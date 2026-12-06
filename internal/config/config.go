// Package config provides configuration management utilities for the PW-Panel panel,
// including version information, logging levels, database paths, and environment variable handling.
package config

import (
	_ "embed"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"testing"
)

//go:embed version
var version string

//go:embed name
var name string

// buildCommit and buildDate are injected at build time via `-ldflags -X` for
// CI per-commit (dev channel) builds; see .github/workflows/release.yml. They
// stay empty for a plain `go build` and for stable tagged releases, which is how
// IsDevBuild tells a rolling dev build apart from a stable/local one.
var (
	buildCommit string
	buildDate   string
)

// LogLevel represents the logging level for the application.
type LogLevel string

// Logging level constants
const (
	Debug   LogLevel = "debug"
	Info    LogLevel = "info"
	Notice  LogLevel = "notice"
	Warning LogLevel = "warning"
	Error   LogLevel = "error"
)

// GetBaseVersion returns the raw embedded release version of the PW-Panel panel
// (e.g. "3.4.0"). This is the panel's own version, not the Xray version. For the
// version a panel advertises/displays (which adds a "dev+<sha>" label on dev
// builds), use GetPanelVersion.
func GetBaseVersion() string {
	return strings.TrimSpace(version)
}

// GetName returns the name of the PW-Panel application.
func GetName() string {
	return strings.TrimSpace(name)
}

// envCompat reads the canonical PWPANEL_* spelling of an environment
// variable first and falls back to the legacy XUI_* spelling, so existing
// operator environments keep working after the rename. name is the
// canonical (PWPANEL_*) name.
func envCompat(name string) string {
	if v := os.Getenv(name); v != "" {
		return v
	}
	return os.Getenv("XUI_" + strings.TrimPrefix(name, "PWPANEL_"))
}

// lookupEnvCompat is envCompat with presence reporting: the canonical
// spelling wins when both are set.
func lookupEnvCompat(name string) (string, bool) {
	if v, ok := os.LookupEnv(name); ok {
		return v, true
	}
	return os.LookupEnv("XUI_" + strings.TrimPrefix(name, "PWPANEL_"))
}

// EnvCompat is the exported form of envCompat for other packages.
func EnvCompat(name string) string { return envCompat(name) }

// LookupEnvCompat is the exported form of lookupEnvCompat for other packages.
func LookupEnvCompat(name string) (string, bool) { return lookupEnvCompat(name) }

// LegacyDBPaths lists previous database file names in the DB folder that
// are adopted (renamed to the current name) on first init when the current
// database does not exist yet:
//   - <dbfolder>/x-ui.db — the name before the PW-Panel rename
//
// The current GetDBPath is never included.
func LegacyDBPaths() []string {
	return []string{filepath.Join(GetDBFolderPath(), "x-ui.db")}
}

// GetBuildCommit returns the short git commit this binary was built from, or an
// empty string for a plain/local build or a stable tagged release.
func GetBuildCommit() string {
	return strings.TrimSpace(buildCommit)
}

// GetBuildDate returns the UTC build timestamp injected at build time, or empty.
func GetBuildDate() string {
	return strings.TrimSpace(buildDate)
}

// IsDevBuild reports whether this binary is a CI per-commit (dev channel) build,
// detected by the injected commit. Stable releases and local builds return false.
func IsDevBuild() bool {
	return GetBuildCommit() != ""
}

// GetPanelVersion returns the version a panel advertises to a managing master
// node and displays in the UI: the plain version for stable builds, or
// "dev+<short commit>" for dev builds. The dev form mirrors the master's
// getPanelUpdateInfo latestVersion so a node on the current dev commit compares
// as up to date instead of always showing "update available".
func GetPanelVersion() string {
	if !IsDevBuild() {
		return GetBaseVersion()
	}
	commit := GetBuildCommit()
	if len(commit) > 8 {
		commit = commit[:8]
	}
	return "dev+" + commit
}

// DefaultSponsorFeedURL is the build-time default sponsor feed endpoint:
// the public GET /sponsors feed of the developer-run master panel. It is a
// NEUTRAL PLACEHOLDER — the real master address is set at release time (or
// per-install via PWPANEL_SPONSOR_FEED_URL) and must never be a personal
// panel address committed to the tree.
const DefaultSponsorFeedURL = "https://sponsors.example.com/sponsors"

