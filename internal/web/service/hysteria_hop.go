package service

import (
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"sort"
	"strconv"
	"strings"

	"github.com/tooti4270/pw-panel/v3/internal/database"
	"github.com/tooti4270/pw-panel/v3/internal/database/model"
	"github.com/tooti4270/pw-panel/v3/internal/logger"
)

// Hysteria2 port hopping, server side (§5) — ported from the fork's
// web/service/hysteria_hop.go.
//
// The core has no server-side hop listener: finalmask quicParams
// .udpHop is a CLIENT-side expression (the inbound still listens only
// on its own port), so the hop range is delivered to clients by the
// subscription layer (§6 link work) and the SERVER side is this
// panel-managed nftables REDIRECT. The hop rules live in their OWN
// table (ip hyhop) in their own file (/etc/pw-panel/hyhop.nft) so no
// other firewall regeneration can clobber them. SyncHyHopRules
// rebuilds the whole table from the DB, so update/delete/disable all
// converge to "no row, no rule" with no per-inbound bookkeeping. It
// is called from AddInbound/UpdateInbound/DelInbound for LOCAL
// hysteria inbounds only (fork semantics: node inbounds are the node
// operator's firewall problem). The REDIRECT is runtime-agnostic —
// it forwards to the inbound's listen port, so a gecko (sidecar) Hy2
// inbound hops exactly like a core one.
//
// PWPANEL_HYHOP_FILE overrides the managed file path (rigs and tests
// scope the file; the loaded table name stays ip hyhop).

const hyHopTable = "hyhop"
const hyHopDefaultFile = "/etc/pw-panel/hyhop.nft"

func hyHopFile() string {
	if v := os.Getenv("PWPANEL_HYHOP_FILE"); v != "" {
		return v
	}
	return hyHopDefaultFile
}

// hyHopRun executes a host command; a variable so tests can stub it.
var hyHopRun = func(name string, args ...string) error {
	out, err := exec.Command(name, args...).CombinedOutput()
	if err != nil {
		return fmt.Errorf("%s %s: %v (%s)", name, strings.Join(args, " "), err, strings.TrimSpace(string(out)))
	}
	return nil
}

type hyHopInbound struct {
	ListenPort int
	Start      int
	End        int
}

// ParseHyHopPorts validates a "start:end" hop range from Settings JSON.
func ParseHyHopPorts(settings string) (int, int, bool) {
	var m map[string]any
	if err := json.Unmarshal([]byte(settings), &m); err != nil {
		return 0, 0, false
	}
	raw, _ := m["hopPorts"].(string)
	parts := strings.Split(strings.TrimSpace(raw), ":")
	if len(parts) != 2 {
		return 0, 0, false
	}
	start, err1 := strconv.Atoi(strings.TrimSpace(parts[0]))
	end, err2 := strconv.Atoi(strings.TrimSpace(parts[1]))
	if err1 != nil || err2 != nil || start < 1 || end > 65535 || start >= end {
		return 0, 0, false
	}
	return start, end, true
}

// buildHyHopNFT renders the full managed table for the given hop
// inbounds (sorted for determinism). Pure: tested without touching nft.
//
// Two chains carry the same REDIRECT rules on purpose: PREROUTING only
// sees packets arriving from the wire, so a client running on the panel
// host itself would bypass the hop range entirely — locally originated
// packets traverse OUTPUT, never PREROUTING. The OUTPUT chain gives
// those packets the identical redirect.
func buildHyHopNFT(hops []hyHopInbound) string {
	sort.Slice(hops, func(i, j int) bool { return hops[i].ListenPort < hops[j].ListenPort })
	var b strings.Builder
	b.WriteString("# panel-managed Hysteria2 port hopping (pw-panel) — do not edit\n")
	fmt.Fprintf(&b, "table ip %s {\n", hyHopTable)
	for _, chain := range []string{"prerouting", "output"} {
		fmt.Fprintf(&b, "  chain %s {\n", chain)
		fmt.Fprintf(&b, "    type nat hook %s priority dstnat; policy accept;\n", chain)
		for _, h := range hops {
			fmt.Fprintf(&b, "    udp dport %d-%d redirect to :%d\n", h.Start, h.End, h.ListenPort)
		}
		b.WriteString("  }\n")
	}
	b.WriteString("}\n")
	return b.String()
}

// SyncHyHopRules rebuilds the panel-managed hop REDIRECT table from
// the current DB state. Best-effort: failures are logged, never fatal
// to the inbound write that triggered the sync.
func SyncHyHopRules() {
	db := database.GetDB()
	if db == nil {
		return
	}
	var inbounds []*model.Inbound
	if err := db.Model(&model.Inbound{}).Where("enable = ?", true).Find(&inbounds).Error; err != nil {
		logger.Warning("hyhop: listing inbounds failed: ", err)
		return
	}
	var hops []hyHopInbound
	for _, inb := range inbounds {
		if inb.NodeID != nil || inb.Protocol != model.Hysteria {
			continue
		}
		if start, end, ok := ParseHyHopPorts(inb.Settings); ok {
			hops = append(hops, hyHopInbound{ListenPort: inb.Port, Start: start, End: end})
		}
	}
	file := hyHopFile()
	if len(hops) == 0 {
		// No hop inbounds left: drop the managed table entirely (this
		// is also the delete/disable path).
		_ = hyHopRun("nft", "delete", "table", "ip", hyHopTable)
		_ = os.Remove(file)
		return
	}
	if dir := dirOf(file); dir != "" {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			logger.Warning("hyhop: mkdir failed: ", err)
			return
		}
	}
	script := "delete table ip " + hyHopTable + "\n" + buildHyHopNFT(hops)
	if err := os.WriteFile(file, []byte(script), 0o644); err != nil {
		logger.Warning("hyhop: writing rules failed: ", err)
		return
	}
	if err := hyHopRun("nft", "-f", file); err != nil {
		// Retry without the delete line (first-ever apply: the delete
		// of an absent table fails the whole file load).
		_ = os.WriteFile(file, []byte(buildHyHopNFT(hops)), 0o644)
		if err2 := hyHopRun("nft", "-f", file); err2 != nil {
			logger.Warning("hyhop: applying rules failed: ", err2)
		}
	}
}

func dirOf(path string) string {
	i := strings.LastIndex(path, "/")
	if i < 0 {
		return ""
	}
	return path[:i]
}
