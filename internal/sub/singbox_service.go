package sub

import (
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/goccy/go-json"

	"github.com/tooti4270/pw-panel/v3/internal/database/model"
	wgutil "github.com/tooti4270/pw-panel/v3/internal/util/wireguard"
	"github.com/tooti4270/pw-panel/v3/internal/web/service"
)

// sing-box subscription format (§6, ported from the fork's
// sub/subSingboxService.go and re-based on v3's endpoint/host model).
//
// Output shape follows the sing-box ecosystem norm: a full client config
// with log/dns/inbounds/outbounds/route. The generated part is the
// outbounds list: one proxy outbound per delivered entry (per host
// endpoint where hosts exist, else the inbound's own endpoint), a
// `selector` tagged "proxy" wrapping them (the route final), a `urltest`
// group when there is more than one, and a `direct` outbound. WireGuard
// rides as an ENDPOINT (sing-box removed the wireguard outbound in 1.13).
//
// Format-gate decisions (mirroring the fork, documented there):
//   - mieru: upstream sing-box has NO mieru outbound — excluded; the
//     account is delivered by the raw sub's mierus:// link.
//   - trusttunnel: upstream sing-box has NO trusttunnel outbound —
//     excluded (the fork's Clash shape-gate drops it for the same
//     reason: field clients cannot consume it); delivered by tt:// link.
//   - masque: sing-box has no MASQUE / CONNECT-IP outbound — excluded;
//     delivered by the Xray JSON sub's masque outbound.
//   - hysteria v1: sing-box dropped it — excluded.
//   - XHTTP transport: sing-box has no XHTTP transport — those entries
//     are skipped per entry.
//   - naive rides sing-box's naive outbound (Cronet): its TLS block is
//     sanitized in buildOutbound because Cronet rejects the generic
//     insecure/ALPN/uTLS fields and takes the server certificate itself
//     as the trust anchor instead.

type SubSingboxService struct {
	SubService *SubService
	template   string
}

func NewSubSingboxService(subService *SubService) *SubSingboxService {
	return &SubSingboxService{SubService: subService}
}

// SetTemplate sets the global sing-box document template ("" = built-in).
func (s *SubSingboxService) SetTemplate(t string) { s.template = t }

