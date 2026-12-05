package service

import (
	"bytes"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"io"
	"math/big"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sort"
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

// Managed-daemon protocol families (§5) — ported from the fork's
// web/service/mieru.go and web/service/trusttunnel.go onto v3's
// lifecycle patterns (the mtproto manager and §4's SingboxService are
// the local models).
//
// Neither the stock Xray core nor the sing-box sidecar speaks Mieru or
// TrustTunnel, so the panel renders, supervises and accounts one
// daemon process per inbound itself:
//
//   - mieru: one `mita run` process per inbound in bin/mieru/inbound-<id>/
//     (config JSON + UDS socket), restarted whenever its rendered config
//     changes (mita's apply/reload path did not reliably take effect in
//     the fork's investigation; a restart always did);
//   - trusttunnel: one endpoint process per inbound in
//     bin/trusttunnel/inbound-<id>/ holding vpn.toml + hosts.toml +
//     credentials.toml and a panel-generated self-signed cert pair
//     (persisted per inbound, regenerated only on hostname change);
//   - enforcement is the render: only ENABLED clients are written as
//     daemon users;
//   - accounting polls each daemon's cumulative per-user counters and
//     folds DELTAS through the same AddXrayTrafficBatch sink as every
//     other family, against baselines persisted in
//     model.NodeDaemonBaseline with node_id = 0 (the local rows of the
//     §3 node-baseline table — one folding discipline for both).
//
// Each family is gated on its on-demand component (§4 registry): with
// the component absent the sync stops any running daemons and idles.

// MieruVersion / TrustTunnelVersion are the component pins (see
// internal/componentsbundle and build/components/).
const (
	MieruVersion       = "v3.40.0"
	TrustTunnelVersion = "v1.3.1"
)

// absBinPath joins the bin folder with elem and resolves the result to
// an ABSOLUTE path. The daemons run with cmd.Dir set to their per-inbound
// work dir, and exec resolves a relative binary path against that Dir,
// so every path handed to a daemon (binary, config, socket, the paths
// inside the TOML files) must be absolute.
func absBinPath(elem ...string) string {
	parts := append([]string{config.GetBinFolderPath()}, elem...)
	p := filepath.Join(parts...)
	if abs, err := filepath.Abs(p); err == nil {
		return abs
	}
	return p
}

// daemonUserCounters is one user's cumulative daemon counters, already
// folded into panel direction (Up/Down) by the family's parser.
type daemonUserCounters struct {
	Up   int64
	Down int64
}

// foldDaemonDeltas turns cumulative counters into per-user traffic
// records stamped with the source inbound, given the persisted
// baselines. Pure: the caller persists the returned new baselines
// after a successful fold. A counter that went BACKWARDS (the daemon
// restarted from zero) folds as the new value. Users the panel does
// not know are ignored — neither billed nor baselined. A user seen for
// the first time folds its full cumulative value: its daemon is
// panel-managed from birth, so the history IS new. (The fork's
// foldMieruDeltas/foldTrustTunnelDeltas, unified — the two were twins.)
func foldDaemonDeltas(inboundId int, current map[string]daemonUserCounters, prev map[string]daemonUserCounters, known map[string]bool) ([]*xray.ClientTraffic, map[string]daemonUserCounters) {
	newState := make(map[string]daemonUserCounters, len(current))
	var records []*xray.ClientTraffic
	names := make([]string, 0, len(current))
	for name := range current {
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		if !known[name] {
			continue
		}
		cur := current[name]
		newState[name] = cur
		var du, dd int64
		if p, seen := prev[name]; seen {
			du, dd = cur.Up-p.Up, cur.Down-p.Down
			if du < 0 {
				du = cur.Up
			}
			if dd < 0 {
				dd = cur.Down
			}
		} else {
			du, dd = cur.Up, cur.Down
		}
		if du == 0 && dd == 0 {
			continue
		}
		records = append(records, &xray.ClientTraffic{Email: name, InboundId: inboundId, Up: du, Down: dd})
	}
	return records, newState
}

// loadDaemonBaselines reads the persisted local (node_id = 0) baselines
// of one engine+inbound.
func loadDaemonBaselines(engine string, inboundId int) map[string]daemonUserCounters {
	prev := map[string]daemonUserCounters{}
	db := database.GetDB()
	if db == nil {
		return prev
	}
	var rows []model.NodeDaemonBaseline
	if err := db.Where("node_id = ? AND engine = ? AND inbound_id = ?", 0, engine, inboundId).Find(&rows).Error; err == nil {
		for _, r := range rows {
			prev[r.Email] = daemonUserCounters{Up: r.Up, Down: r.Down}
		}
	}
	return prev
}

// persistDaemonBaselines advances the local baselines after a fold.
func persistDaemonBaselines(engine string, inboundId int, state map[string]daemonUserCounters) {
	db := database.GetDB()
	if db == nil {
		return
	}
	for email, st := range state {
		row := model.NodeDaemonBaseline{NodeId: 0, Engine: engine, InboundId: inboundId, Email: email, Up: st.Up, Down: st.Down}
		if err := db.Clauses(clause.OnConflict{
			Columns:   []clause.Column{{Name: "node_id"}, {Name: "engine"}, {Name: "inbound_id"}, {Name: "email"}},
			DoUpdates: clause.AssignmentColumns([]string{"up", "down"}),
		}).Create(&row).Error; err != nil {
			logger.Warning("daemon accounting: persist baseline failed:", err)
		}
	}
}

// loadDaemonInbounds reads one daemon family's current LOCAL set from
// the DB (enabled rows with no node assignment), with clients resolved
// from the normalized client tables plus the settings-JSON credential
// overlay (§4 pattern for migrated rows).
func loadDaemonInbounds(want model.Protocol) ([]*model.Inbound, map[int][]model.Client, map[string]bool, error) {
	var inboundSvc InboundService
	var clientSvc ClientService
	all, err := inboundSvc.GetAllInbounds()
	if err != nil {
		return nil, nil, nil, err
	}
	var set []*model.Inbound
	clientsBy := map[int][]model.Client{}
	enableByEmail := map[string]bool{}
	for _, ib := range all {
		if ib == nil || !ib.Enable || ib.NodeID != nil || ib.Protocol != want {
			continue
		}
		clients, err := clientSvc.ListForInbound(nil, ib.Id)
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

type daemonLogWriter struct{ tag string }

func (w *daemonLogWriter) Write(p []byte) (int, error) {
	for _, ln := range strings.Split(strings.TrimRight(string(p), "\n"), "\n") {
		if ln != "" {
			logger.Debug(w.tag + ": " + ln)
		}
	}
	return len(p), nil
}

// --- mieru (mita) --------------------------------------------------------------

type mieruSettings struct {
	Transport string `json:"transport"`
}

// mieruTransportProtocols expands the stored transport spelling into
// the mita portBinding protocol names, in render order (TCP first).
func mieruTransportProtocols(transport string) []string {
	switch strings.ToLower(strings.TrimSpace(transport)) {
	case "udp":
		return []string{"UDP"}
	case "tcp+udp", "udp+tcp":
		return []string{"TCP", "UDP"}
	default: // "tcp" and the absent/legacy spelling
		return []string{"TCP"}
	}
}

// IsMieruInbound reports whether this inbound belongs to the mieru
// daemon set: an ENABLED local mieru inbound.
func IsMieruInbound(inbound *model.Inbound) bool {
	return inbound != nil && inbound.Enable && inbound.NodeID == nil && inbound.Protocol == model.Mieru
}

// IsMieruShaped is IsMieruInbound without the enable/node checks.
func IsMieruShaped(inbound *model.Inbound) bool {
	return inbound != nil && inbound.Protocol == model.Mieru
}

// RenderMieruConfig renders one inbound's mita server config JSON from
// the DB inbound + its ENABLED clients. Clients without a password are
// omitted — mita cannot authenticate them. Returns the config bytes
// and the served user names (emails), sorted. Pure.
func RenderMieruConfig(inbound *model.Inbound, clients []model.Client, enableByEmail map[string]bool) ([]byte, []string, error) {
	var st mieruSettings
	if strings.TrimSpace(inbound.Settings) != "" {
		var raw map[string]json.RawMessage
		if err := json.Unmarshal([]byte(inbound.Settings), &raw); err != nil {
			return nil, nil, fmt.Errorf("inbound %s: bad mieru settings: %w", inbound.Tag, err)
		}
		if b, ok := raw["transport"]; ok {
			_ = json.Unmarshal(b, &st.Transport)
		}
	}
	var users []map[string]any
	var names []string
	for _, c := range clients {
		if !singboxClientEnabled(c, enableByEmail) {
			continue
		}
		if c.Password == "" {
			continue
		}
		users = append(users, map[string]any{"name": c.Email, "password": c.Password})
		names = append(names, c.Email)
	}
	if len(users) == 0 {
		return nil, nil, nil
	}
	var bindings []map[string]any
	for _, proto := range mieruTransportProtocols(st.Transport) {
		bindings = append(bindings, map[string]any{"port": inbound.Port, "protocol": proto})
	}
	cfg := map[string]any{
		"portBindings": bindings,
		"users":        users,
		"loggingLevel": "INFO",
	}
	data, err := json.MarshalIndent(cfg, "", " ")
	if err != nil {
		return nil, nil, err
	}
	sort.Strings(names)
	return data, names, nil
}

// MieruBinaryPath resolves the mita binary: the bundled extraction
// first, then PATH.
func MieruBinaryPath() string {
	p := absBinPath("mita-" + runtime.GOOS + "-" + runtime.GOARCH)
	if _, err := os.Stat(p); err == nil {
		return p
	}
	if lp, err := exec.LookPath("mita"); err == nil {
		return lp
	}
	return p
}

func mieruWorkDir(inboundId int) string {
	return absBinPath("mieru", fmt.Sprintf("inbound-%d", inboundId))
}

func mieruConfigPath(inboundId int) string {
	return filepath.Join(mieruWorkDir(inboundId), "config.json")
}

func mieruSockPath(inboundId int) string {
	return filepath.Join(mieruWorkDir(inboundId), "mita.sock")
}

// MieruService owns the per-inbound mita child processes.
type MieruService struct{}

type mieruProc struct {
	cmd  *exec.Cmd
	hash [32]byte
}

var (
	mieruMu    sync.Mutex
	mieruProcs = map[int]*mieruProc{}
)

// SyncMieru reconciles the running mita processes with the DB: one
// process per mieru inbound, restarted whenever its rendered config
// changes. A failed render leaves that inbound's running process and
// its on-disk config untouched. Without the mieru component, any
// running daemons are stopped.
func (s *MieruService) SyncMieru() {
	if !componentInstalled(engineMieru) {
		mieruMu.Lock()
		for id := range mieruProcs {
			s.stopMieruLocked(id)
		}
		mieruMu.Unlock()
		return
	}
	set, clientsBy, enableByEmail, err := loadDaemonInbounds(model.Mieru)
	if err != nil {
		logger.Warning("mieru daemon: load failed:", err)
		return
	}
	mieruMu.Lock()
	defer mieruMu.Unlock()
	alive := map[int]bool{}
	for _, ib := range set {
		alive[ib.Id] = true
		data, _, err := RenderMieruConfig(ib, clientsBy[ib.Id], enableByEmail)
		if err != nil {
			logger.Warning("mieru daemon: render failed (keeping previous config):", err)
			continue
		}
		if len(data) == 0 {
			s.stopMieruLocked(ib.Id)
			continue
		}
		hash := sha256.Sum256(data)
		if p, ok := mieruProcs[ib.Id]; ok && p.cmd.ProcessState == nil && p.hash == hash {
			continue
		}
		if err := checkMieruConfig(data); err != nil {
			logger.Warning("mieru daemon: config check failed (keeping previous config):", err)
			continue
		}
		dir := mieruWorkDir(ib.Id)
		if err := os.MkdirAll(dir, 0o755); err != nil {
			logger.Warning("mieru daemon: workdir failed:", err)
			continue
		}
		if err := os.WriteFile(mieruConfigPath(ib.Id), data, 0o600); err != nil {
			logger.Warning("mieru daemon: write config failed:", err)
			continue
		}
		s.stopMieruLocked(ib.Id)
		s.startMieruLocked(ib.Id, hash)
	}
	for id := range mieruProcs {
		if !alive[id] {
			s.stopMieruLocked(id)
		}
	}
}

// checkMieruConfig is the pre-flight the restart path runs so a bad
// render never replaces a working config.
func checkMieruConfig(data []byte) error {
	var cfg struct {
		PortBindings []map[string]any `json:"portBindings"`
		Users        []map[string]any `json:"users"`
	}
	if err := json.Unmarshal(data, &cfg); err != nil {
		return err
	}
	if len(cfg.PortBindings) == 0 || len(cfg.Users) == 0 {
		return fmt.Errorf("mieru config has no port bindings or no users")
	}
	return nil
}

func (s *MieruService) startMieruLocked(inboundId int, hash [32]byte) {
	bin := MieruBinaryPath()
	cmd := exec.Command(bin, "run")
	cmd.Dir = mieruWorkDir(inboundId)
	cmd.Env = append(os.Environ(),
		"MITA_CONFIG_JSON_FILE="+mieruConfigPath(inboundId),
		"MITA_UDS_PATH="+mieruSockPath(inboundId),
		"MITA_INSECURE_UDS=1",
	)
	cmd.Stdout = &daemonLogWriter{tag: "mita"}
	cmd.Stderr = &daemonLogWriter{tag: "mita"}
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	if err := cmd.Start(); err != nil {
		logger.Warning("mieru daemon: start failed:", err)
		return
	}
	mieruProcs[inboundId] = &mieruProc{cmd: cmd, hash: hash}
	logger.Info("mieru daemon: started for inbound", inboundId, ", pid", cmd.Process.Pid)
	go func() {
		_ = cmd.Wait()
		mieruMu.Lock()
		if p, ok := mieruProcs[inboundId]; ok && p.cmd == cmd {
			delete(mieruProcs, inboundId)
		}
		mieruMu.Unlock()
	}()
}

func (s *MieruService) stopMieruLocked(inboundId int) {
	p, ok := mieruProcs[inboundId]
	if !ok {
		return
	}
	delete(mieruProcs, inboundId)
	if p.cmd.Process != nil && p.cmd.ProcessState == nil {
		_ = syscall.Kill(-p.cmd.Process.Pid, syscall.SIGTERM)
	}
	logger.Info("mieru daemon: stopped for inbound", inboundId)
}

// IsMieruRunning reports whether the inbound's mita child is alive.
func (s *MieruService) IsMieruRunning(inboundId int) bool {
	mieruMu.Lock()
	defer mieruMu.Unlock()
	p, ok := mieruProcs[inboundId]
	return ok && p.cmd.Process != nil && p.cmd.ProcessState == nil
}

// StopMieru stops every mita child (panel shutdown).
func (s *MieruService) StopMieru() {
	mieruMu.Lock()
	defer mieruMu.Unlock()
	for id := range mieruProcs {
		s.stopMieruLocked(id)
	}
}

// parseMieruMetrics decodes `mita get metrics` output: a metrics JSON
// document whose "users" object maps each user name to its cumulative
// counters. The command logs the JSON through mita's logger, so the
// document is located inside the output rather than assumed whole.
func parseMieruMetrics(out []byte) (map[string]daemonUserCounters, error) {
	start := strings.Index(string(out), "{")
	end := strings.LastIndex(string(out), "}")
	if start < 0 || end < start {
		return nil, fmt.Errorf("no metrics JSON in mita output")
	}
	var doc struct {
		Users map[string]struct {
			DownloadBytes int64
			UploadBytes   int64
		} `json:"users"`
	}
	if err := json.Unmarshal([]byte(string(out)[start:end+1]), &doc); err != nil {
		return nil, err
	}
	res := make(map[string]daemonUserCounters, len(doc.Users))
	for name, u := range doc.Users {
		res[name] = daemonUserCounters{Up: u.UploadBytes, Down: u.DownloadBytes}
	}
	return res, nil
}

// mieruMetricsRunner fetches one inbound's metrics; a variable so
// tests can substitute a recorded response.
var mieruMetricsRunner = func(inboundId int) (map[string]daemonUserCounters, error) {
	cmd := exec.Command(MieruBinaryPath(), "get", "metrics")
	cmd.Env = append(os.Environ(),
		"MITA_UDS_PATH="+mieruSockPath(inboundId),
		"MITA_INSECURE_UDS=1",
	)
	out, err := cmd.CombinedOutput()
	if err != nil {
		return nil, fmt.Errorf("mita get metrics: %w (%s)", err, strings.TrimSpace(string(out)))
	}
	return parseMieruMetrics(out)
}

// CollectMieruTraffic syncs the daemons, then folds each running
// daemon's cumulative counters against the persisted baselines.
func (s *MieruService) CollectMieruTraffic() []*xray.ClientTraffic {
	s.SyncMieru()
	set, clientsBy, _, err := loadDaemonInbounds(model.Mieru)
	if err != nil {
		logger.Warning("mieru daemon: traffic load failed:", err)
		return nil
	}
	var out []*xray.ClientTraffic
	for _, ib := range set {
		if !s.IsMieruRunning(ib.Id) {
			continue
		}
		current, err := mieruMetricsRunner(ib.Id)
		if err != nil {
			logger.Warning("mieru daemon: metrics failed for inbound", ib.Id, ":", err)
			continue
		}
		known := map[string]bool{}
		for _, c := range clientsBy[ib.Id] {
			known[c.Email] = true
		}
		records, newState := foldDaemonDeltas(ib.Id, current, loadDaemonBaselines(engineMieru, ib.Id), known)
		persistDaemonBaselines(engineMieru, ib.Id, newState)
		out = append(out, records...)
	}
	return out
}

// --- trusttunnel deep link ------------------------------------------------------

// ttVarint encodes v as a QUIC variable-length integer (RFC 9000 §16),
// the framing the tt:// deep-link TLV stream uses.
func ttVarint(v uint64) []byte {
	switch {
	case v < 0x40:
		return []byte{byte(v)}
	case v < 0x4000:
		return []byte{byte(v>>8) | 0x40, byte(v)}
	case v < 0x40000000:
		return []byte{byte(v>>24) | 0x80, byte(v >> 16), byte(v >> 8), byte(v)}
	default:
		return []byte{byte(v>>56) | 0xc0, byte(v >> 48), byte(v >> 40), byte(v >> 32),
			byte(v >> 24), byte(v >> 16), byte(v >> 8), byte(v)}
	}
}

func ttTLV(tag uint64, value []byte) []byte {
	out := ttVarint(tag)
	out = append(out, ttVarint(uint64(len(value)))...)
	return append(out, value...)
}

// BuildTrustTunnelLink constructs the per-client tt:// deep link from
// the connection fields, byte-for-byte the way the endpoint's own
// export builds it: a base64url (unpadded) QUIC-varint TLV stream —
// version tag 0x00 = format 2, then hostname (0x01), username (0x05),
// password (0x06), the address (0x02, host:port) and the endpoint
// certificate as raw DER (0x08); the optional display name rides tag
// 0x0C. (Fork parity; the full subscription generators are §6.)
func BuildTrustTunnelLink(hostname, address string, username, password string, certDER []byte) string {
	return buildTrustTunnelLink(hostname, address, username, password, "", certDER)
}

func buildTrustTunnelLink(hostname, address string, username, password, name string, certDER []byte) string {
	var buf []byte
	buf = append(buf, ttTLV(0x00, ttVarint(2))...)
	buf = append(buf, ttTLV(0x01, []byte(hostname))...)
	buf = append(buf, ttTLV(0x05, []byte(username))...)
	buf = append(buf, ttTLV(0x06, []byte(password))...)
	buf = append(buf, ttTLV(0x02, []byte(address))...)
	if len(certDER) > 0 {
		buf = append(buf, ttTLV(0x08, certDER)...)
	}
	if name != "" {
		buf = append(buf, ttTLV(0x0c, []byte(name))...)
	}
	return "tt://?" + base64.RawURLEncoding.EncodeToString(buf)
}

// TrustTunnelClientLink assembles one client's tt:// link for an
// inbound: the effective hostname, the inbound's persisted certificate
// (materialised on first use, so the pinned cert IS the served cert)
// and the dest:port the client should dial.
func TrustTunnelClientLink(inbound *model.Inbound, dest string, port int, email, password, remark string) (string, error) {
	der, err := EnsureTrustTunnelCert(inbound)
	if err != nil {
		return "", err
	}
	return buildTrustTunnelLink(trustTunnelHostname(inbound), net.JoinHostPort(dest, fmt.Sprint(port)), email, password, remark, der), nil
}

// --- trusttunnel (endpoint) ----------------------------------------------------

type trusttunnelSettings struct {
	Hostname string `json:"hostname"`
}

// trustTunnelHostname resolves the effective TLS hostname of an
// inbound: the settings value when set, else the inbound's listen
// address when it is a specific one, else localhost. The result is
// the SNI clients present, the main_hosts key and the certificate
// name — it must be a DNS name, never an IP literal: rustls discards
// an IP presented as SNI, after which the endpoint drops every
// connection (fork-proven live against endpoint 1.3.1). An IP result
// therefore falls back to localhost: the generated certificate always
// carries localhost as a DNS SAN and clients pin that certificate.
func trustTunnelHostname(inbound *model.Inbound) string {
	var st trusttunnelSettings
	if strings.TrimSpace(inbound.Settings) != "" {
		var raw map[string]json.RawMessage
		if err := json.Unmarshal([]byte(inbound.Settings), &raw); err == nil {
			if b, ok := raw["hostname"]; ok {
				_ = json.Unmarshal(b, &st.Hostname)
			}
		}
	}
	h := strings.TrimSpace(st.Hostname)
	if h == "" {
		if l := strings.TrimSpace(inbound.Listen); l != "" && l != "0.0.0.0" && l != "::" {
			h = l
		}
	}
	if h == "" || net.ParseIP(h) != nil {
		return "localhost"
	}
	return h
}

// TrustTunnelHostname is trustTunnelHostname for the delivery layer.
func TrustTunnelHostname(inbound *model.Inbound) string {
	return trustTunnelHostname(inbound)
}

// IsTrustTunnelInbound reports whether this inbound belongs to the
// trusttunnel daemon set: an ENABLED local trusttunnel inbound.
func IsTrustTunnelInbound(inbound *model.Inbound) bool {
	return inbound != nil && inbound.Enable && inbound.NodeID == nil && inbound.Protocol == model.TrustTunnel
}

// IsTrustTunnelShaped is IsTrustTunnelInbound without the checks.
func IsTrustTunnelShaped(inbound *model.Inbound) bool {
	return inbound != nil && inbound.Protocol == model.TrustTunnel
}

// trusttunnelMetricsPort is the 127.0.0.1 metrics port of one
// inbound's endpoint, derived from the inbound id.
func trusttunnelMetricsPort(inboundId int) int {
	return 31000 + inboundId
}

// tomlQuote renders s as a TOML basic string (escaped, never raw).
func tomlQuote(s string) string {
	var b strings.Builder
	b.WriteByte('"')
	for _, r := range s {
		switch r {
		case '"':
			b.WriteString(`\"`)
		case '\\':
			b.WriteString(`\\`)
		case '\n':
			b.WriteString(`\n`)
		case '\r':
			b.WriteString(`\r`)
		case '\t':
			b.WriteString(`\t`)
		default:
			if r < 0x20 {
				fmt.Fprintf(&b, `\u%04X`, r)
			} else {
				b.WriteRune(r)
			}
		}
	}
	b.WriteByte('"')
	return b.String()
}

// RenderTrustTunnelConfigs renders one inbound's three endpoint TOML
// files from the DB inbound + its ENABLED clients. Pure.
func RenderTrustTunnelConfigs(inbound *model.Inbound, clients []model.Client, enableByEmail map[string]bool) (map[string][]byte, []string, error) {
	return renderTrustTunnelConfigs(inbound, clients, enableByEmail, trusttunnelWorkDir(inbound.Id))
}

// renderTrustTunnelConfigs is RenderTrustTunnelConfigs with the
// directory the TOML files reference chosen by the caller. The local
// lifecycle passes the inbound's absolute workdir; a NODE render
// passes "" so the files reference their own basenames — the node's
// agent writes them into the daemon's workdir and starts the endpoint
// with that workdir as its cwd.
func renderTrustTunnelConfigs(inbound *model.Inbound, clients []model.Client, enableByEmail map[string]bool, dir string) (map[string][]byte, []string, error) {
	type ttUser struct{ name, password string }
	var users []ttUser
	var names []string
	for _, c := range clients {
		if !singboxClientEnabled(c, enableByEmail) {
			continue
		}
		if c.Password == "" {
			continue
		}
		users = append(users, ttUser{c.Email, c.Password})
		names = append(names, c.Email)
	}
	if len(users) == 0 {
		return nil, nil, nil
	}
	sort.Slice(users, func(i, j int) bool { return users[i].name < users[j].name })
	sort.Strings(names)

	listen := strings.TrimSpace(inbound.Listen)
	if listen == "" {
		listen = "0.0.0.0"
	}

	// vpn.toml — [listen_protocols] with ALL THREE subsections is
	// mandatory in v1.3.1: the endpoint's HTTP/1 codec unwraps
	// listen_protocols.http1 and panics per request without it (the
	// metrics server rides that same codec), and the endpoint refuses
	// to start without the section at all. The metrics address is
	// loopback-only: /clients exposes usernames and IPs.
	vpn := fmt.Sprintf(`listen_address = %s
ipv6_available = false
allow_private_network_connections = false
credentials_file = %s

[metrics]
address = %s
request_timeout_secs = 3
per_client_metrics = true

[listen_protocols.http1]
upload_buffer_size = 32768

[listen_protocols.http2]
initial_connection_window_size = 8388608
initial_stream_window_size = 131072
max_concurrent_streams = 1000
max_frame_size = 16384
header_table_size = 65536

[listen_protocols.quic]
recv_udp_payload_size = 1350
send_udp_payload_size = 1350
initial_max_data = 104857600
initial_max_stream_data_bidi_local = 1048576
initial_max_stream_data_bidi_remote = 1048576
initial_max_stream_data_uni = 1048576
initial_max_streams_bidi = 4096
initial_max_streams_uni = 4096
max_connection_window = 25165824
max_stream_window = 16777216
disable_active_migration = true
enable_early_data = true
message_queue_capacity = 4096
`, tomlQuote(fmt.Sprintf("%s:%d", listen, inbound.Port)),
		tomlQuote(filepath.Join(dir, "credentials.toml")),
		tomlQuote(fmt.Sprintf("127.0.0.1:%d", trusttunnelMetricsPort(inbound.Id))))

	hosts := fmt.Sprintf(`[[main_hosts]]
hostname = %s
cert_chain_path = %s
private_key_path = %s
`, tomlQuote(trustTunnelHostname(inbound)),
		tomlQuote(filepath.Join(dir, "cert.pem")),
		tomlQuote(filepath.Join(dir, "key.pem")))

	var cred strings.Builder
	for _, u := range users {
		fmt.Fprintf(&cred, "[[client]]\nusername = %s\npassword = %s\n\n", tomlQuote(u.name), tomlQuote(u.password))
	}

	files := map[string][]byte{
		"vpn.toml":         []byte(vpn),
		"hosts.toml":       []byte(hosts),
		"credentials.toml": []byte(cred.String()),
	}
	return files, names, nil
}

// generateTrustTunnelCert mints a self-signed cert+key for hostname.
// Ten-year validity: the cert is a pinned trust anchor here, not a
// web PKI identity.
func generateTrustTunnelCert(hostname string) (certPEM, keyPEM []byte, err error) {
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return nil, nil, err
	}
	serial, err := rand.Int(rand.Reader, new(big.Int).Lsh(big.NewInt(1), 128))
	if err != nil {
		return nil, nil, err
	}
	tmpl := &x509.Certificate{
		SerialNumber:          serial,
		Subject:               pkix.Name{CommonName: hostname},
		NotBefore:             time.Now().Add(-time.Hour),
		NotAfter:              time.Now().AddDate(10, 0, 0),
		KeyUsage:              x509.KeyUsageDigitalSignature | x509.KeyUsageKeyEncipherment | x509.KeyUsageCertSign,
		ExtKeyUsage:           []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
		BasicConstraintsValid: true,
		IsCA:                  true,
	}
	if ip := net.ParseIP(hostname); ip != nil {
		tmpl.IPAddresses = append(tmpl.IPAddresses, ip)
	} else {
		tmpl.DNSNames = append(tmpl.DNSNames, hostname)
	}
	if hostname != "localhost" {
		tmpl.DNSNames = append(tmpl.DNSNames, "localhost")
	}
	tmpl.IPAddresses = append(tmpl.IPAddresses, net.ParseIP("127.0.0.1"), net.ParseIP("::1"))
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	if err != nil {
		return nil, nil, err
	}
	certPEM = pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})
	keyDER, err := x509.MarshalECPrivateKey(key)
	if err != nil {
		return nil, nil, err
	}
	keyPEM = pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: keyDER})
	return certPEM, keyPEM, nil
}

