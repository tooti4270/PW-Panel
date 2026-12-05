package model

import (
	"encoding/json"
	"slices"
)

// UnmarshalJSON accepts, in addition to this panel's WireGuard client shape
// (privateKey/publicKey/preSharedKey/allowedIPs/wireguardDevices), the
// legacy fork shape a migrated database carries: privKey/pubKey/psk on the
// client, a flat addresses[] list, and a devices[] list of
// {privKey, pubKey, psk} entries paired by index with addresses[]. In the
// legacy shape the client's own keys duplicate devices[0]; the first address
// therefore becomes the primary device's AllowedIPs and the remaining
// devices become additional WireguardDevices, so no peer is lost or doubled.
func (c *Client) UnmarshalJSON(data []byte) error {
	type clientAlias Client
	var alias clientAlias
	if err := json.Unmarshal(data, &alias); err != nil {
		return err
	}
	*c = Client(alias)

	var legacy struct {
		PrivKey   string   `json:"privKey"`
		PubKey    string   `json:"pubKey"`
		Psk       string   `json:"psk"`
		Addresses []string `json:"addresses"`
		Devices   []struct {
			PrivKey string `json:"privKey"`
			PubKey  string `json:"pubKey"`
			Psk     string `json:"psk"`
		} `json:"devices"`
	}
	if err := json.Unmarshal(data, &legacy); err != nil {
		return nil // legacy shape is best-effort; the modern shape already parsed
	}
	if c.PrivateKey == "" {
		c.PrivateKey = legacy.PrivKey
	}
	if c.PublicKey == "" {
		c.PublicKey = legacy.PubKey
	}
	if c.PreSharedKey == "" {
		c.PreSharedKey = legacy.Psk
	}
	if len(c.AllowedIPs) == 0 && len(legacy.Addresses) > 0 {
		c.AllowedIPs = []string{legacy.Addresses[0]}
	}
	if len(c.WireguardDevices) == 0 && len(legacy.Devices) > 1 {
		devices := make([]WireguardDevice, 0, len(legacy.Devices)-1)
		for i, d := range legacy.Devices[1:] {
			device := WireguardDevice{
				Enable:       true,
				PrivateKey:   d.PrivKey,
				PublicKey:    d.PubKey,
				PreSharedKey: d.Psk,
			}
			if idx := i + 1; idx < len(legacy.Addresses) {
				device.AllowedIPs = []string{legacy.Addresses[idx]}
			}
			devices = append(devices, device)
		}
		c.WireguardDevices = devices
	}
	return nil
}

const (
	DefaultWireguardDeviceLimit = 5
	MaxWireguardDevices         = 32
)

// WireguardDevice is an additional peer sharing its client's quota and lifecycle.
// The original client credentials remain the primary device for compatibility.
type WireguardDevice struct {
	Id           string   `json:"id"`
	Name         string   `json:"name"`
	Enable       bool     `json:"enable"`
	PrivateKey   string   `json:"privateKey"`
	PublicKey    string   `json:"publicKey"`
	PreSharedKey string   `json:"preSharedKey,omitempty"`
	AllowedIPs   []string `json:"allowedIPs"`
}

func CloneWireguardDevices(devices []WireguardDevice) []WireguardDevice {
	result := slices.Clone(devices)
	for i := range result {
		result[i].AllowedIPs = slices.Clone(result[i].AllowedIPs)
	}
	return result
}

func EffectiveWireguardDeviceLimit(limit int) int {
	if limit <= 0 {
		return DefaultWireguardDeviceLimit
	}
	return limit
}

// WireguardClients expands enabled peers while retaining parent attribution.
// Callers enforce the parent client's enable and traffic/expiry limits.
func WireguardClients(c Client) []Client {
	devices := c.WireguardDevices
	c.WireguardDevices = nil
	clients := []Client{c}
	for _, device := range devices {
		if !device.Enable {
			continue
		}
		peer := c
		peer.PrivateKey = device.PrivateKey
		peer.PublicKey = device.PublicKey
		peer.PreSharedKey = device.PreSharedKey
		peer.AllowedIPs = slices.Clone(device.AllowedIPs)
		clients = append(clients, peer)
	}
	return clients
}

func WireguardPeersFromClient(c Client) []any {
	clients := WireguardClients(c)
	peers := make([]any, 0, len(clients))
	for _, client := range clients {
		peers = append(peers, WireguardPeerFromClient(client))
	}
	return peers
}

// WireguardAllowedIPs includes disabled devices because their IPs stay reserved.
func WireguardAllowedIPs(c Client) []string {
	addresses := slices.Clone(c.AllowedIPs)
	for _, device := range c.WireguardDevices {
		addresses = append(addresses, device.AllowedIPs...)
	}
	return addresses
}
