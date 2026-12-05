package sub

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/json"
	"encoding/pem"
	"math/big"
	"strings"
	"testing"
	"time"

	"github.com/tooti4270/pw-panel/v3/internal/database"
	"github.com/tooti4270/pw-panel/v3/internal/database/model"
)

// selfSignedCertPEM mints a panel-style self-signed certificate
// (CN=localhost, issued by itself) as PEM text lines, the shape the fork
// stores inside tlsSettings.certificates.
func selfSignedCertLines(t *testing.T) []string {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatalf("gen key: %v", err)
	}
	tmpl := &x509.Certificate{
		SerialNumber: big.NewInt(1),
		Subject:      pkix.Name{CommonName: "localhost"},
		NotBefore:    time.Now().Add(-time.Hour),
		NotAfter:     time.Now().Add(24 * time.Hour),
		KeyUsage:     x509.KeyUsageDigitalSignature | x509.KeyUsageCertSign,
		ExtKeyUsage:  []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
		DNSNames:     []string{"localhost"},
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	if err != nil {
		t.Fatalf("create cert: %v", err)
	}
	pemText := string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}))
	return strings.Split(strings.TrimSpace(pemText), "\n")
}

// §6 MASQUE diagnosis/regression: a migrated fork-shaped MASQUE inbound
// (settings clients + address pools; stream tlsSettings carrying ONLY
// alpn and a self-signed certificate — no serverName, no masqueSettings
// serverName) must produce a JSON entry a real client can use: the
// self-signed verdict supplies the cert pin (Xray ≥26 dropped
// allowInsecure) and the certificate's own
// name as the SNI. Before the fix the entry carried neither (and a null
// serverName), so the delivered artefact could not connect.
func TestMasqueForkShapeJsonEntryIsUsable(t *testing.T) {
	initSubDB(t)
	db := database.GetDB()
	certLines, _ := json.Marshal(selfSignedCertLines(t))
	settings := `{"address":["10.14.0.1/24","fd14::1/64"],"clients":[{"email":"mq@example.test","password":"pw-mq","subId":"mqsub","enable":true}],"mtu":0}`
	stream := `{"network":"masque","security":"tls","masqueSettings":{"path":"/.well-known/masque/ip/*/*/"},
		"tlsSettings":{"alpn":["h3"],"certificates":[{"certificate":` + string(certLines) + `,"key":["-----BEGIN EC PRIVATE KEY-----","MHcCAQEEIA==","-----END EC PRIVATE KEY-----"]}]}}`
	in := &model.Inbound{Port: 31011, Protocol: model.MASQUE, Enable: true, Tag: "masque-fs", Remark: "masque", Settings: settings, StreamSettings: stream}
	if err := db.Create(in).Error; err != nil {
		t.Fatalf("create inbound: %v", err)
	}
	rec := &model.ClientRecord{Email: "mq@example.test", SubID: "mqsub", Password: "pw-mq", Enable: true}
	if err := db.Create(rec).Error; err != nil {
		t.Fatalf("create client: %v", err)
	}
	if err := db.Create(&model.ClientInbound{ClientId: rec.Id, InboundId: in.Id}).Error; err != nil {
		t.Fatalf("create link: %v", err)
	}

	out, _, err := NewSubJsonService("", "", "", "", NewSubService("")).GetJson("mqsub", "sub.example.com", false)
	if err != nil {
		t.Fatalf("GetJson: %v", err)
	}
	var cfg struct {
		Outbounds []struct {
			Protocol       string         `json:"protocol"`
			StreamSettings map[string]any `json:"streamSettings"`
		} `json:"outbounds"`
	}
	if err := json.Unmarshal([]byte(out), &cfg); err != nil {
		t.Fatalf("parse delivered JSON: %v", err)
	}
	var found bool
	for _, o := range cfg.Outbounds {
		if o.Protocol != "masque" {
			continue
		}
		found = true
		tls, _ := o.StreamSettings["tlsSettings"].(map[string]any)
		pinStr, _ := tls["pinnedPeerCertSha256"].(string)
		if len(pinStr) != 64 {
			t.Fatalf("masque tlsSettings = %v, want a pinnedPeerCertSha256 from the self-signed verdict", tls)
		}
		if _, hasAI := tls["allowInsecure"]; hasAI {
			t.Fatalf("masque tlsSettings must not carry allowInsecure (Xray ≥26 rejects it): %v", tls)
		}
		if tls["serverName"] != "localhost" {
			t.Fatalf("masque tlsSettings serverName = %v, want the certificate's name (localhost)", tls["serverName"])
		}
	}
	if !found {
		t.Fatalf("no masque outbound in delivered JSON: %s", out)
	}
}
