package service

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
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
	"github.com/tooti4270/pw-panel/v3/internal/database/model"
	"github.com/tooti4270/pw-panel/v3/internal/logger"
	"github.com/tooti4270/pw-panel/v3/internal/util/common"
	"github.com/tooti4270/pw-panel/v3/internal/xray"

	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials/insecure"
)

// Sing-box sidecar lane (§4) — ported from the fork's
// web/service/singbox.go onto v3's inbound lifecycle, mirroring the
// reconcile pattern of v3's internal/mtproto sidecars.
//
// The stock Xray core removed the QUIC transport (v24.9.7) and the
// plain HTTP transport (v24.12.15), and it never had ShadowTLS or
// Snell; it also rejects the gecko finalmask outright. Inbounds of
// those shapes are therefore EXCLUDED from the Xray render (see
// XrayService.GetXrayConfig) and served here instead: ONE panel-managed
// sing-box child process rendering all of them into one config. The
// panel owns the process end to end: render → `sing-box check` →
// SIGHUP reload or start; a bad render never touches the running
// process. The sidecar exists only while the singbox on-demand
// component is installed (Core Settings, components.go).
//
// Traffic accounting folds through the same AddXrayTrafficBatch path
// as Xray's: the panel's sing-box build carries the with_v2ray_api tag,
// so per-user counters come from its StatsService (see
// CollectSingboxTraffic, driven by the Xray traffic job). Per-client IP
// limits are enforced by the clash-API worker in singbox_limits.go
// (the build also carries the clashapi-user patch, which attributes
// every live connection to an account name).

// SingboxAPIPort is the loopback port of the sidecar's v2ray_api
// StatsService. Loopback only, always.
const SingboxAPIPort = 10085

// SingboxClashPort is the loopback port of the sidecar's Clash API.
// Loopback only, always: the connection view names every live
// session's account and source address, and DELETE /connections/{id}
// is the IP-limit worker's cut primitive.
const SingboxClashPort = 10086

const singboxProcName = "sing-box"

// Auxiliary engine names (node_engines vocabulary, fork parity).
const (
	engineSingbox     = "singbox"
	engineMieru       = "mieru"
	engineTrustTunnel = "trusttunnel"
)

// sbAccountKey is the account identity key: email, case-folded.
func sbAccountKey(email string) string { return strings.ToLower(strings.TrimSpace(email)) }

func isSidecarProtocol(p model.Protocol) bool {
	switch p {
	case model.VLESS, model.VMESS, model.Trojan:
		return true
	}
	return false
}

// hysteriaObfs is one parsed UDP mask of a hysteria stream's finalmask.
type hysteriaObfs struct {
	Type          string
	Password      string
	MinPacketSize int
	MaxPacketSize int
}

func hysteriaObfsOf(inbound *model.Inbound, maskType string) (hysteriaObfs, bool) {
	var stream map[string]any
	if err := json.Unmarshal([]byte(inbound.StreamSettings), &stream); err != nil {
		return hysteriaObfs{}, false
	}
	fm, _ := stream["finalmask"].(map[string]any)
	udp, _ := fm["udp"].([]any)
	for _, raw := range udp {
		mask, _ := raw.(map[string]any)
		if mask == nil {
			continue
		}
		if t, _ := mask["type"].(string); t != maskType {
			continue
		}
		ob := hysteriaObfs{Type: maskType}
		settings, _ := mask["settings"].(map[string]any)
		ob.Password, _ = settings["password"].(string)
		if v, ok := settings["minPacketSize"].(float64); ok {
			ob.MinPacketSize = int(v)
		}
		if v, ok := settings["maxPacketSize"].(float64); ok {
			ob.MaxPacketSize = int(v)
		}
		return ob, true
	}
	return hysteriaObfs{}, false
}

// GeckoObfs returns the gecko obfs parameters of an inbound's stream,
// if it selects gecko. Exported for the subscription layer (§6).
func GeckoObfs(inbound *model.Inbound) (password string, minPacketSize, maxPacketSize int, ok bool) {
	ob, found := hysteriaObfsOf(inbound, "gecko")
	if !found {
		return "", 0, 0, false
	}
	return ob.Password, ob.MinPacketSize, ob.MaxPacketSize, true
}

func isGeckoHysteria(inbound *model.Inbound) bool {
	if inbound == nil || inbound.Protocol != model.Hysteria {
		return false
	}
	_, ok := hysteriaObfsOf(inbound, "gecko")
	return ok
}

// isNativeSidecarProtocol reports whether a protocol is served by the
// sidecar as a whole: shadowtls and snell have no Xray runtime path at
// all, and sing-box speaks both natively (snell only since sing-box
// v1.14 — the reason for the 1.14.6 pin).
func isNativeSidecarProtocol(p model.Protocol) bool {
	// §5: anytls and naive join shadowtls/snell on this lane — the
	// fork served them from its patched Xray core; the v3 port drops
	// the core patch set and sing-box speaks both natively (naive's
	// cronet dependency ships inside the singbox component).
	return p == model.ShadowTLS || p == model.Snell || p == model.AnyTLS || p == model.Naive
}

// SidecarNetwork reports whether a stream network names a sidecar transport.
func SidecarNetwork(network string) bool { return network == "quic" || network == "http" }

func streamNetworkOf(inbound *model.Inbound) string {
	var stream map[string]any
	if err := json.Unmarshal([]byte(inbound.StreamSettings), &stream); err != nil {
		return ""
	}
	n, _ := stream["network"].(string)
	return n
}

// IsSidecarInbound reports whether this inbound belongs to the sing-box
// sidecar set: an ENABLED local vless/vmess/trojan inbound on quic/http,
// a native sidecar protocol (shadowtls/snell), or a Hysteria2 inbound
// whose obfs is gecko. Node-assigned rows are not local: their sidecar
// set travels in the node's engines document instead (§4 node push).
func IsSidecarInbound(inbound *model.Inbound) bool {
	if inbound == nil || !inbound.Enable || inbound.NodeID != nil {
		return false
	}
	return IsSidecarShaped(inbound)
}

