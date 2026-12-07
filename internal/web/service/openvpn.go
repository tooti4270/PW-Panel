package service

import (
	"bufio"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"math/big"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/tooti4270/pw-panel/v3/internal/config"
	"github.com/tooti4270/pw-panel/v3/internal/database"
	"github.com/tooti4270/pw-panel/v3/internal/database/model"
	"github.com/tooti4270/pw-panel/v3/internal/logger"
	"github.com/tooti4270/pw-panel/v3/internal/xray"

	"gorm.io/gorm/clause"
)

// OpenVPN daemon lane (Phase 1: simultaneous-connection cap) — a third
// per-inbound daemon family beside mieru/trusttunnel (§5 pattern), with
// one architectural difference the blueprint mandates: authentication
// is NOT rendered into the daemon. The openvpn server is configured
// with username/password auth (no client certs) and defers every
// credential check to the PANEL through hook scripts, because only the
// panel knows the live session count the cap is enforced against:
//
//   - the panel renders, per inbound: a CA + server cert/key (RSA,
//     persisted in the inbound's workdir like the TrustTunnel pair), a
//     static tls-crypt key, server.conf (duplicate-cn, management
//     interface on loopback, auth-user-pass-verify + client-connect /
//     client-disconnect hooks) and the three hook scripts + hook.env;
//   - the OpenVPN username is the panel client's email and the password
//     is the client's panel password (the same identity the mieru /
//     trusttunnel renders write as daemon users);
//   - the cap is the client's EXISTING device limit — Client.
//     WgDeviceLimit, the number the WireGuard lane already enforces
//     (0/unset = unlimited). There is deliberately no OpenVPN-only
//     limit field;
//   - a rejection carries a Persian reason. The auth hook writes the
//     reason into the file OpenVPN ≥ 2.5 names in the
//     $auth_failed_reason_file environment variable (part of the
//     deferred-auth control plumbing); the server then returns it to
//     the client inside AUTH_FAILED and client apps display it;
//   - live sessions live in a DB registry (model.OpenVPNSession) fed
//     by the connect/disconnect hooks AND reconciled by a periodic
//     management-interface poll in the DaemonsJob cadence. A session
//     whose client died without a disconnect hook ages out after
//     OpenVPNSessionTimeout, so the cap never wedges shut.
//
// Flavours: panel-local daemons are supervised by OpenVPNService
// below; agent nodes receive the same rendered files through the
// engines document (§5 node_sidecar.go). The openvpn binary is a
// system package (not a Core Settings component): the lane idles
// while no binary is resolvable.

const engineOpenVPN = "openvpn"

// OpenVPNSessionTimeout is the registry expiry: a session not
// refreshed (by a hook event or a management poll) for this long is
// deleted and stops counting against the cap. The DaemonsJob polls
// every 10s, so 90s tolerates ~8 missed polls (a restarting daemon, a
// busy panel) while still freeing a dead client's slot in about a
// minute and a half.
const OpenVPNSessionTimeout = 90 * time.Second

// Persian rejection reasons delivered to the client app in AUTH_FAILED.
const (
	OvpnReasonBadCredentials = "نام کاربری یا رمز عبور اشتباه است"
	OvpnReasonDisabled       = "اشتراک شما غیرفعال است"
	OvpnReasonExpired        = "اشتراک شما منقضی شده است"
	OvpnReasonExhausted      = "حجم اشتراک شما به پایان رسیده است؛ برای تمدید: @AliPW2"
	OvpnReasonCap            = "به سقف تعداد کاربر اشتراک خود رسیده‌اید؛ برای اضافه کردن کاربر با @AliPW2 در تماس باشید"
	// OvpnReasonEmergency is the Phase 2 window gate: inside the
	// emergency window a connect needs emergency volume remaining.
	// Ali's order (2026-12-07): the in-window no-volume denial is
	// ONE message — whether the client never had emergency volume
	// or had it and spent it — identical to the enforcer's
	// OvpnReasonEmergencyExhausted text, with the renewal contact.
	OvpnReasonEmergency = "حجم اضطراری شما تموم شده است؛ برای تمدید: @AliPW2"
)

type openvpnSettings struct {
	// Proto is "udp" (default) or "tcp".
	Proto string `json:"proto"`
	// Network optionally pins the tunnel subnet (a /24, e.g.
	// "10.80.3.0"); empty derives one from the inbound id.
	Network string `json:"network"`
	// HookBaseURL is the panel base URL the hook scripts on an agent
	// NODE call (e.g. "https://panel.example.com/panel"). Unused for
	// panel-local inbounds, whose scripts call the loopback listener.
	HookBaseURL string `json:"hookBaseUrl"`
	// EmergencyWindowStart / EmergencyWindowEnd were this inbound's
	// override of the panel-global emergency window (Phase 2). The
	// 2026-12-06 rework moved the window onto the CLIENT (plus the
	// panel force switch); these fields are still parsed so stored
	// settings keep loading, but nothing resolves a window from them
	// any more — see ResolveEmergencyWindowForClient.
	EmergencyWindowStart string `json:"emergencyWindowStart"`
	EmergencyWindowEnd   string `json:"emergencyWindowEnd"`
	// SpeedNormalMbps / SpeedEmergencyMbps are this inbound's
	// override of the panel-global OpenVPN speeds (Phase 3), in
	// megabits per second, 0 = unlimited. A nil pointer inherits the
	// global default for that value; see ResolveOpenVPNSpeeds.
	SpeedNormalMbps    *int `json:"speedNormalMbps"`
	SpeedEmergencyMbps *int `json:"speedEmergencyMbps"`

	// --- Form fields (2026-12-07): the inbound create/edit UI -------
	// Every field below defaults to the pre-form auto behaviour, so an
	// inbound that never opens the new form renders byte-identical
	// configs to the ones the panel generated before the form existed.

	// DNS1 / DNS2 are the DNS servers pushed to clients. An empty
	// pair renders the panel defaults (1.1.1.1 / 8.8.8.8); a single
	// set value renders alone.
	DNS1 string `json:"dns1"`
	DNS2 string `json:"dns2"`
	// MTU is the tun-mtu written to the server config and the
	// delivered profiles; 0 = unset (OpenVPN's built-in default).
	MTU int `json:"mtu"`
	// CipherMode is the form's preset label ("new" | "all" | "old" |
	// "custom", mirroring the vpn-ui form). It is informational —
	// Ciphers is the authoritative list the renderer consumes.
	CipherMode string `json:"cipherMode"`
	// Ciphers is the data-ciphers list, in preference order. Empty =
	// the default AEAD pair (AES-256-GCM:AES-128-GCM). Entries are
	// filtered against OpenVPNCipherCatalog at render time, so a
	// hand-edited settings blob can never inject a bogus directive.
	Ciphers []string `json:"ciphers"`
	// AuthDigest is the `auth` directive; empty = SHA256.
	AuthDigest string `json:"authDigest"`
	// Compression is "" (off, the default and the safe choice) or
	// one of "lz4-v2" | "lz4" | "lzo".
	Compression string `json:"compression"`
	// RedirectGateway pushes redirect-gateway def1 bypass-dhcp;
	// nil = true (the pre-form behaviour).
	RedirectGateway *bool `json:"redirectGateway"`
	// ClientToClient emits the client-to-client directive.
	ClientToClient bool `json:"clientToClient"`
	// KeepalivePing / KeepaliveRestart are the keepalive pair;
	// 0 = the pre-form defaults (10 / 60).
	KeepalivePing    int `json:"keepalivePing"`
	KeepaliveRestart int `json:"keepaliveRestart"`
	// RenegSec, when set, emits reneg-sec; nil = not emitted.
	RenegSec *int `json:"renegSec"`
	// TLSCryptEnable toggles the tls-crypt wrap; nil = true (the
	// pre-form behaviour — every existing profile carries the key).
	TLSCryptEnable *bool `json:"tlsCryptEnable"`
	// FriendlyName, when set, is written into delivered profiles as
	// setenv FRIENDLY_NAME (the name OpenVPN Connect lists).
	FriendlyName string `json:"friendlyName"`
}

