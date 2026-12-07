package service

import (
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"math/big"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/tooti4270/pw-panel/v3/internal/database/dbtest"
)

// mintTestCert returns PEM cert+key for a self-signed certificate with
// the given common name.
func mintTestCert(t *testing.T, cn string) (certPEM, keyPEM []byte) {
	t.Helper()
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatalf("generate key: %v", err)
	}
	tmpl := &x509.Certificate{
		SerialNumber: big.NewInt(1),
		Subject:      pkix.Name{CommonName: cn},
		DNSNames:     []string{cn},
		NotBefore:    time.Now().Add(-time.Hour),
		NotAfter:     time.Now().Add(30 * 24 * time.Hour),
		KeyUsage:     x509.KeyUsageDigitalSignature | x509.KeyUsageKeyEncipherment,
		ExtKeyUsage:  []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	if err != nil {
		t.Fatalf("create cert: %v", err)
	}
	certPEM = pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})
	keyPEM = pem.EncodeToMemory(&pem.Block{Type: "RSA PRIVATE KEY", Bytes: x509.MarshalPKCS1PrivateKey(key)})
	return certPEM, keyPEM
}

func TestParseCertFileInfo(t *testing.T) {
	certPEM, _ := mintTestCert(t, "pw-test.example")
	path := filepath.Join(t.TempDir(), "cert.pem")
	if err := os.WriteFile(path, certPEM, 0o644); err != nil {
		t.Fatal(err)
	}
	info := parseCertFileInfo(path)
	if !info.Exists {
		t.Fatalf("exists = false, error %q", info.Error)
	}
	if !strings.Contains(info.Subject, "pw-test.example") {
		t.Errorf("subject = %q, want the minted CN", info.Subject)
	}
	if info.DaysLeft < 29 || info.DaysLeft > 30 {
		t.Errorf("daysLeft = %d, want ~30", info.DaysLeft)
	}
	if len(info.DNSNames) != 1 || info.DNSNames[0] != "pw-test.example" {
		t.Errorf("dnsNames = %v", info.DNSNames)
	}

	missing := parseCertFileInfo(filepath.Join(t.TempDir(), "nope.pem"))
	if missing.Exists || missing.Error == "" {
		t.Errorf("missing file: %+v", missing)
	}

	badPath := filepath.Join(t.TempDir(), "bad.pem")
	if err := os.WriteFile(badPath, []byte("not a pem"), 0o644); err != nil {
		t.Fatal(err)
	}
	// A present-but-unparseable file reports Exists (it IS configured
	// and on disk) together with the parse error.
	bad := parseCertFileInfo(badPath)
	if !bad.Exists || bad.Error == "" || bad.Subject != "" {
		t.Errorf("garbage file: %+v", bad)
	}
}

func TestSaveSubCertificate(t *testing.T) {
	// SaveSubCertificate stores beside the panel database, whose folder
	// comes from PWPANEL_DB_FOLDER (config.GetDBPath).
	dir := t.TempDir()
	t.Setenv("PWPANEL_DB_FOLDER", dir)
	dbPath := filepath.Join(dir, "pw-panel.db")
	dbtest.InitDB(t, dbPath)
	certPEM, keyPEM := mintTestCert(t, "sub.example")

	var svc SettingService
	certPath, keyPath, err := svc.SaveSubCertificate(certPEM, keyPEM)
	if err != nil {
		t.Fatalf("SaveSubCertificate: %v", err)
	}
	if want := filepath.Join(filepath.Dir(dbPath), "cert", "sub.crt"); certPath != want {
		t.Errorf("certPath = %q, want %q", certPath, want)
	}
	if st, err := os.Stat(keyPath); err != nil || st.Mode().Perm() != 0o600 {
		t.Errorf("key file mode: %v %v", st, err)
	}
	gotCert, err := svc.GetSubCertFile()
	if err != nil || gotCert != certPath {
		t.Errorf("GetSubCertFile = %q, %v", gotCert, err)
	}
	status := svc.CertStatus()
	if !status.Sub.Exists || !strings.Contains(status.Sub.Subject, "sub.example") {
		t.Errorf("CertStatus after save: %+v", status)
	}

	// A mismatched pair is rejected before anything is stored.
	_, otherKey := mintTestCert(t, "other.example")
	if _, _, err := svc.SaveSubCertificate(certPEM, otherKey); err == nil {
		t.Error("mismatched pair accepted")
	}
	// Garbage input is rejected too.
	if _, _, err := svc.SaveSubCertificate([]byte("x"), []byte("y")); err == nil {
		t.Error("garbage pair accepted")
	}
}