// IsSidecarShaped is IsSidecarInbound without the enable/node checks —
// the save validator's and the component dependents' view.
func IsSidecarShaped(inbound *model.Inbound) bool {
	if inbound == nil {
		return false
	}
	if isNativeSidecarProtocol(inbound.Protocol) {
		return true
	}
	if isGeckoHysteria(inbound) {
		return true
	}
	return isSidecarProtocol(inbound.Protocol) && SidecarNetwork(streamNetworkOf(inbound))
}

// validateSidecarInbound enforces the sidecar save rules and the
// component gate (called from AddInbound/UpdateInbound):
//   - quic/http on any protocol outside {vless, vmess, trojan} is rejected;
//   - quic requires TLS or REALITY; REALITY is rejected for vmess and
//     for the http transport;
//   - gecko is only legal on Hysteria2 with TLS and a password, and
//     never alongside salamander;
//   - a LOCAL sidecar-shaped inbound requires the singbox component
//     (checkLocalComponentInstalled — the bilingual gate error);
//   - mieru/trusttunnel rows are gated on their own components the
//     same way (their daemons land in §5; the gate exists now).
func validateSidecarInbound(inbound *model.Inbound) error {
	local := inbound.NodeID == nil
	gate := func(engine string) error {
		if !local {
			return nil // node targets are capability-checked by the node layer
		}
		return checkLocalComponentInstalled(engine, inbound)
	}
	switch inbound.Protocol {
	case model.Mieru:
		return gate(engineMieru)
	case model.TrustTunnel:
		return gate(engineTrustTunnel)
	case model.OpenVPN:
		// OpenVPN is served by a per-inbound daemon like mieru /
		// trusttunnel, but its binary is a system package rather than
		// a Core Settings component: a LOCAL openvpn inbound requires
		// the openvpn binary on this server.
		if local && !openvpnBinaryAvailable() {
			return common.NewError(
				"the openvpn binary is not installed on this server — install the openvpn package before using the openvpn protocol. | باینری openvpn روی این سرور نصب نیست — قبل از استفاده از پروتکل openvpn، بسته openvpn را نصب کنید.")
		}
		return nil
	}
	if isNativeSidecarProtocol(inbound.Protocol) {
		return gate(engineSingbox)
	}
	if obfs, hasGecko := hysteriaObfsOf(inbound, "gecko"); hasGecko {
		if inbound.Protocol != model.Hysteria {
			return common.NewErrorf(
				"gecko obfs is only supported on Hysteria2 inbounds (got protocol %q)", string(inbound.Protocol))
		}
		var stream map[string]any
		_ = json.Unmarshal([]byte(inbound.StreamSettings), &stream)
		if security, _ := stream["security"].(string); security != "tls" {
			return common.NewError("gecko obfs requires TLS security (Hysteria2 is a TLS transport)")
		}
		var hySettings struct {
			Version int `json:"version"`
		}
		_ = json.Unmarshal([]byte(inbound.Settings), &hySettings)
		if hySettings.Version == 1 {
			return common.NewError("gecko obfs requires Hysteria2 (version 2); the sing-box engine has no Hysteria v1 server")
		}
		if obfs.Password == "" {
			return common.NewError("gecko obfs requires a password")
		}
		if _, hasSalamander := hysteriaObfsOf(inbound, "salamander"); hasSalamander {
			return common.NewError("an inbound carries ONE obfs: remove the salamander mask or the gecko mask (gecko runs on the sing-box engine, salamander on the core)")
		}
		if obfs.MinPacketSize < 0 || obfs.MaxPacketSize < 0 ||
			(obfs.MinPacketSize > 0 && obfs.MaxPacketSize > 0 && obfs.MinPacketSize > obfs.MaxPacketSize) {
			return common.NewError("gecko packet sizes must not be negative and minPacketSize must not exceed maxPacketSize (0 = the client's defaults)")
		}
		return gate(engineSingbox)
	}
	network := streamNetworkOf(inbound)
	if !SidecarNetwork(network) {
		return nil
	}
	if !isSidecarProtocol(inbound.Protocol) {
		return common.NewErrorf(
			"transport %q is served by the built-in sing-box engine, which only supports vless, vmess and trojan (got %q)",
			network, string(inbound.Protocol))
	}
	var stream map[string]any
	_ = json.Unmarshal([]byte(inbound.StreamSettings), &stream)
	security, _ := stream["security"].(string)
	if network == "quic" && security != "tls" && security != "reality" {
		return common.NewError("QUIC transport requires TLS or REALITY security (QUIC is a TLS transport)")
	}
	if security == "reality" && inbound.Protocol == model.VMESS {
		return common.NewError("REALITY is not supported for VMess on the sing-box engine")
	}
	if security == "reality" && network == "http" {
		return common.NewError("REALITY is not supported with the HTTP transport on the sing-box engine")
	}
	return gate(engineSingbox)
}

// --- rendering ---------------------------------------------------------------

type singboxRender struct {
	Config       []byte
	EmailInbound map[string]int
	Tags         map[string]int
	Users        []string
	InboundTags  []string
}

func singboxClientEnabled(c model.Client, enableByEmail map[string]bool) bool {
	if !c.Enable {
		return false
	}
	if en, ok := enableByEmail[sbAccountKey(c.Email)]; ok && !en {
		return false
	}
	return true
}

func singboxUsers(inbound *model.Inbound, clients []model.Client, enableByEmail map[string]bool) []map[string]any {
	var users []map[string]any
	for _, c := range clients {
		if !singboxClientEnabled(c, enableByEmail) {
			continue
		}
		u := map[string]any{"name": c.Email}
		switch inbound.Protocol {
		case model.VLESS, model.VMESS:
			u["uuid"] = c.ID
			if inbound.Protocol == model.VMESS {
				u["alterId"] = 0
			}
		case model.Trojan:
			u["password"] = c.Password
		}
		users = append(users, u)
	}
	return users
}

// singboxCertSink decides where one inbound's TLS material lands in a
// render (fork parity): the local sink materialises inline PEM under
// bin/singbox-certs/; the node sink collects the files for the engines
// document.
type singboxCertSink interface {
	certPaths(inbound *model.Inbound, certFile, keyFile string, crtLines, keyLines []string) (string, string, error)
}

type localCertSink struct{}

