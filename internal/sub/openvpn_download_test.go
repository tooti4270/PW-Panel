package sub

// OpenVPN subscription-page delivery: the page (and ?format=info) carries
// one .ovpn download entry per enabled OpenVPN inbound the subscription's
// clients are attached to, so an OpenVPN-only subscription finally has
// something to download. The raw subscription body is untouched.

import (
	"strconv"
	"testing"

	"github.com/tooti4270/pw-panel/v3/internal/database"
	"github.com/tooti4270/pw-panel/v3/internal/database/model"
)

func seedDownloadSub(t *testing.T, subId, email string, protocols ...model.Protocol) []int {
	t.Helper()
	db := database.GetDB()
	rec := &model.ClientRecord{Email: email, SubID: subId, Enable: true}
	if err := db.Create(rec).Error; err != nil {
		t.Fatalf("seed client: %v", err)
	}
	ids := make([]int, 0, len(protocols))
	for i, p := range protocols {
		ib := &model.Inbound{UserId: 1, Remark: "dl-in", Enable: true, Port: 31200 + i,
			Protocol: p, Settings: `{"clients":[]}`, StreamSettings: `{}`, Tag: "dl-" + subId + string(rune('a'+i))}
		if err := db.Create(ib).Error; err != nil {
			t.Fatalf("seed inbound: %v", err)
		}
		if err := db.Create(&model.ClientInbound{ClientId: rec.Id, InboundId: ib.Id}).Error; err != nil {
			t.Fatalf("seed link: %v", err)
		}
		ids = append(ids, ib.Id)
	}
	return ids
}

func TestOpenVPNDownloadsOpenVPNOnly(t *testing.T) {
	initSubDB(t)
	ids := seedDownloadSub(t, "ovpn-sub", "ovpn@x", model.OpenVPN)
	s := &SubService{}
	dls := s.openVPNDownloads("ovpn-sub", "http://ui.example:2096/sub/ovpn-sub")
	if len(dls) != 1 {
		t.Fatalf("downloads = %v, want exactly one entry", dls)
	}
	if dls[0].InboundID != ids[0] || dls[0].Remark != "dl-in" {
		t.Fatalf("entry = %+v, want inbound %d remark dl-in", dls[0], ids[0])
	}
	want := "http://ui.example:2096/sub/ovpn-sub/openvpn/" + strconv.Itoa(ids[0])
	if dls[0].URL != want {
		t.Fatalf("URL = %q, want %q", dls[0].URL, want)
	}
}

func TestOpenVPNDownloadsMixedClient(t *testing.T) {
	initSubDB(t)
	ids := seedDownloadSub(t, "mix-sub", "mix@x", model.VLESS, model.OpenVPN)
	s := &SubService{}
	dls := s.openVPNDownloads("mix-sub", "http://ui.example:2096/sub/mix-sub")
	if len(dls) != 1 || dls[0].InboundID != ids[1] {
		t.Fatalf("downloads = %v, want only the OpenVPN inbound %d", dls, ids[1])
	}
}

func TestOpenVPNDownloadsSkipsDisabledAndNonOpenVPN(t *testing.T) {
	initSubDB(t)
	seedDownloadSub(t, "vless-sub", "vless@x", model.VLESS)
	s := &SubService{}
	if dls := s.openVPNDownloads("vless-sub", "http://ui.example:2096/sub/vless-sub"); len(dls) != 0 {
		t.Fatalf("non-OpenVPN client got downloads: %v", dls)
	}
	// Disabled OpenVPN inbound: the dedicated endpoint 404s for it,
	// so the page must not offer it either.
	db := database.GetDB()
	ib := &model.Inbound{UserId: 1, Remark: "off-in", Enable: false, Port: 31299,
		Protocol: model.OpenVPN, Settings: `{"clients":[]}`, StreamSettings: `{}`, Tag: "dl-off"}
	if err := db.Create(ib).Error; err != nil {
		t.Fatal(err)
	}
	rec := &model.ClientRecord{Email: "off@x", SubID: "off-sub", Enable: true}
	if err := db.Create(rec).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Create(&model.ClientInbound{ClientId: rec.Id, InboundId: ib.Id}).Error; err != nil {
		t.Fatal(err)
	}
	if dls := s.openVPNDownloads("off-sub", "http://ui.example:2096/sub/off-sub"); len(dls) != 0 {
		t.Fatalf("disabled inbound got downloads: %v", dls)
	}
	// Unknown subscription: nothing.
	if dls := s.openVPNDownloads("nope", "http://ui.example:2096/sub/nope"); len(dls) != 0 {
		t.Fatalf("unknown sub got downloads: %v", dls)
	}
}

func TestOpenVPNDownloadsStripsQuery(t *testing.T) {
	initSubDB(t)
	seedDownloadSub(t, "q-sub", "q@x", model.OpenVPN)
	s := &SubService{}
	dls := s.openVPNDownloads("q-sub", "http://ui.example:2096/sub/q-sub?wgDevice=phone")
	if len(dls) != 1 {
		t.Fatalf("downloads = %v", dls)
	}
	if dls[0].URL != "http://ui.example:2096/sub/q-sub/openvpn/"+strconv.Itoa(dls[0].InboundID) {
		t.Fatalf("URL kept the query: %q", dls[0].URL)
	}
}

func TestSubPageContextOpenVPNDownloads(t *testing.T) {
	dls := []OpenVPNDownload{{InboundID: 7, Remark: "ovpn", URL: "http://x/sub/s/openvpn/7"}}
	ctx := (&SUBController{}).subPageContext(PageData{OpenVPNDownloads: dls})
	got, ok := ctx["openvpnDownloads"].([]OpenVPNDownload)
	if !ok || len(got) != 1 || got[0].URL != dls[0].URL {
		t.Fatalf("context downloads = %#v, want the entry", ctx["openvpnDownloads"])
	}
	// Absent — not zeroed — when there is nothing to download, so
	// every other subscription renders byte-identical.
	ctx = (&SUBController{}).subPageContext(PageData{})
	if _, present := ctx["openvpnDownloads"]; present {
		t.Fatal("context must omit openvpnDownloads when there is none")
	}
}
