package service

import (
	"strings"
	"testing"

	"github.com/tooti4270/pw-panel/v3/internal/database/model"
)

// The pre-form render for a bare {"proto":"udp"} inbound is the
// compatibility contract: the form's defaults must reproduce it
// byte-for-byte so an unedited inbound (e.g. live inbound 193) keeps
// the exact config it has today.
func TestRenderOpenVPNDefaultsUnchanged(t *testing.T) {
	t.Setenv("PWPANEL_BIN_FOLDER", t.TempDir())
	ib := testOpenVPNInbound()
	files, err := renderOpenVPNFiles(ib, "/srv/ovpn", "http://127.0.0.1:2053/openvpn/hook", mustMaterial(t))
	if err != nil {
		t.Fatal(err)
	}
	conf := string(files["server.conf"])
	for _, want := range []string{
		"data-ciphers AES-256-GCM:AES-128-GCM\n",
		"cipher AES-256-GCM\n",
		"auth SHA256\n",
		"keepalive 10 60\n",
		"tls-crypt /srv/ovpn/tc.key\n",
		"push \"redirect-gateway def1 bypass-dhcp\"\n",
		"push \"dhcp-option DNS 1.1.1.1\"\n",
		"push \"dhcp-option DNS 8.8.8.8\"\n",
	} {
		if !strings.Contains(conf, want) {
			t.Errorf("default server.conf missing %q:\n%s", want, conf)
		}
	}
	for _, unwanted := range []string{"tun-mtu", "compress", "client-to-client", "reneg-sec", "data-ciphers-fallback"} {
		if strings.Contains(conf, unwanted) {
			t.Errorf("default server.conf must not contain %q:\n%s", unwanted, conf)
		}
	}
	cfg, err := BuildOpenVPNClientConfig(ib, "203.0.113.10", model.Client{Email: "user@example.test"})
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"data-ciphers AES-256-GCM:AES-128-GCM\n", "cipher AES-256-GCM\n", "auth SHA256\n", "<tls-crypt>"} {
		if !strings.Contains(cfg, want) {
			t.Errorf("default profile missing %q:\n%s", want, cfg)
		}
	}
	if strings.Contains(cfg, "tun-mtu") || strings.Contains(cfg, "FRIENDLY_NAME") {
		t.Errorf("default profile gained optional lines:\n%s", cfg)
	}
}

func TestRenderOpenVPNFormFields(t *testing.T) {
	t.Setenv("PWPANEL_BIN_FOLDER", t.TempDir())
	reneg := 3600
	ib := testOpenVPNInbound()
	ib.Settings = `{"proto":"udp","dns1":"178.22.122.100","dns2":"185.51.200.2","mtu":1400,` +
		`"cipherMode":"custom","ciphers":["AES-128-GCM","AES-256-CBC"],"authDigest":"SHA512",` +
		`"compression":"lz4-v2","clientToClient":true,"keepalivePing":15,"keepaliveRestart":90,` +
		`"renegSec":3600,"friendlyName":"My VPN"}`
	_ = reneg
	files, err := renderOpenVPNFiles(ib, "/srv/ovpn", "http://127.0.0.1:2053/openvpn/hook", mustMaterial(t))
	if err != nil {
		t.Fatal(err)
	}
	conf := string(files["server.conf"])
	for _, want := range []string{
		"tun-mtu 1400\n",
		"push \"dhcp-option DNS 178.22.122.100\"\n",
		"push \"dhcp-option DNS 185.51.200.2\"\n",
		"data-ciphers AES-128-GCM:AES-256-CBC\n",
		"cipher AES-128-GCM\n",
		"data-ciphers-fallback AES-256-CBC\n",
		"auth SHA512\n",
		"compress lz4-v2\n",
		"push \"compress lz4-v2\"\n",
		"client-to-client\n",
		"keepalive 15 90\n",
		"reneg-sec 3600\n",
	} {
		if !strings.Contains(conf, want) {
			t.Errorf("server.conf missing %q:\n%s", want, conf)
		}
	}
	if strings.Contains(conf, "dhcp-option DNS 1.1.1.1") {
		t.Errorf("custom DNS leaked the default:\n%s", conf)
	}
	cfg, err := BuildOpenVPNClientConfig(ib, "203.0.113.10", model.Client{Email: "user@example.test"})
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		"tun-mtu 1400\n", "data-ciphers AES-128-GCM:AES-256-CBC\n", "auth SHA512\n",
		"compress lz4-v2\n", "setenv FRIENDLY_NAME \"My VPN\"\n",
	} {
		if !strings.Contains(cfg, want) {
			t.Errorf("profile missing %q:\n%s", want, cfg)
		}
	}
}

func TestRenderOpenVPNTLSCryptOffAndRedirectOff(t *testing.T) {
	t.Setenv("PWPANEL_BIN_FOLDER", t.TempDir())
	ib := testOpenVPNInbound()
	ib.Settings = `{"proto":"udp","tlsCryptEnable":false,"redirectGateway":false}`
	files, err := renderOpenVPNFiles(ib, "/srv/ovpn", "http://127.0.0.1:2053/openvpn/hook", mustMaterial(t))
	if err != nil {
		t.Fatal(err)
	}
	conf := string(files["server.conf"])
	if strings.Contains(conf, "tls-crypt") {
		t.Errorf("tls-crypt off must drop the server directive:\n%s", conf)
	}
	if strings.Contains(conf, "redirect-gateway") {
		t.Errorf("redirect off must drop the push:\n%s", conf)
	}
	cfg, err := BuildOpenVPNClientConfig(ib, "203.0.113.10", model.Client{Email: "user@example.test"})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(cfg, "<tls-crypt>") {
		t.Errorf("tls-crypt off must drop the profile block:\n%s", cfg)
	}
}

func TestParseOpenVPNPush(t *testing.T) {
	log := "PUSH: Received control message: 'PUSH_REPLY,redirect-gateway def1 bypass-dhcp,dhcp-option DNS 178.22.122.100,dhcp-option DNS 185.51.200.2,route-gateway 10.80.7.1,ifconfig 10.80.7.2 255.255.255.0'"
	dns, redirect := parseOpenVPNPush(log)
	if !redirect {
		t.Error("redirect-gateway not detected")
	}
	if len(dns) != 2 || dns[0] != "178.22.122.100" || dns[1] != "185.51.200.2" {
		t.Errorf("dns = %v", dns)
	}
}

func TestOpenVPNCipherFiltering(t *testing.T) {
	st := openvpnSettings{Ciphers: []string{"bogus-cipher", "aes-128-gcm", "AES-128-GCM"}}
	got := st.cipherList()
	if len(got) != 1 || got[0] != "AES-128-GCM" {
		t.Errorf("cipherList = %v", got)
	}
	st = openvpnSettings{Ciphers: []string{"bogus"}}
	if got := st.cipherList(); len(got) != 2 || got[0] != "AES-256-GCM" {
		t.Errorf("cipherList fallback = %v", got)
	}
}
