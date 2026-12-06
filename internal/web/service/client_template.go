package service

import (
	"bytes"
	"encoding/json"
	"fmt"
	htmltemplate "html/template"
	"strings"
	"text/template"

	yaml "github.com/goccy/go-yaml"
)

// Per-format whole-document client templates (§6, ported from the fork's
// web/service/client_template.go — see that file for the design notes).
//
// A template is a Go text/template that renders the WHOLE subscription
// document. It never generates entries: the panel's generators produce the
// per-client entries exactly as before, and the template receives them as
// pre-rendered fragments (ClientTemplateContext) to wrap in its own shell.
// An empty template means the built-in generator, byte-identical.
//
// Validation happens TWICE, deliberately:
//   - at SAVE (ValidateClientTemplate, called from UpdateAllSetting): the
//     template is rendered against a sample context and the output must
//     parse for its format, or the save is rejected;
//   - at REQUEST time (the sub package re-renders through
//     RenderClientTemplate): a value corrupted by a direct DB edit falls
//     back to the built-in document. A template must never break a
//     subscription.

// ClientTemplateFormat names one templatable subscription format.
type ClientTemplateFormat string

const (
	ClientTemplateClash   ClientTemplateFormat = "clash"
	ClientTemplateSingbox ClientTemplateFormat = "singbox"
	ClientTemplateJSON    ClientTemplateFormat = "json"
)

// MaxClientTemplateBytes caps a stored document template.
const MaxClientTemplateBytes = 256 * 1024

// MaxSubPageTemplateBytes caps the in-panel subscription page template.
const MaxSubPageTemplateBytes = 256 * 1024

// ClientTemplateContext is the documented variable set every client
// template renders against.
//
//	{{ .Email }} {{ .Remark }} {{ .SubID }} {{ .Host }}
//	{{ .Up }} {{ .Down }} {{ .Total }} {{ .Used }} {{ .Remaining }}
//	{{ .Expire }} (unix seconds) {{ .ExpireMs }}
//	{{ .SubURL }} {{ .ClashURL }} {{ .SingboxURL }} {{ .JsonURL }}
//
// Clash fragments (YAML text): {{ .Proxies }}, {{ .ProxyGroups }},
// {{ .Rules }}, {{ .ProxyNames }}.
// sing-box fragments (JSON text): {{ .Outbounds }}, {{ .ProxyOutbounds }}.
// Xray-JSON fragments: {{ .Configs }}, {{ .Config }}.
// {{ .Entries }} aliases the format's main fragment.
// Functions: {{ indent 2 .Proxies }}, {{ json .ProxyNames }}.
type ClientTemplateContext struct {
	Email     string
	Remark    string
	SubID     string
	Host      string
	Up        int64
	Down      int64
	Total     int64
	Used      int64
	Remaining int64
	Expire    int64
	ExpireMs  int64

	// OpenVPN Phase 4: the emergency pool, for templates that render
	// it. All zero when the client holds no emergency quota.
	EmergencyTotal     int64
	EmergencyUsed      int64
	EmergencyRemaining int64

	SubURL     string
	ClashURL   string
	SingboxURL string
	JsonURL    string

	Proxies     string
	ProxyGroups string
	Rules       string
	ProxyNames  []string

	Outbounds      string
	ProxyOutbounds string

	Configs string
	Config  string

	Entries string
}

func clientTemplateFuncs() template.FuncMap {
	return template.FuncMap{
		"indent": func(spaces int, s string) string {
			if spaces <= 0 || s == "" {
				return s
			}
			pad := strings.Repeat(" ", spaces)
			lines := strings.Split(s, "\n")
			for i, line := range lines {
				if line != "" {
					lines[i] = pad + line
				}
			}
			return strings.Join(lines, "\n")
		},
		"json": func(v any) (string, error) {
			b, err := json.Marshal(v)
			if err != nil {
				return "", err
			}
			return string(b), nil
		},
	}
}

// RenderClientTemplate renders one template against ctx and verifies the
// output parses for its format. Any failure is an error; the caller falls
// back to the built-in document.
func RenderClientTemplate(format ClientTemplateFormat, text string, ctx ClientTemplateContext) (string, error) {
	if len(text) > MaxClientTemplateBytes {
		return "", fmt.Errorf("client template: %d bytes exceeds the %d byte limit", len(text), MaxClientTemplateBytes)
	}
	tmpl, err := template.New(string(format)).Funcs(clientTemplateFuncs()).Option("missingkey=error").Parse(text)
	if err != nil {
		return "", fmt.Errorf("client template (%s): %w", format, err)
	}
	var buf bytes.Buffer
	if err := tmpl.Execute(&buf, ctx); err != nil {
		return "", fmt.Errorf("client template (%s): %w", format, err)
	}
	out := buf.String()
	if err := ValidateClientTemplateOutput(format, out); err != nil {
		return "", err
	}
	return out, nil
}

