package sub

import (
	"encoding/json"
	"fmt"

	"github.com/tooti4270/pw-panel/v3/internal/util/json_util"
)

type statusNode struct {
	remark  string
	blocked bool
}

func (n statusNode) endpoint() (string, int) {
	if n.blocked {
		// A rejected device must not reach an existing local SOCKS proxy.
		return "192.0.2.1", 1
	}
	return "127.0.0.1", 1080
}

func (n statusNode) link() string {
	address, port := n.endpoint()
	return fmt.Sprintf("socks://%s:%d#%s", address, port, encodeURIComponent(n.remark))
}

func (n statusNode) clashProxy() map[string]any {
	address, port := n.endpoint()
	return map[string]any{
		"name": n.remark, "type": "socks5", "server": address, "port": port,
	}
}

func (n statusNode) outbound() json_util.RawMessage {
	outbound := map[string]any{
		"tag": "proxy", "protocol": "blackhole", "settings": map[string]any{},
	}
	if !n.blocked {
		address, port := n.endpoint()
		outbound["protocol"] = "socks"
		outbound["settings"] = map[string]any{
			"servers": []any{map[string]any{"address": address, "port": port}},
		}
	}
	raw, _ := json.Marshal(outbound)
	return raw
}

// marshalSingboxStatusConfig renders the sing-box form of a status node:
// a minimal but complete, importable config whose only proxy outbound is
// a SOCKS entry tagged with the state's message (expired / depleted /
// disabled), pointing at the same loopback endpoint the links form uses.
// Apps importing it show the message as the proxy name instead of failing
// on an empty body.
func marshalSingboxStatusConfig(remark string) (string, error) {
	address, port := (statusNode{remark: remark}).endpoint()
	config := map[string]any{
		"log": map[string]any{"level": "warn"},
		"dns": map[string]any{
			"servers": []any{map[string]any{"type": "local", "tag": "dns-local"}},
			"final":   "dns-local",
		},
		"inbounds": []any{
			map[string]any{"type": "mixed", "tag": "mixed-in", "listen": "127.0.0.1", "listen_port": 2080},
		},
		"outbounds": []any{
			map[string]any{"type": "selector", "tag": "proxy", "outbounds": []string{remark, "direct"}, "default": remark},
			map[string]any{"type": "socks", "tag": remark, "server": address, "server_port": port, "version": "5"},
			map[string]any{"type": "direct", "tag": "direct"},
		},
		"route": map[string]any{"final": "proxy", "auto_detect_interface": true},
	}
	b, err := json.MarshalIndent(config, "", "  ")
	if err != nil {
		return "", err
	}
	return string(b), nil
}
