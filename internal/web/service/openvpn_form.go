package service

import (
	"bytes"
	"context"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/tooti4270/pw-panel/v3/internal/database"
	"github.com/tooti4270/pw-panel/v3/internal/database/model"
)

// This file backs the OpenVPN inbound create/edit form (2026-12-07):
// a capabilities probe of the local openvpn binary (so the form's
// warnings cite what the binary can actually do, never guesses) and
// the «تست اتصال» action — a REAL openvpn client connection from the
// panel host against the inbound's endpoint, reporting the options
// the server actually pushed.

// OpenVPNCapabilities describes what the panel host's openvpn binary
// supports. When the binary is missing, Available is false and the
// catalogs fall back to the static form lists (the form still works;
// node inbounds run the agent's binary, not this one).
type OpenVPNCapabilities struct {
	Available   bool     `json:"available"`
	Version     string   `json:"version"`
	Ciphers     []string `json:"ciphers"`
	Digests     []string `json:"digests"`
	Compression []string `json:"compression"`
}

func runOpenVPNHelp(args ...string) (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 6*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, OpenVPNBinaryPath(), args...)
	var out bytes.Buffer
	cmd.Stdout = &out
	cmd.Stderr = &out
	err := cmd.Run()
	return out.String(), err
}

var ovpnShowLineRe = regexp.MustCompile(`^([A-Za-z0-9][A-Za-z0-9\-_]*)\s{2,}`)

// parseShowList extracts the leading algorithm names from
// `openvpn --show-ciphers` / `--show-digests` output (one per line,
// name first, then padding and a description).
func parseShowList(out string, allow map[string]bool) []string {
	var res []string
	seen := map[string]bool{}
	for _, line := range strings.Split(out, "\n") {
		m := ovpnShowLineRe.FindStringSubmatch(strings.TrimRight(line, "\r"))
		if m == nil {
			continue
		}
		name := strings.ToUpper(m[1])
		if allow != nil && !allow[name] {
			continue
		}
		if !seen[name] {
			seen[name] = true
			res = append(res, name)
		}
	}
	return res
}

// GetOpenVPNCapabilities probes the local openvpn binary. The cipher
// list is the form catalog ∩ what the binary reports, so a cipher the
// binary cannot negotiate is never offered as supported here.
func GetOpenVPNCapabilities() OpenVPNCapabilities {
	caps := OpenVPNCapabilities{
		Ciphers:     append([]string{}, OpenVPNCipherCatalog...),
		Digests:     []string{"SHA1", "SHA224", "SHA256", "SHA384", "SHA512"},
		Compression: []string{},
	}
	if !openvpnBinaryAvailable() {
		return caps
	}
	caps.Available = true
	if out, err := runOpenVPNHelp("--version"); err == nil {
		lines := strings.Split(out, "\n")
		if len(lines) > 0 {
			caps.Version = strings.TrimSpace(lines[0])
		}
		lower := strings.ToLower(out)
		// The version banner lists the libraries the build links;
		// lz4/lzo appear there only when compiled in.
		if strings.Contains(lower, "lz4") {
			caps.Compression = append(caps.Compression, "lz4-v2", "lz4")
		}
		if strings.Contains(lower, "lzo") {
			caps.Compression = append(caps.Compression, "lzo")
		}
	}
	if out, err := runOpenVPNHelp("--show-ciphers"); err == nil {
		if got := parseShowList(out, openvpnCipherSet); len(got) > 0 {
			// Keep the catalog's preference order, not the binary's.
			inBinary := map[string]bool{}
			for _, c := range got {
				inBinary[c] = true
			}
			ordered := []string{}
			for _, c := range OpenVPNCipherCatalog {
				if inBinary[c] {
					ordered = append(ordered, c)
				}
			}
			caps.Ciphers = ordered
		}
	}
	digestAllow := map[string]bool{"SHA1": true, "SHA224": true, "SHA256": true, "SHA384": true, "SHA512": true}
	if out, err := runOpenVPNHelp("--show-digests"); err == nil {
		if got := parseShowList(out, digestAllow); len(got) > 0 {
			caps.Digests = got
		}
	}
	return caps
}

