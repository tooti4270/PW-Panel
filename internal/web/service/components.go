package service

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"sync"
	"time"

	"github.com/tooti4270/pw-panel/v3/internal/componentsbundle"
	"github.com/tooti4270/pw-panel/v3/internal/config"
	"github.com/tooti4270/pw-panel/v3/internal/database"
	"github.com/tooti4270/pw-panel/v3/internal/database/model"
	"github.com/tooti4270/pw-panel/v3/internal/logger"
	"github.com/tooti4270/pw-panel/v3/internal/util/common"
)

// On-demand components (Core Settings, §4) — ported from the fork's
// web/service/components.go onto v3's SettingService.
//
// Four pieces of the data plane are optional COMPONENTS: the sing-box
// sidecar, the mieru daemon (mita), the TrustTunnel endpoint and the
// previous stable Xray core. Each is a small set of files in the bin
// directory that the operator installs and removes from Core Settings.
// A build that embeds a component installs it from the bundle
// (internal/componentsbundle); a build that does not downloads it from
// the panel's own GitHub release, sha256-verified against the release's
// SHA256SUMS. The main Xray core and the geo files are NOT components.
//
// The installed set is recorded in the `installedComponents` setting:
// a comma list, the sentinel "none" for recorded-empty, and — while
// unrecorded — a one-time seed from disk presence, which is what
// upgrades a pre-component install without stranding it. A removed
// component therefore stays removed across restarts: the recorded set,
// not disk presence, is the answer once recorded.

const componentsNone = "none"

// componentPanelRepo is the panel's own release repo, the download
// fallback's source (fork parity: panelRepo in the fork's
// panelupdate.go).
const componentPanelRepo = "tooti4270/pw-panel"

type componentFileSpec struct {
	diskName string
	asset    string
}

type componentSpec struct {
	name      string
	display   string
	pin       string
	files     []componentFileSpec
	sizeAMD64 int64

	hasEmbedded     func() bool
	extractEmbedded func(binDir string) error
}

func componentSpecs() []componentSpec {
	arch := runtime.GOARCH
	osName := runtime.GOOS
	asset := func(base string) string { return base + "-" + osName + "-" + arch }
	extract := func(fn func(string) (string, error)) func(string) error {
		return func(binDir string) error { _, err := fn(binDir); return err }
	}
	return []componentSpec{
		{
			name: "singbox", display: "sing-box", pin: componentsbundle.SingboxVersion, sizeAMD64: 74867149,
			files: []componentFileSpec{
				{componentsbundle.SingboxBinaryName(), asset("sing-box")},
				{componentsbundle.LibcronetName(), asset("libcronet")},
			},
			hasEmbedded:     componentsbundle.HasSingbox,
			extractEmbedded: extract(componentsbundle.ExtractSingbox),
		},
		{
			name: "mieru", display: "mieru", pin: componentsbundle.MieruVersion, sizeAMD64: 13115576,
			files: []componentFileSpec{
				{componentsbundle.MitaBinaryName(), asset("mita")},
			},
			hasEmbedded:     componentsbundle.HasMita,
			extractEmbedded: extract(componentsbundle.ExtractMita),
		},
		{
			name: "trusttunnel", display: "TrustTunnel", pin: componentsbundle.TrustTunnelVersion, sizeAMD64: 19592528,
			files: []componentFileSpec{
				{componentsbundle.TrustTunnelBinaryName(), asset("trusttunnel-endpoint")},
			},
			hasEmbedded:     componentsbundle.HasTrustTunnel,
			extractEmbedded: extract(componentsbundle.ExtractTrustTunnel),
		},
		{
			name: "xray-legacy", display: "xray-legacy", pin: componentsbundle.LegacyCoreVersion, sizeAMD64: 32927870,
			files: []componentFileSpec{
				{componentsbundle.VersionedXrayBinaryName(componentsbundle.LegacyCoreVersion), asset("xray-legacy")},
			},
			hasEmbedded:     componentsbundle.HasLegacyXray,
			extractEmbedded: extract(componentsbundle.ExtractLegacyXray),
		},
	}
}

func componentSpecFor(name string) *componentSpec {
	for _, s := range componentSpecs() {
		if s.name == name {
			spec := s
			return &spec
		}
	}
	return nil
}

