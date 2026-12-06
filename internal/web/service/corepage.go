package service

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/tooti4270/pw-panel/v3/internal/database"
	"github.com/tooti4270/pw-panel/v3/internal/database/model"
	"github.com/tooti4270/pw-panel/v3/internal/logger"
	"github.com/tooti4270/pw-panel/v3/internal/util/common"
)

// The faithful Core Settings page backend (the fork's /panel/core API
// carried onto v3, fork response shapes preserved). The fork's page is
// built around installable host-daemon cores (xl2tpd, pptpd, ocserv,
// accel-ppp, strongSwan, telemt, …). v3's data plane is the Xray core
// plus the on-demand components instead, so this layer reports the
// fork's core list with honest v3 states:
//
//   - xray is real: state, version and control come from XrayService.
//   - mtproto rides inside Xray in v3 (it is an Xray protocol here, not
//     a telemt daemon), so it is a built-in core whose state follows
//     Xray's, and its restart/stop act on Xray.
//   - ipsec and radius are DERIVED cores, exactly as in the fork: they
//     exist only when an installed core needs them. No v3 core claims
//     the shared IPsec layer or authenticates against RADIUS, so both
//     read not_installed.
//   - the remaining daemon cores (l2tp, pptp, openvpn, openconnect,
//     sstp, ikev2, wgc, awg, gre) and ssh were not ported to v3: they
//     read not_installed, appear in the picker, and a provision run
//     reports each of them as a warning step ("not included in this
//     build") instead of pretending to install anything.
//
// Provisioning in v3 terms is the host work the v3 data plane actually
// needs — the TPROXY kernel module and IP forwarding — run through the
// same step console the fork used. Nothing here installs kernel
// packages, so a run never sets rebootRequired.

// --- shapes (the fork's, field for field) -----------------------------------

type FaithfulCoreStatus struct {
	Name     string `json:"name"`
	State    string `json:"state"` // running | stopped | idle | not_installed | error
	Detail   string `json:"detail"`
	Version  string `json:"version"`
	Inbounds int    `json:"inbounds"`
}

type FaithfulModuleStatus struct {
	Name     string `json:"name"`
	Loaded   bool   `json:"loaded"`
	Optional bool   `json:"optional,omitempty"`
}

type FaithfulSystemStatus struct {
	IpForward bool                   `json:"ipForward"`
	Nftables  bool                   `json:"nftables"`
	Iproute   bool                   `json:"iproute"`
	Modules   []FaithfulModuleStatus `json:"modules"`
	ModulesOK bool                   `json:"modulesOk"`
}

type FaithfulCorePageStatus struct {
	Cores            []FaithfulCoreStatus `json:"cores"`
	System           FaithfulSystemStatus `json:"system"`
	Provisioned      bool                 `json:"provisioned"`
	MissingProtocols []string             `json:"missingProtocols"`
	RebootRequired   bool                 `json:"rebootRequired"`
	RebootModules    []string             `json:"rebootModules"`
	RebootPkg        string               `json:"rebootPkg"`
}

type FaithfulConflict struct {
	Kind   string `json:"kind"`
	What   string `json:"what"`
	Detail string `json:"detail"`
}

type FaithfulCoreOption struct {
	Name      string             `json:"name"`
	Title     string             `json:"title"`
	Backend   string             `json:"backend"`
	Desc      string             `json:"desc"`
	Installed bool               `json:"installed"`
	Inbounds  int                `json:"inbounds"`
	Shares    []string           `json:"shares,omitempty"`
	Conflicts []FaithfulConflict `json:"conflicts,omitempty"`
	Builtin   bool               `json:"builtin"`
}

// FaithfulStep is the fork's ProvisionStep: one console row.
type FaithfulStep struct {
	Name string `json:"name"`
	OK   bool   `json:"ok"`
	Warn bool   `json:"warn,omitempty"`
	Msg  string `json:"msg"`
	Log  string `json:"log,omitempty"`
}

type FaithfulRunState struct {
	Running        bool           `json:"running"`
	Done           bool           `json:"done"`
	Steps          []FaithfulStep `json:"steps"`
	Kept           []string       `json:"kept,omitempty"`
	Cores          []string       `json:"cores,omitempty"`
	RebootRequired bool           `json:"rebootRequired"`
	RebootModules  []string       `json:"rebootModules"`
	RebootPkg      string         `json:"rebootPkg"`
	Provisioned    bool           `json:"provisioned"`
}