// OpenVPNTestResult is the «تست اتصال» report. Stage names the phase
// the run reached; Message is a short technical summary (the UI maps
// stages to localized text; Message/LogTail are raw diagnostics).
type OpenVPNTestResult struct {
	OK             bool     `json:"ok"`
	Stage          string   `json:"stage"`
	Message        string   `json:"message"`
	Address        string   `json:"address"`
	PushedDNS      []string `json:"pushedDns"`
	RedirectPushed bool     `json:"redirectGatewayPushed"`
	ProfileMTU     int      `json:"profileMtu"`
	SuggestedMTU   int      `json:"suggestedMtu,omitempty"`
	MTUScope       string   `json:"mtuScope,omitempty"` // "external" | "loopback" | "unavailable"
	LogTail        string   `json:"logTail"`
	DurationMs     int64    `json:"durationMs"`
}

// PickOpenVPNTestClient finds an enabled client attached to the
// inbound that carries a panel password — the identity the test
// connection authenticates as.
func PickOpenVPNTestClient(inboundId int) (email, password string, err error) {
	db := database.GetDB()
	if db == nil {
		return "", "", fmt.Errorf("database unavailable")
	}
	var records []model.ClientRecord
	if err := db.Where("enable = ?", true).Order("id asc").Limit(500).Find(&records).Error; err != nil {
		return "", "", err
	}
	var clientSvc ClientService
	for i := range records {
		rec := &records[i]
		if rec.Password == "" {
			continue
		}
		ids, ierr := clientSvc.GetInboundIdsForRecord(rec.Id)
		if ierr != nil {
			continue
		}
		for _, id := range ids {
			if id == inboundId {
				return rec.Email, rec.Password, nil
			}
		}
	}
	return "", "", fmt.Errorf("no enabled client with a password is attached to this inbound")
}

var ovpnPushRe = regexp.MustCompile(`PUSH_REPLY,([^\r\n']*)`)
var ovpnDNSRe = regexp.MustCompile(`dhcp-option DNS ([0-9a-fA-F.:]+)`)

// parseOpenVPNPush extracts the pushed options from a client log.
func parseOpenVPNPush(log string) (dns []string, redirect bool) {
	dns = []string{}
	m := ovpnPushRe.FindStringSubmatch(log)
	if m == nil {
		return dns, false
	}
	for _, dm := range ovpnDNSRe.FindAllStringSubmatch(m[1], -1) {
		dns = append(dns, dm[1])
	}
	return dns, strings.Contains(m[1], "redirect-gateway")
}

// probeTunnelMTU binary-searches the largest DF ping payload that
// crosses the established tunnel to the gateway, and converts it to
// a suggested tun-mtu (payload + 28 bytes of IP/ICMP headers). It is
// a measurement of THIS path from THIS host — the caller labels it
// as such; nothing is extrapolated.
func probeTunnelMTU(gateway string) (int, bool) {
	pingPath, err := exec.LookPath("ping")
	if err != nil {
		return 0, false
	}
	ping := func(size int) bool {
		ctx, cancel := context.WithTimeout(context.Background(), 4*time.Second)
		defer cancel()
		cmd := exec.CommandContext(ctx, pingPath, "-c", "1", "-W", "2", "-M", "do",
			"-s", strconv.Itoa(size), gateway)
		return cmd.Run() == nil
	}
	sizes := []int{1400, 1300, 1200, 1100, 1000, 900, 800, 700, 600, 500, 400}
	best := 0
	for _, s := range sizes {
		if ping(s) {
			best = s
			break
		}
	}
	if best == 0 {
		return 0, false
	}
	// Refine upward in 20-byte steps while the path still takes it.
	for s := best + 20; s <= 1472; s += 20 {
		if !ping(s) {
			break
		}
		best = s
	}
	return best + 28, true
}