// OpenVPNCipherCatalog is every data cipher the bundled OpenVPN 2.6 /
// OpenSSL 3 builds can negotiate — the same catalog the vpn-ui form
// offers. Order is the form's display order (AEAD first).
var OpenVPNCipherCatalog = []string{
	"AES-256-GCM", "AES-192-GCM", "AES-128-GCM", "CHACHA20-POLY1305",
	"AES-256-CBC", "AES-192-CBC", "AES-128-CBC",
	"CAMELLIA-256-CBC", "CAMELLIA-192-CBC", "CAMELLIA-128-CBC",
	"ARIA-256-CBC", "ARIA-192-CBC", "ARIA-128-CBC",
	"SM4-CBC", "SEED-CBC", "BF-CBC", "CAST5-CBC",
	"DES-EDE3-CBC", "DES-EDE-CBC", "DES-CBC",
	"RC2-CBC", "RC2-64-CBC", "RC2-40-CBC",
}

// OpenVPNCipherModes mirrors the vpn-ui form's preset selections.
var OpenVPNCipherModes = map[string][]string{
	"new": {"AES-256-GCM", "AES-128-GCM", "CHACHA20-POLY1305"},
	"old": {"AES-256-CBC", "AES-192-CBC", "AES-128-CBC", "BF-CBC", "DES-EDE3-CBC"},
	"all": {"AES-256-GCM", "AES-128-GCM", "CHACHA20-POLY1305",
		"AES-256-CBC", "AES-192-CBC", "AES-128-CBC", "BF-CBC", "DES-EDE3-CBC"},
}

var openvpnCipherSet = func() map[string]bool {
	m := make(map[string]bool, len(OpenVPNCipherCatalog))
	for _, c := range OpenVPNCipherCatalog {
		m[c] = true
	}
	return m
}()

var openvpnAEADSet = map[string]bool{
	"AES-256-GCM": true, "AES-192-GCM": true, "AES-128-GCM": true,
	"CHACHA20-POLY1305": true,
}

// dnsServers resolves the pushed DNS list.
func (st openvpnSettings) dnsServers() []string {
	out := []string{}
	for _, d := range []string{strings.TrimSpace(st.DNS1), strings.TrimSpace(st.DNS2)} {
		if d != "" {
			out = append(out, d)
		}
	}
	if len(out) == 0 {
		return []string{"1.1.1.1", "8.8.8.8"}
	}
	return out
}

// cipherList resolves the data-ciphers list: stored entries filtered
// to the catalog, or the default AEAD pair when nothing valid remains.
func (st openvpnSettings) cipherList() []string {
	out := []string{}
	seen := map[string]bool{}
	for _, c := range st.Ciphers {
		c = strings.ToUpper(strings.TrimSpace(c))
		if openvpnCipherSet[c] && !seen[c] {
			seen[c] = true
			out = append(out, c)
		}
	}
	if len(out) == 0 {
		return []string{"AES-256-GCM", "AES-128-GCM"}
	}
	return out
}

// cipherFallback returns the first CBC cipher in the list (the
// data-ciphers-fallback for pre-2.4 clients), or "" when the list is
// AEAD-only.
func (st openvpnSettings) cipherFallback() string {
	for _, c := range st.cipherList() {
		if !openvpnAEADSet[c] {
			return c
		}
	}
	return ""
}

func (st openvpnSettings) authDigest() string {
	switch strings.ToUpper(strings.TrimSpace(st.AuthDigest)) {
	case "SHA1", "SHA224", "SHA256", "SHA384", "SHA512":
		return strings.ToUpper(strings.TrimSpace(st.AuthDigest))
	}
	return "SHA256"
}

func (st openvpnSettings) compressionAlg() string {
	switch strings.ToLower(strings.TrimSpace(st.Compression)) {
	case "lz4-v2", "lz4", "lzo":
		return strings.ToLower(strings.TrimSpace(st.Compression))
	}
	return ""
}

func (st openvpnSettings) redirectGateway() bool {
	return st.RedirectGateway == nil || *st.RedirectGateway
}

func (st openvpnSettings) tlsCrypt() bool {
	return st.TLSCryptEnable == nil || *st.TLSCryptEnable
}

func (st openvpnSettings) keepalive() (int, int) {
	ping, restart := st.KeepalivePing, st.KeepaliveRestart
	if ping <= 0 {
		ping = 10
	}
	if restart <= 0 {
		restart = 60
	}
	return ping, restart
}

func parseOpenVPNSettings(inbound *model.Inbound) openvpnSettings {
	var st openvpnSettings
	if strings.TrimSpace(inbound.Settings) != "" {
		var raw map[string]json.RawMessage
		if err := json.Unmarshal([]byte(inbound.Settings), &raw); err == nil {
			if b, ok := raw["proto"]; ok {
				_ = json.Unmarshal(b, &st.Proto)
			}
			if b, ok := raw["network"]; ok {
				_ = json.Unmarshal(b, &st.Network)
			}
			if b, ok := raw["hookBaseUrl"]; ok {
				_ = json.Unmarshal(b, &st.HookBaseURL)
			}
			if b, ok := raw["emergencyWindowStart"]; ok {
				_ = json.Unmarshal(b, &st.EmergencyWindowStart)
			}
			if b, ok := raw["emergencyWindowEnd"]; ok {
				_ = json.Unmarshal(b, &st.EmergencyWindowEnd)
			}
			if b, ok := raw["speedNormalMbps"]; ok {
				_ = json.Unmarshal(b, &st.SpeedNormalMbps)
			}
			if b, ok := raw["speedEmergencyMbps"]; ok {
				_ = json.Unmarshal(b, &st.SpeedEmergencyMbps)
			}
			if b, ok := raw["dns1"]; ok {
				_ = json.Unmarshal(b, &st.DNS1)
			}
			if b, ok := raw["dns2"]; ok {
				_ = json.Unmarshal(b, &st.DNS2)
			}
			if b, ok := raw["mtu"]; ok {
				_ = json.Unmarshal(b, &st.MTU)
			}
			if b, ok := raw["cipherMode"]; ok {
				_ = json.Unmarshal(b, &st.CipherMode)
			}
			if b, ok := raw["ciphers"]; ok {
				_ = json.Unmarshal(b, &st.Ciphers)
			}
			if b, ok := raw["authDigest"]; ok {
				_ = json.Unmarshal(b, &st.AuthDigest)
			}
			if b, ok := raw["compression"]; ok {
				_ = json.Unmarshal(b, &st.Compression)
			}
			if b, ok := raw["redirectGateway"]; ok {
				_ = json.Unmarshal(b, &st.RedirectGateway)
			}
			if b, ok := raw["clientToClient"]; ok {
				_ = json.Unmarshal(b, &st.ClientToClient)
			}
			if b, ok := raw["keepalivePing"]; ok {
				_ = json.Unmarshal(b, &st.KeepalivePing)
			}
			if b, ok := raw["keepaliveRestart"]; ok {
				_ = json.Unmarshal(b, &st.KeepaliveRestart)
			}
			if b, ok := raw["renegSec"]; ok {
				_ = json.Unmarshal(b, &st.RenegSec)
			}
			if b, ok := raw["tlsCryptEnable"]; ok {
				_ = json.Unmarshal(b, &st.TLSCryptEnable)
			}
			if b, ok := raw["friendlyName"]; ok {
				_ = json.Unmarshal(b, &st.FriendlyName)
			}
		}
	}
	if st.Proto != "tcp" {
		st.Proto = "udp"
	}
	return st
}

// openvpnSubnet resolves the inbound's tunnel /24 network address.
func openvpnSubnet(inbound *model.Inbound) string {
	st := parseOpenVPNSettings(inbound)
	if n := strings.TrimSpace(st.Network); n != "" {
		if ip := net.ParseIP(n); ip != nil && ip.To4() != nil {
			return ip.String()
		}
	}
	return fmt.Sprintf("10.80.%d.0", inbound.Id%256)
}

// openvpnMgmtPort is the 127.0.0.1 management-interface port of one
// inbound's daemon, derived from the inbound id (TrustTunnel metrics
// port pattern).
func openvpnMgmtPort(inboundId int) int {
	return 39100 + (inboundId % 800)
}