type FaithfulConfigTarget struct {
	Inbound  int    `json:"inbound"`
	Remark   string `json:"remark,omitempty"`
	Label    string `json:"label"`
	Path     string `json:"path"`
	File     string `json:"file"`
	Format   string `json:"format"`
	Current  string `json:"current"`
	Override string `json:"override,omitempty"`
}

// --- catalog (the fork's rows, in the fork's order) --------------------------

type faithfulCoreSpec struct {
	name    string
	title   string
	backend string
	desc    string
	feats   []string
	builtin bool
	// usesRadius marks a core that authenticates against the in-panel
	// RADIUS server (drives the derived radius core, as in the fork).
	usesRadius bool
	// daemon is the host binary whose presence on PATH (a distro
	// install the panel did not make) is a picker conflict.
	daemon string
	// configPaths are files a distro install of this core would own;
	// their presence is likewise a picker conflict.
	configPaths []string
}

var faithfulCatalog = []faithfulCoreSpec{
	{name: "l2tp", title: "L2TP", backend: "xl2tpd",
		desc: "L2TP/IPsec dial-in, native on Windows, macOS, iOS and Android", usesRadius: true,
		feats: []string{"pppd", "strongswan", "kernelmods"}, daemon: "xl2tpd",
		configPaths: []string{"/etc/xl2tpd/xl2tpd.conf", "/etc/ppp/options.xl2tpd"}},
	{name: "pptp", title: "PPTP", backend: "pptpd",
		desc: "Legacy PPTP dial-in for old clients", usesRadius: true,
		feats: []string{"pppd", "pptpctrl", "kernelmods"}, daemon: "pptpd",
		configPaths: []string{"/etc/pptpd.conf", "/etc/ppp/pptpd-options"}},
	{name: "openvpn", title: "OpenVPN", backend: "OpenVPN",
		desc: "OpenVPN over TCP and UDP with downloadable .ovpn profiles", usesRadius: true,
		daemon: "openvpn"},
	{name: "openconnect", title: "OpenConnect (cisco)", backend: "ocserv",
		desc: "AnyConnect-compatible TLS VPN", usesRadius: true,
		daemon: "ocserv", configPaths: []string{"/etc/ocserv/ocserv.conf"}},
	{name: "sstp", title: "SSTP", backend: "accel-ppp",
		desc: "Microsoft SSTP over HTTPS, native on Windows", usesRadius: true,
		feats: []string{"accel"}, daemon: "accel-pppd"},
	{name: "ikev2", title: "IKEv2", backend: "strongSwan (charon)",
		desc: "IKEv2/IPsec, native on Windows, macOS, iOS and Android", usesRadius: true,
		feats: []string{"strongswan"}, daemon: "charon",
		configPaths: []string{"/etc/swanctl/swanctl.conf"}},
	{name: "wgc", title: "WireGuard (C)", backend: "WireGuard (kernel)",
		desc: "Kernel WireGuard"},
	{name: "awg", title: "AmneziaWG", backend: "AmneziaWG (kernel)",
		desc: "WireGuard with obfuscated handshakes, built on this host via DKMS",
		feats: []string{"amneziawg"}},
	{name: "gre", title: "GRE", backend: "GRE (kernel)",
		desc: "Site-to-site router tunnels, optionally wrapped in IPsec"},
	// In v3 MTProto is served by the Xray core itself, so — unlike the
	// fork, where a telemt daemon made it installable — it is built in.
	{name: "mtproto", title: "MTProto Proxy", backend: "telemt",
		desc: "Telegram MTProto proxy", builtin: true},
	{name: "ssh", title: "SSH", backend: "Built-in (pw-panel)",
		desc: "SSH tunnel gateway, served by the panel itself", builtin: true},
	{name: "xray", title: "Xray", backend: "Xray-core",
		desc: "The Xray data plane every other core routes through", builtin: true},
	{name: "radius", title: "RADIUS", backend: "Built-in (pw-panel)",
		desc: "Authentication for the dial-in protocols, served by the panel itself", builtin: true},
}

func faithfulSpecFor(name string) *faithfulCoreSpec {
	for i := range faithfulCatalog {
		if faithfulCatalog[i].name == name {
			return &faithfulCatalog[i]
		}
	}
	return nil
}