// loadOrCreateTrustTunnelCert returns the inbound's persisted cert+key
// PEM for hostname, generating and persisting the pair on first use
// or when the hostname changed since the pair was minted.
func loadOrCreateTrustTunnelCert(dir, hostname string) (certPEM, keyPEM []byte, err error) {
	certPath := filepath.Join(dir, "cert.pem")
	keyPath := filepath.Join(dir, "key.pem")
	hostPath := filepath.Join(dir, "hostname.txt")
	if prev, rerr := os.ReadFile(hostPath); rerr == nil && strings.TrimSpace(string(prev)) == hostname {
		if c, rerr := os.ReadFile(certPath); rerr == nil {
			if k, rerr := os.ReadFile(keyPath); rerr == nil {
				if _, perr := x509.ParseCertificate(mustDecodePEM(c)); perr == nil {
					return c, k, nil
				}
			}
		}
	}
	certPEM, keyPEM, err = generateTrustTunnelCert(hostname)
	if err != nil {
		return nil, nil, err
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return nil, nil, err
	}
	if err := os.WriteFile(certPath, certPEM, 0o644); err != nil {
		return nil, nil, err
	}
	if err := os.WriteFile(keyPath, keyPEM, 0o600); err != nil {
		return nil, nil, err
	}
	if err := os.WriteFile(hostPath, []byte(hostname+"\n"), 0o644); err != nil {
		return nil, nil, err
	}
	return certPEM, keyPEM, nil
}