// GetSingbox generates the sing-box JSON config for a subscription.
func (s *SubSingboxService) GetSingbox(subId string, host string) (string, string, error) {
	subReq := s.SubService.ForRequest(host)
	subReq.subscriptionBody = true
	inbounds, err := subReq.getInboundsBySubId(subId)
	if err != nil {
		return "", "", err
	}
	if len(inbounds) == 0 {
		return "", "", nil
	}

	var proxies []map[string]any
	seenEmails := make(map[string]struct{})
	var hasEnabledClient bool
	firstEmail := ""
	for _, inbound := range inbounds {
		clients := subReq.matchingWireguardDeviceClients(inbound, subId)
		if len(clients) == 0 {
			continue
		}
		if inbound.ExcludeFromSub {
			continue
		}
		subReq.projectThroughFallbackMaster(inbound)
		var baseEps []map[string]any
		var hostsClosed bool
		baseStream := inbound.StreamSettings
		if !subReq.hostsFirst {
			if baseEps, hostsClosed = subReq.hostEndpoints(inbound, "singbox"); len(baseEps) > 0 {
				injectExternalProxy(inbound, baseEps)
			}
		}
		for _, client := range clients {
			if client.Enable {
				hasEnabledClient = true
			}
			seenEmails[client.Email] = struct{}{}
			if firstEmail == "" {
				firstEmail = client.Email
			}
			if hostsClosed {
				continue
			}
			if subReq.hostsFirst {
				variants, closed := subReq.selectHostVariants(inbound, client, "singbox")
				if closed {
					continue
				}
				for _, variant := range variants {
					proxies = append(proxies, s.getOutbounds(subReq, variant.inbound(subReq, inbound), client, host)...)
				}
				continue
			}
			effective := inbound
			if effectiveEps, bound := subReq.selectHostEndpoints(inbound, client, "singbox", baseEps); bound {
				if len(effectiveEps) == 0 {
					continue
				}
				clone := *inbound
				clone.StreamSettings = baseStream
				injectExternalProxy(&clone, effectiveEps)
				effective = &clone
			}
			proxies = append(proxies, s.getOutbounds(subReq, effective, client, host)...)
		}
	}
	if err := subReq.validateWireguardDevice(); err != nil {
		return "", "", err
	}

	// Aggregate the client's traffic before the empty check: the state
	// placeholder below needs the same expiry/quota/enable verdict the
	// links, Clash and JSON services compute via resolveInfoNodeRemark.
	emails := make([]string, 0, len(seenEmails))
	for e := range seenEmails {
		emails = append(emails, e)
	}
	slices.Sort(emails)
	traffic, _ := subReq.AggregateTrafficByEmails(emails)
	traffic.Enable = hasEnabledClient
	header := subReq.subscriptionUserinfo(traffic)

	// Placeholder configs (wave-1, Rebecca parity): an expired,
	// traffic-depleted or disabled client gets a minimal importable
	// sing-box config whose single proxy outbound is tagged with the
	// state's message. The links/Clash/JSON services already replace
	// their whole body this way; sing-box previously fell through to an
	// empty body that serveSingboxBody turns into an error — a dead end
	// importing apps cannot use. Mirrors their unconditional replace:
	// the state verdict, not the proxy count, decides.
	if mode, remark := subReq.resolveInfoNodeRemark(subId, emails, traffic, len(proxies) > 0); mode == infoNodeExpired || mode == infoNodeDepleted || mode == infoNodeDisabled {
		body, merr := marshalSingboxStatusConfig(remark)
		if merr != nil {
			return "", "", merr
		}
		return body, header, nil
	}

	if len(proxies) == 0 {
		return "", "", nil
	}

	// Tags must be unique: remarks can collide across inbounds/hosts.
	seen := map[string]int{}
	tags := make([]string, 0, len(proxies))
	for _, p := range proxies {
		tag, _ := p["tag"].(string)
		if tag == "" {
			tag = "proxy"
		}
		if n, dup := seen[tag]; dup {
			seen[tag] = n + 1
			tag = fmt.Sprintf("%s-%d", tag, n+1)
			p["tag"] = tag
		} else {
			seen[tag] = 1
		}
		tags = append(tags, tag)
	}
	outbounds := make([]any, 0, len(proxies)+3)
	selector := map[string]any{
		"type": "selector", "tag": "proxy", "outbounds": append(append([]string{}, tags...), "direct"),
		"default": tags[0],
	}
	outbounds = append(outbounds, selector)
	if len(tags) > 1 {
		outbounds = append(outbounds, map[string]any{
			"type": "urltest", "tag": "auto", "outbounds": tags, "tolerance": 50,
		})
	}
	var endpoints []any
	proxyOutbounds := make([]any, 0, len(proxies))
	for _, p := range proxies {
		// Endpoint entries (wireguard): the entry itself is only a tag
		// carrier for the selector lists; the real object belongs in the
		// config's "endpoints" array under the entry's final tag.
		if spec, ok := p["_endpointSpec"].(map[string]any); ok {
			delete(p, "_endpointSpec")
			spec["tag"] = p["tag"].(string)
			endpoints = append(endpoints, spec)
			proxyOutbounds = append(proxyOutbounds, spec)
			continue
		}
		outbounds = append(outbounds, p)
		proxyOutbounds = append(proxyOutbounds, p)
		// Detour extras (shadowtls): the shadowtls outbound the entry's
		// shadowsocks outbound detours through. It belongs in outbounds
		// but NOT in the selector/urltest lists.
		if spec, ok := p["_detourSpec"].(map[string]any); ok {
			delete(p, "_detourSpec")
			stTag := p["tag"].(string) + "-shadowtls"
			spec["tag"] = stTag
			p["detour"] = stTag
			outbounds = append(outbounds, spec)
		}
	}
	outbounds = append(outbounds, map[string]any{"type": "direct", "tag": "direct"})

	config := map[string]any{
		"log": map[string]any{"level": "warn"},
		"dns": map[string]any{
			"servers": []any{map[string]any{"type": "local", "tag": "dns-local"}},
			"final":   "dns-local",
		},
		"inbounds": []any{
			map[string]any{"type": "mixed", "tag": "mixed-in", "listen": "127.0.0.1", "listen_port": 2080},
		},
		"outbounds": outbounds,
		"route":     map[string]any{"final": "proxy", "auto_detect_interface": true},
	}
	if len(endpoints) > 0 {
		config["endpoints"] = endpoints
	}
	b, err := json.MarshalIndent(config, "", "  ")
	if err != nil {
		return "", "", err
	}

	builtin := string(b)
	effectiveTemplate := subReq.pinOrGlobalTemplate(s.template, inbounds, service.ClientTemplateSingbox)
	if effectiveTemplate != "" {
		ctx := subReq.templateContext(subId, host, firstEmail, tags[0], traffic)
		if ob, err := json.Marshal(outbounds); err == nil {
			ctx.Outbounds = string(ob)
		}
		if pb, err := json.Marshal(proxyOutbounds); err == nil {
			ctx.ProxyOutbounds = string(pb)
		}
		ctx.Entries = ctx.ProxyOutbounds
		builtin = renderClientTemplate(service.ClientTemplateSingbox, effectiveTemplate, ctx, builtin)
	}
	return builtin, header, nil
}

