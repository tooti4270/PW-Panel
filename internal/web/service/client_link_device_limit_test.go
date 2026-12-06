package service

import (
	"testing"

	"github.com/tooti4270/pw-panel/v3/internal/database"
	"github.com/tooti4270/pw-panel/v3/internal/database/model"
)

func wgDeviceLimitOf(t *testing.T, email string) int {
	t.Helper()
	var rec model.ClientRecord
	if err := database.GetDB().Where("email = ?", email).First(&rec).Error; err != nil {
		t.Fatalf("record %q: %v", email, err)
	}
	return rec.WgDeviceLimit
}

func recordOf(t *testing.T, email string) model.ClientRecord {
	t.Helper()
	var rec model.ClientRecord
	if err := database.GetDB().Where("email = ?", email).First(&rec).Error; err != nil {
		t.Fatalf("record %q: %v", email, err)
	}
	return rec
}

// A client with no WireGuard inbound has no owner for WgDeviceLimit, so the
// client form's edit — fanned out over the client's own inbounds — must
// persist after creation, and the OpenVPN cap fallback must read the new
// value. Before the fix every non-WireGuard sync reverted the field.
func TestWgDeviceLimitEditableWithoutWireguardInbound(t *testing.T) {
	t.Run("openvpn form edit", func(t *testing.T) {
		setupBulkDB(t)
		cs := &ClientService{}
		is := &InboundService{}

		created := model.Client{Email: "ovpn-only@x", Password: "pw-1", Enable: true, WgDeviceLimit: 1}
		ib := mkInbound(t, 23101, model.OpenVPN, clientsSettings(t, []model.Client{created}))
		if err := cs.SyncInbound(nil, ib.Id, []model.Client{created}); err != nil {
			t.Fatalf("seed SyncInbound: %v", err)
		}
		if got := wgDeviceLimitOf(t, created.Email); got != 1 {
			t.Fatalf("after create WgDeviceLimit = %d, want 1", got)
		}

		// The exact call the client form's fan-out makes for this inbound.
		edited := created
		edited.WgDeviceLimit = 3
		data := &model.Inbound{Id: ib.Id, Settings: clientsSettings(t, []model.Client{edited})}
		if _, err := cs.UpdateInboundClient(is, data, created.Email); err != nil {
			t.Fatalf("form-shaped UpdateInboundClient: %v", err)
		}
		if got := wgDeviceLimitOf(t, created.Email); got != 3 {
			t.Fatalf("after form edit WgDeviceLimit = %d, want 3 (edit was reverted)", got)
		}
		rec := recordOf(t, created.Email)
		if got := OpenVPNDeviceLimitFor(rec.ToClient()); got != 3 {
			t.Fatalf("OpenVPN fallback cap = %d, want 3 from the edited WgDeviceLimit", got)
		}
	})

	t.Run("vless sync edit", func(t *testing.T) {
		setupBulkDB(t)
		cs := &ClientService{}

		created := model.Client{ID: "22222222-2222-2222-2222-222222222222", Email: "vless-only@x", Enable: true, SubID: "s-vless", WgDeviceLimit: 2}
		ib := mkInbound(t, 23102, model.VLESS, clientsSettings(t, []model.Client{created}))
		if err := cs.SyncInbound(nil, ib.Id, []model.Client{created}); err != nil {
			t.Fatalf("seed SyncInbound: %v", err)
		}
		edited := created
		edited.WgDeviceLimit = 6
		if err := cs.ApplyInboundClientDelta(nil, ib.Id, []model.Client{edited}, nil); err != nil {
			t.Fatalf("edit delta: %v", err)
		}
		if got := wgDeviceLimitOf(t, created.Email); got != 6 {
			t.Fatalf("after edit WgDeviceLimit = %d, want 6 (edit was reverted)", got)
		}
	})
}

// A client that does hold a WireGuard inbound keeps the existing ownership
// semantics: only the (top-ranked) WireGuard inbound's sync may change
// WgDeviceLimit; other inbounds' syncs — OpenVPN or a lower-ranked
// WireGuard — leave it alone.
func TestWgDeviceLimitWireguardOwnershipUnchanged(t *testing.T) {
	setupBulkDB(t)
	cs := &ClientService{}

	wgClient := model.Client{
		Email: "both@x", Enable: true, PublicKey: "pub-both",
		AllowedIPs: []string{"10.0.0.2/32"}, WgDeviceLimit: 2,
	}
	wgIb := mkInbound(t, 23111, model.WireGuard, clientsSettings(t, []model.Client{wgClient}))
	if err := cs.SyncInbound(nil, wgIb.Id, []model.Client{wgClient}); err != nil {
		t.Fatalf("seed WireGuard SyncInbound: %v", err)
	}
	if got := wgDeviceLimitOf(t, wgClient.Email); got != 2 {
		t.Fatalf("after WireGuard create WgDeviceLimit = %d, want 2", got)
	}

	// An OpenVPN sync carrying a different limit must not move the field.
	ovpnClient := model.Client{Email: "both@x", Password: "pw-1", Enable: true, WgDeviceLimit: 9}
	ovpnIb := mkInbound(t, 23112, model.OpenVPN, clientsSettings(t, []model.Client{ovpnClient}))
	if err := cs.SyncInbound(nil, ovpnIb.Id, []model.Client{ovpnClient}); err != nil {
		t.Fatalf("OpenVPN SyncInbound: %v", err)
	}
	if got := wgDeviceLimitOf(t, wgClient.Email); got != 2 {
		t.Fatalf("after OpenVPN sync WgDeviceLimit = %d, want 2 (WireGuard owns the field)", got)
	}

	// A lower-ranked (higher id) WireGuard inbound's sync must not either.
	wgClientLow := wgClient
	wgClientLow.WgDeviceLimit = 7
	wgIbLow := mkInbound(t, 23113, model.WireGuard, clientsSettings(t, []model.Client{wgClientLow}))
	if err := cs.SyncInbound(nil, wgIbLow.Id, []model.Client{wgClientLow}); err != nil {
		t.Fatalf("lower WireGuard SyncInbound: %v", err)
	}
	if got := wgDeviceLimitOf(t, wgClient.Email); got != 2 {
		t.Fatalf("after lower-ranked WireGuard sync WgDeviceLimit = %d, want 2 (outranked)", got)
	}

	// The owning WireGuard inbound's sync still can.
	wgClientEdited := wgClient
	wgClientEdited.WgDeviceLimit = 4
	if err := cs.SyncInbound(nil, wgIb.Id, []model.Client{wgClientEdited}); err != nil {
		t.Fatalf("owner WireGuard SyncInbound: %v", err)
	}
	if got := wgDeviceLimitOf(t, wgClient.Email); got != 4 {
		t.Fatalf("after owner WireGuard sync WgDeviceLimit = %d, want 4", got)
	}
}