func (localCertSink) certPaths(inbound *model.Inbound, certFile, keyFile string, crtLines, keyLines []string) (string, string, error) {
	if certFile != "" && keyFile != "" {
		return certFile, keyFile, nil
	}
	if len(crtLines) == 0 || len(keyLines) == 0 {
		return "", "", fmt.Errorf("inbound %s: certificate has neither file paths nor inline PEM", inbound.Tag)
	}
	dir := filepath.Join(config.GetBinFolderPath(), "singbox-certs")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", "", err
	}
	certPath := filepath.Join(dir, inbound.Tag+".crt")
	keyPath := filepath.Join(dir, inbound.Tag+".key")
	if err := os.WriteFile(certPath, []byte(strings.Join(crtLines, "\n")+"\n"), 0o644); err != nil {
		return "", "", err
	}
	if err := os.WriteFile(keyPath, []byte(strings.Join(keyLines, "\n")+"\n"), 0o600); err != nil {
		return "", "", err
	}
	return certPath, keyPath, nil
}

// nodeCertSink collects the render's TLS material into Files (relative
// path -> PEM content) for the engines document.
type nodeCertSink struct {
	Files map[string]string
}

func (s *nodeCertSink) certPaths(inbound *model.Inbound, certFile, keyFile string, crtLines, keyLines []string) (string, string, error) {
	crtRel := "singbox-certs/" + inbound.Tag + ".crt"
	keyRel := "singbox-certs/" + inbound.Tag + ".key"
	if certFile != "" && keyFile != "" {
		crt, err := os.ReadFile(certFile)
		if err != nil {
			return "", "", fmt.Errorf("inbound %s: reading certificate file for node delivery: %w", inbound.Tag, err)
		}
		key, err := os.ReadFile(keyFile)
		if err != nil {
			return "", "", fmt.Errorf("inbound %s: reading key file for node delivery: %w", inbound.Tag, err)
		}
		s.Files[crtRel] = string(crt)
		s.Files[keyRel] = string(key)
		return crtRel, keyRel, nil
	}
	if len(crtLines) == 0 || len(keyLines) == 0 {
		return "", "", fmt.Errorf("inbound %s: certificate has neither file paths nor inline PEM", inbound.Tag)
	}
	s.Files[crtRel] = strings.Join(crtLines, "\n") + "\n"
	s.Files[keyRel] = strings.Join(keyLines, "\n") + "\n"
	return crtRel, keyRel, nil
}

func singboxTLS(inbound *model.Inbound, stream map[string]any, network string, sink singboxCertSink) (map[string]any, error) {
	security, _ := stream["security"].(string)
	switch security {
	case "", "none":
		return nil, nil
	case "tls":
		ts, _ := stream["tlsSettings"].(map[string]any)
		tls := map[string]any{"enabled": true}
		if sn, _ := ts["serverName"].(string); sn != "" {
			tls["server_name"] = sn
		}
		alpn := stringList(ts["alpn"])
		if len(alpn) == 0 {
			if network == "quic" || network == "hysteria" {
				alpn = []string{"h3"}
			} else {
				alpn = []string{"h2"}
			}
		}
		tls["alpn"] = alpn
		certs, _ := ts["certificates"].([]any)
		if len(certs) == 0 {
			return nil, fmt.Errorf("inbound %s: TLS security but no certificate configured", inbound.Tag)
		}
		cert, _ := certs[0].(map[string]any)
		certFile, _ := cert["certificateFile"].(string)
		keyFile, _ := cert["keyFile"].(string)
		crtLines := stringList(cert["certificate"])
		keyLines := stringList(cert["key"])
		certPath, keyPath, err := sink.certPaths(inbound, certFile, keyFile, crtLines, keyLines)
		if err != nil {
			return nil, err
		}
		tls["certificate_path"] = certPath
		tls["key_path"] = keyPath
		return tls, nil
	case "reality":
		rs, _ := stream["realitySettings"].(map[string]any)
		priv, _ := rs["privateKey"].(string)
		if priv == "" {
			return nil, fmt.Errorf("inbound %s: REALITY security but no privateKey", inbound.Tag)
		}
		tls := map[string]any{"enabled": true}
		names := stringList(rs["serverNames"])
		serverName := ""
		if len(names) > 0 {
			serverName = names[0]
		}
		if sn, _ := rs["serverName"].(string); sn != "" {
			serverName = sn
		}
		if serverName != "" {
			tls["server_name"] = serverName
		}
		target, _ := rs["target"].(string)
		host, portStr, err := net.SplitHostPort(target)
		if err != nil || host == "" {
			return nil, fmt.Errorf("inbound %s: REALITY target %q is not host:port, cannot map to sing-box handshake", inbound.Tag, target)
		}
		port, err := strconv.Atoi(portStr)
		if err != nil {
			return nil, fmt.Errorf("inbound %s: REALITY target port %q is not numeric", inbound.Tag, portStr)
		}
		reality := map[string]any{
			"enabled":     true,
			"private_key": priv,
			"handshake":   map[string]any{"server": host, "server_port": port},
		}
		if sids := stringList(rs["shortIds"]); len(sids) > 0 {
			ids := make([]any, len(sids))
			for i, s := range sids {
				ids[i] = s
			}
			reality["short_id"] = ids
		}
		tls["reality"] = reality
		return tls, nil
	}
	return nil, fmt.Errorf("inbound %s: unsupported security %q for the sing-box engine", inbound.Tag, security)
}

func stringList(v any) []string {
	switch t := v.(type) {
	case []any:
		out := make([]string, 0, len(t))
		for _, e := range t {
			if s, ok := e.(string); ok && s != "" {
				out = append(out, s)
			}
		}
		return out
	case []string:
		return t
	case string:
		if t == "" {
			return nil
		}
		return []string{t}
	}
	return nil
}

// --- shadowtls / snell ---------------------------------------------------------

type shadowtlsSettings struct {
	HandshakeServer   string `json:"handshakeServer"`
	HandshakePort     int    `json:"handshakePort"`
	HandshakePassword string `json:"handshakePassword"`
	Method            string `json:"method"`
	DetourPassword    string `json:"detourPassword"`
}