// faithfulSharers mirrors the fork's sharersOf over the same feature
// graph: the installable cores that claim a host requirement with the
// named core.
func faithfulSharers(name string) []string {
	c := faithfulSpecFor(name)
	if c == nil || len(c.feats) == 0 {
		return nil
	}
	var out []string
	for i := range faithfulCatalog {
		other := &faithfulCatalog[i]
		if other.builtin || other.name == name {
			continue
		}
		shared := false
		for _, fa := range c.feats {
			for _, fb := range other.feats {
				if fa == fb {
					shared = true
				}
			}
		}
		if shared {
			out = append(out, other.name)
		}
	}
	sort.Strings(out)
	return out
}

// faithfulInstalled is the v3 installed set: built-in cores, and
// nothing else — the daemon cores have no v3 install state.
func faithfulInstalled(name string) bool {
	spec := faithfulSpecFor(name)
	return spec != nil && spec.builtin
}

// --- host probes (ported from the fork's core.go helpers) --------------------

func faithfulCommandExists(name string) bool {
	_, err := exec.LookPath(name)
	return err == nil
}

func faithfulProcFileIsOne(path string) bool {
	data, err := os.ReadFile(path)
	if err != nil {
		return false
	}
	return strings.TrimSpace(string(data)) == "1"
}

func faithfulModuleBuiltin(name string) bool {
	rel, err := os.ReadFile("/proc/sys/kernel/osrelease")
	if err != nil {
		return false
	}
	f, err := os.Open(filepath.Join("/lib/modules", strings.TrimSpace(string(rel)), "modules.builtin"))
	if err != nil {
		return false
	}
	defer f.Close()
	buf := make([]byte, 1<<22)
	n, _ := f.Read(buf)
	for _, line := range strings.Split(string(buf[:n]), "\n") {
		base := filepath.Base(line)
		if strings.TrimSuffix(base, ".ko") == name {
			return true
		}
	}
	return false
}

func faithfulModuleLoaded(name string) bool {
	if _, err := os.Stat("/sys/module/" + name); err == nil {
		return true
	}
	return faithfulModuleBuiltin(name)
}