// componentNameForEngine maps an auxiliary engine to the component that
// serves it locally. "" for an engine with no component.
func componentNameForEngine(engine string) string {
	switch engine {
	case engineSingbox:
		return "singbox"
	case engineMieru:
		return "mieru"
	case engineTrustTunnel:
		return "trusttunnel"
	}
	return ""
}

// --- recorded state ---------------------------------------------------------

// recordedComponents reads the recorded component set WITHOUT seeding,
// so callers can tell "never recorded" apart from "recorded empty".
func recordedComponents() (set map[string]bool, recorded bool) {
	set = map[string]bool{}
	if database.GetDB() == nil {
		return set, false
	}
	var ss SettingService
	v, err := ss.getString("installedComponents")
	if err != nil || strings.TrimSpace(v) == "" {
		return set, false
	}
	if strings.TrimSpace(v) == componentsNone {
		return set, true
	}
	for _, p := range strings.Split(v, ",") {
		if p = strings.TrimSpace(p); p != "" {
			set[p] = true
		}
	}
	return set, true
}

func persistComponents(set map[string]bool) error {
	var names []string
	for _, spec := range componentSpecs() {
		if set[spec.name] {
			names = append(names, spec.name)
		}
	}
	joined := strings.Join(names, ",")
	if joined == "" {
		joined = componentsNone
	}
	var ss SettingService
	return ss.setString("installedComponents", joined)
}

func componentFilesPresentIn(spec *componentSpec, binDir string) bool {
	for _, f := range spec.files {
		fi, err := os.Stat(filepath.Join(binDir, f.diskName))
		if err != nil || fi.IsDir() {
			return false
		}
	}
	return true
}

// InstalledComponents returns the recorded set of installed components,
// seeding (and persisting) it from disk presence when never recorded.
func InstalledComponents() map[string]bool {
	if set, recorded := recordedComponents(); recorded {
		return set
	}
	set := map[string]bool{}
	binDir := config.GetBinFolderPath()
	for _, spec := range componentSpecs() {
		spec := spec
		if componentFilesPresentIn(&spec, binDir) {
			set[spec.name] = true
		}
	}
	if database.GetDB() != nil {
		if err := persistComponents(set); err != nil {
			logger.Warning("components: failed to persist seeded installedComponents:", err)
		}
	}
	return set
}

// EnsureComponentState seeds the installed-component state from disk
// when it has never been recorded. Called on every panel start, before
// anything consults the gate.
func EnsureComponentState() { _ = InstalledComponents() }

// componentInstalled is the catalog's Installed test: recorded AND on disk.
func componentInstalled(name string) bool {
	spec := componentSpecFor(name)
	if spec == nil {
		return false
	}
	set, recorded := recordedComponents()
	if !recorded || !set[name] {
		return false
	}
	return componentFilesPresentIn(spec, config.GetBinFolderPath())
}

// --- catalog ----------------------------------------------------------------

// ComponentOption is one row of the Core Settings component list.
type ComponentOption struct {
	Name      string `json:"name"`
	Version   string `json:"version"`
	SizeBytes int64  `json:"sizeBytes"`
	Installed bool   `json:"installed"`
	// Inbounds is how many LOCAL inbounds depend on this component.
	// Non-zero blocks a removal.
	Inbounds int `json:"inbounds"`
}

// ComponentService serves the Core Settings component registry.
type ComponentService struct{}

// ComponentsCatalog returns every component with its current state.
func (s *ComponentService) ComponentsCatalog() []ComponentOption {
	binDir := config.GetBinFolderPath()
	recorded := InstalledComponents()
	deps := dependentsByComponent()
	out := make([]ComponentOption, 0, len(componentSpecs()))
	for _, spec := range componentSpecs() {
		spec := spec
		present := componentFilesPresentIn(&spec, binDir)
		opt := ComponentOption{
			Name:      spec.name,
			Installed: recorded[spec.name] && present,
			Inbounds:  len(deps[spec.name]),
		}
		if opt.Installed {
			opt.Version = probeComponentVersion(&spec, binDir)
			for _, f := range spec.files {
				if fi, err := os.Stat(filepath.Join(binDir, f.diskName)); err == nil {
					opt.SizeBytes += fi.Size()
				}
			}
		} else {
			opt.Version = spec.pin
			if runtime.GOARCH == "amd64" {
				opt.SizeBytes = spec.sizeAMD64
			}
		}
		out = append(out, opt)
	}
	return out
}