// SponsorMaster reports whether THIS panel is the sponsor master: the one
// installation whose operator manages the sponsor list every other panel
// displays. Read from the environment at call time (never cached),
// following the envCompat pattern. Only "1" and "true" count.
func SponsorMaster() bool {
	v := envCompat("PWPANEL_SPONSOR_MASTER")
	return v == "1" || v == "true"
}

// NodeSyncDisabled reports whether ALL node sync/push activity is
// disabled via PWPANEL_NODE_SYNC=off (envCompat pattern: the XUI_
// spelling works too). This is a rig/boot safety kill-switch: a panel
// booted with it performs NO node traffic sync, NO config/engines/
// speed-limit pushes to agent nodes, and NO mutating calls to panel
// nodes — reads (status probes) still work. It exists so a database
// containing a REAL node row can be booted for migration/seeding work
// without the boot pushing anything to the live node; every rig boot
// over such a database MUST set it. See docs/node-sync.md. Only the
// exact value "off" (any case) disables sync; unset or any other value
// leaves sync on.
func NodeSyncDisabled() bool {
	return strings.EqualFold(strings.TrimSpace(envCompat("PWPANEL_NODE_SYNC")), "off")
}

// SponsorFeedURL returns where a distributed (non-master) panel fetches the
// sponsor feed from: PWPANEL_SPONSOR_FEED_URL when set, else the build-time
// default above.
func SponsorFeedURL() string {
	if v := envCompat("PWPANEL_SPONSOR_FEED_URL"); v != "" {
		return v
	}
	return DefaultSponsorFeedURL
}

// GetLogLevel returns the current logging level based on environment variables or defaults to Info.
func GetLogLevel() LogLevel {
	if IsDebug() {
		return Debug
	}
	logLevel := envCompat("PWPANEL_LOG_LEVEL")
	if logLevel == "" {
		return Info
	}
	return LogLevel(logLevel)
}

// IsDebug returns true if debug mode is enabled via the PWPANEL_DEBUG environment variable.
func IsDebug() bool {
	return envCompat("PWPANEL_DEBUG") == "true"
}

// IsSkipHSTS returns true if skipping HSTS mode is enabled via the PWPANEL_SKIP_HSTS environment variable.
func IsSkipHSTS() bool {
	return envCompat("PWPANEL_SKIP_HSTS") == "true"
}

func GetPortOverride() (port int, configured bool, err error) {
	value, ok := lookupEnvCompat("PWPANEL_PORT")
	if !ok || strings.TrimSpace(value) == "" {
		return 0, false, nil
	}

	port, err = strconv.Atoi(strings.TrimSpace(value))
	if err != nil {
		return 0, true, fmt.Errorf("parse PWPANEL_PORT: %w", err)
	}
	if port < 1 || port > 65535 {
		return 0, true, fmt.Errorf("PWPANEL_PORT must be between 1 and 65535")
	}

	return port, true, nil
}

// GetBinFolderPath returns the path to the binary folder, defaulting to "bin" if not set via PWPANEL_BIN_FOLDER.
func GetBinFolderPath() string {
	binFolderPath := envCompat("PWPANEL_BIN_FOLDER")
	if binFolderPath == "" {
		binFolderPath = "bin"
	}
	return binFolderPath
}

func getBaseDir() string {
	exePath, err := os.Executable()
	if err != nil {
		return "."
	}
	exeDir := filepath.Dir(exePath)
	exeDirLower := strings.ToLower(filepath.ToSlash(exeDir))
	if strings.Contains(exeDirLower, "/appdata/local/temp/") || strings.Contains(exeDirLower, "/go-build") {
		wd, err := os.Getwd()
		if err != nil {
			return "."
		}
		return wd
	}
	return exeDir
}

// GetDBFolderPath returns the path to the database folder based on environment variables or platform defaults.
func GetDBFolderPath() string {
	dbFolderPath := envCompat("PWPANEL_DB_FOLDER")
	if dbFolderPath != "" {
		return dbFolderPath
	}
	if runtime.GOOS == "windows" {
		return getBaseDir()
	}
	return "/etc/pw-panel"
}

