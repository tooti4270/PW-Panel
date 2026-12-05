package sub

// Raw share links for the §4/§5 protocol families, ported from the fork's
// subService generators (§6). v3's GetLink previously had no cases for
// these protocols, so their accounts produced empty lines in the raw
// subscription. Host fan-out for these families rides the document
// formats (Clash/JSON/sing-box endpoint projection); the raw links here
// describe the inbound's own endpoint, matching the fork's no-host path.

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net"
	"net/url"
	"strconv"
	"strings"

	"github.com/tooti4270/pw-panel/v3/internal/database/model"
	"github.com/tooti4270/pw-panel/v3/internal/web/service"
)

// applyFixedTLSParams fills `sni` (and the self-signed verdict's
// allowInsecure) for the protocols whose TLS is not optional (tuic,
// naive, masque). Fork semantics: the skip-verification flag is keyed to
// the cryptographic self-signed verdict on the inbound's certificate,
// never to a settings flag.
func applyFixedTLSParams(stream map[string]any, params map[string]string) {
	tlsSetting, _ := stream["tlsSettings"].(map[string]any)
	if tlsSetting == nil {
		return
	}
	if sniValue, ok := searchKey(tlsSetting, "serverName"); ok {
		if sni, _ := sniValue.(string); sni != "" {
			params["sni"] = sni
		}
	}
	if selfSigned, _ := tlsSelfSigned(tlsSetting); selfSigned {
		params["allowInsecure"] = "1"
	}
}

// genAnytlsLink emits `anytls://<password>@host:port?<stream params>#<remark>`,
// the URI sing-box, mihomo and the NekoBox family import.
func (s *SubService) genAnytlsLink(inbound *model.Inbound, email string) string {
	if inbound.Protocol != model.AnyTLS {
		return ""
	}
	client, ok := s.clientForLink(inbound, email)
	if !ok || client.Password == "" {
		return ""
	}
	address := s.resolveInboundAddress(inbound)
	stream := unmarshalStreamSettings(inbound.StreamSettings)
	userinfo := url.User(client.Password).String()
	streamNetwork, _ := stream["network"].(string)
	params := make(map[string]string)
	params["type"] = streamNetwork
	applyShareNetworkParams(stream, streamNetwork, params)
	if finalmask, ok := stream["finalmask"].(map[string]any); ok {
		applyFinalMaskParams(finalmask, params)
	}
	security, _ := stream["security"].(string)
	switch security {
	case "tls":
		applyShareTLSParams(stream, params)
	case "reality":
		applyShareRealityParams(stream, params, subKey(client))
	default:
		params["security"] = "none"
	}
	link := fmt.Sprintf("anytls://%s@%s", userinfo, net.JoinHostPort(address, strconv.Itoa(inbound.Port)))
	return buildLinkWithParams(link, params, s.genRemark(inbound, email, "", ""))
}

// genShadowTlsLink emits an ss:// link carrying the shadow-tls plugin
// options (the SIP002 plugin form the fork emits).
func (s *SubService) genShadowTlsLink(inbound *model.Inbound, email string) string {
	if inbound.Protocol != model.ShadowTLS {
		return ""
	}
	client, ok := s.clientForLink(inbound, email)
	if !ok || client.ShadowTlsPassword == "" {
		return ""
	}
	var settings map[string]any
	_ = json.Unmarshal([]byte(inbound.Settings), &settings)
	method, _ := settings["method"].(string)
	if method == "" {
		return ""
	}
	hsServer, _ := settings["handshakeServer"].(string)
	hsPort, _ := settings["handshakePort"].(float64)
	encPart := fmt.Sprintf("%s:%s", method, client.Password)
	if strings.HasPrefix(method, "2022") {
		if dp, _ := settings["detourPassword"].(string); dp != "" {
			encPart = fmt.Sprintf("%s:%s:%s", method, dp, client.Password)
		}
	}
	encB64 := base64.RawURLEncoding.EncodeToString([]byte(encPart))
	pluginOpts := fmt.Sprintf("host=%s;password=%s", hsServer, client.ShadowTlsPassword)
	if hsPort > 0 && int(hsPort) != 443 {
		pluginOpts = fmt.Sprintf("host=%s:%d;password=%s", hsServer, int(hsPort), client.ShadowTlsPassword)
	}
	params := map[string]string{"plugin": "shadow-tls", "plugin-opts": pluginOpts}
	link := fmt.Sprintf("ss://%s@%s", encB64, net.JoinHostPort(s.resolveInboundAddress(inbound), strconv.Itoa(inbound.Port)))
	return buildLinkWithParams(link, params, s.genRemark(inbound, email, "", ""))
}