// renderShadowTLS builds the shadowtls inbound PLUS its detour
// shadowsocks inbound (fork-proven shape): the detour SS inbound binds
// loopback on an ephemeral port and is never reachable directly; stats
// attribute to the ST user name (the email).
func renderShadowTLS(inbound *model.Inbound, clients []model.Client, enableByEmail map[string]bool) (entries []any, emails []string, err error) {
	var st shadowtlsSettings
	if err := json.Unmarshal([]byte(inbound.Settings), &st); err != nil {
		return nil, nil, fmt.Errorf("inbound %s: bad shadowtls settings: %w", inbound.Tag, err)
	}
	var stUsers, ssUsers []any
	for _, c := range clients {
		if !singboxClientEnabled(c, enableByEmail) {
			continue
		}
		if c.Password == "" || c.ShadowTlsPassword == "" {
			continue
		}
		stUsers = append(stUsers, map[string]any{"name": c.Email, "password": c.ShadowTlsPassword})
		ssUsers = append(ssUsers, map[string]any{"name": c.Email, "password": c.Password})
		emails = append(emails, c.Email)
	}
	if len(stUsers) == 0 {
		return nil, nil, nil
	}
	detourTag := inbound.Tag + "-ss"
	ss := map[string]any{
		"type": "shadowsocks", "tag": detourTag,
		"listen": "127.0.0.1", "listen_port": 0,
		"method": st.Method, "users": ssUsers,
	}
	if strings.HasPrefix(st.Method, "2022") {
		ss["password"] = st.DetourPassword
	}
	listen := inbound.Listen
	if listen == "" {
		listen = "::"
	}
	stIn := map[string]any{
		"type": "shadowtls", "tag": inbound.Tag,
		"listen": listen, "listen_port": inbound.Port,
		"version": 3, "password": st.HandshakePassword, "users": stUsers,
		"handshake": map[string]any{"server": st.HandshakeServer, "server_port": st.HandshakePort},
		"detour":    detourTag,
	}
	return []any{stIn, ss}, emails, nil
}

type snellSettings struct {
	PSK      string `json:"psk"`
	ObfsMode string `json:"obfsMode"`
}

// renderSnell builds the snell inbound (version 5, fork-proven shape):
// users[] carry each client's userkey on top of the shared PSK.
func renderSnell(inbound *model.Inbound, clients []model.Client, enableByEmail map[string]bool) (entries []any, emails []string, err error) {
	var sn snellSettings
	if err := json.Unmarshal([]byte(inbound.Settings), &sn); err != nil {
		return nil, nil, fmt.Errorf("inbound %s: bad snell settings: %w", inbound.Tag, err)
	}
	var users []any
	for _, c := range clients {
		if !singboxClientEnabled(c, enableByEmail) {
			continue
		}
		if c.SnellUserkey == "" {
			continue
		}
		users = append(users, map[string]any{"name": c.Email, "userkey": c.SnellUserkey})
		emails = append(emails, c.Email)
	}
	if len(users) == 0 {
		return nil, nil, nil
	}
	listen := inbound.Listen
	if listen == "" {
		listen = "::"
	}
	ib := map[string]any{
		"type": "snell", "tag": inbound.Tag,
		"listen": listen, "listen_port": inbound.Port,
		"version": 5, "psk": sn.PSK, "users": users,
	}
	if sn.ObfsMode == "http" || sn.ObfsMode == "tls" {
		ib["obfs_mode"] = sn.ObfsMode
	}
	return []any{ib}, emails, nil
}

// --- anytls / naive (§5, re-homed from the fork's patched core) ---------------

type anytlsSettings struct {
	PaddingScheme []string `json:"paddingScheme"`
}

// renderAnyTLS builds the sing-box anytls inbound: users carry each
// client's password; the padding scheme rides the settings JSON of
// migrated fork rows (the fork's Xray shape) verbatim.
func renderAnyTLS(inbound *model.Inbound, clients []model.Client, enableByEmail map[string]bool, stream map[string]any, sink singboxCertSink) (entries []any, emails []string, err error) {
	var st anytlsSettings
	if strings.TrimSpace(inbound.Settings) != "" {
		var raw map[string]json.RawMessage
		if err := json.Unmarshal([]byte(inbound.Settings), &raw); err != nil {
			return nil, nil, fmt.Errorf("inbound %s: bad anytls settings: %w", inbound.Tag, err)
		}
		if b, ok := raw["paddingScheme"]; ok {
			_ = json.Unmarshal(b, &st.PaddingScheme)
		}
	}
	var users []any
	for _, c := range clients {
		if !singboxClientEnabled(c, enableByEmail) {
			continue
		}
		if c.Password == "" {
			continue
		}
		users = append(users, map[string]any{"name": c.Email, "password": c.Password})
		emails = append(emails, c.Email)
	}
	if len(users) == 0 {
		return nil, nil, nil
	}
	tls, err := singboxTLS(inbound, stream, "tcp", sink)
	if err != nil {
		return nil, nil, err
	}
	if tls == nil {
		return nil, nil, fmt.Errorf("inbound %s: anytls requires TLS security", inbound.Tag)
	}
	listen := inbound.Listen
	if listen == "" {
		listen = "::"
	}
	ib := map[string]any{
		"type": "anytls", "tag": inbound.Tag,
		"listen": listen, "listen_port": inbound.Port,
		"users": users, "tls": tls,
	}
	if len(st.PaddingScheme) > 0 {
		scheme := make([]any, len(st.PaddingScheme))
		for i, s := range st.PaddingScheme {
			scheme[i] = s
		}
		ib["padding_scheme"] = scheme
	}
	return []any{ib}, emails, nil
}