// IsOpenVPNInbound reports whether this inbound belongs to the openvpn
// daemon set: an ENABLED local openvpn inbound.
func IsOpenVPNInbound(inbound *model.Inbound) bool {
	return inbound != nil && inbound.Enable && inbound.NodeID == nil && inbound.Protocol == model.OpenVPN
}

// IsOpenVPNShaped is IsOpenVPNInbound without the enable/node checks.
func IsOpenVPNShaped(inbound *model.Inbound) bool {
	return inbound != nil && inbound.Protocol == model.OpenVPN
}

func openvpnWorkDir(inboundId int) string {
	return absBinPath("openvpn", fmt.Sprintf("inbound-%d", inboundId))
}

// OpenVPNBinaryPath resolves the openvpn binary: a bin-dir override
// first, then PATH (the system package).
func OpenVPNBinaryPath() string {
	p := absBinPath("openvpn-" + runtime.GOOS + "-" + runtime.GOARCH)
	if _, err := os.Stat(p); err == nil {
		return p
	}
	if lp, err := exec.LookPath("openvpn"); err == nil {
		return lp
	}
	return p
}

func openvpnBinaryAvailable() bool {
	_, err := os.Stat(OpenVPNBinaryPath())
	return err == nil
}

// --- persisted per-inbound material (CA, server cert, tls-crypt, hook secret) --

type openvpnMaterial struct {
	CACertPEM     []byte
	CAKeyPEM      []byte
	ServerCertPEM []byte
	ServerKeyPEM  []byte
	TLSCryptKey   []byte
	HookSecret    string
}

func openvpnMaterialFiles() []string {
	return []string{"ca.crt", "ca.key", "server.crt", "server.key", "tc.key", "hook-secret.txt"}
}

// loadOrCreateOpenVPNMaterial returns the inbound's persisted key
// material, generating and persisting the whole set on first use (the
// TrustTunnel cert discipline: the panel's workdir copy is the source
// of truth, and node renders read the very files clients pin).
func loadOrCreateOpenVPNMaterial(dir string) (*openvpnMaterial, error) {
	read := func(name string) ([]byte, bool) {
		b, err := os.ReadFile(filepath.Join(dir, name))
		return b, err == nil && len(b) > 0
	}
	m := &openvpnMaterial{}
	var ok bool
	if m.CACertPEM, ok = read("ca.crt"); ok {
		if m.CAKeyPEM, ok = read("ca.key"); ok {
			if m.ServerCertPEM, ok = read("server.crt"); ok {
				if m.ServerKeyPEM, ok = read("server.key"); ok {
					if m.TLSCryptKey, ok = read("tc.key"); ok {
						if sec, sok := read("hook-secret.txt"); sok {
							m.HookSecret = strings.TrimSpace(string(sec))
							return m, nil
						}
					}
				}
			}
		}
	}
	fresh, err := generateOpenVPNMaterial()
	if err != nil {
		return nil, err
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return nil, err
	}
	writes := []struct {
		name string
		data []byte
		mode os.FileMode
	}{
		{"ca.crt", fresh.CACertPEM, 0o644},
		{"ca.key", fresh.CAKeyPEM, 0o600},
		{"server.crt", fresh.ServerCertPEM, 0o644},
		{"server.key", fresh.ServerKeyPEM, 0o600},
		{"tc.key", fresh.TLSCryptKey, 0o600},
		{"hook-secret.txt", []byte(fresh.HookSecret + "\n"), 0o600},
	}
	for _, w := range writes {
		if err := os.WriteFile(filepath.Join(dir, w.name), w.data, w.mode); err != nil {
			return nil, err
		}
	}
	return fresh, nil
}

func generateOpenVPNMaterial() (*openvpnMaterial, error) {
	serial := func() (*big.Int, error) {
		return rand.Int(rand.Reader, new(big.Int).Lsh(big.NewInt(1), 128))
	}
	caKey, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		return nil, err
	}
	caSerial, err := serial()
	if err != nil {
		return nil, err
	}
	caTmpl := &x509.Certificate{
		SerialNumber:          caSerial,
		Subject:               pkix.Name{CommonName: "OpenVPN CA"},
		NotBefore:             time.Now().Add(-time.Hour),
		NotAfter:              time.Now().AddDate(10, 0, 0),
		KeyUsage:              x509.KeyUsageCertSign | x509.KeyUsageDigitalSignature,
		BasicConstraintsValid: true,
		IsCA:                  true,
	}
	caDER, err := x509.CreateCertificate(rand.Reader, caTmpl, caTmpl, &caKey.PublicKey, caKey)
	if err != nil {
		return nil, err
	}
	srvKey, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		return nil, err
	}
	srvSerial, err := serial()
	if err != nil {
		return nil, err
	}
	srvTmpl := &x509.Certificate{
		SerialNumber:          srvSerial,
		Subject:               pkix.Name{CommonName: "server"},
		NotBefore:             time.Now().Add(-time.Hour),
		NotAfter:              time.Now().AddDate(10, 0, 0),
		KeyUsage:              x509.KeyUsageDigitalSignature | x509.KeyUsageKeyEncipherment,
		ExtKeyUsage:           []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
		BasicConstraintsValid: true,
	}
	srvDER, err := x509.CreateCertificate(rand.Reader, srvTmpl, caTmpl, &srvKey.PublicKey, caKey)
	if err != nil {
		return nil, err
	}
	// tls-crypt static key: 256 random bytes in the OpenVPN Static
	// key V1 text format (512 hex chars, 32 per line).
	raw := make([]byte, 256)
	if _, err := rand.Read(raw); err != nil {
		return nil, err
	}
	hexStr := hex.EncodeToString(raw)
	var tc strings.Builder
	tc.WriteString("#\n# 2048 bit OpenVPN static key (tls-crypt)\n#\n-----BEGIN OpenVPN Static key V1-----\n")
	for i := 0; i < len(hexStr); i += 32 {
		end := i + 32
		if end > len(hexStr) {
			end = len(hexStr)
		}
		tc.WriteString(hexStr[i:end] + "\n")
	}
	tc.WriteString("-----END OpenVPN Static key V1-----\n")
	secRaw := make([]byte, 32)
	if _, err := rand.Read(secRaw); err != nil {
		return nil, err
	}
	return &openvpnMaterial{
		CACertPEM:     pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: caDER}),
		CAKeyPEM:      pem.EncodeToMemory(&pem.Block{Type: "RSA PRIVATE KEY", Bytes: x509.MarshalPKCS1PrivateKey(caKey)}),
		ServerCertPEM: pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: srvDER}),
		ServerKeyPEM:  pem.EncodeToMemory(&pem.Block{Type: "RSA PRIVATE KEY", Bytes: x509.MarshalPKCS1PrivateKey(srvKey)}),
		TLSCryptKey:   []byte(tc.String()),
		HookSecret:    hex.EncodeToString(secRaw),
	}, nil
}

// --- rendering ---------------------------------------------------------------

// RenderOpenVPNFiles renders one inbound's complete daemon file set:
// server.conf, the key material, the three hook scripts and hook.env.
// dir is the directory the config's paths reference — the local lane
// passes the inbound's absolute workdir; a NODE render passes "" so
// the files reference their own basenames (the node's agent writes
// them into the daemon's workdir). hookURL is the full panel hook
// endpoint the scripts POST to. Pure apart from material persistence.
func RenderOpenVPNFiles(inbound *model.Inbound, dir string, hookURL string) (map[string][]byte, error) {
	mat, err := loadOrCreateOpenVPNMaterial(openvpnWorkDir(inbound.Id))
	if err != nil {
		return nil, err
	}
	return renderOpenVPNFiles(inbound, dir, hookURL, mat)
}

