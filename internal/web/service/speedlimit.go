package service

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"sort"

	"github.com/tooti4270/pw-panel/v3/internal/database"
	"github.com/tooti4270/pw-panel/v3/internal/database/model"
	"github.com/tooti4270/pw-panel/v3/internal/logger"
	"github.com/tooti4270/pw-panel/v3/internal/xray"
)

// Speed limits (§10) — the fork's speedlimit.go resolution, re-based on
// v3's model. The policy is configured PER INBOUND (Inbound.SpeedLimit*)
// with a PER-CLIENT override (Client.SpeedLimitDown/Up, KB/s; >0 replaces
// the inbound's rate for that direction, 0 inherits — v3 stores the
// override as a plain int, so unlike the fork's *int there is no
// per-client "force unlimited" state). Enforcement is PER EMAIL: every
// account on a limited inbound gets its own bucket at the resolved rate.
//
// The panel decides, the core obeys: "Limit After" is resolved HERE
// against cumulative usage, and the published document carries only the
// already-resolved rates. Delivery is a sidecar document, NOT the Xray
// config — a rate change must not restart the core. The local core reads
// it via XRAY_SPEEDLIMIT_FILE (set at launch in internal/xray) when the
// core is the §10 patched build; agent nodes receive the same document
// over /node/v1/speedlimits (PushAgentSpeedLimits). Rates are BYTES per
// second in the document; 0 in a direction means unlimited, and a fully
// unlimited account is absent from the document entirely.

type speedLimitUser struct {
	Email    string   `json:"email"`
	DownBps  int64    `json:"downBps"`
	UpBps    int64    `json:"upBps"`
	IPLimit  int      `json:"ipLimit,omitempty"`
	Strategy string   `json:"strategy,omitempty"`
	IPs      []string `json:"ips"`
}

type speedLimitDoc struct {
	Users []speedLimitUser `json:"users"`
}

const bytesPerKB = 1024

func kbpsToBps(kbps int) int64 {
	if kbps <= 0 {
		return 0
	}
	return int64(kbps) * bytesPerKB
}

// inboundSpeedLimitRates resolves one inbound's columns into a
// (down, up) candidate in bytes/s. Non-separate mode mirrors the down
// rate onto up (each direction capped independently at that value).
func inboundSpeedLimitRates(inb *model.Inbound) (down, up int64) {
	if inb == nil || !inb.SpeedLimitEnable {
		return 0, 0
	}
	down = kbpsToBps(inb.SpeedLimitDown)
	if inb.SpeedLimitSeparate {
		return down, kbpsToBps(inb.SpeedLimitUp)
	}
	return down, down
}

// resolveSpeedLimitRates folds one client's override into the inbound's
// rates, per direction independently. A client override REPLACES the
// inbound rate for that direction (it is an entitlement, so it can raise
// as well as lower); the merge across inbounds happens later.
func resolveSpeedLimitRates(inb *model.Inbound, c model.Client) (down, up int64) {
	down, up = inboundSpeedLimitRates(inb)
	if c.SpeedLimitDown > 0 {
		down = kbpsToBps(c.SpeedLimitDown)
	}
	if c.SpeedLimitUp > 0 {
		up = kbpsToBps(c.SpeedLimitUp)
	}
	return down, up
}

// speedLimitArmed: an account whose cumulative usage has passed the
// inbound's "Limit After" threshold (0 = from the first byte). Stateless
// by design: zeroing the counters re-arms automatically.
func speedLimitArmed(inb *model.Inbound, usage int64) bool {
	if inb == nil {
		return true
	}
	return usage >= inb.SpeedLimitAfter
}

func minNonZero64(a, b int64) int64 {
	if a == 0 {
		return b
	}
	if b == 0 {
		return a
	}
	if a < b {
		return a
	}
	return b
}

// computeSpeedLimits resolves (inbound, clients) policies into the
// published per-email limits. Same email on several inbounds: minimum
// non-zero wins per direction (the bucket is per email). A not-yet-armed
// inbound contributes nothing rather than "unlimited".
func computeSpeedLimits(inbounds []*model.Inbound, clientsBy map[int][]model.Client, usage map[string]int64) []speedLimitUser {
	type limits struct{ down, up int64; ipLimit int }
	merged := make(map[string]*limits)
	for _, inb := range inbounds {
		if inb == nil || !inb.Enable {
			continue
		}
		for _, c := range clientsBy[inb.Id] {
			if c.Email == "" || !c.Enable {
				continue
			}
			down, up := resolveSpeedLimitRates(inb, c)
			m := merged[c.Email]
			if m == nil {
				m = &limits{}
				merged[c.Email] = m
			}
			if speedLimitArmed(inb, usage[c.Email]) {
				m.down = minNonZero64(m.down, down)
				m.up = minNonZero64(m.up, up)
			}
			if c.LimitIP > 0 && inb.Protocol != model.MTProto {
				if m.ipLimit == 0 || c.LimitIP < m.ipLimit {
					m.ipLimit = c.LimitIP
				}
			}
		}
	}
	users := make([]speedLimitUser, 0, len(merged))
	for email, r := range merged {
		if r.down == 0 && r.up == 0 && r.ipLimit == 0 {
			continue
		}
		users = append(users, speedLimitUser{
			Email: email, DownBps: r.down, UpBps: r.up, IPLimit: r.ipLimit,
			IPs: []string{},
		})
	}
	sort.Slice(users, func(i, j int) bool { return users[i].Email < users[j].Email })
	return users
}