// renderNaive builds the sing-box naive inbound. A naive account with
// no username of its own authenticates with its EMAIL (the fork's
// delivery rule), so the sing-box username is the client email and
// the password the client password. TLS is mandatory for naive.
func renderNaive(inbound *model.Inbound, clients []model.Client, enableByEmail map[string]bool, stream map[string]any, sink singboxCertSink) (entries []any, emails []string, err error) {
	var users []any
	for _, c := range clients {
		if !singboxClientEnabled(c, enableByEmail) {
			continue
		}
		if c.Password == "" {
			continue
		}
		// No "name" key: sing-box's naive user struct is exactly
		// {username, password} and its strict decoder rejects unknown
		// fields. Stats attribution keys on the username, which IS
		// the email here, so accounting still lands on the account.
		users = append(users, map[string]any{"username": c.Email, "password": c.Password})
		emails = append(emails, c.Email)
	}
	if len(users) == 0 {
		return nil, nil, nil
	}
	tls, err := singboxTLS(inbound, stream, "tcp", sink)
	if err != nil {
		return nil, nil, err
	}
	if tls == nil {
		return nil, nil, fmt.Errorf("inbound %s: naive requires TLS security", inbound.Tag)
	}
	listen := inbound.Listen
	if listen == "" {
		listen = "::"
	}
	ib := map[string]any{
		"type": "naive", "tag": inbound.Tag,
		"listen": listen, "listen_port": inbound.Port,
		"users": users, "tls": tls,
	}
	return []any{ib}, emails, nil
}

// renderHysteria2Gecko builds the sing-box hysteria2 inbound for a Hy2
// inbound whose obfs is gecko (fork-proven shape).
func renderHysteria2Gecko(inbound *model.Inbound, clients []model.Client, enableByEmail map[string]bool, stream map[string]any, sink singboxCertSink) (entries []any, emails []string, err error) {
	obfs, ok := hysteriaObfsOf(inbound, "gecko")
	if !ok {
		return nil, nil, fmt.Errorf("inbound %s: no gecko obfs mask", inbound.Tag)
	}
	var users []any
	for _, c := range clients {
		if !singboxClientEnabled(c, enableByEmail) {
			continue
		}
		if c.Auth == "" {
			continue
		}
		users = append(users, map[string]any{"name": c.Email, "password": c.Auth})
		emails = append(emails, c.Email)
	}
	if len(users) == 0 {
		return nil, nil, nil
	}
	tls, err := singboxTLS(inbound, stream, "hysteria", sink)
	if err != nil {
		return nil, nil, err
	}
	if tls == nil {
		return nil, nil, fmt.Errorf("inbound %s: hysteria2 requires TLS security", inbound.Tag)
	}
	ob := map[string]any{"type": "gecko", "password": obfs.Password}
	if obfs.MinPacketSize > 0 {
		ob["min_packet_size"] = obfs.MinPacketSize
	}
	if obfs.MaxPacketSize > 0 {
		ob["max_packet_size"] = obfs.MaxPacketSize
	}
	listen := inbound.Listen
	if listen == "" {
		listen = "::"
	}
	ib := map[string]any{
		"type": "hysteria2", "tag": inbound.Tag,
		"listen": listen, "listen_port": inbound.Port,
		"users": users, "obfs": ob, "tls": tls,
	}
	return []any{ib}, emails, nil
}

// singboxTransport builds the transport block for quic/http.
func singboxTransport(stream map[string]any, network string) map[string]any {
	switch network {
	case "quic":
		return map[string]any{"type": "quic"}
	case "http":
		hs, _ := stream["httpSettings"].(map[string]any)
		tr := map[string]any{"type": "http"}
		if hosts := stringList(hs["host"]); len(hosts) > 0 {
			arr := make([]any, len(hosts))
			for i, h := range hosts {
				arr[i] = h
			}
			tr["host"] = arr
		}
		if p, _ := hs["path"].(string); p != "" {
			tr["path"] = p
		}
		if m, _ := hs["method"].(string); m != "" {
			tr["method"] = m
		}
		return tr
	}
	return nil
}

// RenderSingboxConfig renders the complete sing-box config for the
// given sidecar inbounds with the local certificate sink.
func RenderSingboxConfig(inbounds []*model.Inbound, clientsByInbound map[int][]model.Client, enableByEmail map[string]bool) (*singboxRender, error) {
	return renderSingboxConfig(inbounds, clientsByInbound, enableByEmail, localCertSink{})
}

func renderSingboxConfig(inbounds []*model.Inbound, clientsByInbound map[int][]model.Client, enableByEmail map[string]bool, sink singboxCertSink) (*singboxRender, error) {
	r := &singboxRender{EmailInbound: map[string]int{}, Tags: map[string]int{}}
	var sbInbounds []any
	emailCount := map[string]int{}
	for _, inbound := range inbounds {
		if inbound.Protocol == model.Mieru || inbound.Protocol == model.TrustTunnel {
			continue // served by their own daemons (§5), never the sidecar
		}
		var stream map[string]any
		if strings.TrimSpace(inbound.StreamSettings) == "" && isNativeSidecarProtocol(inbound.Protocol) {
			stream = map[string]any{}
		} else if err := json.Unmarshal([]byte(inbound.StreamSettings), &stream); err != nil {
			return nil, fmt.Errorf("inbound %s: bad streamSettings: %w", inbound.Tag, err)
		}
		if isNativeSidecarProtocol(inbound.Protocol) || isGeckoHysteria(inbound) {
			var entries []any
			var emails []string
			var err error
			switch {
			case inbound.Protocol == model.ShadowTLS:
				entries, emails, err = renderShadowTLS(inbound, clientsByInbound[inbound.Id], enableByEmail)
			case inbound.Protocol == model.Snell:
				entries, emails, err = renderSnell(inbound, clientsByInbound[inbound.Id], enableByEmail)
			case inbound.Protocol == model.AnyTLS:
				entries, emails, err = renderAnyTLS(inbound, clientsByInbound[inbound.Id], enableByEmail, stream, sink)
			case inbound.Protocol == model.Naive:
				entries, emails, err = renderNaive(inbound, clientsByInbound[inbound.Id], enableByEmail, stream, sink)
			default:
				entries, emails, err = renderHysteria2Gecko(inbound, clientsByInbound[inbound.Id], enableByEmail, stream, sink)
			}
			if err != nil {
				return nil, err
			}
			if len(entries) == 0 {
				continue
			}
			sbInbounds = append(sbInbounds, entries...)
			r.Tags[inbound.Tag] = inbound.Id
			r.InboundTags = append(r.InboundTags, inbound.Tag)
			for _, email := range emails {
				emailCount[email]++
				r.Users = append(r.Users, email)
			}
			continue
		}
		users := singboxUsers(inbound, clientsByInbound[inbound.Id], enableByEmail)
		if len(users) == 0 {
			continue
		}
		network := streamNetworkOf(inbound)
		tls, err := singboxTLS(inbound, stream, network, sink)
		if err != nil {
			return nil, err
		}
		listen := inbound.Listen
		if listen == "" {
			listen = "::"
		}
		ib := map[string]any{
			"type":        strings.ToLower(string(inbound.Protocol)),
			"tag":         inbound.Tag,
			"listen":      listen,
			"listen_port": inbound.Port,
			"users":       users,
			"transport":   singboxTransport(stream, network),
		}
		if tls != nil {
			ib["tls"] = tls
		}
		sbInbounds = append(sbInbounds, ib)
		r.Tags[inbound.Tag] = inbound.Id
		r.InboundTags = append(r.InboundTags, inbound.Tag)
		for _, u := range users {
			email := u["name"].(string)
			emailCount[email]++
			r.Users = append(r.Users, email)
		}
	}
	seen := map[string]int{}
	for _, inbound := range inbounds {
		for _, c := range clientsByInbound[inbound.Id] {
			if emailCount[c.Email] == 1 {
				seen[sbAccountKey(c.Email)] = inbound.Id
			}
		}
	}
	r.EmailInbound = seen
	sort.Strings(r.Users)
	sort.Strings(r.InboundTags)
	cfg := map[string]any{
		"log": map[string]any{"level": "warn", "timestamp": true},
		"experimental": map[string]any{
			"clash_api": map[string]any{
				"external_controller": fmt.Sprintf("127.0.0.1:%d", SingboxClashPort),
			},
			"v2ray_api": map[string]any{
				"listen": fmt.Sprintf("127.0.0.1:%d", SingboxAPIPort),
				"stats": map[string]any{
					"enabled":   true,
					"inbounds":  r.InboundTags,
					"outbounds": []string{"direct"},
					"users":     r.Users,
				},
			},
		},
		"inbounds":  sbInbounds,
		"outbounds": []any{map[string]any{"type": "direct", "tag": "direct"}},
		"route":     map[string]any{"final": "direct"},
	}
	data, err := json.MarshalIndent(cfg, "", " ")
	if err != nil {
		return nil, err
	}
	r.Config = data
	return r, nil
}

