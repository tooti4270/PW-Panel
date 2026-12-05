package service

import (
	"fmt"
	"os"
	"path/filepath"

	"github.com/tooti4270/pw-panel/v3/internal/componentsbundle"
	"github.com/tooti4270/pw-panel/v3/internal/config"
	"github.com/tooti4270/pw-panel/v3/internal/database/model"
	"github.com/tooti4270/pw-panel/v3/internal/logger"
	"github.com/tooti4270/pw-panel/v3/internal/util/common"
	"github.com/tooti4270/pw-panel/v3/internal/xray"
)

// Per-target core capabilities + the two-core switch (§4), ported from
// the fork's corecap.go / corebundle choice model.
//
// The panel ships two cores: the current one (26.11.9) and the previous
// stable one (26.4.17, the xray-legacy on-demand component). The
// operator switches between them from Core Settings; the choice is
// recorded in bin/xray-core-choice and honoured on every start, so a
// switch survives restarts and panel updates. Nodes are never
// affected — a node runs the core its own agent was installed with.
//
// Capability is PER TARGET: the local target answers from the local
// core choice, each node from its own core. The one capability rule
// that bites today is MASQUE: it arrived upstream in v26.9.30, so the
// legacy core has no masque transport, and one masque inbound in its
// config makes it refuse the WHOLE config. While the legacy core is
// active, the LOCAL render leaves masque inbounds out (they stay in
// the database and resume on the current core) — see GetXrayConfig.

// LocalCoreChoice returns the recorded local core choice
// (componentsbundle.NewCoreVersion unless legacy is recorded).
func LocalCoreChoice() string {
	return componentsbundle.ReadCoreChoice(config.GetBinFolderPath())
}

// LocalMasqueSupported reports whether the panel server's ACTIVE core
// carries the masque transport, from the recorded core choice. It is
// also what the panel UI consults for the "MASQUE is paused" notice.
func LocalMasqueSupported() bool {
	return LocalCoreChoice() != componentsbundle.LegacyCoreVersion
}

// CoreSupportsMasque answers the masque capability for an arbitrary
// core version string: MASQUE exists from 26.9.30 up.
func CoreSupportsMasque(version string) bool {
	return compareCoreVersion(version, "26.9.30") >= 0 && version != ""
}

// compareCoreVersion compares dotted numeric versions (-1/0/1);
// unparseable parts count as 0.
func compareCoreVersion(a, b string) int {
	parse := func(s string) [3]int {
		var out [3]int
		n := 0
		cur := 0
		flush := func() {
			if n < 3 {
				out[n] = cur
			}
			n++
			cur = 0
		}
		for _, r := range s {
			if r == '.' {
				flush()
			} else if r >= '0' && r <= '9' {
				cur = cur*10 + int(r-'0')
			}
		}
		flush()
		return out
	}
	pa, pb := parse(a), parse(b)
	for i := 0; i < 3; i++ {
		if pa[i] != pb[i] {
			if pa[i] < pb[i] {
				return -1
			}
			return 1
		}
	}
	return 0
}

// nodeMasqueSupported reports whether a node's core carries the masque
// transport (fork parity): the panel cannot interrogate an agent
// node's core binary directly, so the capability is versioned on the
// agent release — agent 1.2.0 is the release line whose installer puts
// the current (26.11.9) core beside it. Panel-flavour nodes answer
// from their reported Xray version when they have one.
func nodeMasqueSupported(node *model.Node) bool {
	if node == nil {
		return false
	}
	if node.XrayVersion != "" {
		return CoreSupportsMasque(node.XrayVersion)
	}
	return agentVersionAtLeast(node.PanelVersion, "1.2.0")
}

// agentVersionAtLeast compares an agent version ("1.2.0", optionally
// prefixed — the §3 probe stores "agent-1.2.0" in PanelVersion).
func agentVersionAtLeast(v, min string) bool {
	for len(v) > 0 && (v[0] < '0' || v[0] > '9') {
		v = v[1:]
	}
	if v == "" {
		return false
	}
	return compareCoreVersion(v, min) >= 0
}

// --- the switch ---------------------------------------------------------------

// CoreStatus is the Core Settings core block: the two cores, the
// active choice and the running core's reported version.
type CoreStatus struct {
	Choice         string `json:"choice"`
	CurrentVersion string `json:"currentVersion"` // the 26.11.9 core
	LegacyVersion  string `json:"legacyVersion"`  // the 26.4.17 core
	LegacyInstalled bool  `json:"legacyInstalled"`
	RunningVersion string `json:"runningVersion"`
	MasquePaused   bool   `json:"masquePaused"`
}

// CoreStatus returns the current core state for Core Settings.
func (s *ComponentService) CoreStatus() CoreStatus {
	var xs XrayService
	return CoreStatus{
		Choice:          LocalCoreChoice(),
		CurrentVersion:  componentsbundle.NewCoreVersion,
		LegacyVersion:   componentsbundle.LegacyCoreVersion,
		LegacyInstalled: componentInstalled("xray-legacy"),
		RunningVersion:  xs.GetXrayVersion(),
		MasquePaused:    !LocalMasqueSupported(),
	}
}