// --- version probing ----------------------------------------------------------

var componentVersionRe = regexp.MustCompile(`\d+\.\d+\.\d+`)

var (
	componentVersionMu    sync.Mutex
	componentVersionCache = map[string]componentVersionEntry{}
)

type componentVersionEntry struct {
	key     string
	version string
}

func probeComponentVersion(spec *componentSpec, binDir string) string {
	path := filepath.Join(binDir, spec.files[0].diskName)
	fi, err := os.Stat(path)
	if err != nil {
		return spec.pin
	}
	key := fmt.Sprintf("%s|%d|%d", path, fi.Size(), fi.ModTime().UnixNano())
	componentVersionMu.Lock()
	if e, ok := componentVersionCache[spec.name]; ok && e.key == key {
		componentVersionMu.Unlock()
		return e.version
	}
	componentVersionMu.Unlock()

	v := ""
	switch spec.name {
	case "xray-legacy":
		v = xrayBinaryVersion(path)
	case "singbox":
		v = componentVersionRe.FindString(execComponentOutput(path, "version"))
	default:
		for _, arg := range []string{"--version", "version", "--help"} {
			if tok := componentVersionRe.FindString(execComponentOutput(path, arg)); tok != "" {
				v = tok
				break
			}
		}
	}
	if v == "" {
		v = spec.pin
	}
	componentVersionMu.Lock()
	componentVersionCache[spec.name] = componentVersionEntry{key: key, version: v}
	componentVersionMu.Unlock()
	return v
}

// xrayBinaryVersion runs an Xray binary's `-version` and returns the
// reported version ("26.4.17"), "" on any failure.
func xrayBinaryVersion(path string) string {
	out := execComponentOutput(path, "-version")
	// Output shape: "Xray 26.4.17 (Xray, Penetrates Everything.) ..."
	fields := strings.Fields(out)
	for i, f := range fields {
		if f == "Xray" && i+1 < len(fields) {
			return strings.TrimPrefix(fields[i+1], "v")
		}
	}
	return ""
}

func execComponentOutput(path string, args ...string) string {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	out, _ := exec.CommandContext(ctx, path, args...).CombinedOutput()
	return string(out)
}

// --- dependents ---------------------------------------------------------------

// dependentsByComponent groups the LOCAL dependents per component. A
// local dependent is an inbound with no node target (NodeID nil) whose
// shape the sing-box sidecar serves, or a mieru/trusttunnel row. The
// enable flag is NOT part of the test here (unlike the sidecar set):
// a disabled inbound still names the component in its stored shape and
// would light up the moment it is enabled, so it blocks removal too —
// the operator deletes or retargets it first. (Fork semantics resolved
// targets; v3's local test is NodeID == nil.)
func dependentsByComponent() map[string][]*model.Inbound {
	out := map[string][]*model.Inbound{}
	db := database.GetDB()
	if db == nil {
		return out
	}
	var inbounds []*model.Inbound
	if err := db.Model(&model.Inbound{}).Find(&inbounds).Error; err != nil {
		logger.Warning("components: listing inbounds for dependents failed:", err)
		return out
	}
	for _, ib := range inbounds {
		if ib.NodeID != nil {
			continue
		}
		switch {
		case IsSidecarShaped(ib):
			out["singbox"] = append(out["singbox"], ib)
		case ib.Protocol == model.Mieru:
			out["mieru"] = append(out["mieru"], ib)
		case ib.Protocol == model.TrustTunnel:
			out["trusttunnel"] = append(out["trusttunnel"], ib)
		}
	}
	return out
}

// ComponentDependents lists the local inbounds that depend on a component.
func ComponentDependents(name string) []*model.Inbound {
	return dependentsByComponent()[name]
}

// --- install / remove runs ----------------------------------------------------

// ComponentStep is one step of a component install/remove run. Warn
// and Log carry the fork console's extra row states; component runs
// do not produce them, but the shared console type stays one shape.
type ComponentStep struct {
	Name string `json:"name"`
	OK   bool   `json:"ok"`
	Warn bool   `json:"warn,omitempty"`
	Msg  string `json:"msg"`
	Log  string `json:"log,omitempty"`
}