func renderOpenVPNFiles(inbound *model.Inbound, dir string, hookURL string, mat *openvpnMaterial) (map[string][]byte, error) {
	st := parseOpenVPNSettings(inbound)
	join := func(name string) string { return filepath.Join(dir, name) }
	listen := strings.TrimSpace(inbound.Listen)
	var conf strings.Builder
	fmt.Fprintf(&conf, "port %d\n", inbound.Port)
	fmt.Fprintf(&conf, "proto %s\n", st.Proto)
	if listen != "" && listen != "0.0.0.0" && listen != "::" {
		fmt.Fprintf(&conf, "local %s\n", listen)
	}
	conf.WriteString("dev tun\n")
	if st.MTU > 0 {
		fmt.Fprintf(&conf, "tun-mtu %d\n", st.MTU)
	}
	conf.WriteString("topology subnet\n")
	fmt.Fprintf(&conf, "server %s 255.255.255.0\n", openvpnSubnet(inbound))
	fmt.Fprintf(&conf, "ifconfig-pool-persist %s\n", join("ipp.txt"))
	fmt.Fprintf(&conf, "ca %s\n", join("ca.crt"))
	fmt.Fprintf(&conf, "cert %s\n", join("server.crt"))
	fmt.Fprintf(&conf, "key %s\n", join("server.key"))
	conf.WriteString("dh none\n")
	conf.WriteString("ecdh-curve prime256v1\n")
	if st.tlsCrypt() {
		fmt.Fprintf(&conf, "tls-crypt %s\n", join("tc.key"))
	}
	ciphers := st.cipherList()
	fmt.Fprintf(&conf, "data-ciphers %s\n", strings.Join(ciphers, ":"))
	fmt.Fprintf(&conf, "cipher %s\n", ciphers[0])
	if fb := st.cipherFallback(); fb != "" {
		// Pre-2.4 clients don't negotiate data-ciphers; the fallback
		// is the first legacy cipher the operator allowed.
		fmt.Fprintf(&conf, "data-ciphers-fallback %s\n", fb)
	}
	fmt.Fprintf(&conf, "auth %s\n", st.authDigest())
	if alg := st.compressionAlg(); alg != "" {
		fmt.Fprintf(&conf, "compress %s\n", alg)
		fmt.Fprintf(&conf, "push \"compress %s\"\n", alg)
	}
	// duplicate-cn: one identity may hold several simultaneous
	// sessions — the CAP (enforced at auth time by the panel) is what
	// limits them, not the certificate name.
	conf.WriteString("duplicate-cn\n")
	if st.ClientToClient {
		conf.WriteString("client-to-client\n")
	}
	// Username/password is the ONLY client credential: no client
	// certificates exist in this lane. verify-client-cert none is
	// the OpenVPN >= 2.5 spelling (client-cert-not-required is gone
	// in 2.6); without it the TLS handshake stalls waiting for a
	// client cert that never comes. username-as-common-name makes
	// the authenticated username the session's common name, which is
	// what the hooks and the management status key sessions by.
	conf.WriteString("verify-client-cert none\n")
	conf.WriteString("username-as-common-name\n")
	conf.WriteString("script-security 2\n")
	fmt.Fprintf(&conf, "auth-user-pass-verify %s via-file\n", join("auth.sh"))
	fmt.Fprintf(&conf, "client-connect %s\n", join("connect.sh"))
	fmt.Fprintf(&conf, "client-disconnect %s\n", join("disconnect.sh"))
	// Management interface on loopback only: the panel polls it to
	// reconcile the session registry and fold traffic (Phase 3 will
	// also kill sessions through it).
	fmt.Fprintf(&conf, "management 127.0.0.1 %d\n", openvpnMgmtPort(inbound.Id))
	// keepalive 10 60: the server drops a peer that stays silent for
	// ~120s, which bounds how long a dead client's ghost session can
	// occupy a cap slot in the management status (the registry poll
	// trusts the status while the server still lists the session).
	kaPing, kaRestart := st.keepalive()
	fmt.Fprintf(&conf, "keepalive %d %d\n", kaPing, kaRestart)
	if st.RenegSec != nil {
		fmt.Fprintf(&conf, "reneg-sec %d\n", *st.RenegSec)
	}
	conf.WriteString("persist-key\n")
	conf.WriteString("persist-tun\n")
	if st.Proto == "udp" {
		conf.WriteString("explicit-exit-notify 1\n")
	}
	if st.redirectGateway() {
		conf.WriteString("push \"redirect-gateway def1 bypass-dhcp\"\n")
	}
	for _, dns := range st.dnsServers() {
		fmt.Fprintf(&conf, "push \"dhcp-option DNS %s\"\n", dns)
	}
	conf.WriteString("verb 3\n")

	hookEnv := fmt.Sprintf("PANEL_HOOK_URL=%s\nOVPN_INBOUND_ID=%d\nOVPN_HOOK_SECRET=%s\n",
		hookURL, inbound.Id, mat.HookSecret)

	files := map[string][]byte{
		"server.conf": []byte(conf.String()),
		"ca.crt":      mat.CACertPEM,
		"ca.key":      mat.CAKeyPEM,
		"server.crt":  mat.ServerCertPEM,
		"server.key":  mat.ServerKeyPEM,
		"tc.key":      mat.TLSCryptKey,
		"hook.env":    []byte(hookEnv),
		"auth.sh":     []byte(ovpnAuthScript),
		"connect.sh":  []byte(ovpnConnectScript),
		"disconnect.sh": []byte(ovpnDisconnectScript),
	}
	return files, nil
}

// The hook scripts are standalone POSIX sh: they run on whatever
// machine runs the daemon (panel host or agent node), read hook.env
// from their own directory, and talk to the panel's hook endpoint with
// curl. They never print the secret or the password anywhere.
const ovpnHookPreamble = `#!/bin/sh
# Rendered by the panel — do not edit; regenerated on every sync.
DIR=$(CDPATH= cd -- "$(dirname -- "$0")" && pwd)
. "$DIR/hook.env"
`

const ovpnAuthScript = ovpnHookPreamble + `
# auth-user-pass-verify (via-file): $1 names a temp file whose first
# line is the username and second line the password. via-file is
# used because via-env delivers an EMPTY $password on OpenVPN 2.6
# (proven on the staging rig: username arrived, password did not,
# and every login failed as bad credentials). The panel answers
# ALLOW or "DENY <reason>".
username=$(sed -n '1p' "$1")
password=$(sed -n '2p' "$1")
resp=$(curl -sk --max-time 10 -X POST "$PANEL_HOOK_URL" \
  --data-urlencode "event=auth" \
  --data-urlencode "inboundId=$OVPN_INBOUND_ID" \
  --data-urlencode "secret=$OVPN_HOOK_SECRET" \
  --data-urlencode "username=$username" \
  --data-urlencode "password=$password" 2>/dev/null)
case "$resp" in
  ALLOW*)
    exit 0
    ;;
  DENY*)
    reason=$(printf '%s' "$resp" | sed 's/^DENY *//')
    # OpenVPN >= 2.5 deferred-auth reason plumbing: the reason written
    # to $auth_failed_reason_file is returned to the client inside
    # AUTH_FAILED and displayed by client apps.
    if [ -n "$auth_failed_reason_file" ] && [ -n "$reason" ]; then
      printf '%s' "$reason" > "$auth_failed_reason_file" 2>/dev/null
    fi
    exit 1
    ;;
  *)
    # Panel unreachable or garbled reply: fail closed.
    exit 1
    ;;
esac
`

const ovpnConnectScript = ovpnHookPreamble + `
# client-connect: register the session. Never block a connection on
# registry trouble — the management poll reconciles regardless.
curl -sk --max-time 5 -X POST "$PANEL_HOOK_URL" \
  --data-urlencode "event=connect" \
  --data-urlencode "inboundId=$OVPN_INBOUND_ID" \
  --data-urlencode "secret=$OVPN_HOOK_SECRET" \
  --data-urlencode "username=$common_name" \
  --data-urlencode "virtualIp=$ifconfig_pool_remote_ip" \
  --data-urlencode "realIp=$untrusted_ip" \
  --data-urlencode "connectedAt=$time_unix" >/dev/null 2>&1
exit 0
`

const ovpnDisconnectScript = ovpnHookPreamble + `
# client-disconnect: drop the session from the registry.
curl -sk --max-time 5 -X POST "$PANEL_HOOK_URL" \
  --data-urlencode "event=disconnect" \
  --data-urlencode "inboundId=$OVPN_INBOUND_ID" \
  --data-urlencode "secret=$OVPN_HOOK_SECRET" \
  --data-urlencode "username=$common_name" \
  --data-urlencode "virtualIp=$ifconfig_pool_remote_ip" \
  --data-urlencode "realIp=$untrusted_ip" >/dev/null 2>&1
exit 0
`