func faithfulModuleAvailable(name string) bool {
	if faithfulModuleLoaded(name) {
		return true
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	return exec.CommandContext(ctx, "modprobe", "-nq", name).Run() == nil
}

// --- inbound counts ----------------------------------------------------------

// faithfulInboundCounts counts LOCAL inbounds per fork core. v3
// protocols map to cores the way the fork's protocolCoreName did;
// mieru/trusttunnel inbounds belong to components, not cores, and are
// counted there. Node-assigned rows are not this host's cores' load.
func faithfulInboundCounts() map[string]int {
	counts := map[string]int{}
	db := database.GetDB()
	if db == nil {
		return counts
	}
	var inbounds []*model.Inbound
	if err := db.Model(&model.Inbound{}).Find(&inbounds).Error; err != nil {
		logger.Warning("core page: listing inbounds failed:", err)
		return counts
	}
	for _, ib := range inbounds {
		if ib.NodeID != nil {
			continue
		}
		switch ib.Protocol {
		case model.WireGuard:
			counts["wgc"]++
		case model.AmneziaWG:
			counts["awg"]++
		case model.MTProto:
			counts["mtproto"]++
		}
	}
	return counts
}

// --- status ------------------------------------------------------------------

// CorePageService serves the faithful Core Settings page.
type CorePageService struct{}

// CorePageStatus is the fork's /panel/core/status payload.
func (s *CorePageService) CorePageStatus() FaithfulCorePageStatus {
	counts := faithfulInboundCounts()

	var xs XrayService
	xray := FaithfulCoreStatus{Name: "xray", Inbounds: counts["xray"]}
	switch {
	case xs.IsXrayRunning():
		xray.State = "running"
		xray.Version = xs.GetXrayVersion()
	case xs.GetXrayErr() != nil:
		xray.State = "error"
		xray.Detail = xs.GetXrayErr().Error()
	default:
		xray.State = "stopped"
	}

	notInstalled := func(name string) FaithfulCoreStatus {
		return FaithfulCoreStatus{
			Name: name, State: "not_installed",
			Detail: "not installed on this host", Inbounds: counts[name],
		}
	}

	// mtproto rides Xray in v3: its health is Xray's health, qualified
	// by whether an MTProto inbound exists at all (the fork's rule for
	// Xray-served protocols).
	mtproto := FaithfulCoreStatus{Name: "mtproto", Inbounds: counts["mtproto"]}
	switch {
	case !xs.IsXrayRunning() && xs.GetXrayErr() == nil:
		mtproto.State = "stopped"
	case xs.GetXrayErr() != nil:
		mtproto.State = "error"
		mtproto.Detail = xs.GetXrayErr().Error()
	case counts["mtproto"] > 0:
		mtproto.State = "running"
	default:
		mtproto.State = "idle"
	}

	cores := []FaithfulCoreStatus{
		xray,
		notInstalled("l2tp"),
		notInstalled("ipsec"), // derived: needs an installed strongSwan claimant
		notInstalled("pptp"),
		notInstalled("openvpn"),
		notInstalled("openconnect"),
		notInstalled("sstp"),
		notInstalled("ikev2"),
		notInstalled("wgc"),
		notInstalled("awg"),
		notInstalled("gre"),
		mtproto,
		notInstalled("ssh"),    // no SSH gateway exists in this build
		notInstalled("radius"), // derived: no installed core uses RADIUS
	}

	// Missing = installable (non-builtin) catalog cores not installed,
	// the fork's MissingProtocols over the v3 installed set.
	var missing []string
	for _, c := range faithfulCatalog {
		if !c.builtin && !faithfulInstalled(c.name) {
			missing = append(missing, c.name)
		}
	}

	return FaithfulCorePageStatus{
		Cores:            cores,
		System:           s.CorePageSystemStatus(),
		Provisioned:      true, // v3 panels have no first-run host setup
		MissingProtocols: missing,
		RebootRequired:   false, // no v3 run installs kernel packages
		RebootModules:    []string{},
		RebootPkg:        "",
	}
}

// CorePageSystemStatus is the fork's GetSystemStatus: host/kernel
// prerequisites, with the module list scoped to what the v3 data plane
// needs (the global TPROXY module; WireGuard shown as optional only
// when the kernel ships it).
func (s *CorePageService) CorePageSystemStatus() FaithfulSystemStatus {
	st := FaithfulSystemStatus{
		IpForward: faithfulProcFileIsOne("/proc/sys/net/ipv4/ip_forward"),
		Nftables:  faithfulCommandExists("nft"),
		Iproute:   faithfulCommandExists("ip"),
		ModulesOK: true,
	}
	for _, m := range []string{"nf_tproxy_ipv4"} {
		loaded := faithfulModuleLoaded(m)
		if !loaded {
			st.ModulesOK = false
		}
		st.Modules = append(st.Modules, FaithfulModuleStatus{Name: m, Loaded: loaded})
	}
	for _, m := range []string{"wireguard"} {
		if faithfulModuleAvailable(m) {
			st.Modules = append(st.Modules, FaithfulModuleStatus{
				Name: m, Loaded: faithfulModuleLoaded(m), Optional: true,
			})
		}
	}
	return st
}

// CorePageCatalog is the fork's /panel/core/catalog payload.
func (s *CorePageService) CorePageCatalog() []FaithfulCoreOption {
	counts := faithfulInboundCounts()
	out := make([]FaithfulCoreOption, 0, len(faithfulCatalog))
	for _, c := range faithfulCatalog {
		opt := FaithfulCoreOption{
			Name:      c.name,
			Title:     c.title,
			Backend:   c.backend,
			Desc:      c.desc,
			Installed: faithfulInstalled(c.name),
			Inbounds:  counts[c.name],
			Shares:    faithfulSharers(c.name),
			Builtin:   c.builtin,
		}
		// Pre-flight conflicts, fork semantics: what is ALREADY on
		// this host that installing the core would meet. Probed only
		// for cores that are not installed (once installed, the
		// artifacts are the panel's own record).
		if !opt.Installed && !c.builtin {
			opt.Conflicts = faithfulConflicts(&c)
		}
		out = append(out, opt)
	}
	return out
}

// faithfulConflicts probes for a distro install of the core's daemon:
// a binary on PATH the panel did not put there, or the daemon's own
// config files already on disk.
func faithfulConflicts(c *faithfulCoreSpec) []FaithfulConflict {
	var out []FaithfulConflict
	if c.daemon != "" {
		if path, err := exec.LookPath(c.daemon); err == nil {
			out = append(out, FaithfulConflict{
				Kind:   "daemon",
				What:   path,
				Detail: "a " + c.title + " daemon is already installed on this host",
			})
		}
		if unit := c.daemon + ".service"; faithfulCommandExists("systemctl") {
			ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
			res, _ := exec.CommandContext(ctx, "systemctl", "list-unit-files", unit).Output()
			cancel()
			if strings.Contains(string(res), unit) {
				out = append(out, FaithfulConflict{
					Kind:   "unit",
					What:   unit,
					Detail: "a systemd unit for the distro " + c.title + " daemon exists",
				})
			}
		}
	}
	for _, p := range c.configPaths {
		if _, err := os.Stat(p); err == nil {
			out = append(out, FaithfulConflict{
				Kind:   "config",
				What:   p,
				Detail: "an existing " + c.title + " configuration file is on this host",
			})
		}
	}
	return out
}

// --- runs (provision / uninstall) ---------------------------------------------

type faithfulRunStore struct {
	mu    sync.Mutex
	state FaithfulRunState
}

func (r *faithfulRunStore) begin(cores []string) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.state.Running {
		return false
	}
	r.state = FaithfulRunState{
		Running: true, Steps: []FaithfulStep{}, Cores: cores,
		RebootModules: []string{},
	}
	return true
}