// speedLimitDocument renders deterministic bytes (sorted users), so an
// unchanged tick compares equal and is not rewritten.
func speedLimitDocument(inbounds []*model.Inbound, clientsBy map[int][]model.Client, usage map[string]int64) ([]byte, error) {
	doc := speedLimitDoc{Users: computeSpeedLimits(inbounds, clientsBy, usage)}
	if doc.Users == nil {
		doc.Users = []speedLimitUser{}
	}
	data, err := json.MarshalIndent(doc, "", "  ")
	if err != nil {
		return nil, err
	}
	return append(data, '\n'), nil
}

// loadSpeedPolicies loads enabled inbounds (optionally one node's, or
// local-only when nodeId is nil) with their clients and the panel-wide
// cumulative usage map.
func loadSpeedPolicies(nodeId *int) ([]*model.Inbound, map[int][]model.Client, map[string]int64, error) {
	db := database.GetDB()
	q := db.Model(&model.Inbound{}).Where("enable = ?", true)
	if nodeId == nil {
		q = q.Where("node_id IS NULL")
	} else {
		q = q.Where("node_id = ?", *nodeId)
	}
	var inbounds []*model.Inbound
	if err := q.Find(&inbounds).Error; err != nil {
		return nil, nil, nil, err
	}
	clientsBy := make(map[int][]model.Client)
	var inboundSvc InboundService
	for _, ib := range inbounds {
		cs, err := inboundSvc.GetClients(ib)
		if err != nil {
			continue
		}
		clientsBy[ib.Id] = cs
	}
	usage := make(map[string]int64)
	var rows []xray.ClientTraffic
	if err := db.Model(xray.ClientTraffic{}).Select("email", "up", "down").Find(&rows).Error; err == nil {
		for _, r := range rows {
			usage[r.Email] = r.Up + r.Down
		}
	}
	return inbounds, clientsBy, usage, nil
}

// speedLimitMasterEnabled reads the speedLimitEnabled master toggle
// (Rebecca's user_speed_limit_enabled). A read error fails open to the
// pre-existing behaviour (limits on).
func speedLimitMasterEnabled() bool {
	var settingSvc SettingService
	enabled, err := settingSvc.GetSpeedLimitEnabled()
	if err != nil {
		return true
	}
	return enabled
}

// LocalSpeedLimitDocument renders the local core's document.
func LocalSpeedLimitDocument() ([]byte, error) {
	if !speedLimitMasterEnabled() {
		return speedLimitDocument(nil, nil, nil)
	}
	inbounds, clientsBy, usage, err := loadSpeedPolicies(nil)
	if err != nil {
		return nil, err
	}
	return speedLimitDocument(inbounds, clientsBy, usage)
}

// NodeSpeedLimitDocument renders one agent node's document (the same
// schema the local core consumes).
func NodeSpeedLimitDocument(nodeId int) ([]byte, error) {
	if !speedLimitMasterEnabled() {
		return speedLimitDocument(nil, nil, nil)
	}
	inbounds, clientsBy, usage, err := loadSpeedPolicies(&nodeId)
	if err != nil {
		return nil, err
	}
	return speedLimitDocument(inbounds, clientsBy, usage)
}

// WriteLocalSpeedLimits republishes the local sidecar document,
// writing only on change (the core watches the file; an unconditional
// write would make it reload every tick). Called from the traffic job.
func WriteLocalSpeedLimits() {
	data, err := LocalSpeedLimitDocument()
	if err != nil {
		logger.Warning("speed limit: render failed:", err)
		return
	}
	path := xray.GetSpeedLimitPath()
	if old, readErr := os.ReadFile(path); readErr == nil && bytes.Equal(old, data) {
		return
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		logger.Warning("speed limit: mkdir failed:", err)
		return
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), ".speedlimits-*")
	if err != nil {
		logger.Warning("speed limit: write failed:", err)
		return
	}
	tmpName := tmp.Name()
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		_ = os.Remove(tmpName)
		logger.Warning("speed limit: write failed:", err)
		return
	}
	_ = tmp.Chmod(0o600)
	if err := tmp.Close(); err != nil {
		_ = os.Remove(tmpName)
		return
	}
	if err := os.Rename(tmpName, path); err != nil {
		_ = os.Remove(tmpName)
		logger.Warning("speed limit: rename failed:", err)
	}
}

// auxShapesForInbounds resolves the auxlimits per-port speed shapes for
// a set of (sidecar-family) inbounds from the inbound-level speed
// defaults: one shape per limited inbound port. Client overrides are
// per-account and cannot be expressed as a per-port tc shape — they
// ride the speedlimits document instead; the shape carries the
// inbound's own rate as the port ceiling.
func auxShapesForInbounds(inbounds []*model.Inbound) []agentAuxShape {
	shapes := []agentAuxShape{}
	for _, ib := range inbounds {
		if ib == nil || !ib.Enable {
			continue
		}
		down, up := inboundSpeedLimitRates(ib)
		if down == 0 && up == 0 {
			continue
		}
		shapes = append(shapes, agentAuxShape{
			Port: ib.Port, TCP: true, UDP: true, DownBps: down, UpBps: up,
		})
	}
	sort.Slice(shapes, func(i, j int) bool { return shapes[i].Port < shapes[j].Port })
	return shapes
}