func mustDecodePEM(pemBytes []byte) []byte {
	block, _ := pem.Decode(pemBytes)
	if block == nil {
		return nil
	}
	return block.Bytes
}

// EnsureTrustTunnelCert returns the DER bytes of the inbound's
// endpoint certificate, materialising the persisted pair first when
// needed. The sub's link builder pins exactly these bytes.
func EnsureTrustTunnelCert(inbound *model.Inbound) ([]byte, error) {
	certPEM, _, err := loadOrCreateTrustTunnelCert(trusttunnelWorkDir(inbound.Id), trustTunnelHostname(inbound))
	if err != nil {
		return nil, err
	}
	der := mustDecodePEM(certPEM)
	if der == nil {
		return nil, fmt.Errorf("trusttunnel inbound %d: persisted cert is not PEM", inbound.Id)
	}
	return der, nil
}

// TrustTunnelBinaryPath resolves the endpoint binary: the bundled
// extraction first, then PATH.
func TrustTunnelBinaryPath() string {
	p := absBinPath("trusttunnel-endpoint-" + runtime.GOOS + "-" + runtime.GOARCH)
	if _, err := os.Stat(p); err == nil {
		return p
	}
	if lp, err := exec.LookPath("trusttunnel_endpoint"); err == nil {
		return lp
	}
	return p
}