// ValidateClientTemplateOutput checks a rendered document parses for its
// format: a YAML mapping for Clash, JSON (object or array) for sing-box
// and Xray-JSON.
func ValidateClientTemplateOutput(format ClientTemplateFormat, out string) error {
	if strings.TrimSpace(out) == "" {
		return fmt.Errorf("client template (%s): rendered output is empty", format)
	}
	switch format {
	case ClientTemplateClash:
		var doc map[string]any
		if err := yaml.Unmarshal([]byte(out), &doc); err != nil {
			return fmt.Errorf("client template (clash): rendered output is not valid YAML: %w", err)
		}
		if doc == nil {
			return fmt.Errorf("client template (clash): rendered output is not a YAML mapping")
		}
		return nil
	case ClientTemplateSingbox, ClientTemplateJSON:
		var doc any
		if err := json.Unmarshal([]byte(out), &doc); err != nil {
			return fmt.Errorf("client template (%s): rendered output is not valid JSON: %w", format, err)
		}
		switch doc.(type) {
		case map[string]any, []any:
			return nil
		}
		return fmt.Errorf("client template (%s): rendered output must be a JSON object or array", format)
	default:
		return fmt.Errorf("client template: unknown format %q", format)
	}
}

// SampleClientTemplateContext is the dummy context save-time validation
// renders against: one plausible entry per format, marker identity and
// traffic figures.
func SampleClientTemplateContext(format ClientTemplateFormat) ClientTemplateContext {
	ctx := ClientTemplateContext{
		Email:      "sample@example.com",
		Remark:     "SAMPLE",
		SubID:      "sample-sub-id",
		Host:       "panel.example",
		Up:         1024,
		Down:       2048,
		Total:      10737418240,
		Expire:     1893456000,
		ExpireMs:   1893456000000,
		SubURL:     "https://panel.example/sub/sample-sub-id",
		ClashURL:   "https://panel.example/clash/sample-sub-id",
		SingboxURL: "https://panel.example/singbox/sample-sub-id",
		JsonURL:    "https://panel.example/json/sample-sub-id",
	}
	ctx.Used = ctx.Up + ctx.Down
	ctx.Remaining = ctx.Total - ctx.Used
	switch format {
	case ClientTemplateClash:
		ctx.Proxies = "- name: SAMPLE\n  type: vless\n  server: panel.example\n  port: 8443\n  udp: true\n  uuid: 11111111-1111-1111-1111-111111111111"
		ctx.ProxyGroups = "- name: PROXY\n  type: select\n  proxies:\n    - SAMPLE\n    - DIRECT"
		ctx.Rules = "- MATCH,PROXY"
		ctx.ProxyNames = []string{"SAMPLE"}
		ctx.Entries = ctx.Proxies
	case ClientTemplateSingbox:
		proxy := `{"type":"vless","tag":"SAMPLE","server":"panel.example","server_port":8443,"uuid":"11111111-1111-1111-1111-111111111111"}`
		ctx.ProxyOutbounds = "[" + proxy + "]"
		ctx.Outbounds = `[{"type":"selector","tag":"proxy","outbounds":["SAMPLE","direct"],"default":"SAMPLE"},` + proxy + `,{"type":"direct","tag":"direct"}]`
		ctx.Entries = ctx.ProxyOutbounds
	case ClientTemplateJSON:
		cfg := `{"remarks":"SAMPLE","outbounds":[{"protocol":"vless","tag":"proxy","settings":{"vnext":[{"address":"panel.example","port":8443,"users":[{"id":"11111111-1111-1111-1111-111111111111","email":"sample@example.com"}]}]}}]}`
		ctx.Configs = cfg
		ctx.Config = cfg
		ctx.Entries = cfg
	}
	return ctx
}

// ValidateClientTemplate is the save-time gate: empty is always valid (it
// means the built-in generator); a non-empty template must render against
// the sample context and produce a parseable document for its format.
func ValidateClientTemplate(format ClientTemplateFormat, text string) error {
	if strings.TrimSpace(text) == "" {
		return nil
	}
	_, err := RenderClientTemplate(format, text, SampleClientTemplateContext(format))
	return err
}

// ValidateSubPageTemplate is the save-time gate for the in-panel
// subscription page template: it must at least parse as an html/template.
// (Execution failures at request time fall back to the built-in page.)
func ValidateSubPageTemplate(text string) error {
	if strings.TrimSpace(text) == "" {
		return nil
	}
	if len(text) > MaxSubPageTemplateBytes {
		return fmt.Errorf("subscription page template: %d bytes exceeds the %d byte limit", len(text), MaxSubPageTemplateBytes)
	}
	if _, err := htmltemplate.New("subpage-panel").Parse(text); err != nil {
		return fmt.Errorf("subscription page template: %w", err)
	}
	return nil
}
