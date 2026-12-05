[English](/README.md) | [فارسی](/README.fa_IR.md) | [العربية](/README.ar_EG.md) | [中文](/README.zh_CN.md) | [Español](/README.es_ES.md) | [Русский](/README.ru_RU.md) | [Türkçe](/README.tr_TR.md)

# PW-Panel

<p align="center">
  <a href="https://github.com/tooti4270/pw-panel/releases"><img src="https://img.shields.io/github/v/release/tooti4270/pw-panel" alt="Release"></a>
  <a href="https://github.com/tooti4270/pw-panel/actions"><img src="https://img.shields.io/github/actions/workflow/status/tooti4270/pw-panel/release.yml.svg" alt="Build"></a>
  <a href="https://github.com/tooti4270/pw-panel/releases/latest"><img src="https://img.shields.io/github/downloads/tooti4270/pw-panel/total.svg" alt="Downloads"></a>
  <a href="https://www.gnu.org/licenses/gpl-3.0.en.html"><img src="https://img.shields.io/badge/license-GPL%20V3-blue.svg?longCache=true" alt="License"></a>
</p>

**PW-Panel** is an advanced, open-source web control panel for managing [Xray-core](https://github.com/XTLS/Xray-core) servers. It provides a clean, multi-language interface for deploying, configuring, and monitoring a wide range of proxy and VPN protocols — from a single VPS to multi-node deployments.

> [!IMPORTANT]
> This project is intended for personal use only. Please do not use it for illegal purposes.

## Features

- **Multi-protocol inbounds** — VLESS, VMess, Trojan, Shadowsocks, WireGuard, AmneziaWG, TUIC v5, Hysteria2, MTProto, HTTP, SOCKS (Mixed), Dokodemo-door / Tunnel, and TUN.
- **Modern transports & security** — TCP (Raw), mKCP, WebSocket, gRPC, HTTPUpgrade, and XHTTP, secured with TLS, XTLS, and REALITY.
- **AmneziaWG built in** — DPI-resistant WireGuard runs inside the panel on a userspace network stack, with no kernel module, DKMS, or extra packages to install.
- **Native TUIC v5 server** — in-process Go QUIC server with Xray routing and per-client traffic accounting.
- **MTProto proxies** — per-client FakeTLS secrets, ad-tags, and quotas, applied live without dropping existing connections.
- **Fallbacks** — serve multiple protocols on a single port (e.g. VLESS and Trojan on 443) using Xray's fallback support.
- **Per-client management** — traffic quotas, expiry dates, IP limits with trusted-address exemptions, HWID device limits, scheduled renewal cycles, live online status, and one-click share links, QR codes, and subscriptions.
- **Traffic statistics** — per inbound, per client, and per outbound, with reset controls.
- **Multi-node support** — manage and scale across multiple servers from a single panel, including cloning inbounds onto other nodes.
- **Outbound & routing** — WARP, NordVPN, PIA, custom routing rules, load balancers, and outbound proxy chaining.
- **Built-in subscription server** — raw, JSON, and Clash output, auto-selected from the client's User-Agent, plus custom page templates.
- **Telegram and Discord bots** for remote monitoring and management.
- **RESTful API** with scoped, optionally expiring tokens and an in-panel API reference.
- **Installable panel (PWA)** — pin PW-Panel to a desktop or phone home screen.
- **Flexible storage** — SQLite (default) or PostgreSQL.
- **14 UI languages** with dark and light themes.
- **Fail2ban integration** for enforcing per-client IP limits.

## Installation

```bash
bash <(curl -Ls https://raw.githubusercontent.com/tooti4270/pw-panel/main/install.sh)
```

The installer places the panel in `/opt/pw-panel`, registers the `pw-panel.service` systemd unit, and installs the `pw-panel` terminal menu command. On first start the panel prints the generated administrator credentials to its log — save them and change the password right away.

To update an existing install, use the panel's built-in updater or run:

```bash
bash <(curl -Ls https://raw.githubusercontent.com/tooti4270/pw-panel/main/update.sh)
```

## Docker

```bash
docker compose up -d
```

## License

PW-Panel is released under the [GPL-3.0 license](/LICENSE).

PW-Panel بر پایه‌ی پروژه‌ی متن‌باز 3x-ui توسعه یافته و به‌صورت مستقل ادامه پیدا می‌کند. / PW-Panel is developed based on the open-source 3x-ui project and continues independently.