// --- lifecycle ---------------------------------------------------------------

// SingboxService owns the sidecar child process (package-level
// singleton state, mirroring XrayService's process handling).
type SingboxService struct {
	inboundService InboundService
	clientService  ClientService
}

var (
	singboxMu      sync.Mutex
	singboxCmd     *exec.Cmd
	singboxHash    [32]byte
	singboxRender_ *singboxRender
)

// SingboxConfigPath is the sidecar config file, in the bin folder.
func SingboxConfigPath() string {
	return filepath.Join(config.GetBinFolderPath(), "singbox.json")
}

// SingboxBinaryPath resolves the sidecar binary in the bin folder.
func SingboxBinaryPath() string {
	return filepath.Join(config.GetBinFolderPath(), "sing-box-"+runtime.GOOS+"-"+runtime.GOARCH)
}

// IsSingboxRunning reports whether the sidecar child is alive.
func (s *SingboxService) IsSingboxRunning() bool {
	singboxMu.Lock()
	defer singboxMu.Unlock()
	return singboxCmd != nil && singboxCmd.Process != nil && singboxCmd.ProcessState == nil
}

// overlaySidecarCredentials fills ShadowTlsPassword/SnellUserkey from
// the inbound's stored settings clients[] when the client record does
// not carry them (rows migrated from the fork keep those credentials
// in the settings JSON; the seeder's client records predate the §4
// columns).
func overlaySidecarCredentials(inbound *model.Inbound, clients []model.Client) []model.Client {
	switch inbound.Protocol {
	case model.ShadowTLS, model.Snell, model.AnyTLS, model.Naive, model.Mieru, model.TrustTunnel:
	default:
		return clients
	}
	legacy, err := ParseInboundSettingsClients(inbound.Settings)
	if err != nil || len(legacy) == 0 {
		return clients
	}
	byEmail := map[string]model.Client{}
	for _, lc := range legacy {
		byEmail[sbAccountKey(lc.Email)] = lc
	}
	out := make([]model.Client, len(clients))
	copy(out, clients)
	for i := range out {
		lc, ok := byEmail[sbAccountKey(out[i].Email)]
		if !ok {
			continue
		}
		if out[i].ShadowTlsPassword == "" {
			out[i].ShadowTlsPassword = lc.ShadowTlsPassword
		}
		if out[i].SnellUserkey == "" {
			out[i].SnellUserkey = lc.SnellUserkey
		}
		if out[i].Password == "" {
			out[i].Password = lc.Password
		}
	}
	return out
}

// loadSidecarInbounds reads the current LOCAL sidecar set from the DB.
func (s *SingboxService) loadSidecarInbounds() ([]*model.Inbound, map[int][]model.Client, map[string]bool, error) {
	all, err := s.inboundService.GetAllInbounds()
	if err != nil {
		return nil, nil, nil, err
	}
	var set []*model.Inbound
	clientsBy := map[int][]model.Client{}
	enableByEmail := map[string]bool{}
	for _, ib := range all {
		if !IsSidecarInbound(ib) {
			continue
		}
		clients, err := s.clientService.ListForInbound(nil, ib.Id)
		if err != nil {
			return nil, nil, nil, err
		}
		clients = overlaySidecarCredentials(ib, clients)
		clientsBy[ib.Id] = clients
		for _, c := range clients {
			enableByEmail[sbAccountKey(c.Email)] = c.Enable
		}
		set = append(set, ib)
	}
	return set, clientsBy, enableByEmail, nil
}