// genMasqueLink emits `masque://<email>:<password>@host:port?...#<remark>`,
// the share link Xray's own MASQUE outbound imports. The username half is
// the account's EMAIL: that is the name the server matches the client's
// HTTP Basic user against. `path` is the server's masqueSettings.path
// byte for byte — the core answers 404 for any other path.
func (s *SubService) genMasqueLink(inbound *model.Inbound, email string) string {
	if inbound.Protocol != model.MASQUE {
		return ""
	}
	client, ok := s.clientForLink(inbound, email)
	if !ok || client.Password == "" {
		return ""
	}
	stream := unmarshalStreamSettings(inbound.StreamSettings)
	params := map[string]string{"security": "tls"}
	applyFixedTLSParams(stream, params)
	if tlsSetting, _ := stream["tlsSettings"].(map[string]any); tlsSetting != nil {
		if alpn, _ := tlsSetting["alpn"].([]any); len(alpn) > 0 {
			parts := make([]string, 0, len(alpn))
			for _, a := range alpn {
				if v, _ := a.(string); v != "" {
					parts = append(parts, v)
				}
			}
			if len(parts) > 0 {
				params["alpn"] = strings.Join(parts, ",")
			}
		}
	}
	path := ""
	if masqueSetting, _ := stream["masqueSettings"].(map[string]any); masqueSetting != nil {
		path, _ = masqueSetting["path"].(string)
	}
	if strings.TrimSpace(path) == "" {
		path = "/.well-known/masque/ip/*/*/"
	}
	params["path"] = path
	userinfo := url.UserPassword(email, client.Password).String()
	link := fmt.Sprintf("masque://%s@%s", userinfo, net.JoinHostPort(s.resolveInboundAddress(inbound), strconv.Itoa(inbound.Port)))
	return buildLinkWithParams(link, params, s.genRemark(inbound, email, "", ""))
}

// genMieruLink emits the official mieru client's mierus:// link: the
// account's email is the mita user name, its password the credential, and
// the port + wire protocol ride the query.
func (s *SubService) genMieruLink(inbound *model.Inbound, email string) string {
	if inbound.Protocol != model.Mieru {
		return ""
	}
	client, ok := s.clientForLink(inbound, email)
	if !ok || client.Password == "" {
		return ""
	}
	var settings map[string]any
	_ = json.Unmarshal([]byte(inbound.Settings), &settings)
	transport, _ := settings["transport"].(string)
	protocol := "TCP"
	if strings.EqualFold(transport, "udp") {
		protocol = "UDP"
	}
	params := map[string]string{"profile": "default", "protocol": protocol}
	userinfo := url.UserPassword(email, client.Password).String()
	link := fmt.Sprintf("mierus://%s@%s?port=%d", userinfo, s.resolveInboundAddress(inbound), inbound.Port)
	return buildLinkWithParams(link, params, s.genRemark(inbound, email, "", ""))
}

// genTrustTunnelLink emits the client's tt:// deep link via the service
// layer's builder (the endpoint's own export format, cert pinned as DER).
func (s *SubService) genTrustTunnelLink(inbound *model.Inbound, email string) string {
	if inbound.Protocol != model.TrustTunnel {
		return ""
	}
	client, ok := s.clientForLink(inbound, email)
	if !ok || client.Password == "" {
		return ""
	}
	link, err := service.TrustTunnelClientLink(inbound, s.resolveInboundAddress(inbound), inbound.Port, email, client.Password, s.genRemark(inbound, email, "", ""))
	if err != nil {
		return ""
	}
	return link
}

// genNaiveLink emits `naive+https://<email>:<password>@host:port#<remark>`.
// v3 naive accounts authenticate by email (§5), so the email is the
// username half. The scheme follows the inbound's network: udp-only is
// the one case that must say naive+quic.
func (s *SubService) genNaiveLink(inbound *model.Inbound, email string) string {
	if inbound.Protocol != model.Naive {
		return ""
	}
	client, ok := s.clientForLink(inbound, email)
	if !ok || client.Password == "" {
		return ""
	}
	stream := unmarshalStreamSettings(inbound.StreamSettings)
	var settings map[string]any
	_ = json.Unmarshal([]byte(inbound.Settings), &settings)
	scheme := "naive+https"
	if network, _ := settings["network"].(string); strings.TrimSpace(network) == "udp" {
		scheme = "naive+quic"
	}
	params := make(map[string]string)
	applyFixedTLSParams(stream, params)
	userinfo := url.UserPassword(email, client.Password).String()
	link := fmt.Sprintf("%s://%s@%s", scheme, userinfo, net.JoinHostPort(s.resolveInboundAddress(inbound), strconv.Itoa(inbound.Port)))
	return buildLinkWithParams(link, params, s.genRemark(inbound, email, "", ""))
}
