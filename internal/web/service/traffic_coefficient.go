package service

import (
	"math"

	"github.com/tooti4270/pw-panel/v3/internal/database/model"

	"gorm.io/gorm"
)

// Traffic weighting (§10) — ported from the fork's trafficmultiplier.go.
//
// COMPOSITION RULE (pinned by coefficient_test.go):
//  1. The flat per-inbound coefficient scales the RAW delta FIRST:
//     scaled = round(raw × Coefficient), apportioned across up/down.
//  2. The threshold multiplier then evaluates on the SCALED figure: its
//     threshold split compares the stored (already billed) counter
//     against TrafficMultiplierAfter and weights only the part of the
//     scaled delta past that threshold.
//  3. Downstream weights compose on top, each exactly once: the §3 node
//     multiplier scales agent-reported deltas in scaleAgentTraffic
//     BEFORE they reach this fold, and §7a silo coefficients charge
//     ceil(billed × silo coefficient) when a reseller wallet is charged
//     from the billed counters (applyCoeff in reseller.go).
//
// So one raw byte from a client on an agent node behind a coefficient
// silo is billed: raw × nodeMultiplier → (× coefficient → threshold
// split) at this fold → × silo coefficient at charge time. No layer
// re-reads another layer's input, so nothing double-applies.
//
// Coefficient == 1 (and the legacy 0 of an unmigrated row) is a strict
// no-op: accounting is byte-identical to the pre-§10 panel.

const (
	MinCoefficient = 0.01
	MaxCoefficient = 100.0
)

// MaxTrafficMultiplier bounds the threshold weight (fork parity).
const MaxTrafficMultiplier = 1000

func validCoefficient(c float64) bool {
	return !math.IsNaN(c) && !math.IsInf(c, 0) && c >= MinCoefficient && c <= MaxCoefficient
}

// effectiveCoefficient is the weight accounting may use: anything unset
// (0), invalid, or exactly 1 collapses to 1, so a poisoned row bills raw
// rather than zero/NaN.
func effectiveCoefficient(inb *model.Inbound) float64 {
	if inb == nil || !validCoefficient(inb.Coefficient) {
		return 1
	}
	return inb.Coefficient
}

func validMultiplier(m float64) bool {
	return !math.IsNaN(m) && !math.IsInf(m, 0) && m > 1 && m <= MaxTrafficMultiplier
}

// applyCoefficient scales one raw delta by the inbound's flat
// coefficient, preserving the up/down ratio and the exact scaled total.
func applyCoefficient(inb *model.Inbound, deltaUp, deltaDown int64) (int64, int64) {
	c := effectiveCoefficient(inb)
	raw := deltaUp + deltaDown
	if c == 1 || raw <= 0 {
		return deltaUp, deltaDown
	}
	scaled := int64(math.Round(float64(raw) * c))
	up := int64(math.Round(float64(scaled) * (float64(deltaUp) / float64(raw))))
	return up, scaled - up
}

// multiplyDelta weights one (already coefficient-scaled) delta by the
// inbound's threshold policy. currentUpDown is the client's stored
// up+down BEFORE this delta. Split deltas straddle the threshold: the
// part below counts once, the rest is weighted.
func multiplyDelta(inb *model.Inbound, currentUpDown, deltaUp, deltaDown int64) (int64, int64) {
	if inb == nil || !inb.TrafficMultiplierEnable || !validMultiplier(inb.TrafficMultiplier) {
		return deltaUp, deltaDown
	}
	raw := deltaUp + deltaDown
	if raw <= 0 {
		return deltaUp, deltaDown
	}
	if currentUpDown < 0 {
		currentUpDown = 0
	}
	pre := inb.TrafficMultiplierAfter - currentUpDown
	if pre < 0 {
		pre = 0
	}
	if pre >= raw {
		return deltaUp, deltaDown
	}
	billed := pre + int64(math.Round(float64(raw-pre)*inb.TrafficMultiplier))
	up := int64(math.Round(float64(billed) * (float64(deltaUp) / float64(raw))))
	return up, billed - up
}

// billDelta is THE fold: coefficient first, threshold multiplier second.
// addClientTraffic calls this and nothing else, so a delta is weighted
// exactly once per layer.
func billDelta(inb *model.Inbound, currentUpDown, deltaUp, deltaDown int64) (int64, int64) {
	scaledUp, scaledDown := applyCoefficient(inb, deltaUp, deltaDown)
	return multiplyDelta(inb, currentUpDown, scaledUp, scaledDown)
}

// anyWeightingActive reports whether ANY inbound carries a non-1
// coefficient or an enabled threshold multiplier. It gates the
// membership resolution in addClientTraffic: when nothing is weighted,
// accounting stays on the exact pre-§10 path.
func anyWeightingActive(tx *gorm.DB) bool {
	var count int64
	if err := tx.Model(model.Inbound{}).
		Where("(coefficient > 0 AND coefficient != 1) OR traffic_multiplier_enable = ?", true).
		Count(&count).Error; err != nil {
		return true // cannot tell: do the extra work rather than mis-bill
	}
	return count > 0
}

// weightingScore ranks inbounds for the unattributed case: Xray's
// per-email counter carries no inbound component, so a record that
// cannot be attributed to one inbound bills at the membership with the
// highest effective weight (over-bill rather than hand out free
// traffic — the fork's rule).
func weightingScore(inb *model.Inbound) float64 {
	score := effectiveCoefficient(inb)
	if inb != nil && inb.TrafficMultiplierEnable && validMultiplier(inb.TrafficMultiplier) {
		if inb.TrafficMultiplier > score {
			score = inb.TrafficMultiplier
		}
	}
	return score
}

// billingInboundForEmail resolves the inbound whose weighting bills one
// email's delta: the membership with the highest weighting score.
func billingInboundForEmail(tx *gorm.DB, email string) *model.Inbound {
	var ids []int
	if err := tx.Table("client_inbounds").
		Joins("JOIN clients ON clients.id = client_inbounds.client_id").
		Where("clients.email = ?", email).
		Distinct().Pluck("client_inbounds.inbound_id", &ids).Error; err != nil || len(ids) == 0 {
		return nil
	}
	var inbounds []*model.Inbound
	if err := tx.Model(model.Inbound{}).
		Select("id", "coefficient", "traffic_multiplier_enable", "traffic_multiplier_after", "traffic_multiplier").
		Where("id IN ?", ids).Find(&inbounds).Error; err != nil {
		return nil
	}
	var best *model.Inbound
	for _, inb := range inbounds {
		if weightingScore(inb) <= 1 && (inb == nil || !inb.TrafficMultiplierEnable) {
			continue
		}
		if best == nil || weightingScore(inb) > weightingScore(best) {
			best = inb
		}
	}
	return best
}

// weightedDelta applies the full local composition to one email's delta
// inside the accounting transaction. Returns the delta unchanged when
// no weighting is active anywhere.
func (s *InboundService) weightedDelta(tx *gorm.DB, email string, currentUpDown, up, down int64) (int64, int64) {
	if up+down <= 0 {
		return up, down
	}
	inb := billingInboundForEmail(tx, email)
	if inb == nil {
		return up, down
	}
	return billDelta(inb, currentUpDown, up, down)
}