func (r *faithfulRunStore) emit(st FaithfulStep) {
	r.mu.Lock()
	r.state.Steps = append(r.state.Steps, st)
	r.mu.Unlock()
}

func (r *faithfulRunStore) keep(items []string) {
	r.mu.Lock()
	r.state.Kept = items
	r.mu.Unlock()
}

func (r *faithfulRunStore) finish() {
	r.mu.Lock()
	r.state.Running = false
	r.state.Done = true
	r.state.Provisioned = true
	r.mu.Unlock()
}

func (r *faithfulRunStore) snapshot() FaithfulRunState {
	r.mu.Lock()
	defer r.mu.Unlock()
	st := r.state
	st.Steps = append([]FaithfulStep{}, r.state.Steps...)
	st.Kept = append([]string{}, r.state.Kept...)
	st.Cores = append([]string{}, r.state.Cores...)
	st.RebootModules = []string{}
	st.Provisioned = true
	return st
}

var faithfulProvisionRun faithfulRunStore
var faithfulUninstallRun faithfulRunStore

// validFaithfulCores filters a selection to real, installable catalog
// names (the fork's validCoreNames).
func validFaithfulCores(names []string) []string {
	var out []string
	seen := map[string]bool{}
	for _, n := range names {
		if seen[n] {
			continue
		}
		seen[n] = true
		if spec := faithfulSpecFor(n); spec != nil && !spec.builtin {
			out = append(out, n)
		}
	}
	return out
}

// StartCorePageProvision starts a provision run: the host work v3
// needs (kernel module + IP forwarding), with one warning step per
// selected daemon core — those cores are not part of this build, and
// the console says so instead of faking an install.
func (s *CorePageService) StartCorePageProvision(names []string) bool {
	if !faithfulProvisionRun.begin(validFaithfulCores(names)) {
		return false
	}
	go runCorePageProvision(validFaithfulCores(names))
	return true
}

func runCorePageProvision(cores []string) {
	defer faithfulProvisionRun.finish()
	emit := faithfulProvisionRun.emit

	// Kernel modules the v3 data plane needs (the fork's step names).
	for _, m := range []string{"nf_tproxy_ipv4"} {
		if faithfulModuleLoaded(m) {
			emit(FaithfulStep{Name: "module " + m, OK: true, Msg: "already loaded"})
			continue
		}
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		out, err := exec.CommandContext(ctx, "modprobe", m).CombinedOutput()
		cancel()
		if err == nil {
			emit(FaithfulStep{Name: "modprobe " + m, OK: true, Msg: "loaded"})
		} else {
			emit(FaithfulStep{Name: "modprobe " + m, OK: true, Warn: true,
				Msg: "could not be loaded on this host", Log: strings.TrimSpace(string(out))})
		}
	}

	// IP forwarding: the fork's sysctl step, attempted for real.
	if faithfulProcFileIsOne("/proc/sys/net/ipv4/ip_forward") {
		emit(FaithfulStep{Name: "sysctl net.ipv4.ip_forward=1", OK: true, Msg: "already enabled"})
	} else if err := os.WriteFile("/proc/sys/net/ipv4/ip_forward", []byte("1\n"), 0o644); err != nil {
		emit(FaithfulStep{Name: "sysctl net.ipv4.ip_forward=1", OK: false, Msg: err.Error()})
	} else {
		emit(FaithfulStep{Name: "sysctl net.ipv4.ip_forward=1", OK: true, Msg: "ok"})
	}

	// The selected cores: daemon cores are not part of this build.
	for _, name := range cores {
		spec := faithfulSpecFor(name)
		emit(FaithfulStep{
			Name: spec.title, OK: true, Warn: true,
			Msg: "not included in this PW-Panel build — skipped",
		})
	}
}