// BuildOpenVPNClientConfig renders the delivered .ovpn artefact for
// one client of an inbound: embedded CA + tls-crypt key, username /
// password auth (the client app prompts; the username is the panel
// email and the password the panel password).
func BuildOpenVPNClientConfig(inbound *model.Inbound, address string, client model.Client) (string, error) {
	mat, err := loadOrCreateOpenVPNMaterial(openvpnWorkDir(inbound.Id))
	if err != nil {
		return "", err
	}
	st := parseOpenVPNSettings(inbound)
	var b strings.Builder
	b.WriteString("client\n")
	b.WriteString("dev tun\n")
	if st.MTU > 0 {
		fmt.Fprintf(&b, "tun-mtu %d\n", st.MTU)
	}
	fmt.Fprintf(&b, "proto %s\n", st.Proto)
	fmt.Fprintf(&b, "remote %s %d\n", address, inbound.Port)
	b.WriteString("resolv-retry infinite\n")
	b.WriteString("nobind\n")
	b.WriteString("persist-key\n")
	b.WriteString("persist-tun\n")
	b.WriteString("remote-cert-tls server\n")
	ciphers := st.cipherList()
	fmt.Fprintf(&b, "data-ciphers %s\n", strings.Join(ciphers, ":"))
	fmt.Fprintf(&b, "cipher %s\n", ciphers[0])
	fmt.Fprintf(&b, "auth %s\n", st.authDigest())
	if alg := st.compressionAlg(); alg != "" {
		fmt.Fprintf(&b, "compress %s\n", alg)
	}
	b.WriteString("auth-user-pass\n")
	if name := openvpnFriendlyName(st.FriendlyName); name != "" {
		fmt.Fprintf(&b, "setenv FRIENDLY_NAME \"%s\"\n", name)
	}
	b.WriteString("verb 3\n")
	b.WriteString("<ca>\n")
	b.Write(mat.CACertPEM)
	b.WriteString("</ca>\n")
	if st.tlsCrypt() {
		b.WriteString("<tls-crypt>\n")
		b.Write(mat.TLSCryptKey)
		b.WriteString("</tls-crypt>\n")
	}
	return b.String(), nil
}

// openvpnFriendlyName strips characters that would break the profile
// line (quotes, newlines) from the operator-chosen profile name.
func openvpnFriendlyName(s string) string {
	s = strings.Map(func(r rune) rune {
		if r == '"' || r == '\n' || r == '\r' {
			return -1
		}
		return r
	}, s)
	return strings.TrimSpace(s)
}

// --- session registry --------------------------------------------------------

// ovpnSessionUpsert inserts or refreshes one registry row.
func ovpnSessionUpsert(s *model.OpenVPNSession) {
	db := database.GetDB()
	if db == nil {
		return
	}
	if err := db.Clauses(clause.OnConflict{
		Columns:   []clause.Column{{Name: "inbound_id"}, {Name: "email"}, {Name: "virtual_ip"}},
		DoUpdates: clause.AssignmentColumns([]string{"common_name", "real_ip", "last_seen", "node_id"}),
	}).Create(s).Error; err != nil {
		logger.Warning("openvpn registry: upsert failed:", err)
	}
}

// RecordOpenVPNSessionConnect is the connect-hook / poll entry point.
func RecordOpenVPNSessionConnect(inboundId, nodeId int, email, virtualIP, realIP string, connectedAt int64) {
	now := time.Now().Unix()
	if connectedAt <= 0 {
		connectedAt = now
	}
	ovpnSessionUpsert(&model.OpenVPNSession{
		InboundId: inboundId, NodeId: nodeId, Email: email, CommonName: email,
		VirtualIP: virtualIP, RealIP: realIP, ConnectedAt: connectedAt, LastSeen: now,
	})
}

// RecordOpenVPNSessionDisconnect drops one session (disconnect hook).
func RecordOpenVPNSessionDisconnect(inboundId int, email, virtualIP string) {
	db := database.GetDB()
	if db == nil {
		return
	}
	q := db.Where("inbound_id = ? AND email = ?", inboundId, email)
	if virtualIP != "" {
		q = q.Where("virtual_ip = ?", virtualIP)
	}
	if err := q.Delete(&model.OpenVPNSession{}).Error; err != nil {
		logger.Warning("openvpn registry: disconnect delete failed:", err)
	}
}

// ExpireStaleOpenVPNSessions deletes every session not refreshed
// within OpenVPNSessionTimeout. Returns the number removed.
func ExpireStaleOpenVPNSessions() int64 {
	db := database.GetDB()
	if db == nil {
		return 0
	}
	cutoff := time.Now().Add(-OpenVPNSessionTimeout).Unix()
	res := db.Where("last_seen < ?", cutoff).Delete(&model.OpenVPNSession{})
	if res.Error != nil {
		logger.Warning("openvpn registry: expiry failed:", res.Error)
		return 0
	}
	return res.RowsAffected
}

// CountLiveOpenVPNSessions counts one client's live sessions across
// ALL openvpn inbounds (the device limit is a property of the client,
// not of one inbound), expiring stale rows first.
func CountLiveOpenVPNSessions(email string) int {
	ExpireStaleOpenVPNSessions()
	db := database.GetDB()
	if db == nil {
		return 0
	}
	var n int64
	if err := db.Model(&model.OpenVPNSession{}).Where("email = ?", email).Count(&n).Error; err != nil {
		logger.Warning("openvpn registry: count failed:", err)
		return 0
	}
	return int(n)
}

// ListOpenVPNSessions returns the registry rows of one inbound (or all
// inbounds when inboundId <= 0), freshest first.
func ListOpenVPNSessions(inboundId int) ([]model.OpenVPNSession, error) {
	db := database.GetDB()
	if db == nil {
		return nil, nil
	}
	var rows []model.OpenVPNSession
	q := db.Order("last_seen DESC")
	if inboundId > 0 {
		q = q.Where("inbound_id = ?", inboundId)
	}
	err := q.Find(&rows).Error
	return rows, err
}

// --- auth decision -----------------------------------------------------------

// openVPNAuthFacts is the pure input of the auth decision, split out
// so the reason selection is unit-testable without a database.
type openVPNAuthFacts struct {
	Found        bool
	Attached     bool
	PasswordOK   bool
	Enabled      bool
	Expired      bool
	Exhausted    bool
	LiveSessions int
	DeviceLimit  int // resolved cap (OpenVPNDeviceLimitFor); 0 = unlimited
	// Phase 2 window gate facts. InWindow is false whenever no
	// emergency window is resolved, so every Phase 1 decision is
	// reproduced exactly for the zero value.
	InWindow           bool
	EmergencyRemaining int64 // bytes; <= 0 means no emergency volume
	// GroupPoolCutoff is true when the client sits in the recorded
	// disabled set of a group whose shared-pool cutoff is active
	// (groups.cutoff_active + cutoff_clients, written by
	// GroupService.applyGroupCutoff): the client is off because the
	// GROUP pool ran out, which the denial names as volume
	// exhaustion, not a plain disable.
	GroupPoolCutoff bool
}