// TestOpenVPNConnection runs a real openvpn client (this host's
// binary) against the inbound endpoint with the given client's
// credentials and reports what the server pushed. The tunnel is torn
// down before returning; the MTU probe runs only while the tunnel is
// up and only when the endpoint is a real external address (a
// loopback probe would measure the loopback interface, not the
// path — reported honestly as "loopback" instead of a fake number).
func TestOpenVPNConnection(inbound *model.Inbound, address, username, password string) (*OpenVPNTestResult, error) {
	start := time.Now()
	res := &OpenVPNTestResult{Stage: "config", Address: address, PushedDNS: []string{}}
	defer func() { res.DurationMs = time.Since(start).Milliseconds() }()
	if !openvpnBinaryAvailable() {
		res.Message = "openvpn binary is not available on the panel host"
		return res, nil
	}
	st := parseOpenVPNSettings(inbound)
	res.ProfileMTU = st.MTU
	profile, err := BuildOpenVPNClientConfig(inbound, address, model.Client{Email: username})
	if err != nil {
		res.Message = "profile render failed: " + err.Error()
		return res, nil
	}
	dir, err := os.MkdirTemp("", "ovpn-test-")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(dir)
	profilePath := filepath.Join(dir, "test.ovpn")
	credsPath := filepath.Join(dir, "creds.txt")
	if err := os.WriteFile(profilePath, []byte(profile), 0o600); err != nil {
		return nil, err
	}
	if err := os.WriteFile(credsPath, []byte(username+"\n"+password+"\n"), 0o600); err != nil {
		return nil, err
	}

	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, OpenVPNBinaryPath(),
		"--config", profilePath,
		"--auth-user-pass", credsPath,
		"--connect-timeout", "10",
		"--connect-retry-max", "2",
		"--verb", "3",
	)
	var buf bytes.Buffer
	cmd.Stdout = &buf
	cmd.Stderr = &buf
	if err := cmd.Start(); err != nil {
		res.Message = "client failed to start: " + err.Error()
		return res, nil
	}
	waitDone := make(chan error, 1)
	go func() { waitDone <- cmd.Wait() }()
	res.Stage = "connect"
	connected := false
	exited := false
	deadline := time.Now().Add(40 * time.Second)
	for time.Now().Before(deadline) && !connected && !exited {
		out := buf.String()
		if strings.Contains(out, "Initialization Sequence Completed") {
			connected = true
			break
		}
		if strings.Contains(out, "AUTH_FAILED") {
			res.Stage = "auth"
			break
		}
		select {
		case <-waitDone:
			exited = true
		case <-time.After(250 * time.Millisecond):
		}
	}
	log := buf.String()
	res.PushedDNS, res.RedirectPushed = parseOpenVPNPush(log)
	if connected {
		res.Stage = "push"
		gateway := openvpnSubnet(inbound)
		if ip := net.ParseIP(gateway); ip != nil {
			gw := ip.To4()
			gw[3] = 1
			if address == "127.0.0.1" || address == "::1" || address == "localhost" {
				// A loopback probe would measure the loopback
				// interface, not the path — say so instead of
				// inventing a number.
				res.MTUScope = "loopback"
			} else if suggested, ok := probeTunnelMTU(gw.String()); ok {
				res.SuggestedMTU = suggested
				res.MTUScope = "external"
			} else {
				res.MTUScope = "unavailable"
			}
		}
		res.OK = true
		res.Message = "connected; server pushed its options"
	} else if res.Stage == "connect" {
		res.Message = "connection did not complete before the timeout"
	} else if res.Stage == "auth" {
		res.Message = "the server rejected the test client's credentials"
	}
	// Tear the tunnel down.
	if !exited && cmd.Process != nil {
		_ = cmd.Process.Signal(os.Interrupt)
		select {
		case <-waitDone:
		case <-time.After(5 * time.Second):
			_ = cmd.Process.Kill()
			<-waitDone
		}
	}
	log = buf.String()
	if len(log) > 4000 {
		log = log[len(log)-4000:]
	}
	res.LogTail = log
	return res, nil
}