func trusttunnelWorkDir(inboundId int) string {
	return absBinPath("trusttunnel", fmt.Sprintf("inbound-%d", inboundId))
}

// TrustTunnelService owns the per-inbound endpoint child processes.
type TrustTunnelService struct{}

type trusttunnelProc struct {
	cmd  *exec.Cmd
	hash [32]byte
}

var (
	trusttunnelMu    sync.Mutex
	trusttunnelProcs = map[int]*trusttunnelProc{}
)

// SyncTrustTunnel reconciles the running endpoint processes with the
// DB: one process per trusttunnel inbound, restarted whenever its
// rendered config (files + cert) changes. A failed render leaves the
// running process and its on-disk config untouched. Without the
// trusttunnel component, any running endpoints are stopped.
func (s *TrustTunnelService) SyncTrustTunnel() {
	if !componentInstalled(engineTrustTunnel) {
		trusttunnelMu.Lock()
		for id := range trusttunnelProcs {
			s.stopTrustTunnelLocked(id)
		}
		trusttunnelMu.Unlock()
		return
	}
	set, clientsBy, enableByEmail, err := loadDaemonInbounds(model.TrustTunnel)
	if err != nil {
		logger.Warning("trusttunnel daemon: load failed:", err)
		return
	}
	trusttunnelMu.Lock()
	defer trusttunnelMu.Unlock()
	alive := map[int]bool{}
	for _, ib := range set {
		alive[ib.Id] = true
		files, _, err := RenderTrustTunnelConfigs(ib, clientsBy[ib.Id], enableByEmail)
		if err != nil {
			logger.Warning("trusttunnel daemon: render failed (keeping previous config):", err)
			continue
		}
		if len(files) == 0 {
			s.stopTrustTunnelLocked(ib.Id)
			continue
		}
		dir := trusttunnelWorkDir(ib.Id)
		certPEM, _, err := loadOrCreateTrustTunnelCert(dir, trustTunnelHostname(ib))
		if err != nil {
			logger.Warning("trusttunnel daemon: cert failed (keeping previous config):", err)
			continue
		}
		if err := checkTrustTunnelConfigs(files); err != nil {
			logger.Warning("trusttunnel daemon: config check failed (keeping previous config):", err)
			continue
		}
		hash := trusttunnelConfigHash(files, certPEM)
		if p, ok := trusttunnelProcs[ib.Id]; ok && p.cmd.ProcessState == nil && p.hash == hash {
			continue
		}
		if err := os.MkdirAll(dir, 0o755); err != nil {
			logger.Warning("trusttunnel daemon: workdir failed:", err)
			continue
		}
		failed := false
		for name, data := range files {
			if err := os.WriteFile(filepath.Join(dir, name), data, 0o600); err != nil {
				logger.Warning("trusttunnel daemon: write config failed:", err)
				failed = true
				break
			}
		}
		if failed {
			continue
		}
		s.stopTrustTunnelLocked(ib.Id)
		s.startTrustTunnelLocked(ib.Id, hash)
	}
	for id := range trusttunnelProcs {
		if !alive[id] {
			s.stopTrustTunnelLocked(id)
		}
	}
}