// SyncSingbox reconciles the running sidecar with the DB: render →
// check → SIGHUP/start/stop. A failed render or check leaves the
// running process and its config untouched. Without the singbox
// component there is nothing to run: any live sidecar is stopped.
func (s *SingboxService) SyncSingbox() {
	if !componentInstalled("singbox") {
		singboxMu.Lock()
		if singboxCmd != nil {
			s.stopLocked()
		}
		singboxMu.Unlock()
		return
	}
	set, clientsBy, enableByEmail, err := s.loadSidecarInbounds()
	if err != nil {
		logger.Warning("sing-box sidecar: load failed:", err)
		return
	}
	singboxMu.Lock()
	defer singboxMu.Unlock()
	if len(set) == 0 {
		if singboxCmd != nil {
			s.stopLocked()
		}
		return
	}
	render, err := RenderSingboxConfig(set, clientsBy, enableByEmail)
	if err != nil {
		logger.Warning("sing-box sidecar: render failed (keeping previous config):", err)
		return
	}
	if len(render.InboundTags) == 0 {
		if singboxCmd != nil {
			s.stopLocked()
		}
		return
	}
	hash := sha256.Sum256(render.Config)
	if singboxCmd != nil && singboxCmd.ProcessState == nil && hash == singboxHash {
		singboxRender_ = render
		return
	}
	tmp := SingboxConfigPath() + ".tmp"
	if err := os.WriteFile(tmp, render.Config, 0o644); err != nil {
		logger.Warning("sing-box sidecar: write tmp config failed:", err)
		return
	}
	bin := SingboxBinaryPath()
	if out, err := exec.Command(bin, "check", "-c", tmp).CombinedOutput(); err != nil {
		logger.Warning("sing-box sidecar: config check failed (keeping previous config):", err, string(out))
		_ = os.Remove(tmp)
		return
	}
	if err := os.Rename(tmp, SingboxConfigPath()); err != nil {
		logger.Warning("sing-box sidecar: install config failed:", err)
		return
	}
	singboxHash = hash
	singboxRender_ = render
	if singboxCmd != nil && singboxCmd.Process != nil && singboxCmd.ProcessState == nil {
		if err := singboxCmd.Process.Signal(syscall.SIGHUP); err != nil {
			logger.Warning("sing-box sidecar: SIGHUP failed, restarting:", err)
			s.stopLocked()
			s.startLocked(bin)
		} else {
			logger.Info("sing-box sidecar: reloaded config via SIGHUP")
		}
		return
	}
	s.startLocked(bin)
}

func (s *SingboxService) startLocked(bin string) {
	cmd := exec.Command(bin, "run", "-c", SingboxConfigPath())
	// libcronet (the Naive engine's Cronet library) ships inside the
	// singbox component next to the binary; sing-box dlopens it, so
	// put the bin folder on the loader path (§5 naive wiring).
	if abs, err := filepath.Abs(filepath.Dir(bin)); err == nil {
		cmd.Env = append(os.Environ(), "LD_LIBRARY_PATH="+abs+string(os.PathListSeparator)+os.Getenv("LD_LIBRARY_PATH"))
	}
	cmd.Stdout = &singboxLogWriter{}
	cmd.Stderr = &singboxLogWriter{}
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	if err := cmd.Start(); err != nil {
		logger.Warning("sing-box sidecar: start failed:", err)
		return
	}
	singboxCmd = cmd
	logger.Info("sing-box sidecar: started, pid", cmd.Process.Pid)
	go func() {
		_ = cmd.Wait()
		singboxMu.Lock()
		if singboxCmd == cmd {
			singboxCmd = nil
		}
		singboxMu.Unlock()
	}()
}

func (s *SingboxService) stopLocked() {
	if singboxCmd == nil || singboxCmd.Process == nil {
		singboxCmd = nil
		return
	}
	pid := singboxCmd.Process.Pid
	_ = syscall.Kill(-pid, syscall.SIGTERM)
	singboxCmd = nil
	singboxHash = [32]byte{}
	logger.Info("sing-box sidecar: stopped")
}

// StopSingboxSidecar stops the sidecar singleton from outside the
// service (the singbox component's removal path).
func StopSingboxSidecar() { (&SingboxService{}).StopSingbox() }

// StopSingbox stops the sidecar (panel shutdown / empty set).
func (s *SingboxService) StopSingbox() {
	singboxMu.Lock()
	defer singboxMu.Unlock()
	s.stopLocked()
}

// CurrentRender returns the last good render (stats stamping source).
func (s *SingboxService) CurrentRender() *singboxRender {
	singboxMu.Lock()
	defer singboxMu.Unlock()
	return singboxRender_
}

type singboxLogWriter struct{}

func (w *singboxLogWriter) Write(p []byte) (int, error) {
	for _, ln := range strings.Split(strings.TrimRight(string(p), "\n"), "\n") {
		if ln != "" {
			logger.Debug(singboxProcName + ": " + ln)
		}
	}
	return len(p), nil
}

// --- stats (v2ray_api StatsService) ------------------------------------------
//
// sing-box's v2ray_api speaks the V2Ray stats protocol, whose wire
// layout differs from Xray's, so the messages are encoded by hand
// (fork parity).

type rawBytesCodec struct{}

func (rawBytesCodec) Marshal(v any) ([]byte, error) {
	b, ok := v.([]byte)
	if !ok {
		return nil, fmt.Errorf("rawBytesCodec: unexpected type %T", v)
	}
	return b, nil
}

func (rawBytesCodec) Unmarshal(data []byte, v any) error {
	p, ok := v.(*[]byte)
	if !ok {
		return fmt.Errorf("rawBytesCodec: unexpected type %T", v)
	}
	*p = append((*p)[:0], data...)
	return nil
}

func (rawBytesCodec) Name() string { return "proto" }

func sbAppendVarint(buf []byte, v uint64) []byte {
	for v >= 0x80 {
		buf = append(buf, byte(v)|0x80)
		v >>= 7
	}
	return append(buf, byte(v))
}

func appendVarintField(buf []byte, num int, v uint64) []byte {
	buf = sbAppendVarint(buf, uint64(num)<<3|0)
	return sbAppendVarint(buf, v)
}

func appendBytesField(buf []byte, num int, b []byte) []byte {
	buf = sbAppendVarint(buf, uint64(num)<<3|2)
	buf = sbAppendVarint(buf, uint64(len(b)))
	return append(buf, b...)
}

func appendStringField(buf []byte, num int, s string) []byte {
	if s == "" {
		return buf
	}
	return appendBytesField(buf, num, []byte(s))
}