var componentRun struct {
	mu        sync.Mutex
	running   bool
	done      bool
	steps     []ComponentStep
	component string
}

// ComponentRunState is the polling snapshot for a component run.
type ComponentRunState struct {
	Running   bool            `json:"running"`
	Done      bool            `json:"done"`
	Steps     []ComponentStep `json:"steps"`
	Component string          `json:"component"`
}

// ComponentRunState returns the current/most-recent component run.
func (s *ComponentService) ComponentRunState() ComponentRunState {
	componentRun.mu.Lock()
	defer componentRun.mu.Unlock()
	steps := make([]ComponentStep, len(componentRun.steps))
	copy(steps, componentRun.steps)
	return ComponentRunState{
		Running:   componentRun.running,
		Done:      componentRun.done,
		Steps:     steps,
		Component: componentRun.component,
	}
}

func componentRunBegin(name string) bool {
	componentRun.mu.Lock()
	defer componentRun.mu.Unlock()
	if componentRun.running {
		return false
	}
	componentRun.running = true
	componentRun.done = false
	componentRun.steps = nil
	componentRun.component = name
	return true
}

func componentRunEmit(st ComponentStep) {
	componentRun.mu.Lock()
	componentRun.steps = append(componentRun.steps, st)
	componentRun.mu.Unlock()
}

func componentRunFinish() {
	componentRun.mu.Lock()
	componentRun.running = false
	componentRun.done = true
	componentRun.mu.Unlock()
}

// componentReleaseBase is the release download base for component
// assets. PWPANEL_RELEASE_BASE replaces it wholesale (tests point it at
// a fake release server).
func componentReleaseBase() string {
	if b := strings.TrimSpace(os.Getenv("PWPANEL_RELEASE_BASE")); b != "" {
		return strings.TrimSuffix(b, "/")
	}
	return "https://github.com/" + componentPanelRepo + "/releases/latest/download"
}

var componentHTTPClient = &http.Client{Timeout: 10 * time.Minute}

// fetchReleaseSums downloads and parses the release's SHA256SUMS into
// asset name -> lowercase hex digest ("<hex>  <name>" lines).
func fetchReleaseSums(base string) (map[string]string, error) {
	resp, err := componentHTTPClient.Get(base + "/SHA256SUMS")
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("downloading SHA256SUMS: HTTP %d", resp.StatusCode)
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return nil, err
	}
	sums := map[string]string{}
	for _, line := range strings.Split(string(body), "\n") {
		fields := strings.Fields(line)
		if len(fields) != 2 {
			continue
		}
		sums[strings.TrimPrefix(fields[1], "*")] = strings.ToLower(fields[0])
	}
	return sums, nil
}

// downloadComponentAsset downloads one release asset into binDir as
// diskName, verifying its sha256 against sums BEFORE anything lands:
// bytes stream into a temp file in the same directory and only a
// verified temp is renamed into place.
func downloadComponentAsset(base string, sums map[string]string, f componentFileSpec, binDir string) error {
	want, ok := sums[f.asset]
	if !ok {
		return fmt.Errorf("release SHA256SUMS has no entry for %s", f.asset)
	}
	resp, err := componentHTTPClient.Get(base + "/" + f.asset)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("downloading %s: HTTP %d", f.asset, resp.StatusCode)
	}
	if err := os.MkdirAll(binDir, 0o755); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(binDir, ".component-dl-*")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	h := sha256.New()
	_, copyErr := io.Copy(io.MultiWriter(tmp, h), resp.Body)
	closeErr := tmp.Close()
	if copyErr != nil || closeErr != nil {
		_ = os.Remove(tmpName)
		if copyErr != nil {
			return copyErr
		}
		return closeErr
	}
	if got := hex.EncodeToString(h.Sum(nil)); got != want {
		_ = os.Remove(tmpName)
		return fmt.Errorf("sha256 mismatch for %s (got %s, release says %s) — nothing was installed", f.asset, got, want)
	}
	if err := os.Chmod(tmpName, 0o755); err != nil {
		_ = os.Remove(tmpName)
		return err
	}
	if err := os.Rename(tmpName, filepath.Join(binDir, f.diskName)); err != nil {
		_ = os.Remove(tmpName)
		return err
	}
	return nil
}