// trusttunnelConfigHash folds the three rendered files and the cert
// PEM into the restart key.
func trusttunnelConfigHash(files map[string][]byte, certPEM []byte) [32]byte {
	h := sha256.New()
	for _, name := range []string{"vpn.toml", "hosts.toml", "credentials.toml"} {
		h.Write([]byte(name))
		h.Write(files[name])
	}
	h.Write(certPEM)
	var sum [32]byte
	copy(sum[:], h.Sum(nil))
	return sum
}

// checkTrustTunnelConfigs is the pre-flight the restart path runs so a
// bad render never replaces a working config.
func checkTrustTunnelConfigs(files map[string][]byte) error {
	vpn := string(files["vpn.toml"])
	if !strings.Contains(vpn, "[listen_protocols.http1]") ||
		!strings.Contains(vpn, "[listen_protocols.http2]") ||
		!strings.Contains(vpn, "[listen_protocols.quic]") {
		return fmt.Errorf("trusttunnel vpn.toml is missing a [listen_protocols] subsection")
	}
	if !strings.Contains(string(files["hosts.toml"]), "[[main_hosts]]") {
		return fmt.Errorf("trusttunnel hosts.toml has no [[main_hosts]] entry")
	}
	if !strings.Contains(string(files["credentials.toml"]), "[[client]]") {
		return fmt.Errorf("trusttunnel credentials.toml has no users")
	}
	return nil
}