// getOutbounds builds the sing-box entries for one (inbound, client): one
// per endpoint of the inbound's (host-injected) stream, mirroring the
// Clash service's endpoint iteration.
func (s *SubSingboxService) getOutbounds(subReq *SubService, inbound *model.Inbound, client model.Client, host string) []map[string]any {
	if inbound.Protocol == model.WireGuard {
		return s.buildWireguardEndpoints(subReq, inbound, client, host)
	}
	stream := unmarshalStreamSettings(inbound.StreamSettings)
	if stream == nil {
		stream = map[string]any{}
	}
	defaultDest := subReq.resolveInboundAddress(inbound)
	if defaultDest == "" {
		defaultDest = host
	}
	externalProxies, ok := stream["externalProxy"].([]any)
	hasExternalProxy := ok && len(externalProxies) > 0
	if !hasExternalProxy {
		externalProxies = []any{map[string]any{
			"forceTls": "same",
			"dest":     defaultDest,
			"port":     float64(inbound.Port),
			"remark":   "",
		}}
	}
	delete(stream, "externalProxy")
	network, _ := stream["network"].(string)

	out := make([]map[string]any, 0, len(externalProxies))
	for _, ep := range externalProxies {
		extPrxy, ok := ep.(map[string]any)
		if !ok {
			continue
		}
		subReq.renderHostRemark(inbound, client, extPrxy, network)
		workingInbound := *inbound
		dest, _ := extPrxy["dest"].(string)
		workingInbound.Listen = strings.Trim(dest, "[]")
		if port, ok := extPrxy["port"].(float64); ok {
			workingInbound.Port = int(port)
		}
		workingStream := cloneStreamForExternalProxy(stream)
		forceTls, _ := extPrxy["forceTls"].(string)
		switch forceTls {
		case "tls":
			if workingStream["security"] != "tls" {
				workingStream["security"] = "tls"
				workingStream["tlsSettings"] = map[string]any{}
			}
		case "none":
			if workingStream["security"] != "none" {
				workingStream["security"] = "none"
				delete(workingStream, "tlsSettings")
				delete(workingStream, "realitySettings")
			}
		}
		security, _ := workingStream["security"].(string)
		if hasExternalProxy {
			applyExternalProxyTLSToStream(extPrxy, workingStream, security)
		}
		applyHostStreamOverrides(extPrxy, workingStream)
		remark := subReq.endpointRemark(inbound, client.Email, extPrxy, network)
		if ob := s.buildOutbound(subReq, &workingInbound, client, workingStream, remark); ob != nil {
			out = append(out, ob)
		}
	}
	return out
}