func isELFExecutable(path string) bool {
	fi, err := os.Stat(path)
	if err != nil || fi.IsDir() || fi.Mode()&0o111 == 0 {
		return false
	}
	fh, err := os.Open(path)
	if err != nil {
		return false
	}
	defer fh.Close()
	var magic [4]byte
	if _, err := io.ReadFull(fh, magic[:]); err != nil {
		return false
	}
	return magic == [4]byte{0x7f, 'E', 'L', 'F'}
}

// verifyComponent proves a freshly placed component actually runs.
func verifyComponent(spec *componentSpec, binDir string) error {
	for _, f := range spec.files {
		if _, err := os.Stat(filepath.Join(binDir, f.diskName)); err != nil {
			return fmt.Errorf("file %s is missing after install", f.diskName)
		}
	}
	primary := filepath.Join(binDir, spec.files[0].diskName)
	switch spec.name {
	case "singbox":
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if out, err := exec.CommandContext(ctx, primary, "version").CombinedOutput(); err != nil {
			return fmt.Errorf("sing-box version failed: %v (%s)", err, strings.TrimSpace(string(out)))
		}
	case "xray-legacy":
		v := xrayBinaryVersion(primary)
		if v == "" {
			return fmt.Errorf("the downloaded legacy core does not run")
		}
		if v != componentsbundle.LegacyCoreVersion {
			return fmt.Errorf("the downloaded legacy core reports version %s, not %s", v, componentsbundle.LegacyCoreVersion)
		}
	default: // mieru, trusttunnel
		if isELFExecutable(primary) {
			return nil
		}
		for _, arg := range []string{"--version", "version", "--help"} {
			ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
			err := exec.CommandContext(ctx, primary, arg).Run()
			cancel()
			if err == nil {
				return nil
			}
		}
		return fmt.Errorf("%s is not a runnable executable (no ELF header, no working version/help invocation)", spec.files[0].diskName)
	}
	return nil
}

// StartComponentInstall begins installing a component in the background
// and returns true, or false (without starting) when another component
// run is already in progress.
func (s *ComponentService) StartComponentInstall(name string) (bool, error) {
	spec := componentSpecFor(name)
	if spec == nil {
		return false, common.NewErrorf("unknown component %q", name)
	}
	if componentInstalled(name) {
		return false, common.NewErrorf("the %s component is already installed", spec.display)
	}
	if !componentRunBegin(name) {
		return false, nil
	}
	go runComponentInstall(spec)
	return true, nil
}

func runComponentInstall(spec *componentSpec) {
	defer componentRunFinish()
	binDir := config.GetBinFolderPath()
	preExisting := map[string]bool{}
	for _, f := range spec.files {
		if _, err := os.Stat(filepath.Join(binDir, f.diskName)); err == nil {
			preExisting[f.diskName] = true
		}
	}
	cleanup := func() {
		for _, f := range spec.files {
			if !preExisting[f.diskName] {
				_ = os.Remove(filepath.Join(binDir, f.diskName))
			}
		}
	}

	// Embedded first: a build that carries the component installs it
	// without touching the network. Extraction may cover only some
	// files, so the per-file pass below downloads whatever is missing.
	if spec.hasEmbedded() {
		err := spec.extractEmbedded(binDir)
		componentRunEmit(ComponentStep{
			Name: "extract " + spec.display, OK: err == nil,
			Msg: map[bool]string{true: "extracted from this panel build", false: errString(err)}[err == nil],
		})
		if err != nil {
			cleanup()
			return
		}
	}

	base := componentReleaseBase()
	var sums map[string]string
	for _, f := range spec.files {
		if _, err := os.Stat(filepath.Join(binDir, f.diskName)); err == nil {
			continue
		}
		if sums == nil {
			var err error
			sums, err = fetchReleaseSums(base)
			if err != nil {
				componentRunEmit(ComponentStep{Name: "download SHA256SUMS", OK: false, Msg: err.Error()})
				cleanup()
				return
			}
		}
		err := downloadComponentAsset(base, sums, f, binDir)
		componentRunEmit(ComponentStep{
			Name: "download " + f.asset, OK: err == nil,
			Msg: map[bool]string{true: "downloaded and sha256-verified", false: errString(err)}[err == nil],
		})
		if err != nil {
			cleanup()
			return
		}
	}

	if err := verifyComponent(spec, binDir); err != nil {
		componentRunEmit(ComponentStep{Name: "verify " + spec.display, OK: false, Msg: err.Error()})
		cleanup()
		return
	}
	componentRunEmit(ComponentStep{Name: "verify " + spec.display, OK: true, Msg: "the installed binary runs"})

	set := InstalledComponents()
	set[spec.name] = true
	if err := persistComponents(set); err != nil {
		componentRunEmit(ComponentStep{Name: "record install", OK: false, Msg: err.Error()})
		return
	}
	componentRunEmit(ComponentStep{Name: "record install", OK: true, Msg: spec.display + " is installed"})
	// A freshly installed sing-box lights the sidecar lane up.
	if spec.name == "singbox" {
		var sb SingboxService
		sb.SyncSingbox()
	}
}