func (s *TrustTunnelService) startTrustTunnelLocked(inboundId int, hash [32]byte) {
	bin := TrustTunnelBinaryPath()
	dir := trusttunnelWorkDir(inboundId)
	cmd := exec.Command(bin, filepath.Join(dir, "vpn.toml"), filepath.Join(dir, "hosts.toml"))
	cmd.Dir = dir
	cmd.Stdout = &daemonLogWriter{tag: "trusttunnel_endpoint"}
	cmd.Stderr = &daemonLogWriter{tag: "trusttunnel_endpoint"}
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	if err := cmd.Start(); err != nil {
		logger.Warning("trusttunnel daemon: start failed:", err)
		return
	}
	trusttunnelProcs[inboundId] = &trusttunnelProc{cmd: cmd, hash: hash}
	logger.Info("trusttunnel daemon: started for inbound", inboundId, ", pid", cmd.Process.Pid)
	go func() {
		_ = cmd.Wait()
		trusttunnelMu.Lock()
		if p, ok := trusttunnelProcs[inboundId]; ok && p.cmd == cmd {
			delete(trusttunnelProcs, inboundId)
		}
		trusttunnelMu.Unlock()
	}()
}

func (s *TrustTunnelService) stopTrustTunnelLocked(inboundId int) {
	p, ok := trusttunnelProcs[inboundId]
	if !ok {
		return
	}
	delete(trusttunnelProcs, inboundId)
	if p.cmd.Process != nil && p.cmd.ProcessState == nil {
		_ = syscall.Kill(-p.cmd.Process.Pid, syscall.SIGTERM)
	}
	logger.Info("trusttunnel daemon: stopped for inbound", inboundId)
}