// CorePageProvisionState is the run snapshot for the console poll.
func (s *CorePageService) CorePageProvisionState() FaithfulRunState {
	return faithfulProvisionRun.snapshot()
}

// StartCorePageUninstall mirrors the fork's synchronous refusals: a
// core that is not installed, or one whose inbounds have no recorded
// disposition, refuses before any console opens.
func (s *CorePageService) StartCorePageUninstall(names []string, inbounds string) (bool, error) {
	cores := validFaithfulCores(names)
	if len(cores) == 0 {
		return false, common.NewError("no cores selected")
	}
	counts := faithfulInboundCounts()
	for _, name := range cores {
		if !faithfulInstalled(name) {
			return false, common.NewErrorf("the %s core is not installed on this host", faithfulSpecFor(name).title)
		}
		if counts[name] > 0 && inbounds != "delete" && inbounds != "keep" {
			return false, common.NewErrorf(
				"the %s core still has %d inbound(s): choose whether to delete or keep them first",
				faithfulSpecFor(name).title, counts[name])
		}
	}
	if !faithfulUninstallRun.begin(cores) {
		return false, nil
	}
	// Nothing uninstallable exists in this build (every selectable
	// core was refused above as not installed), so a started run has
	// no steps to emit; finish immediately with the shared-requirement
	// bookkeeping the fork reports.
	go func() {
		defer faithfulUninstallRun.finish()
		var kept []string
		for _, name := range cores {
			for _, other := range faithfulSharers(name) {
				if faithfulInstalled(other) {
					kept = append(kept, fmt.Sprintf("%s (needed by %s)", name, other))
				}
			}
		}
		faithfulUninstallRun.keep(kept)
	}()
	return true, nil
}

// CorePageUninstallState is the uninstall run snapshot.
func (s *CorePageService) CorePageUninstallState() FaithfulRunState {
	return faithfulUninstallRun.snapshot()
}

// --- control -------------------------------------------------------------------

// RestartCorePageCore restarts a core's serving process. Only xray
// and mtproto (which rides Xray) have one in v3.
func (s *CorePageService) RestartCorePageCore(name string) error {
	switch name {
	case "xray", "mtproto":
		var ss ServerService
		return ss.RestartXrayService()
	}
	return common.NewErrorf("the %s core has no process to restart in this build", name)
}

// StopCorePageCore stops a core's serving process.
func (s *CorePageService) StopCorePageCore(name string) error {
	switch name {
	case "xray", "mtproto":
		var ss ServerService
		return ss.StopXrayService()
	}
	return common.NewErrorf("the %s core has no process to stop in this build", name)
}

// RestartAllCorePageCores restarts every serving process v3 has: the
// Xray core and, when installed, the sing-box sidecar.
func (s *CorePageService) RestartAllCorePageCores() error {
	var ss ServerService
	if err := ss.RestartXrayService(); err != nil {
		return err
	}
	if componentInstalled("singbox") {
		var sb SingboxService
		sb.SyncSingbox()
	}
	return nil
}

// CorePageLogs returns a core's recent output as plain text (the
// fork's CoreLogs shape). Xray-served cores read the Xray access log;
// the panel-built-in cores read the panel log; daemon cores have no
// process here and so no output.
func (s *CorePageService) CorePageLogs(name string) string {
	var ss ServerService
	switch name {
	case "xray", "mtproto":
		freedoms, blackholes := ss.GetDefaultLogOutboundTags()
		entries := ss.GetXrayLogs("300", "", "true", "true", "true", freedoms, blackholes)
		lines := make([]string, 0, len(entries))
		for _, e := range entries {
			line := e.DateTime.Format("2006-01-02 15:04:05")
			line += " FROM=" + e.FromAddress + " TO=" + e.ToAddress +
				" INBOUND=" + e.Inbound + " OUTBOUND=" + e.Outbound
			if e.Email != "" {
				line += " Email=" + e.Email
			}
			lines = append(lines, line)
		}
		return strings.Join(lines, "\n")
	case "ssh", "radius":
		return strings.Join(ss.GetLogs("300", "info", "false"), "\n")
	}
	return ""
}

// CorePageConfigTargets lists a core's editable config files. In v3
// every non-Xray config is generated by the panel per inbound and no
// file is exposed for editing (Xray's own editor is the Xray page, as
// in the fork), so the list is always empty and the editor modal
// shows its empty state.
func (s *CorePageService) CorePageConfigTargets(core string) []FaithfulConfigTarget {
	return []FaithfulConfigTarget{}
}