// SwitchCore swaps the LOCAL active core binary between the shipped
// current core and the legacy component, records the choice and
// restarts Xray on the new binary. The previously active binary is
// kept under its versioned name, so switching back is the same
// operation in reverse. Node cores are never touched.
func (s *ComponentService) SwitchCore(to string) error {
	binDir := config.GetBinFolderPath()
	active := xray.GetBinaryPath()
	switch to {
	case componentsbundle.LegacyCoreVersion:
		if !componentInstalled("xray-legacy") {
			return common.NewErrorf(
				"the xray-legacy component is not installed — install it from Core Settings before switching to the %s core. | کامپوننت xray-legacy نصب نیست — قبل از سوییچ به هسته %s، آن را از بخش Core Settings نصب کنید.",
				componentsbundle.LegacyCoreVersion, componentsbundle.LegacyCoreVersion)
		}
		legacyPath := filepath.Join(binDir, componentsbundle.VersionedXrayBinaryName(componentsbundle.LegacyCoreVersion))
		if err := preserveVersionedLocked(binDir, componentsbundle.NewCoreVersion, active); err != nil {
			return err
		}
		if err := copyFileAtomic(legacyPath, active); err != nil {
			return fmt.Errorf("installing the legacy core as the active binary: %w", err)
		}
	case componentsbundle.NewCoreVersion:
		currentPath := filepath.Join(binDir, componentsbundle.VersionedXrayBinaryName(componentsbundle.NewCoreVersion))
		if _, err := os.Stat(currentPath); err != nil {
			return common.NewError("the current core binary is not preserved beside the active one; cannot switch back without a panel reinstall")
		}
		if err := copyFileAtomic(currentPath, active); err != nil {
			return fmt.Errorf("restoring the current core as the active binary: %w", err)
		}
	default:
		return common.NewErrorf("unknown core %q: this panel ships exactly two cores (%s and %s)", to, componentsbundle.NewCoreVersion, componentsbundle.LegacyCoreVersion)
	}
	if err := componentsbundle.WriteCoreChoice(binDir, to); err != nil {
		return err
	}
	logger.Infof("core switch: local core is now %s (recorded in %s)", to, filepath.Join(binDir, "xray-core-choice"))
	var xs XrayService
	if err := xs.RestartXrayFrom(true, XrayOriginBinaryUpdate); err != nil {
		return fmt.Errorf("core switched to %s but the Xray restart failed: %w", to, err)
	}
	return nil
}

// preserveVersionedLocked copies the currently active binary to its
// versioned name if that file is not already there (the first switch
// away from a core preserves it).
func preserveVersionedLocked(binDir, version, active string) error {
	dest := filepath.Join(binDir, componentsbundle.VersionedXrayBinaryName(version))
	if _, err := os.Stat(dest); err == nil {
		return nil
	}
	return copyFileAtomic(active, dest)
}

func copyFileAtomic(src, dest string) error {
	data, err := os.ReadFile(src)
	if err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(dest), ".core-swap-*")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		_ = os.Remove(tmpName)
		return err
	}
	if err := tmp.Chmod(0o755); err != nil {
		_ = tmp.Close()
		_ = os.Remove(tmpName)
		return err
	}
	if err := tmp.Close(); err != nil {
		_ = os.Remove(tmpName)
		return err
	}
	if err := os.Rename(tmpName, dest); err != nil {
		_ = os.Remove(tmpName)
		return err
	}
	return nil
}

// ApplyRecordedCoreChoice honours bin/xray-core-choice at panel start:
// when the legacy core is recorded AND installed, the active binary is
// made the legacy one (and the current core preserved versioned). It
// is idempotent — when the active binary already IS the recorded
// choice nothing is copied. Called from main before Xray first starts.
func ApplyRecordedCoreChoice() {
	binDir := config.GetBinFolderPath()
	choice := componentsbundle.ReadCoreChoice(binDir)
	active := xray.GetBinaryPath()
	if choice == componentsbundle.LegacyCoreVersion {
		if !componentFilesPresentIn(componentSpecFor("xray-legacy"), binDir) {
			logger.Warning("core choice records the legacy core but the xray-legacy component is not installed; staying on the active binary")
			return
		}
		legacyPath := filepath.Join(binDir, componentsbundle.VersionedXrayBinaryName(componentsbundle.LegacyCoreVersion))
		if sameFileBytes(active, legacyPath) {
			return
		}
		if err := preserveVersionedLocked(binDir, componentsbundle.NewCoreVersion, active); err != nil {
			logger.Warning("core choice: preserving the current core failed:", err)
			return
		}
		if err := copyFileAtomic(legacyPath, active); err != nil {
			logger.Warning("core choice: installing the legacy core failed:", err)
			return
		}
		logger.Infof("core choice: active core is the recorded legacy core %s", choice)
		return
	}
	// Current core recorded: if a versioned current binary exists and
	// the active one is the legacy build, restore it.
	currentPath := filepath.Join(binDir, componentsbundle.VersionedXrayBinaryName(componentsbundle.NewCoreVersion))
	legacyPath := filepath.Join(binDir, componentsbundle.VersionedXrayBinaryName(componentsbundle.LegacyCoreVersion))
	if _, err := os.Stat(currentPath); err == nil && sameFileBytes(active, legacyPath) && !sameFileBytes(active, currentPath) {
		if err := copyFileAtomic(currentPath, active); err != nil {
			logger.Warning("core choice: restoring the current core failed:", err)
			return
		}
		logger.Infof("core choice: active core restored to %s", componentsbundle.NewCoreVersion)
	}
}

func sameFileBytes(a, b string) bool {
	da, err1 := os.ReadFile(a)
	db, err2 := os.ReadFile(b)
	if err1 != nil || err2 != nil || len(da) != len(db) {
		return false
	}
	for i := range da {
		if da[i] != db[i] {
			return false
		}
	}
	return true
}