// StartComponentRemove begins removing a component in the background.
// The guards run SYNCHRONOUSLY: dependents block with the list, and the
// legacy core is refused while it is the recorded core choice.
func (s *ComponentService) StartComponentRemove(name string) (bool, error) {
	spec := componentSpecFor(name)
	if spec == nil {
		return false, common.NewErrorf("unknown component %q", name)
	}
	if deps := ComponentDependents(name); len(deps) > 0 {
		parts := make([]string, 0, len(deps))
		for _, ib := range deps {
			parts = append(parts, fmt.Sprintf("%q (id %d)", ib.Remark, ib.Id))
		}
		return false, common.NewErrorf(
			"cannot remove the %s component: %d local inbound(s) still depend on it: %s — delete or retarget those inbounds first",
			spec.display, len(deps), strings.Join(parts, ", "))
	}
	if name == "xray-legacy" &&
		componentsbundle.ReadCoreChoice(config.GetBinFolderPath()) == componentsbundle.LegacyCoreVersion {
		return false, common.NewError(
			"cannot remove the xray-legacy component: the previous stable core (26.4.17) is this server's selected core — switch back to the current core first (Core Settings)")
	}
	if !componentInstalled(name) {
		return false, common.NewErrorf("the %s component is not installed", spec.display)
	}
	if !componentRunBegin(name) {
		return false, nil
	}
	go runComponentRemove(spec)
	return true, nil
}

func runComponentRemove(spec *componentSpec) {
	defer componentRunFinish()
	binDir := config.GetBinFolderPath()

	if spec.name == "singbox" {
		StopSingboxSidecar()
	}
	componentRunEmit(ComponentStep{Name: "stop processes", OK: true, Msg: "no component process is running"})

	failed := false
	for _, f := range spec.files {
		err := os.Remove(filepath.Join(binDir, f.diskName))
		if err != nil && !os.IsNotExist(err) {
			componentRunEmit(ComponentStep{Name: "delete " + f.diskName, OK: false, Msg: err.Error()})
			failed = true
			continue
		}
		componentRunEmit(ComponentStep{Name: "delete " + f.diskName, OK: true, Msg: "removed from the bin directory"})
	}
	if failed {
		return
	}

	set := InstalledComponents()
	delete(set, spec.name)
	if err := persistComponents(set); err != nil {
		componentRunEmit(ComponentStep{Name: "record removal", OK: false, Msg: err.Error()})
		return
	}
	componentRunEmit(ComponentStep{Name: "record removal", OK: true, Msg: spec.display + " is no longer installed"})
}

func errString(err error) string {
	if err == nil {
		return ""
	}
	return err.Error()
}

// checkLocalComponentInstalled is the save-time gate for a LOCAL
// auxiliary-engine inbound: the engine's component must be installed on
// THIS server. While the component state has never been recorded the
// gate passes (state is seeded at panel startup, so an unrecorded read
// means a context that predates seeding).
func checkLocalComponentInstalled(engine string, inbound *model.Inbound) error {
	name := componentNameForEngine(engine)
	if name == "" {
		return nil
	}
	if _, recorded := recordedComponents(); !recorded {
		return nil
	}
	if componentInstalled(name) {
		return nil
	}
	spec := componentSpecFor(name)
	proto := string(inbound.Protocol)
	return common.NewErrorf(
		"the %s component is not installed on this server — install it from Core Settings before using the %s protocol. | کامپوننت %s روی این سرور نصب نیست — قبل از استفاده از پروتکل %s، آن را از بخش Core Settings نصب کنید.",
		spec.display, proto, spec.display, proto)
}