// buildWireguardEndpoints emits one sing-box wireguard ENDPOINT per
// client, from the client's key material (the same source the JSON
// service's genWireguard uses). The entry rides in the proxies list as a
// {"tag", "_endpointSpec"} pair; GetSingbox moves the spec into the
// config's "endpoints" array under the entry's final tag.
func (s *SubSingboxService) buildWireguardEndpoints(subReq *SubService, inbound *model.Inbound, client model.Client, host string) []map[string]any {
	if client.PrivateKey == "" {
		return nil
	}
	inboundSettings := subReq.linkSettings(inbound)
	secretKey, _ := inboundSettings["secretKey"].(string)
	dest := subReq.resolveInboundAddress(inbound)
	if dest == "" {
		dest = host
	}
	peer := map[string]any{
		"address":                       dest,
		"port":                          inbound.Port,
		"allowed_ips":                   []string{"0.0.0.0/0", "::/0"},
		"persistent_keepalive_interval": 25,
	}
	if secretKey != "" {
		if pub, err := wgutil.PublicKeyFromPrivate(secretKey); err == nil {
			peer["public_key"] = pub
		}
	}
	if client.PreSharedKey != "" {
		peer["pre_shared_key"] = client.PreSharedKey
	}
	addrs := client.AllowedIPs
	if len(addrs) == 0 {
		return nil
	}
	spec := map[string]any{
		"type":        "wireguard",
		"address":     addrs,
		"private_key": client.PrivateKey,
		"peers":       []any{peer},
	}
	if mtu, ok := inboundSettings["mtu"].(float64); ok && mtu > 0 {
		spec["mtu"] = int(mtu)
	}
	remark := subReq.endpointRemark(inbound, client.Email, map[string]any{}, "wireguard")
	return []map[string]any{{"tag": remark, "_endpointSpec": spec}}
}