// evaluateOpenVPNAuth maps facts to (allow, Persian reason). Order
// matters: credential failures report as bad credentials even for a
// disabled account (the caller proved nothing yet), then account
// state — with a depletion-switched client re-routed to the volume
// reason inside the disabled branch — then the cap last: the cap is
// only meaningful for an otherwise-valid login.
func evaluateOpenVPNAuth(f openVPNAuthFacts) (bool, string) {
	if !f.Found || !f.Attached || !f.PasswordOK {
		return false, OvpnReasonBadCredentials
	}
	if !f.Enabled {
		// A client the panel itself switched off because a pool ran
		// dry must not read as a plain «غیرفعال است» to its user —
		// the denial names the pool that blocks it NOW (Ali's order,
		// 2026-12-07). The depletion judgement is durable state,
		// never a guess about who flipped the switch: Exhausted is
		// the traffic-row-vs-quota predicate the panel's own
		// lifecycle uses (disableInvalidClients / ClientResetCycle.
		// Depleted, plus the emergency model's configured-empty
		// normal pool), and GroupPoolCutoff is the cutoff's own
		// recorded marker. A manual disable with volume remaining
		// has neither and keeps the plain disabled reason; so does
		// the total=0 emergency-off client, whose 0 means unlimited
		// (Exhausted stays false there by construction).
		// Inside the emergency window the emergency pool is the
		// live gate, so its message takes precedence whenever it
		// is the pool that is empty right now.
		if f.InWindow && f.EmergencyRemaining <= 0 {
			return false, OvpnReasonEmergency
		}
		if f.Exhausted || f.GroupPoolCutoff {
			return false, OvpnReasonExhausted
		}
		return false, OvpnReasonDisabled
	}
	if f.Expired {
		return false, OvpnReasonExpired
	}
	if f.InWindow {
		// Emergency window (Phase 2): the normal pool does not
		// operate inside the window, so normal exhaustion is not
		// judged here — the ONLY volume gate is the emergency pool.
		// A connect is allowed only with emergency volume remaining;
		// when it runs out mid-window the remaining balance reads
		// <= 0 and this same gate refuses the next connect.
		if f.EmergencyRemaining <= 0 {
			return false, OvpnReasonEmergency
		}
	} else if f.Exhausted {
		return false, OvpnReasonExhausted
	}
	if f.DeviceLimit > 0 && f.LiveSessions >= f.DeviceLimit {
		return false, OvpnReasonCap
	}
	return true, ""
}

// OpenVPNNormalPoolEmpty reports whether the client's NORMAL pool
// is empty BY CONFIGURATION for the OpenVPN emergency regime: the
// client's emergency switch is on and its normal traffic total
// is 0. The panel-wide convention reads a total of 0 as UNLIMITED;
// inside Ali's emergency model that reading is wrong — a client
// who was given no normal volume has none, so outside its
// emergency window it has nothing to connect with (his live phone
// test, 2026-12-06: a total-0 emergency client connected happily
// after its window ended, at full "unlimited" speed). Clients
// whose emergency switch is OFF keep the panel-wide convention
// untouched, and a positive total keeps the usual usage-based
// exhaustion judged in DecideOpenVPNAuth. The connect gate and
// the window-edge enforcer both judge through this one predicate
// so the two can never drift apart.
func OpenVPNNormalPoolEmpty(emergencyEnabled bool, total int64) bool {
	return emergencyEnabled && total <= 0
}

// OpenVPNDeviceLimitFor resolves the simultaneous-connection cap
// that governs one client's OpenVPN sessions: the client's own
// OpenVPNDeviceLimit when set (> 0), otherwise the client's existing
// WgDeviceLimit (0 = unlimited), exactly the Phase 1 fallback.
func OpenVPNDeviceLimitFor(client *model.Client) int {
	if client == nil {
		return 0
	}
	if client.OpenVPNDeviceLimit > 0 {
		return client.OpenVPNDeviceLimit
	}
	return client.WgDeviceLimit
}

// DecideOpenVPNAuth is the panel-side auth decision the hook endpoint
// serves: it resolves the client, verifies the panel password, the
// account state (enabled / expiry / traffic quota, read from the same
// traffic row every other lane enforces) and finally the
// simultaneous-connection cap against the live registry.
func DecideOpenVPNAuth(inboundId int, username, password string) (bool, string) {
	var clientSvc ClientService
	var inboundSvc InboundService
	f := openVPNAuthFacts{}
	record, err := clientSvc.GetRecordByEmail(nil, username)
	if err != nil || record == nil {
		return evaluateOpenVPNAuth(f)
	}
	f.Found = true
	client := record.ToClient()
	ids, err := clientSvc.GetInboundIdsForEmail(nil, username)
	if err == nil {
		for _, id := range ids {
			if id == inboundId {
				f.Attached = true
				break
			}
		}
	}
	f.PasswordOK = client.Password != "" && client.Password == password
	f.Enabled = client.Enable
	// Per-client OpenVPN cap (rework): the client's own
	// OpenVPNDeviceLimit governs when set; otherwise the existing
	// WgDeviceLimit fallback applies, exactly as Phase 1 shipped.
	f.DeviceLimit = OpenVPNDeviceLimitFor(client)
	now := time.Now().UnixMilli()
	if client.ExpiryTime > 0 && client.ExpiryTime < now {
		f.Expired = true
	}
	if traffic, terr := inboundSvc.GetClientTrafficByEmail(username); terr == nil && traffic != nil {
		if !traffic.Enable {
			f.Enabled = false
		}
		if traffic.ExpiryTime > 0 && traffic.ExpiryTime < now {
			f.Expired = true
		}
		if traffic.Total > 0 && traffic.Up+traffic.Down >= traffic.Total {
			f.Exhausted = true
		}
		// Emergency regime (Ali's live-test fix, 2026-12-06): for a
		// client whose emergency switch is on, a normal total of 0
		// is an EMPTY normal pool, not the panel-wide "unlimited" —
		// outside its window the gate refuses it below; inside the
		// window the emergency pool alone governs, as before.
		if OpenVPNNormalPoolEmpty(record.EmergencyEnabled, traffic.Total) {
			f.Exhausted = true
		}
		f.EmergencyRemaining = traffic.EmergencyRemainingBytes()
	}
	if !f.Enabled {
		// The group-pool fact is only consulted for a switched-off
		// client, so the allow path pays no extra query for it.
		f.GroupPoolCutoff = OpenVPNGroupPoolCutoff(username)
	}
	// Emergency window (rework): is THIS CLIENT inside its effective
	// emergency window right now (the force window while the panel
	// force switch is on, else the client's own window)?
	w, loc := ResolveEmergencyWindowForClient(username)
	f.InWindow = w.Contains(time.Now(), loc)
	if f.DeviceLimit > 0 {
		f.LiveSessions = CountLiveOpenVPNSessions(username)
	}
	return evaluateOpenVPNAuth(f)
}

// OpenVPNGroupPoolCutoff reports whether the client is currently
// switched off by a group's shared-pool cutoff: some group with
// cutoff_active set recorded this email in its cutoff_clients set
// when its pool ran out (GroupService.applyGroupCutoff writes both,
// restoreGroupCutoff clears them together). The marker is durable
// DB state written by the cutoff itself, so a manual disable is
// never misread as a pool cutoff — an email the cutoff did not
// record, or a group whose cutoff is no longer active, does not
// count.
func OpenVPNGroupPoolCutoff(email string) bool {
	db := database.GetDB()
	if db == nil {
		return false
	}
	var rows []model.Group
	if err := db.Model(&model.Group{}).Select("cutoff_clients").
		Where("cutoff_active = ?", true).Find(&rows).Error; err != nil {
		logger.Warning("openvpn auth: group cutoff lookup failed:", err)
		return false
	}
	for _, g := range rows {
		if strings.TrimSpace(g.CutoffClients) == "" {
			continue
		}
		var emails []string
		if err := json.Unmarshal([]byte(g.CutoffClients), &emails); err != nil {
			continue
		}
		for _, e := range emails {
			if e == email {
				return true
			}
		}
	}
	return false
}

// OpenVPNHookNodeID resolves the node a hook event belongs to: the
// payload's own node id when it carries one, otherwise the inbound's
// NodeID (Phase 1.5 fix — the rendered hook scripts send no node id,
// so hook-registered sessions landed with node_id=0 and the registry
// could not attribute node sessions to their node). 0 stays 0 for
// panel-local inbounds.
func OpenVPNHookNodeID(inboundId, payloadNodeId int) int {
	if payloadNodeId > 0 {
		return payloadNodeId
	}
	var inboundSvc InboundService
	if ib, err := inboundSvc.GetInbound(inboundId); err == nil && ib != nil && ib.NodeID != nil {
		return *ib.NodeID
	}
	return 0
}