// IsTrustTunnelRunning reports whether the inbound's endpoint child is alive.
func (s *TrustTunnelService) IsTrustTunnelRunning(inboundId int) bool {
	trusttunnelMu.Lock()
	defer trusttunnelMu.Unlock()
	p, ok := trusttunnelProcs[inboundId]
	return ok && p.cmd.Process != nil && p.cmd.ProcessState == nil
}

// StopTrustTunnel stops every endpoint child (panel shutdown).
func (s *TrustTunnelService) StopTrustTunnel() {
	trusttunnelMu.Lock()
	defer trusttunnelMu.Unlock()
	for id := range trusttunnelProcs {
		s.stopTrustTunnelLocked(id)
	}
}

// parseTrustTunnelClients decodes the endpoint's GET /clients JSON:
// an array of {"username","ip","sessions","inbound","outbound"}.
// DIRECTION: v1.3.1's labels are empirically SWAPPED (fork-proven with
// controlled transfers) — the endpoint's "inbound" is the client's
// download and its "outbound" is the client's upload, so the fold
// maps inbound→Down and outbound→Up.
func parseTrustTunnelClients(out []byte) (map[string]daemonUserCounters, error) {
	var doc []struct {
		Username string  `json:"username"`
		IP       *string `json:"ip"`
		Sessions int     `json:"sessions"`
		Inbound  int64   `json:"inbound"`
		Outbound int64   `json:"outbound"`
	}
	if err := json.Unmarshal(out, &doc); err != nil {
		return nil, err
	}
	res := make(map[string]daemonUserCounters, len(doc))
	for _, u := range doc {
		if u.Username == "" {
			continue // unauthenticated sessions surface with an empty name
		}
		c := res[u.Username]
		c.Up += u.Outbound
		c.Down += u.Inbound
		res[u.Username] = c
	}
	return res, nil
}

