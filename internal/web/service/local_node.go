package service

import (
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strings"

	"github.com/tooti4270/pw-panel/v3/internal/config"
	"github.com/tooti4270/pw-panel/v3/internal/database"
	"github.com/tooti4270/pw-panel/v3/internal/database/model"
	"github.com/tooti4270/pw-panel/v3/internal/logger"
)

// The default LOCAL node (Ali's order, 2026-12-07): a fresh panel
// install must come up Sanaei-style — the panel host itself registered
// as a working node out of the box — instead of Rebecca-style, where
// the operator has to add a node by hand before any node-engine
// inbound can exist.
//
// The mechanism is an enrolment hand-off, not a boot-time invention of
// credentials:
//
//   - The installer (install.sh / the Docker entrypoint) installs the
//     pw-panel-node agent on the same host, bound to loopback, runs
//     `pw-panel-node install` and captures the printed summary. It
//     writes the summary into local-node.json inside the panel's DB
//     folder (0600 — it carries the plaintext agent token, exactly
//     like the operator's own copy of the summary block).
//   - On panel start, EnsureLocalNode consumes that file: it creates
//     the agent node record through the ordinary NodeService.Create
//     path (same encryption, same validation as the Add Node form)
//     and deletes the file, so the plaintext token survives only in
//     the encrypted node row.
//
// Safety rails, by construction:
//
//   - The file is written ONLY by a fresh install. Upgrades and plain
//     reboots of an existing install never see one, so an existing
//     install (e.g. production, with its Sweden node and no local
//     one) never gains a local node silently. Placing the file by
//     hand IS the operator's deliberate enrolment action — that is
//     how the local node was added to the live panel.
//   - The host in the file must be loopback. An enrolment file can
//     never auto-register a remote node.
//   - Consumption is idempotent: if a matching agent node already
//     exists, the file is simply discarded.
//   - Nothing here is fatal: any failure is logged and the panel
//     starts exactly as before, with the file left in place for the
//     next start (a malformed file excepted — it is renamed aside so
//     it cannot wedge every boot in the same warning).

// LocalNodeEnrolmentName is the hand-off file's name inside the DB
// folder. install.sh and DockerEntrypoint.sh write it under the same
// name.
const LocalNodeEnrolmentName = "local-node.json"

// DefaultLocalNodeName is the seeded local node's display name.
const DefaultLocalNodeName = "لوکال"

// localNodeEnrolment is the on-disk shape of the hand-off file. The
// fields mirror the agent install summary block (host / port / token /
// cert fingerprint) plus the display name the installer chose.
type localNodeEnrolment struct {
	Name            string `json:"name"`
	Host            string `json:"host"`
	Port            int    `json:"port"`
	Token           string `json:"token"`
	CertFingerprint string `json:"certFingerprint"`
}

// LocalNodeEnrolmentPath resolves the hand-off file inside the
// panel's DB folder — the same folder installers resolve through
// XUI_DB_FOLDER / PWPANEL_DB_FOLDER.
func LocalNodeEnrolmentPath() string {
	return filepath.Join(config.GetDBFolderPath(), LocalNodeEnrolmentName)
}

// IsLoopbackNode reports whether the node's agent endpoint is this
// host itself (the seeded local node, or one the operator pointed at
// loopback by hand).
func IsLoopbackNode(n *model.Node) bool {
	if n == nil {
		return false
	}
	return isLoopbackHost(n.Host) || isLoopbackHost(n.Address)
}

func isLoopbackHost(host string) bool {
	host = strings.TrimSpace(host)
	if strings.EqualFold(host, "localhost") {
		return true
	}
	if ip := net.ParseIP(host); ip != nil {
		return ip.IsLoopback()
	}
	return false
}

// EnsureLocalNode consumes a pending local-node enrolment file, if
// one exists. It is called once per panel start (runWebServer, after
// the first user exists) and never returns an error that should stop
// the panel: the return value is for the caller's log line only.
func EnsureLocalNode() error {
	path := LocalNodeEnrolmentPath()
	raw, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("read local-node enrolment: %w", err)
	}
	var enr localNodeEnrolment
	if err := json.Unmarshal(raw, &enr); err != nil {
		// A malformed file can never heal itself; move it aside so it
		// does not re-warn on every boot, and carry on without it.
		bad := path + ".bad"
		_ = os.Rename(path, bad)
		return fmt.Errorf("parse local-node enrolment (moved to %s): %w", bad, err)
	}
	if err := enr.validate(); err != nil {
		return err
	}

	db := database.GetDB()
	var existing model.Node
	err = db.Where("kind = ? AND host = ? AND agent_port = ?", "agent", enr.Host, enr.Port).First(&existing).Error
	if err == nil {
		// Already enrolled (an earlier start created it, or the
		// operator added the same endpoint by hand): the hand-off is
		// complete, discard the file.
		logger.Infof("local node: %q (%s:%d) is already registered as node %d; discarding the enrolment file", enr.Name, enr.Host, enr.Port, existing.Id)
		removeLocalNodeEnrolment(path)
		return nil
	}

	node := &model.Node{
		Kind:                "agent",
		Name:                enr.Name,
		Remark:              "Default local node (registered at install)",
		Host:                enr.Host,
		Address:             enr.Host,
		AgentPort:           enr.Port,
		ApiToken:            enr.Token,
		CertFP:              enr.CertFingerprint,
		AllowPrivateAddress: true,
		Enable:              true,
	}
	var nodeSvc NodeService
	if err := nodeSvc.Create(node); err != nil {
		// Leave the file: the next start retries (a name clash with a
		// since-added node is the realistic cause, and the operator
		// can resolve it in the Nodes page).
		return fmt.Errorf("create local node: %w", err)
	}
	logger.Infof("local node: registered %q (%s:%d) as node %d from the install enrolment", node.Name, enr.Host, enr.Port, node.Id)
	removeLocalNodeEnrolment(path)
	return nil
}

func (e *localNodeEnrolment) validate() error {
	e.Name = strings.TrimSpace(e.Name)
	if e.Name == "" {
		e.Name = DefaultLocalNodeName
	}
	e.Host = strings.TrimSpace(e.Host)
	if !isLoopbackHost(e.Host) {
		// Refuse, and say so on every boot until the operator removes
		// the file: an enrolment file must never silently register a
		// node the panel would reach over the network.
		return fmt.Errorf("local-node enrolment host %q is not a loopback address; refusing to auto-register a remote node", e.Host)
	}
	if e.Port <= 0 || e.Port > 65535 {
		return fmt.Errorf("local-node enrolment port %d is out of range", e.Port)
	}
	if strings.TrimSpace(e.Token) == "" {
		return errors.New("local-node enrolment carries no agent token")
	}
	if strings.TrimSpace(e.CertFingerprint) == "" {
		return errors.New("local-node enrolment carries no certificate fingerprint")
	}
	return nil
}

func removeLocalNodeEnrolment(path string) {
	if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
		logger.Warningf("local node: could not remove the consumed enrolment file %s: %v", path, err)
	}
}
