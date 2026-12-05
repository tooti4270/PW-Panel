// Package componentsbundle bakes the PW-Panel on-demand components
// (Core Settings, §4) into the panel executable via go:embed and extracts
// them on demand into the panel bin folder.
//
// The components are NOT the main Xray core: they are the optional data
// plane pieces the operator installs/removes from Core Settings — the
// sing-box sidecar (+ libcronet), the mieru daemon (mita), the
// TrustTunnel endpoint and the previous stable Xray core (xray-legacy).
// Pins are the fork's (§3.2 of the port research): sing-box 1.14.6
// (self-built with with_v2ray_api + the clashapi-user patch, see
// build/components/singbox), mieru/mita 3.40.0, TrustTunnel endpoint
// 1.3.1, Xray legacy 26.4.17.
//
// The embedded assets live under bundle/ and are gitignored (only a
// .gitkeep is tracked) — they are produced at build time by the scripts
// in build/components/, exactly like the fork's corebundle. A checkout
// without them still compiles; extraction then reports "not embedded"
// and the component service falls back to the sha256-verified download
// from the panel's own GitHub release (tooti4270/pw-panel).
//
// Layout consumed by the go:embed below:
//
//	bundle/<goarch>/sing-box                 sing-box 1.14.6 (self-build)
//	bundle/<goarch>/libcronet.so             Cronet lib for the naive outbound
//	bundle/<goarch>/mita                     mieru 3.40.0 server
//	bundle/<goarch>/trusttunnel_endpoint     TrustTunnel 1.3.1 endpoint
//	bundle/<goarch>/xray-legacy              patched Xray 26.4.17
package componentsbundle

import (
	"embed"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
)

//go:embed all:bundle
var bundleFS embed.FS

// Component pins (fork parity — see the package doc).
const (
	SingboxVersion     = "1.14.6"
	MieruVersion       = "3.40.0"
	TrustTunnelVersion = "1.3.1"
	NewCoreVersion     = "26.11.9"
	LegacyCoreVersion  = "26.4.17"
)

// On-disk names in the panel bin folder (fork parity).
func SingboxBinaryName() string     { return "sing-box-" + runtime.GOOS + "-" + runtime.GOARCH }
func LibcronetName() string         { return "libcronet.so" }
func MitaBinaryName() string        { return "mita-" + runtime.GOOS + "-" + runtime.GOARCH }
func TrustTunnelBinaryName() string { return "trusttunnel-endpoint-" + runtime.GOOS + "-" + runtime.GOARCH }
func XrayBinaryName() string        { return "xray-" + runtime.GOOS + "-" + runtime.GOARCH }

// VersionedXrayBinaryName is the on-disk name of the legacy core beside
// the active one: xray-<os>-<arch>-26.4.17.
func VersionedXrayBinaryName(version string) string { return XrayBinaryName() + "-" + version }

// embeddedPath maps a component file key to its embedded path.
func embeddedPath(key string) string {
	switch key {
	case "sing-box":
		return "bundle/" + runtime.GOARCH + "/sing-box"
	case "libcronet":
		return "bundle/" + runtime.GOARCH + "/libcronet.so"
	case "mita":
		return "bundle/" + runtime.GOARCH + "/mita"
	case "trusttunnel_endpoint":
		return "bundle/" + runtime.GOARCH + "/trusttunnel_endpoint"
	case "xray-legacy":
		return "bundle/" + runtime.GOARCH + "/xray-legacy"
	}
	return ""
}

// Has reports whether this build carries the named component file
// (key: sing-box, libcronet, mita, trusttunnel_endpoint, xray-legacy).
func Has(key string) bool {
	p := embeddedPath(key)
	if p == "" {
		return false
	}
	f, err := bundleFS.Open(p)
	if err != nil {
		return false
	}
	_ = f.Close()
	return true
}

func HasSingbox() bool     { return Has("sing-box") && Has("libcronet") }
func HasMita() bool        { return Has("mita") }
func HasTrustTunnel() bool { return Has("trusttunnel_endpoint") }
func HasLegacyXray() bool  { return Has("xray-legacy") }

// extractOne writes one embedded file into binDir under diskName,
// atomically (temp + rename), with mode 0755.
func extractOne(key, binDir, diskName string) (string, error) {
	data, err := bundleFS.ReadFile(embeddedPath(key))
	if err != nil {
		return "", fmt.Errorf("component file %s is not embedded in this build", key)
	}
	if err := os.MkdirAll(binDir, 0o755); err != nil {
		return "", err
	}
	dest := filepath.Join(binDir, diskName)
	tmp, err := os.CreateTemp(binDir, ".component-*")
	if err != nil {
		return "", err
	}
	tmpName := tmp.Name()
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		_ = os.Remove(tmpName)
		return "", err
	}
	if err := tmp.Chmod(0o755); err != nil {
		_ = tmp.Close()
		_ = os.Remove(tmpName)
		return "", err
	}
	if err := tmp.Close(); err != nil {
		_ = os.Remove(tmpName)
		return "", err
	}
	if err := os.Rename(tmpName, dest); err != nil {
		_ = os.Remove(tmpName)
		return "", err
	}
	return dest, nil
}

// ExtractSingbox writes the sing-box binary + libcronet into binDir.
func ExtractSingbox(binDir string) (string, error) {
	p, err := extractOne("sing-box", binDir, SingboxBinaryName())
	if err != nil {
		return "", err
	}
	if _, err := extractOne("libcronet", binDir, LibcronetName()); err != nil {
		return "", err
	}
	return p, nil
}

// ExtractMita writes the mieru server binary into binDir.
func ExtractMita(binDir string) (string, error) { return extractOne("mita", binDir, MitaBinaryName()) }

// ExtractTrustTunnel writes the TrustTunnel endpoint into binDir.
func ExtractTrustTunnel(binDir string) (string, error) {
	return extractOne("trusttunnel_endpoint", binDir, TrustTunnelBinaryName())
}

// ExtractLegacyXray writes the legacy core under its versioned name.
func ExtractLegacyXray(binDir string) (string, error) {
	return extractOne("xray-legacy", binDir, VersionedXrayBinaryName(LegacyCoreVersion))
}

// --- core choice ------------------------------------------------------------

// coreChoiceFileName records the operator's core choice in the bin
// directory (fork parity): absent/empty = the current core (26.11.9),
// the legacy version string = the legacy core. It survives panel
// updates because updates replace the panel binary, not bin/.
const coreChoiceFileName = "xray-core-choice"

// ReadCoreChoice returns the recorded core choice: LegacyCoreVersion
// when the legacy core is selected, NewCoreVersion otherwise.
func ReadCoreChoice(binDir string) string {
	data, err := os.ReadFile(filepath.Join(binDir, coreChoiceFileName))
	if err != nil {
		return NewCoreVersion
	}
	if strings.TrimSpace(string(data)) == LegacyCoreVersion {
		return LegacyCoreVersion
	}
	return NewCoreVersion
}

// WriteCoreChoice records the core choice (NewCoreVersion clears the
// file back to the default state).
func WriteCoreChoice(binDir, version string) error {
	if err := os.MkdirAll(binDir, 0o755); err != nil {
		return err
	}
	path := filepath.Join(binDir, coreChoiceFileName)
	if version == NewCoreVersion {
		if err := os.Remove(path); err != nil && !os.IsNotExist(err) {
			return err
		}
		return nil
	}
	return os.WriteFile(path, []byte(version+"\n"), 0o644)
}
