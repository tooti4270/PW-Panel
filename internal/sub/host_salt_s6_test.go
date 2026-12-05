package sub

import (
	"strings"
	"testing"

	"github.com/tooti4270/pw-panel/v3/internal/database"
	"github.com/tooti4270/pw-panel/v3/internal/database/model"
)

// §6: the salt is minted once per client record, persisted, and stable
// across requests; "*" in a host address expands to it.
func TestHostSaltMintedOnceAndExpands(t *testing.T) {
	initSubDB(t)
	db := database.GetDB()
	rec := &model.ClientRecord{Email: "salt@example.test", SubID: "saltsub", Enable: true}
	if err := db.Create(rec).Error; err != nil {
		t.Fatalf("create client: %v", err)
	}
	s1 := &SubService{}
	s1.PrepareForRequest("sub.example.com")
	s1.ensureHostSalt("saltsub")
	if s1.hostSaltValue == "" {
		t.Fatal("salt not minted")
	}
	s2 := &SubService{}
	s2.PrepareForRequest("sub.example.com")
	s2.ensureHostSalt("saltsub")
	if s2.hostSaltValue != s1.hostSaltValue {
		t.Fatalf("salt not stable: %q vs %q", s1.hostSaltValue, s2.hostSaltValue)
	}
	var stored model.ClientRecord
	if err := db.First(&stored, rec.Id).Error; err != nil || stored.HostSalt != s1.hostSaltValue {
		t.Fatalf("stored salt = %q err %v", stored.HostSalt, err)
	}
	h := &model.Host{Id: 7, Address: "node-*.example.com"}
	if got := s1.expandHostField(h, "address", h.Address); got != "node-"+s1.hostSaltValue+".example.com" {
		t.Fatalf("expanded = %q", got)
	}
}

// §6: two different clients get distinct salted addresses.
func TestHostSaltDistinctPerClient(t *testing.T) {
	initSubDB(t)
	db := database.GetDB()
	for _, sub := range []string{"sub-a", "sub-b"} {
		if err := db.Create(&model.ClientRecord{Email: sub + "@example.test", SubID: sub, Enable: true}).Error; err != nil {
			t.Fatalf("create: %v", err)
		}
	}
	h := &model.Host{Id: 9, Address: "*.example.com"}
	got := map[string]bool{}
	for _, sub := range []string{"sub-a", "sub-b"} {
		s := &SubService{}
		s.PrepareForRequest("sub.example.com")
		s.ensureHostSalt(sub)
		got[s.expandHostField(h, "address", h.Address)] = true
	}
	if len(got) != 2 {
		t.Fatalf("salted addresses not distinct: %v", got)
	}
}

// §6: custom vars expand in host fields and are consulted as fallback
// vars by the remark engine; built-in tokens win.
func TestHostCustomVarsExpandAndFallback(t *testing.T) {
	initSubDB(t)
	s := &SubService{}
	s.PrepareForRequest("sub.example.com")
	s.hostCustomVarsMap = parseHostCustomVars("REGION=eu-west\n# comment\nBROKEN LINE\nEMAIL=impostor@example.test")
	h := &model.Host{Id: 3, Address: "{REGION}.example.com"}
	if got := s.expandHostField(h, "address", h.Address); got != "eu-west.example.com" {
		t.Fatalf("expanded = %q", got)
	}
	ctx := remarkContext{client: model.Client{Email: "real@example.test"}, customVars: s.hostCustomVars()}
	if v := remarkVarValue("REGION", ctx); v != "eu-west" {
		t.Fatalf("custom var fallback = %q", v)
	}
	if v := remarkVarValue("EMAIL", ctx); v != "real@example.test" {
		t.Fatalf("built-in must win over custom var, got %q", v)
	}
}

// §6 rotation: sticky picks are identical across calls and formats
// (same request state or not — the hash is the state), random picks stay
// inside the pool, single values pass through byte-identical.
func TestHostRotationStickyAndRandom(t *testing.T) {
	initSubDB(t)
	s := &SubService{}
	s.PrepareForRequest("sub.example.com")
	s.hostIdentity = "rot@example.test"
	sticky := &model.Host{Id: 42, RotationMode: "sticky", RotationTTLMinutes: 60}
	pool := "a.example.com,b.example.com,c.example.com"
	first := s.pickPool(sticky, "address", pool)
	for i := 0; i < 5; i++ {
		s2 := &SubService{}
		s2.PrepareForRequest("sub.example.com")
		s2.hostIdentity = "rot@example.test"
		if got := s2.pickPool(sticky, "address", pool); got != first {
			t.Fatalf("sticky pick drifted: %q vs %q", got, first)
		}
	}
	random := &model.Host{Id: 43, RotationMode: "random"}
	for i := 0; i < 20; i++ {
		s3 := &SubService{}
		s3.PrepareForRequest("sub.example.com")
		got := s3.pickPool(random, "address", pool)
		if !strings.HasSuffix(got, ".example.com") || !strings.Contains(pool, got) {
			t.Fatalf("random pick outside pool: %q", got)
		}
	}
	plain := &model.Host{Id: 44}
	if got := s.pickPool(plain, "address", "single.example.com"); got != "single.example.com" {
		t.Fatalf("single value changed: %q", got)
	}
}

// §6 verdict: self-signed cert → true with the cert name; a CA-shaped
// (issuer != subject) cert and garbage → false.
func TestTlsSelfSignedVerdict(t *testing.T) {
	lines := selfSignedCertLines(t)
	tlsSettings := map[string]any{"certificates": []any{map[string]any{"certificate": lines}}}
	ok, name := tlsSelfSigned(tlsSettings)
	if !ok || name != "localhost" {
		t.Fatalf("verdict = %v name %q", ok, name)
	}
	if ok, _ := tlsSelfSigned(map[string]any{"certificates": []any{map[string]any{"certificate": []string{"not a pem"}}}}); ok {
		t.Fatal("unreadable cert must be treated as genuine")
	}
	if ok, _ := tlsSelfSigned(nil); ok {
		t.Fatal("nil tlsSettings must be genuine")
	}
}

// §6/§3h: REALITY public key resolution order — stored settings value,
// top-level value, derivation from the private key.
func TestRealityPublicKeyResolution(t *testing.T) {
	priv, pub := realityKeyPair(t)
	if got := realityPublicKey(map[string]any{"privateKey": priv}); got != pub {
		t.Fatalf("derived = %q want %q", got, pub)
	}
	if got := realityPublicKey(map[string]any{"settings": map[string]any{"publicKey": "stored"}, "privateKey": priv}); got != "stored" {
		t.Fatalf("stored must win, got %q", got)
	}
	if got := realityPublicKey(map[string]any{"publicKey": "top", "privateKey": priv}); got != "top" {
		t.Fatalf("top-level must win over derivation, got %q", got)
	}
	if got := realityPublicKey(nil); got != "" {
		t.Fatalf("nil must be empty, got %q", got)
	}
}
