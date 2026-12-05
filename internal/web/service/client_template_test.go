package service

import (
	"strings"
	"testing"
)

// §6: save-time validation accepts a well-formed template per format and
// refuses ones that cannot render a parseable document.
func TestValidateClientTemplate(t *testing.T) {
	good := map[ClientTemplateFormat]string{
		ClientTemplateClash:   "proxies:\n{{ indent 2 .Proxies }}\nrules:\n{{ indent 2 .Rules }}\n",
		ClientTemplateSingbox: `{"outbounds":{{ .Outbounds }}}`,
		ClientTemplateJSON:    `{{ .Configs }}`,
	}
	for format, text := range good {
		if err := ValidateClientTemplate(format, text); err != nil {
			t.Fatalf("%s good template refused: %v", format, err)
		}
	}
	bad := map[ClientTemplateFormat]string{
		ClientTemplateClash:   "proxies: [unclosed",
		ClientTemplateSingbox: `{"outbounds": }`,
		ClientTemplateJSON:    `{"x":{{ .MissingField }}}`,
	}
	for format, text := range bad {
		if err := ValidateClientTemplate(format, text); err == nil {
			t.Fatalf("%s broken template accepted", format)
		}
	}
	if err := ValidateClientTemplate(ClientTemplateClash, ""); err != nil {
		t.Fatalf("empty template must be valid (built-in): %v", err)
	}
	if err := ValidateClientTemplate(ClientTemplateClash, strings.Repeat("x", MaxClientTemplateBytes+1)); err == nil {
		t.Fatal("oversize template accepted")
	}
}

// §6: the sub-page template gate accepts parseable html/template only.
func TestValidateSubPageTemplate(t *testing.T) {
	if err := ValidateSubPageTemplate(`<html><body>{{ .subUrl }}</body></html>`); err != nil {
		t.Fatalf("good page template refused: %v", err)
	}
	if err := ValidateSubPageTemplate(`<html>{{ .subUrl </html>`); err == nil {
		t.Fatal("broken page template accepted")
	}
	if err := ValidateSubPageTemplate(""); err != nil {
		t.Fatalf("empty page template must be valid: %v", err)
	}
}
