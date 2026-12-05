package sub

import (
	"strings"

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
// The fork also had per-host template pins; v3's Host model carries no
// pin fields, so only the global per-format templates apply here.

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
