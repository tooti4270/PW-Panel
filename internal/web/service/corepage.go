package service

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/tooti4270/pw-panel/v3/internal/database"
	"github.com/tooti4270/pw-panel/v3/internal/database/model"
	"github.com/tooti4270/pw-panel/v3/internal/logger"
	"github.com/tooti4270/pw-panel/v3/internal/util/common"
)

// The Core Settings page backend. The page shows only the cores that
// actually exist in this build:
//
//   - xray is real: state, version and control come from XrayService.
//   - mtproto rides inside Xray in v3 (it is an Xray protocol here, not
//     a telemt daemon), so it is a built-in core whose state follows
//     Xray's, and its restart/stop act on Xray.
//
// The fork's host-daemon cores (L2TP/IPsec, PPTP, OpenVPN, OpenConnect,
// SSTP, IKEv2, WireGuard-C, AmneziaWG, GRE) and the SSH/RADIUS cards
// were removed in the wave-1 sweep: they read not_installed forever,
// had no install path in this build, and their picker / provision /
// uninstall / config flows could only ever warn, refuse or return
// empty output. The real OpenVPN lives in inbounds/nodes and is not
// represented here. On-demand components (sing-box, mieru, TrustTunnel,
// xray-legacy) are served by components.go, not by this file.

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
	Cores  []FaithfulCoreStatus `json:"cores"`
	System FaithfulSystemStatus `json:"system"`
}

// --- catalog (only the cores that exist in this build) -----------------------

type faithfulCoreSpec struct {
	name    string
	title   string
	backend string
	desc    string
	builtin bool
}

var faithfulCatalog = []faithfulCoreSpec{
	// In v3 MTProto is served by the Xray core itself, so — unlike the
	// fork, where a telemt daemon made it installable — it is built in.
	{name: "mtproto", title: "MTProto Proxy", backend: "telemt",
		desc: "Telegram MTProto proxy", builtin: true},
	{name: "xray", title: "Xray", backend: "Xray-core",
		desc: "The Xray data plane every other core routes through", builtin: true},
}

func faithfulSpecFor(name string) *faithfulCoreSpec {
	for i := range faithfulCatalog {
		if faithfulCatalog[i].name == name {
			return &faithfulCatalog[i]
		}
	}
	return nil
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

// faithfulMTProtoInboundCount counts LOCAL MTProto inbounds — the only
// per-core load the page still shows. Node-assigned rows are not this
// host's cores' load.
func faithfulMTProtoInboundCount() int {
	db := database.GetDB()
	if db == nil {
		return 0
	}
	var inbounds []*model.Inbound
	if err := db.Model(&model.Inbound{}).Find(&inbounds).Error; err != nil {
		logger.Warning("core page: listing inbounds failed:", err)
		return 0
	}
	n := 0
	for _, ib := range inbounds {
		if ib.NodeID != nil {
			continue
		}
		if ib.Protocol == model.MTProto {
			n++
		}
	}
	return n
}

// --- status ------------------------------------------------------------------

// CorePageService serves the Core Settings page.
type CorePageService struct{}

// CorePageStatus is the fork's /panel/core/status payload, reduced to
// the cores that exist in this build.
func (s *CorePageService) CorePageStatus() FaithfulCorePageStatus {
	mtprotoCount := faithfulMTProtoInboundCount()

	var xs XrayService
	xray := FaithfulCoreStatus{Name: "xray"}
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

	// mtproto rides Xray in v3: its health is Xray's health, qualified
	// by whether an MTProto inbound exists at all (the fork's rule for
	// Xray-served protocols).
	mtproto := FaithfulCoreStatus{Name: "mtproto", Inbounds: mtprotoCount}
	switch {
	case !xs.IsXrayRunning() && xs.GetXrayErr() == nil:
		mtproto.State = "stopped"
	case xs.GetXrayErr() != nil:
		mtproto.State = "error"
		mtproto.Detail = xs.GetXrayErr().Error()
	case mtprotoCount > 0:
		mtproto.State = "running"
	default:
		mtproto.State = "idle"
	}

	return FaithfulCorePageStatus{
		Cores:  []FaithfulCoreStatus{xray, mtproto},
		System: s.CorePageSystemStatus(),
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
// fork's CoreLogs shape). Both remaining cores are Xray-served, so
// they read the Xray access log; any other name has no process here
// and so no output.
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
	}
	return ""
}