// VerifyOpenVPNHookSecret checks a hook call's secret against the
// inbound's persisted hook secret.
func VerifyOpenVPNHookSecret(inboundId int, secret string) bool {
	if secret == "" {
		return false
	}
	mat, err := loadOrCreateOpenVPNMaterial(openvpnWorkDir(inboundId))
	if err != nil {
		return false
	}
	return mat.HookSecret == secret
}

// LocalHookURL is the hook endpoint URL for panel-local daemons: the
// panel's own loopback listener under its base path.
func LocalHookURL() string {
	var ss SettingService
	port, err := ss.GetPort()
	if err != nil || port <= 0 {
		port = 2053
	}
	// The PWPANEL_PORT env override wins over the stored setting, the
	// same precedence the web server itself applies at listen time.
	if override, configured, oerr := config.GetPortOverride(); oerr == nil && configured {
		port = override
	}
	base, _ := ss.GetBasePath()
	scheme := "http"
	if cert, cerr := ss.GetCertFile(); cerr == nil && strings.TrimSpace(cert) != "" {
		scheme = "https"
	}
	return fmt.Sprintf("%s://127.0.0.1:%d%s/openvpn/hook", scheme, port, strings.TrimSuffix(base, "/"))
}

// --- local daemon supervision --------------------------------------------------

type OpenVPNService struct{}

type ovpnProc struct {
	cmd  *exec.Cmd
	hash [32]byte
}

var (
	ovpnMu    sync.Mutex
	ovpnProcs = map[int]*ovpnProc{}
)

func ovpnFilesHash(files map[string][]byte) [32]byte {
	h := sha256.New()
	names := make([]string, 0, len(files))
	for name := range files {
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		h.Write([]byte(name))
		h.Write(files[name])
	}
	var sum [32]byte
	copy(sum[:], h.Sum(nil))
	return sum
}

// SyncOpenVPN reconciles the running local openvpn processes with the
// DB: one process per local openvpn inbound, restarted whenever its
// rendered file set changes. Without a resolvable openvpn binary any
// running daemons are stopped and the lane idles.
func (s *OpenVPNService) SyncOpenVPN() {
	if !openvpnBinaryAvailable() {
		ovpnMu.Lock()
		for id := range ovpnProcs {
			s.stopOpenVPNLocked(id)
		}
		ovpnMu.Unlock()
		return
	}
	set, _, _, err := loadDaemonInbounds(model.OpenVPN)
	if err != nil {
		logger.Warning("openvpn daemon: load failed:", err)
		return
	}
	ovpnMu.Lock()
	defer ovpnMu.Unlock()
	alive := map[int]bool{}
	for _, ib := range set {
		alive[ib.Id] = true
		dir := openvpnWorkDir(ib.Id)
		files, err := RenderOpenVPNFiles(ib, dir, LocalHookURL())
		if err != nil {
			logger.Warning("openvpn daemon: render failed (keeping previous config):", err)
			continue
		}
		hash := ovpnFilesHash(files)
		if p, ok := ovpnProcs[ib.Id]; ok && p.cmd.ProcessState == nil && p.hash == hash {
			continue
		}
		if err := os.MkdirAll(dir, 0o755); err != nil {
			logger.Warning("openvpn daemon: workdir failed:", err)
			continue
		}
		failed := false
		for name, data := range files {
			mode := os.FileMode(0o600)
			if strings.HasSuffix(name, ".sh") {
				mode = 0o700
			} else if name == "ca.crt" || name == "server.crt" {
				mode = 0o644
			}
			if err := os.WriteFile(filepath.Join(dir, name), data, mode); err != nil {
				logger.Warning("openvpn daemon: write file failed:", err)
				failed = true
				break
			}
		}
		if failed {
			continue
		}
		s.stopOpenVPNLocked(ib.Id)
		s.startOpenVPNLocked(ib.Id, hash)
	}
	for id := range ovpnProcs {
		if !alive[id] {
			s.stopOpenVPNLocked(id)
		}
	}
}

func (s *OpenVPNService) startOpenVPNLocked(inboundId int, hash [32]byte) {
	dir := openvpnWorkDir(inboundId)
	cmd := exec.Command(OpenVPNBinaryPath(), "--config", filepath.Join(dir, "server.conf"))
	cmd.Dir = dir
	cmd.Stdout = &daemonLogWriter{tag: "openvpn"}
	cmd.Stderr = &daemonLogWriter{tag: "openvpn"}
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	if err := cmd.Start(); err != nil {
		logger.Warning("openvpn daemon: start failed:", err)
		return
	}
	ovpnProcs[inboundId] = &ovpnProc{cmd: cmd, hash: hash}
	logger.Info("openvpn daemon: started for inbound", inboundId, ", pid", cmd.Process.Pid)
	go func() {
		_ = cmd.Wait()
		ovpnMu.Lock()
		if p, ok := ovpnProcs[inboundId]; ok && p.cmd == cmd {
			delete(ovpnProcs, inboundId)
		}
		ovpnMu.Unlock()
	}()
}

func (s *OpenVPNService) stopOpenVPNLocked(inboundId int) {
	p, ok := ovpnProcs[inboundId]
	if !ok {
		return
	}
	delete(ovpnProcs, inboundId)
	if p.cmd.Process != nil && p.cmd.ProcessState == nil {
		_ = syscall.Kill(-p.cmd.Process.Pid, syscall.SIGTERM)
	}
	logger.Info("openvpn daemon: stopped for inbound", inboundId)
}

// IsOpenVPNRunning reports whether the inbound's openvpn child is alive.
func (s *OpenVPNService) IsOpenVPNRunning(inboundId int) bool {
	ovpnMu.Lock()
	defer ovpnMu.Unlock()
	p, ok := ovpnProcs[inboundId]
	return ok && p.cmd.Process != nil && p.cmd.ProcessState == nil
}

// StopOpenVPN stops every openvpn child (panel shutdown).
func (s *OpenVPNService) StopOpenVPN() {
	ovpnMu.Lock()
	defer ovpnMu.Unlock()
	for id := range ovpnProcs {
		s.stopOpenVPNLocked(id)
	}
}

// --- management-interface polling ----------------------------------------------

// mgmtClientStatus is one CLIENT_LIST row of the management status.
type mgmtClientStatus struct {
	Email       string
	VirtualIP   string
	RealIP      string
	Up          int64 // bytes received from the client
	Down        int64 // bytes sent to the client
	ConnectedAt int64 // unix seconds
}