// GetDBPath returns the full path to the database file.
func GetDBPath() string {
	return fmt.Sprintf("%s/%s.db", GetDBFolderPath(), GetName())
}

// GetUpdateStatusFilePath returns the path to the panel self-update status
// file update.sh writes on completion. It lives beside the database, outside
// PWPANEL_MAIN_FOLDER, so it survives an update regardless of what happens to
// that folder.
func GetUpdateStatusFilePath() string {
	return filepath.Join(GetDBFolderPath(), "update-status.json")
}

// GetDBKind returns the configured database backend: "sqlite" (default) or "postgres".
func GetDBKind() string {
	v := strings.ToLower(strings.TrimSpace(envCompat("PWPANEL_DB_TYPE")))
	switch v {
	case "postgres", "postgresql", "pg":
		return "postgres"
	default:
		return "sqlite"
	}
}

// GetDBDSN returns the PostgreSQL DSN from PWPANEL_DB_DSN. Empty for sqlite.
func GetDBDSN() string {
	return strings.TrimSpace(envCompat("PWPANEL_DB_DSN"))
}

// GetNodeTokenEncryptionMode returns off, migration, or required. Explicit
// policy prevents a missing key from silently downgrading encrypted storage.
func GetNodeTokenEncryptionMode() string {
	return strings.TrimSpace(os.Getenv("NODE_TOKEN_ENCRYPTION"))
}

// GetNodeTokenKeyFile returns the mode-0600 keyring path, configurable through
// PWPANEL_NODE_TOKEN_KEY_FILE.
func GetNodeTokenKeyFile() string {
	if p := strings.TrimSpace(envCompat("PWPANEL_NODE_TOKEN_KEY_FILE")); p != "" {
		return p
	}
	return "/etc/pw-panel/node_token_key.json"
}

// GetNodeTokenKeyEnv returns the name of the env var holding a single base64
// 32-byte node-token key (secondary to the key file). Empty value => unused.
func GetNodeTokenKeyEnv() string {
	if _, ok := os.LookupEnv("PWPANEL_NODE_TOKEN_KEY"); ok {
		return "PWPANEL_NODE_TOKEN_KEY"
	}
	return "XUI_NODE_TOKEN_KEY"
}

// GetEnvFilePaths returns the candidate service environment file paths (the file
// systemd loads via EnvironmentFile) across the supported distro families.
func GetEnvFilePaths() []string {
	if runtime.GOOS == "windows" {
		return nil
	}
	return []string{
		"/etc/default/pw-panel",
		"/etc/conf.d/pw-panel",
		"/etc/sysconfig/pw-panel",
	}
}

// GetLogFolder returns the path to the log folder based on environment variables or platform defaults.
func GetLogFolder() string {
	logFolderPath := envCompat("PWPANEL_LOG_FOLDER")
	if logFolderPath != "" {
		return logFolderPath
	}
	// Under `go test` the Windows default below is CWD-relative ("./log"), which
	// scatters a log/ directory through the source tree (one per tested package).
	// Redirect test runs to a shared temp folder so the source tree stays clean.
	if testing.Testing() {
		return filepath.Join(os.TempDir(), "pw-panel-test-log")
	}
	if runtime.GOOS == "windows" {
		return filepath.Join(".", "log")
	}
	return "/var/log/pw-panel"
}

func copyFile(src, dst string) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()

	out, err := os.Create(dst)
	if err != nil {
		return err
	}
	defer out.Close()

	_, err = io.Copy(out, in)
	if err != nil {
		return err
	}

	return out.Sync()
}

func init() {
	if runtime.GOOS != "windows" {
		return
	}
	if envCompat("PWPANEL_DB_FOLDER") != "" {
		return
	}
	oldDBFolder := "/etc/pw-panel"
	oldDBPath := fmt.Sprintf("%s/%s.db", oldDBFolder, GetName())
	newDBFolder := GetDBFolderPath()
	newDBPath := fmt.Sprintf("%s/%s.db", newDBFolder, GetName())
	_, err := os.Stat(newDBPath)
	if err == nil {
		return // new exists
	}
	_, err = os.Stat(oldDBPath)
	if os.IsNotExist(err) {
		return // old does not exist
	}
	_ = copyFile(oldDBPath, newDBPath) // ignore error
}
