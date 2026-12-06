package sub

import (
	"strings"

	"github.com/tooti4270/pw-panel/v3/internal/database/model"
	"github.com/tooti4270/pw-panel/v3/internal/logger"
	"github.com/tooti4270/pw-panel/v3/internal/web/service"
	"github.com/tooti4270/pw-panel/v3/internal/xray"
)

// Per-format whole-document templates (§6) — the delivery side. The
// engine, the variable set and save-time validation live in
// internal/web/service/client_template.go; this file builds the context
// from a generated document and enforces the fallback discipline: any
// render failure at request time is logged and the built-in document is
// served — a template can never break a subscription.
//
// §10 added the fork's per-host template pins on top: see
// hostPinTemplate below.

// subURLPaths carries the configured subscription paths of every format,
// set by the controller at construction so templates can reference the
// subscription's own URLs.
type subURLPaths struct {
	sub     string
	json    string
	clash   string
	singbox string
}

// templateContext builds the shared identity/traffic part of the template
// context from the folded usage figures — the same figures the
// Subscription-Userinfo header carries.
func (s *SubService) templateContext(subId, host, email, remark string, traffic xray.ClientTraffic) service.ClientTemplateContext {
	used := traffic.Up + traffic.Down
	remaining := int64(0)
	if traffic.Total > used {
		remaining = traffic.Total - used
	}
	ctx := service.ClientTemplateContext{
		Email:     email,
		Remark:    remark,
		SubID:     subId,
		Host:      host,
		Up:        traffic.Up,
		Down:      traffic.Down,
		Total:     traffic.Total,
		Used:      used,
		Remaining: remaining,
		Expire:    traffic.ExpiryTime / 1000,
		ExpireMs:  traffic.ExpiryTime,

		EmergencyTotal:     traffic.EmergencyQuotaBytes,
		EmergencyUsed:      traffic.EmergencyUsedBytes,
		EmergencyRemaining: traffic.EmergencyRemainingBytes(),
	}
	if p := s.urlPaths; p != nil {
		subURL, jsonURL, clashURL := s.BuildURLs(p.sub, p.json, p.clash, subId)
		ctx.SubURL = subURL
		ctx.JsonURL = jsonURL
		ctx.ClashURL = clashURL
		if p.singbox != "" && subId != "" {
			configured, _ := s.settingService.GetSubSingboxURI()
			base := s.settingService.BuildSubURIBase(s.address)
			if configured == "" {
				ctx.SingboxURL = s.buildSingleURL("", base, p.singbox, subId)
			} else {
				ctx.SingboxURL = s.buildSingleURL(configured, base, p.singbox, subId)
			}
		}
	}
	return ctx
}

// hostPinTemplate resolves the §10 per-host template pin for one
// document (fork semantics): when the document is delivered through
// exactly ONE host and that host pins a template for the format, the
// pin wins over the global template. Multi-host documents keep the
// global template — a pin is one host's document shape, not a merge.
func (s *SubService) hostPinTemplate(inbounds []*model.Inbound, format service.ClientTemplateFormat) string {
	if len(inbounds) == 0 {
		return ""
	}
	// Reuse the per-request host cache (hostsForInbound) instead of a
	// second hosts query: the subscription pipeline's query budget is
	// contractual (one hosts load per inbound per request).
	var hosts []*model.Host
	for _, ib := range inbounds {
		if ib == nil {
			continue
		}
		for _, h := range s.hostsForInbound(ib) {
			if h != nil && !h.IsDisabled {
				hosts = append(hosts, h)
			}
		}
	}
	if len(hosts) == 0 {
		return ""
	}
	formatName := string(format)
	var single *model.Host
	count := 0
	for _, h := range hosts {
		excluded := false
		for _, t := range h.ExcludeFromSubTypes {
			if t == formatName {
				excluded = true
				break
			}
		}
		if excluded {
			continue
		}
		count++
		single = h
	}
	if count != 1 || single == nil {
		return ""
	}
	switch format {
	case service.ClientTemplateClash:
		return single.ClashTemplate
	case service.ClientTemplateSingbox:
		return single.SingboxTemplate
	case service.ClientTemplateJSON:
		return single.JsonTemplate
	}
	return ""
}

// effectiveTemplate returns the pin when one applies, else the
// service's global template.
func (s *SubService) pinOrGlobalTemplate(global string, inbounds []*model.Inbound, format service.ClientTemplateFormat) string {
	if pin := s.hostPinTemplate(inbounds, format); strings.TrimSpace(pin) != "" {
		return pin
	}
	return global
}

// renderClientTemplate renders the format's template for one document, or
// returns builtin unchanged when no template applies or rendering fails.
func renderClientTemplate(format service.ClientTemplateFormat, text string, ctx service.ClientTemplateContext, builtin string) string {
	if strings.TrimSpace(text) == "" {
		return builtin
	}
	out, err := service.RenderClientTemplate(format, text, ctx)
	if err != nil {
		logger.Error("sub:", format, "client template render failed, serving built-in output:", err)
		return builtin
	}
	return out
}