// parseOpenVPNStatus parses the management interface's `status`
// reply. NOTE: the management format is NOT the status-FILE format —
// rows are bare CSV under header lines, and the data is split across
// two tables that must be joined on (common name, real address):
//
//	OpenVPN CLIENT LIST
//	Common Name,Real Address,Bytes Received,Bytes Sent,Connected Since
//	<cn>,<real>,<recv>,<sent>,<since>
//	ROUTING TABLE
//	Virtual Address,Common Name,Real Address,Last Ref
//	<vip>,<cn>,<real>,<last ref>
//	GLOBAL STATS / END
//
// Column positions are resolved from the header lines, so the longer
// layouts (extra Virtual Address / time_t / Username columns some
// builds emit) parse too. The connected-since epoch comes from a
// "Connected Since (time_t)" column when present, else from parsing
// the formatted date in local time (panel and its local daemons
// share the host clock and zone). Pure.
func parseOpenVPNStatus(out string) []mgmtClientStatus {
	type section struct {
		cols map[string]int
		rows [][]string
	}
	sections := map[string]*section{}
	var cur *section
	var curName string
	for _, line := range strings.Split(out, "\n") {
		line = strings.TrimRight(line, "\r")
		switch line {
		case "OpenVPN CLIENT LIST":
			curName = "clients"
			cur = &section{cols: map[string]int{}}
			sections[curName] = cur
			continue
		case "ROUTING TABLE":
			curName = "routes"
			cur = &section{cols: map[string]int{}}
			sections[curName] = cur
			continue
		case "GLOBAL STATS", "END":
			cur, curName = nil, ""
			continue
		}
		if cur == nil || line == "" || strings.HasPrefix(line, "Updated,") {
			continue
		}
		parts := strings.Split(line, ",")
		if len(cur.cols) == 0 {
			// Header line: remember the column positions.
			for i, name := range parts {
				cur.cols[strings.TrimSpace(name)] = i
			}
			continue
		}
		cur.rows = append(cur.rows, parts)
	}
	_ = curName
	get := func(s *section, row []string, names ...string) string {
		for _, n := range names {
			if i, ok := s.cols[n]; ok && i < len(row) {
				return row[i]
			}
		}
		return ""
	}
	// Virtual IPs keyed by common name + real address.
	vips := map[string]string{}
	if rt := sections["routes"]; rt != nil {
		for _, row := range rt.rows {
			cn := get(rt, row, "Common Name")
			real := get(rt, row, "Real Address")
			vip := get(rt, row, "Virtual Address")
			if cn != "" && vip != "" {
				vips[cn+"\x00"+real] = vip
			}
		}
	}
	var res []mgmtClientStatus
	cl := sections["clients"]
	if cl == nil {
		return nil
	}
	for _, row := range cl.rows {
		st := mgmtClientStatus{
			Email:  get(cl, row, "Common Name"),
			RealIP: get(cl, row, "Real Address"),
		}
		st.VirtualIP = vips[st.Email+"\x00"+st.RealIP]
		if st.VirtualIP == "" {
			// Long layouts carry the virtual address on the client row.
			st.VirtualIP = get(cl, row, "Virtual Address")
		}
		st.Up, _ = strconv.ParseInt(get(cl, row, "Bytes Received"), 10, 64)
		st.Down, _ = strconv.ParseInt(get(cl, row, "Bytes Sent"), 10, 64)
		if ep := get(cl, row, "Connected Since (time_t)"); ep != "" {
			st.ConnectedAt, _ = strconv.ParseInt(ep, 10, 64)
		} else if ds := get(cl, row, "Connected Since"); ds != "" {
			if t, err := time.ParseInLocation("2006-01-02 15:04:05", ds, time.Local); err == nil {
				st.ConnectedAt = t.Unix()
			}
		}
		if st.Email == "" {
			continue
		}
		res = append(res, st)
	}
	return res
}

// openvpnMgmtStatusRunner fetches one inbound's management status; a
// variable so tests can substitute a recorded response.
var openvpnMgmtStatusRunner = func(inboundId int) ([]mgmtClientStatus, error) {
	conn, err := net.DialTimeout("tcp", fmt.Sprintf("127.0.0.1:%d", openvpnMgmtPort(inboundId)), 3*time.Second)
	if err != nil {
		return nil, err
	}
	defer conn.Close()
	_ = conn.SetDeadline(time.Now().Add(5 * time.Second))
	r := bufio.NewReader(conn)
	// Exactly one greeting line (">INFO:...") precedes the command
	// channel; nothing else arrives until a command is sent, so read
	// one line only — waiting for a non-">" line here would block
	// until the deadline on every poll.
	if _, err := r.ReadString('\n'); err != nil {
		return nil, err
	}
	if _, err := fmt.Fprintf(conn, "status\n"); err != nil {
		return nil, err
	}
	var sb strings.Builder
	for {
		line, err := r.ReadString('\n')
		if err != nil {
			return nil, err
		}
		if strings.TrimRight(line, "\r\n") == "END" {
			break
		}
		sb.WriteString(line)
	}
	return parseOpenVPNStatus(sb.String()), nil
}

// reconcileOpenVPNSessions folds one inbound's management status into
// the registry: live sessions are upserted, and panel-local rows the
// daemon no longer reports (and that no hook refreshed within the
// grace window) are deleted — the poll is authoritative for the local
// daemon, so a killed client frees its slot on the next poll that
// misses it, long before the registry timeout.
func reconcileOpenVPNSessions(inboundId int, seen []mgmtClientStatus) {
	seenKeys := map[string]bool{}
	for _, st := range seen {
		if st.Email == "" || st.VirtualIP == "" {
			continue
		}
		seenKeys[st.Email+"\x00"+st.VirtualIP] = true
		RecordOpenVPNSessionConnect(inboundId, 0, st.Email, st.VirtualIP, st.RealIP, st.ConnectedAt)
	}
	db := database.GetDB()
	if db == nil {
		return
	}
	var rows []model.OpenVPNSession
	if err := db.Where("inbound_id = ? AND node_id = 0", inboundId).Find(&rows).Error; err != nil {
		return
	}
	grace := time.Now().Add(-20 * time.Second).Unix()
	for _, row := range rows {
		if seenKeys[row.Email+"\x00"+row.VirtualIP] {
			continue
		}
		if row.LastSeen < grace {
			_ = db.Delete(&model.OpenVPNSession{}, row.Id).Error
		}
	}
}

// --- emergency-window time-split (Phase 2 accounting) -------------------------

// ovpnFoldIntervals remembers, per local inbound, when the previous
// traffic fold happened: a daemon delta is the traffic of the
// interval [previous fold, now], and the emergency split attributes
// it by that interval's overlap with the window. The first fold
// after panel start has no previous stamp, so its interval is the
// single instant "now" (attributed by Contains).
var (
	ovpnFoldMu     sync.Mutex
	ovpnLastFoldAt = map[int]time.Time{}
)

// ovpnFoldInterval returns the [start, end] interval the current
// fold's deltas cover for one inbound and advances the stamp.
func ovpnFoldInterval(inboundId int) (time.Time, time.Time) {
	now := time.Now()
	ovpnFoldMu.Lock()
	defer ovpnFoldMu.Unlock()
	start, ok := ovpnLastFoldAt[inboundId]
	ovpnLastFoldAt[inboundId] = now
	if !ok {
		start = now
	}
	return start, now
}

// splitOpenVPNIntervalRecords applies the emergency time-split to one
// inbound's folded delta records over the interval they cover: the
// in-window share moves from Up/Down into the transient
// EmergencyUp/EmergencyDown fields, which addClientTraffic charges
// against the emergency pool. The window is resolved PER CLIENT
// (rework): a record whose client has no effective window (or no
// overlap with it) passes through untouched.
func splitOpenVPNIntervalRecords(inbound *model.Inbound, records []*xray.ClientTraffic, start, end time.Time) []*xray.ClientTraffic {
	for _, r := range records {
		w, loc := ResolveEmergencyWindowForClient(r.Email)
		if !w.Set {
			continue
		}
		r.Up, r.Down, r.EmergencyUp, r.EmergencyDown = SplitIntervalBytes(r.Up, r.Down, start, end, w, loc)
	}
	return records
}

// CollectOpenVPNTraffic syncs the local daemons, polls each running
// daemon's management interface to reconcile the session registry,
// folds per-user byte counters through the shared daemon-baseline
// discipline, and expires stale registry rows. Called by DaemonsJob.
func (s *OpenVPNService) CollectOpenVPNTraffic() []*xray.ClientTraffic {
	s.SyncOpenVPN()
	set, clientsBy, _, err := loadDaemonInbounds(model.OpenVPN)
	if err != nil {
		logger.Warning("openvpn daemon: traffic load failed:", err)
		return nil
	}
	var out []*xray.ClientTraffic
	for _, ib := range set {
		if !s.IsOpenVPNRunning(ib.Id) {
			continue
		}
		current, err := openvpnMgmtStatusRunner(ib.Id)
		if err != nil {
			logger.Warning("openvpn daemon: management poll failed for inbound", ib.Id, ":", err)
			continue
		}
		reconcileOpenVPNSessions(ib.Id, current)
		counters := map[string]daemonUserCounters{}
		for _, st := range current {
			c := counters[st.Email]
			c.Up += st.Up
			c.Down += st.Down
			counters[st.Email] = c
		}
		known := map[string]bool{}
		for _, c := range clientsBy[ib.Id] {
			known[c.Email] = true
		}
		records, newState := foldDaemonDeltas(ib.Id, counters, loadDaemonBaselines(engineOpenVPN, ib.Id), known)
		persistDaemonBaselines(engineOpenVPN, ib.Id, newState)
		foldStart, foldEnd := ovpnFoldInterval(ib.Id)
		out = append(out, splitOpenVPNIntervalRecords(ib, records, foldStart, foldEnd)...)
	}
	ExpireStaleOpenVPNSessions()
	return out
}