// buildOutbound builds one sing-box outbound from a (host-shaped) stream
// map. Nil = this protocol/transport cannot be expressed in sing-box.
func (s *SubSingboxService) buildOutbound(subReq *SubService, inbound *model.Inbound, client model.Client, stream map[string]any, remark string) map[string]any {
	ob := map[string]any{"tag": remark, "server": inbound.Listen, "server_port": inbound.Port}
	inboundSettings := subReq.linkSettings(inbound)

	switch inbound.Protocol {
	case model.Mieru, model.TrustTunnel, model.MASQUE, model.OpenVPN:
		// No sing-box outbound exists for these (see the format-gate
		// notes at the top of this file).
		return nil
	case model.AnyTLS:
		ob["type"] = "anytls"
		ob["password"] = client.Password
	case model.Naive:
		ob["type"] = "naive"
		// v3 naive accounts authenticate with the email as username
		// (the same rule the §5 server-side renderNaive applies).
		ob["username"] = client.Email
		ob["password"] = client.Password
		if network, _ := inboundSettings["network"].(string); strings.TrimSpace(network) == "udp" {
			ob["quic"] = true
		}
	case model.VLESS:
		ob["type"] = "vless"
		ob["uuid"] = client.ID
		network, _ := stream["network"].(string)
		if client.Flow != "" && !inbound.DisableFlow && vlessFlowAllowed(network, stringValue(stream["security"]), inboundSettings) {
			ob["flow"] = client.Flow
		}
		if enc, _ := inboundSettings["encryption"].(string); enc != "" && enc != "none" {
			// sing-box supports only VLESS encryption "none".
			return nil
		}
	case model.VMESS:
		ob["type"] = "vmess"
		ob["uuid"] = client.ID
		ob["alter_id"] = 0
		sec := client.Security
		if sec == "" {
			sec = "auto"
		}
		ob["security"] = sec
	case model.Trojan:
		ob["type"] = "trojan"
		ob["password"] = client.Password
	case model.Shadowsocks:
		ob["type"] = "shadowsocks"
		method, _ := inboundSettings["method"].(string)
		if method == "" {
			return nil
		}
		ob["method"] = method
		pw := client.Password
		if strings.HasPrefix(method, "2022") {
			if sp, ok := inboundSettings["password"].(string); ok && sp != "" {
				pw = sp + ":" + pw
			}
		}
		ob["password"] = pw
	case model.Hysteria:
		if v, ok := inboundSettings["version"].(float64); ok && int(v) == 1 {
			return nil // sing-box has no hysteria v1 outbound
		}
		ob["type"] = "hysteria2"
		ob["password"] = client.Auth
		if hop := hysteriaHopPorts(stream); hop != "" {
			ob["server_ports"] = []string{strings.ReplaceAll(hop, "-", ":")}
			if interval := hysteriaHopInterval(stream); interval != "" {
				ob["hop_interval"] = interval
			}
		}
		if fm, ok := stream["finalmask"].(map[string]any); ok {
			if udp, ok := fm["udp"].([]any); ok {
				for _, m := range udp {
					mask, _ := m.(map[string]any)
					if mask == nil {
						continue
					}
					maskType, _ := mask["type"].(string)
					if maskType != "salamander" && maskType != "gecko" {
						continue
					}
					settings, _ := mask["settings"].(map[string]any)
					if pw, ok := settings["password"].(string); ok && pw != "" {
						obfs := map[string]any{"type": maskType, "password": pw}
						if maskType == "gecko" {
							if v, ok := settings["minPacketSize"].(float64); ok && v > 0 {
								obfs["min_packet_size"] = int(v)
							}
							if v, ok := settings["maxPacketSize"].(float64); ok && v > 0 {
								obfs["max_packet_size"] = int(v)
							}
						}
						ob["obfs"] = obfs
					}
				}
			}
		}
	case model.ShadowTLS:
		// A shadowsocks outbound carrying the client's SS password,
		// detouring through a shadowtls outbound carrying the client's
		// OWN ST password (fork-proven client shape).
		method, _ := inboundSettings["method"].(string)
		if method == "" || client.ShadowTlsPassword == "" {
			return nil
		}
		ob["type"] = "shadowsocks"
		ob["method"] = method
		pw := client.Password
		if strings.HasPrefix(method, "2022") {
			if sp, ok := inboundSettings["detourPassword"].(string); ok && sp != "" {
				pw = sp + ":" + pw
			}
		}
		ob["password"] = pw
		hsServer, _ := inboundSettings["handshakeServer"].(string)
		ob["_detourSpec"] = map[string]any{
			"type": "shadowtls", "server": inbound.Listen, "server_port": inbound.Port,
			"version": 3, "password": client.ShadowTlsPassword,
			"tls": map[string]any{"enabled": true, "server_name": hsServer, "insecure": true},
		}
	case model.Snell:
		// sing-box's snell outbound is version 4 (the v5 server accepts
		// v4 clients). psk is the inbound's shared secret, userkey the
		// client's own.
		psk, _ := inboundSettings["psk"].(string)
		if psk == "" || client.SnellUserkey == "" {
			return nil
		}
		ob["type"] = "snell"
		ob["version"] = 4
		ob["psk"] = psk
		ob["userkey"] = client.SnellUserkey
		if mode, _ := inboundSettings["obfsMode"].(string); mode == "http" || mode == "tls" {
			ob["obfs_mode"] = mode
		}
	case model.TUIC:
		ob["type"] = "tuic"
		ob["uuid"] = client.ID
		ob["password"] = client.Password
		cc, _ := inboundSettings["congestionControl"].(string)
		if cc == "" {
			cc = "cubic"
		}
		ob["congestion_control"] = cc
		ob["udp_relay_mode"] = "native"
	default:
		return nil
	}

	// Transport.
	network, _ := stream["network"].(string)
	switch network {
	case "", "tcp":
		// sing-box default; a tcp HTTP header camouflage has no sing-box
		// expression and is left as plain tcp.
	case "hysteria", "tuic", "naive", "masque":
		// These protocols are their own transport in sing-box.
	case "ws":
		ws, _ := stream["wsSettings"].(map[string]any)
		tr := map[string]any{"type": "ws"}
		if ws != nil {
			if p, ok := ws["path"].(string); ok && p != "" {
				tr["path"] = p
			}
			hostHdr := ""
			if v, ok := ws["host"].(string); ok && v != "" {
				hostHdr = v
			} else if headers, ok := ws["headers"].(map[string]any); ok {
				if hv, ok := headers["Host"].(string); ok {
					hostHdr = hv
				}
			}
			if hostHdr != "" {
				tr["headers"] = map[string]any{"Host": hostHdr}
			}
		}
		ob["transport"] = tr
	case "grpc":
		grpc, _ := stream["grpcSettings"].(map[string]any)
		tr := map[string]any{"type": "grpc"}
		if grpc != nil {
			if sn, ok := grpc["serviceName"].(string); ok && sn != "" {
				tr["service_name"] = sn
			}
		}
		ob["transport"] = tr
	case "httpupgrade":
		hu, _ := stream["httpupgradeSettings"].(map[string]any)
		tr := map[string]any{"type": "httpupgrade"}
		if hu != nil {
			if p, ok := hu["path"].(string); ok && p != "" {
				tr["path"] = p
			}
			if v, ok := hu["host"].(string); ok && v != "" {
				tr["host"] = v
			}
		}
		ob["transport"] = tr
	case "quic":
		ob["transport"] = map[string]any{"type": "quic"}
	case "http":
		hs, _ := stream["httpSettings"].(map[string]any)
		tr := map[string]any{"type": "http"}
		if hs != nil {
			switch hv := hs["host"].(type) {
			case []any:
				hosts := make([]string, 0, len(hv))
				for _, e := range hv {
					if sv, ok := e.(string); ok && sv != "" {
						hosts = append(hosts, sv)
					}
				}
				if len(hosts) > 0 {
					tr["host"] = hosts
				}
			case string:
				if hv != "" {
					tr["host"] = []string{hv}
				}
			}
			if p, ok := hs["path"].(string); ok && p != "" {
				tr["path"] = p
			}
			if m, ok := hs["method"].(string); ok && m != "" {
				tr["method"] = m
			}
		}
		ob["transport"] = tr
	default:
		// xhttp, kcp and anything else: no sing-box transport.
		return nil
	}

	// TLS / REALITY.
	security, _ := stream["security"].(string)
	isHyTuic := inbound.Protocol == model.TUIC || inbound.Protocol == model.Hysteria
	if security == "tls" || security == "reality" || isHyTuic {
		tls := map[string]any{"enabled": true}
		if security == "reality" {
			if rs, ok := stream["realitySettings"].(map[string]any); ok {
				if sn, ok := rs["serverName"].(string); ok && sn != "" {
					tls["server_name"] = sn
				}
				if names, ok := rs["serverNames"].([]any); ok && len(names) > 0 {
					if sn, ok := names[0].(string); ok && sn != "" {
						tls["server_name"] = sn
					}
				}
				reality := map[string]any{"enabled": true}
				// §6/§3h: stored settings value, else derived from the
				// private key — sing-box refuses a reality outbound
				// with no public_key.
				if pk := realityPublicKey(rs); pk != "" {
					reality["public_key"] = pk
				}
				if sid, ok := rs["shortId"].(string); ok && sid != "" {
					reality["short_id"] = sid
				}
				if sids, ok := rs["shortIds"].([]any); ok && len(sids) > 0 {
					if sid, ok := sids[0].(string); ok && sid != "" {
						reality["short_id"] = sid
					}
				}
				tls["reality"] = reality
				// uTLS is not optional for a reality client.
				tls["utls"] = map[string]any{"enabled": true, "fingerprint": realityFingerprint(rs)}
			}
		} else if ts, ok := stream["tlsSettings"].(map[string]any); ok {
			if sn, ok := ts["serverName"].(string); ok && sn != "" {
				tls["server_name"] = sn
			}
			if alpn, ok := ts["alpn"].([]any); ok && len(alpn) > 0 {
				list := make([]string, 0, len(alpn))
				for _, a := range alpn {
					if v, ok := a.(string); ok && v != "" {
						list = append(list, v)
					}
				}
				if len(list) > 0 {
					tls["alpn"] = list
				}
			}
			settings, _ := ts["settings"].(map[string]any)
			fp, _ := ts["fingerprint"].(string)
			if fp == "" && settings != nil {
				fp, _ = settings["fingerprint"].(string)
			}
			if fp != "" {
				tls["utls"] = map[string]any{"enabled": true, "fingerprint": fp}
			}
			insecure, _ := ts["allowInsecure"].(bool)
			if !insecure && settings != nil {
				insecure, _ = settings["allowInsecure"].(bool)
			}
			if !insecure {
				// §6: the cryptographic self-signed verdict — a genuine
				// CA-issued cert is never flagged.
				if selfSigned, _ := tlsSelfSigned(ts); selfSigned {
					insecure = true
				}
			}
			if insecure {
				tls["insecure"] = true
			}
			echList, _ := ts["echConfigList"].(string)
			if echList == "" && settings != nil {
				echList, _ = settings["echConfigList"].(string)
			}
			if echList != "" {
				tls["ech"] = map[string]any{"enabled": true, "config": []string{echList}}
			}
		}
		if isHyTuic {
			if _, ok := tls["alpn"]; !ok && inbound.Protocol == model.TUIC {
				tls["alpn"] = []string{"h3"}
			}
		}
		if network == "quic" {
			tls["alpn"] = []string{"h3"}
		}
		if inbound.Protocol == model.Naive {
			// Cronet hard-rejects insecure/ALPN/uTLS; trust for a
			// self-signed server cert is expressed by pinning the
			// certificate itself as a trusted root.
			delete(tls, "insecure")
			delete(tls, "alpn")
			delete(tls, "utls")
			delete(tls, "reality")
			if ts, ok := stream["tlsSettings"].(map[string]any); ok {
				if selfSigned, name := tlsSelfSigned(ts); selfSigned {
					if pemText := inboundCertPEM(ts); pemText != "" {
						tls["certificate"] = []string{pemText}
						if name != "" {
							tls["server_name"] = name
						}
					}
				}
			}
		}
		ob["tls"] = tls
	}
	return ob
}

