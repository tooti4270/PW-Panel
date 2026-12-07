package service

import (
	"crypto/tls"
	"crypto/x509"
	"encoding/pem"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"github.com/tooti4270/pw-panel/v3/internal/config"
)

// CertFileInfo describes one configured TLS certificate file for the
// Settings → SSL tab (Rebecca's SSL tab lists certificate status the
// same way). Times are unix milliseconds.
type CertFileInfo struct {
	Path      string   `json:"path"`
	Exists    bool     `json:"exists"`
	Subject   string   `json:"subject"`
	Issuer    string   `json:"issuer"`
	NotBefore int64    `json:"notBefore"`
	NotAfter  int64    `json:"notAfter"`
	DaysLeft  int      `json:"daysLeft"`
	DNSNames  []string `json:"dnsNames"`
	Error     string   `json:"error,omitempty"`
}

// PanelCertStatus pairs the panel (web) and subscription certificates.
type PanelCertStatus struct {
	Web CertFileInfo `json:"web"`
	Sub CertFileInfo `json:"sub"`
}

func parseCertFileInfo(path string) CertFileInfo {
	info := CertFileInfo{Path: path}
	if path == "" {
		info.Error = "not configured"
		return info
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		info.Error = err.Error()
		return info
	}
	info.Exists = true
	for {
		var block *pem.Block
		block, raw = pem.Decode(raw)
		if block == nil {
			break
		}
		if block.Type != "CERTIFICATE" {
			continue
		}
		cert, err := x509.ParseCertificate(block.Bytes)
		if err != nil {
			info.Error = err.Error()
			return info
		}
		info.Subject = cert.Subject.String()
		info.Issuer = cert.Issuer.String()
		info.NotBefore = cert.NotBefore.UnixMilli()
		info.NotAfter = cert.NotAfter.UnixMilli()
		info.DaysLeft = int(time.Until(cert.NotAfter).Hours() / 24)
		info.DNSNames = cert.DNSNames
		return info
	}
	info.Error = "no certificate found in file"
	return info
}

// CertStatus reports the state of the configured panel and subscription
// certificate files.
func (s *SettingService) CertStatus() PanelCertStatus {
	webCert, _ := s.getString("webCertFile")
	subCert, _ := s.GetSubCertFile()
	return PanelCertStatus{
		Web: parseCertFileInfo(webCert),
		Sub: parseCertFileInfo(subCert),
	}
}

// SaveSubCertificate validates a PEM cert/key pair and stores it as the
// subscription server's certificate in a managed directory next to the
// database, then points subCertFile/subKeyFile at the stored files. The
// sub server binds its certificate at startup, so the change applies on
// the next panel restart. Returns the stored paths.
func (s *SettingService) SaveSubCertificate(certPEM, keyPEM []byte) (string, string, error) {
	if _, err := tls.X509KeyPair(certPEM, keyPEM); err != nil {
		return "", "", fmt.Errorf("invalid certificate/key pair: %w", err)
	}
	block, _ := pem.Decode(certPEM)
	if block == nil || block.Type != "CERTIFICATE" {
		return "", "", errors.New("no certificate found in the uploaded file")
	}
	if _, err := x509.ParseCertificate(block.Bytes); err != nil {
		return "", "", fmt.Errorf("unparsable certificate: %w", err)
	}
	dir := filepath.Join(filepath.Dir(config.GetDBPath()), "cert")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", "", err
	}
	certPath := filepath.Join(dir, "sub.crt")
	keyPath := filepath.Join(dir, "sub.key")
	if err := os.WriteFile(certPath, certPEM, 0o644); err != nil {
		return "", "", err
	}
	if err := os.WriteFile(keyPath, keyPEM, 0o600); err != nil {
		return "", "", err
	}
	if err := s.SetSubCertFile(certPath); err != nil {
		return "", "", err
	}
	if err := s.SetSubKeyFile(keyPath); err != nil {
		return "", "", err
	}
	return certPath, keyPath, nil
}