func encodeQueryStatsRequest(reset bool) []byte {
	var buf []byte
	if reset {
		buf = appendVarintField(buf, 2, 1)
	}
	buf = appendStringField(buf, 3, ">>>traffic>>>")
	buf = appendVarintField(buf, 4, 1)
	return buf
}

func parseSingboxStatsResponse(data []byte) (map[string]int64, error) {
	out := map[string]int64{}
	for len(data) > 0 {
		tag, n := consumeVarint(data)
		if n <= 0 {
			return nil, fmt.Errorf("bad varint")
		}
		data = data[n:]
		if tag>>3 != 1 || tag&7 != 2 {
			var err error
			data, err = skipField(data, int(tag&7))
			if err != nil {
				return nil, err
			}
			continue
		}
		l, n := consumeVarint(data)
		if n <= 0 || int(l) > len(data[n:]) {
			return nil, fmt.Errorf("bad stat length")
		}
		stat := data[n : n+int(l)]
		data = data[n+int(l):]
		name, value, err := parseSingboxStat(stat)
		if err != nil {
			return nil, err
		}
		out[name] = value
	}
	return out, nil
}

func parseSingboxStat(data []byte) (string, int64, error) {
	var name string
	var value int64
	for len(data) > 0 {
		tag, n := consumeVarint(data)
		if n <= 0 {
			return "", 0, fmt.Errorf("bad stat varint")
		}
		data = data[n:]
		switch {
		case tag>>3 == 1 && tag&7 == 2:
			l, m := consumeVarint(data)
			if m <= 0 || int(l) > len(data[m:]) {
				return "", 0, fmt.Errorf("bad stat name length")
			}
			name = string(data[m : m+int(l)])
			data = data[m+int(l):]
		case tag>>3 == 2 && tag&7 == 0:
			v, m := consumeVarint(data)
			if m <= 0 {
				return "", 0, fmt.Errorf("bad stat value")
			}
			value = int64(v)
			data = data[m:]
		default:
			var err error
			data, err = skipField(data, int(tag&7))
			if err != nil {
				return "", 0, err
			}
		}
	}
	return name, value, nil
}

func consumeVarint(b []byte) (uint64, int) {
	var v uint64
	for i := 0; i < len(b) && i < 10; i++ {
		v |= uint64(b[i]&0x7f) << (7 * i)
		if b[i] < 0x80 {
			return v, i + 1
		}
	}
	return 0, -1
}

func skipField(data []byte, wire int) ([]byte, error) {
	switch wire {
	case 0:
		_, n := consumeVarint(data)
		if n <= 0 {
			return nil, fmt.Errorf("bad skip varint")
		}
		return data[n:], nil
	case 2:
		l, n := consumeVarint(data)
		if n <= 0 || int(l) > len(data[n:]) {
			return nil, fmt.Errorf("bad skip length")
		}
		return data[n+int(l):], nil
	case 5:
		if len(data) < 4 {
			return nil, fmt.Errorf("bad skip 32")
		}
		return data[4:], nil
	case 1:
		if len(data) < 8 {
			return nil, fmt.Errorf("bad skip 64")
		}
		return data[8:], nil
	}
	return nil, fmt.Errorf("unsupported wire type %d", wire)
}

// QuerySingboxStats queries the sidecar StatsService once. reset=true
// is query-and-reset, exactly the Xray discipline.
func QuerySingboxStats(ctx context.Context, reset bool) (map[string]int64, error) {
	addr := fmt.Sprintf("127.0.0.1:%d", SingboxAPIPort)
	conn, err := grpc.NewClient(addr, grpc.WithTransportCredentials(insecure.NewCredentials()))
	if err != nil {
		return nil, err
	}
	defer conn.Close()
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	var resp []byte
	err = conn.Invoke(ctx, "/v2ray.core.app.stats.command.StatsService/QueryStats",
		encodeQueryStatsRequest(reset), &resp, grpc.ForceCodec(rawBytesCodec{}))
	if err != nil {
		return nil, err
	}
	return parseSingboxStatsResponse(resp)
}

// FoldSingboxStats turns raw stat names into the panel's traffic
// records (fork parity, pure for tests).
func FoldSingboxStats(stats map[string]int64, r *singboxRender) ([]*xray.Traffic, []*xray.ClientTraffic) {
	if r == nil {
		r = &singboxRender{EmailInbound: map[string]int{}, Tags: map[string]int{}}
	}
	clients := map[string]*xray.ClientTraffic{}
	byTag := map[string]*xray.Traffic{}
	for name, v := range stats {
		parts := strings.Split(name, ">>>")
		if len(parts) != 4 || parts[2] != "traffic" {
			continue
		}
		switch parts[0] {
		case "user":
			email := parts[1]
			ct, ok := clients[email]
			if !ok {
				ct = &xray.ClientTraffic{Email: email, InboundId: r.EmailInbound[sbAccountKey(email)]}
				clients[email] = ct
			}
			if parts[3] == "downlink" {
				ct.Down = v
			} else {
				ct.Up = v
			}
		case "inbound":
			if _, ok := r.Tags[parts[1]]; !ok {
				continue
			}
			tr, ok2 := byTag[parts[1]]
			if !ok2 {
				tr = &xray.Traffic{IsInbound: true, Tag: parts[1]}
				byTag[parts[1]] = tr
			}
			if parts[3] == "downlink" {
				tr.Down = v
			} else {
				tr.Up = v
			}
		}
	}
	out := make([]*xray.ClientTraffic, 0, len(clients))
	for _, ct := range clients {
		out = append(out, ct)
	}
	inb := make([]*xray.Traffic, 0, len(byTag))
	for _, tr := range byTag {
		inb = append(inb, tr)
	}
	return inb, out
}

// CollectSingboxTraffic is the traffic job's sidecar poll: sync the
// sidecar with the DB, then query-and-reset its counters and fold them.
func (s *SingboxService) CollectSingboxTraffic() ([]*xray.Traffic, []*xray.ClientTraffic) {
	s.SyncSingbox()
	if !s.IsSingboxRunning() {
		return nil, nil
	}
	stats, err := QuerySingboxStats(context.Background(), true)
	if err != nil {
		logger.Warning("sing-box sidecar: stats query failed:", err)
		return nil, nil
	}
	return FoldSingboxStats(stats, s.CurrentRender())
}