func stringValue(v any) string {
	s, _ := v.(string)
	return s
}

// hysteriaHopInterval reads the hop interval (seconds) from the stream's
// finalmask, in sing-box's duration spelling.
func hysteriaHopInterval(stream map[string]any) string {
	fm, _ := stream["finalmask"].(map[string]any)
	if fm == nil {
		return ""
	}
	if udp, ok := fm["udp"].([]any); ok {
		for _, m := range udp {
			mask, _ := m.(map[string]any)
			if mask == nil {
				continue
			}
			if t, _ := mask["type"].(string); t != "udphop" {
				continue
			}
			settings, _ := mask["settings"].(map[string]any)
			if iv, ok := settings["interval"].(string); ok && iv != "" {
				// sing-box wants a single duration; a range "5-10" takes
				// its lower bound.
				if lo, _, found := strings.Cut(iv, "-"); found {
					iv = lo
				}
				if n, err := strconv.Atoi(strings.TrimSpace(iv)); err == nil && n > 0 {
					return strconv.Itoa(n) + "s"
				}
			}
		}
	}
	if qp, ok := fm["quicParams"].(map[string]any); ok {
		if uh, ok := qp["udpHop"].(map[string]any); ok {
			if iv, ok := uh["interval"].(string); ok && iv != "" {
				if lo, _, found := strings.Cut(iv, "-"); found {
					iv = lo
				}
				if n, err := strconv.Atoi(strings.TrimSpace(iv)); err == nil && n > 0 {
					return strconv.Itoa(n) + "s"
				}
			}
		}
	}
	return ""
}
