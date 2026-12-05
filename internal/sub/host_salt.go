package sub

import (
	"crypto/rand"
	"hash/fnv"
	"math/big"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/tooti4270/pw-panel/v3/internal/database"
	"github.com/tooti4270/pw-panel/v3/internal/database/model"
	"github.com/tooti4270/pw-panel/v3/internal/logger"
)

// Host address templates, per-client salt, custom vars and rotation pools
// (§6, ported from the fork's sub/host_template.go + sub/host_rotation.go
// onto v3's host endpoint projection).
//
// A host's Address, Sni and HostHeader are expanded at projection time
// (hostEndpointMaps), so every format — raw links, JSON, Clash, sing-box —
// inherits the same expansion:
//
//   - {KEY} / {{KEY}} tokens naming an admin custom variable from the
//     subHostCustomVars setting (one KEY=value per line) are replaced by
//     the variable's value. The same variables are consulted as FALLBACK
//     vars by the remark template engine (remarkVarValue): a built-in
//     token always wins over a custom key of the same name.
//   - Any leftover "*" is replaced by the subscription client's HostSalt
//     — a stable per-client random string, minted once and persisted on
//     the client record. It is NOT a glob.
//   - A comma-separated value is a rotation POOL: one element is picked
//     per field. Mode "random" picks fresh per response (memoised within
//     the request so all formats of one response agree); mode "sticky"
//     picks deterministically — FNV-1a of client identity + host id +
//     TTL time bucket — so the pick is identical across formats and
//     responses inside the bucket (TTL 0 = forever).

// parseHostCustomVars parses the subHostCustomVars setting: one KEY=value
// per line, blank lines and "#" comments skipped, keys upper-cased.
func parseHostCustomVars(raw string) map[string]string {
	out := map[string]string{}
	for _, line := range strings.Split(raw, "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		k, v, ok := strings.Cut(line, "=")
		if !ok {
			continue
		}
		k = strings.ToUpper(strings.TrimSpace(k))
		if k == "" {
			continue
		}
		out[k] = strings.TrimSpace(v)
	}
	return out
}

const hostSaltAlphabet = "abcdefghijklmnopqrstuvwxyz0123456789"

// mintHostSalt generates one client's salt.
func mintHostSalt() string {
	const length = 12
	out := make([]byte, length)
	for i := range out {
		n, err := rand.Int(rand.Reader, big.NewInt(int64(len(hostSaltAlphabet))))
		if err != nil {
			return ""
		}
		out[i] = hostSaltAlphabet[n.Int64()]
	}
	return string(out)
}

// ensureHostSalt resolves the subscription's salt + identity for this
// request: the salt is anchored on the lowest-id client record carrying
// the subId, minted and persisted on first use. Called from
// getInboundsBySubId, which every subscription format passes through.
func (s *SubService) ensureHostSalt(subId string) {
	if s.hostSaltLoaded {
		return
	}
	s.hostSaltLoaded = true
	db := database.GetDB()
	if db == nil || subId == "" {
		return
	}
	var rec model.ClientRecord
	if err := db.Where("sub_id = ?", subId).Order("id ASC").First(&rec).Error; err != nil {
		return
	}
	s.hostIdentity = rec.Email
	if rec.HostSalt == "" {
		salt := mintHostSalt()
		if salt == "" {
			return
		}
		if err := db.Model(&model.ClientRecord{}).Where("id = ?", rec.Id).Update("host_salt", salt).Error; err != nil {
			logger.Warning("SubService - ensureHostSalt: persist salt:", err)
			return
		}
		rec.HostSalt = salt
	}
	s.hostSaltValue = rec.HostSalt
}

// hostCustomVars returns the parsed admin custom variables for this
// request (set in PrepareForRequest from the render settings).
func (s *SubService) hostCustomVars() map[string]string {
	if s.hostCustomVarsMap == nil {
		return map[string]string{}
	}
	return s.hostCustomVarsMap
}

var hostVarRe = regexp.MustCompile(`\{\{?([A-Za-z0-9_]+)\}?\}`)

// expandHostVars replaces {KEY} and {{KEY}} tokens naming admin custom
// variables. Unknown tokens are left exactly as written (the fork's
// PasarGuard-style behaviour for address fields).
func (s *SubService) expandHostVars(value string) string {
	if !strings.Contains(value, "{") {
		return value
	}
	vars := s.hostCustomVars()
	if len(vars) == 0 {
		return value
	}
	return hostVarRe.ReplaceAllStringFunc(value, func(m string) string {
		sub := hostVarRe.FindStringSubmatch(m)
		if v, ok := vars[strings.ToUpper(sub[1])]; ok {
			return v
		}
		return m
	})
}

// splitPool splits a comma-separated pool field, trimming spaces and
// dropping empty elements.
func splitPool(raw string) []string {
	if !strings.Contains(raw, ",") {
		if v := strings.TrimSpace(raw); v != "" {
			return []string{v}
		}
		return nil
	}
	var out []string
	for _, p := range strings.Split(raw, ",") {
		if p = strings.TrimSpace(p); p != "" {
			out = append(out, p)
		}
	}
	return out
}

// stickyPoolIndex is the sticky pick: FNV-1a over the client identity,
// the host id, the field name and the TTL time bucket.
func stickyPoolIndex(identity string, hostId int, field string, ttlMinutes, count int, now time.Time) int {
	if count <= 1 {
		return 0
	}
	var bucket int64
	if ttlMinutes > 0 {
		bucket = now.Unix() / int64(ttlMinutes*60)
	}
	h := fnv.New64a()
	_, _ = h.Write([]byte(identity))
	_, _ = h.Write([]byte("|"))
	_, _ = h.Write([]byte(strconv.Itoa(hostId)))
	_, _ = h.Write([]byte("|"))
	_, _ = h.Write([]byte(field))
	_, _ = h.Write([]byte("|"))
	_, _ = h.Write([]byte(strconv.FormatInt(bucket, 10)))
	return int(h.Sum64() % uint64(count))
}

func randomPoolIndex(count int) int {
	n, err := rand.Int(rand.Reader, big.NewInt(int64(count)))
	if err != nil {
		return int(time.Now().UnixNano() % int64(count))
	}
	return int(n.Int64())
}

// pickPool resolves one element of a pool field for this request's client.
func (s *SubService) pickPool(h *model.Host, field, raw string) string {
	vals := splitPool(raw)
	switch {
	case len(vals) == 0:
		return raw
	case len(vals) == 1:
		return vals[0]
	}
	if h.RotationMode == "sticky" {
		return vals[stickyPoolIndex(s.hostIdentity, h.Id, field, h.RotationTTLMinutes, len(vals), time.Now())]
	}
	key := strconv.Itoa(h.Id) + "|" + field
	if s.poolPicks != nil {
		if v, ok := s.poolPicks[key]; ok {
			return v
		}
	}
	v := vals[randomPoolIndex(len(vals))]
	if s.poolPicks == nil {
		s.poolPicks = map[string]string{}
	}
	s.poolPicks[key] = v
	return v
}

// expandHostField runs the full §6 expansion for one host field: custom
// vars, rotation pool pick, then "*" → the client's salt. A field with no
// template markers and no pool returns byte-identical, so pre-§6 hosts
// render exactly as before.
func (s *SubService) expandHostField(h *model.Host, field, raw string) string {
	if raw == "" {
		return raw
	}
	v := s.expandHostVars(raw)
	v = s.pickPool(h, field, v)
	if s.hostSaltValue != "" {
		v = strings.ReplaceAll(v, "*", s.hostSaltValue)
	}
	return v
}