// trusttunnelMetricsRunner fetches one inbound's per-user counters; a
// variable so tests can substitute a recorded response.
var trusttunnelMetricsRunner = func(inboundId int) (map[string]daemonUserCounters, error) {
	url := fmt.Sprintf("http://127.0.0.1:%d/clients", trusttunnelMetricsPort(inboundId))
	client := &http.Client{Timeout: 5 * time.Second}
	resp, err := client.Get(url)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("trusttunnel /clients: %s", resp.Status)
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if err != nil {
		return nil, err
	}
	if !bytes.HasPrefix(bytes.TrimSpace(body), []byte("[")) {
		return nil, fmt.Errorf("trusttunnel /clients: unexpected body")
	}
	return parseTrustTunnelClients(body)
}

// CollectTrustTunnelTraffic syncs the daemons, then folds each
// running daemon's cumulative counters against the persisted
// baselines.
func (s *TrustTunnelService) CollectTrustTunnelTraffic() []*xray.ClientTraffic {
	s.SyncTrustTunnel()
	set, clientsBy, _, err := loadDaemonInbounds(model.TrustTunnel)
	if err != nil {
		logger.Warning("trusttunnel daemon: traffic load failed:", err)
		return nil
	}
	var out []*xray.ClientTraffic
	for _, ib := range set {
		if !s.IsTrustTunnelRunning(ib.Id) {
			continue
		}
		current, err := trusttunnelMetricsRunner(ib.Id)
		if err != nil {
			logger.Warning("trusttunnel daemon: metrics failed for inbound", ib.Id, ":", err)
			continue
		}
		known := map[string]bool{}
		for _, c := range clientsBy[ib.Id] {
			known[c.Email] = true
		}
		records, newState := foldDaemonDeltas(ib.Id, current, loadDaemonBaselines(engineTrustTunnel, ib.Id), known)
		persistDaemonBaselines(engineTrustTunnel, ib.Id, newState)
		out = append(out, records...)
	}
	return out
}
