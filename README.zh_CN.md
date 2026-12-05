[English](/README.md) | [فارسی](/README.fa_IR.md) | [العربية](/README.ar_EG.md) | [中文](/README.zh_CN.md) | [Español](/README.es_ES.md) | [Русский](/README.ru_RU.md) | [Türkçe](/README.tr_TR.md)

# PW-Panel

**PW-Panel** 是一个先进的开源 Web 控制面板，用于管理 [Xray-core](https://github.com/XTLS/Xray-core) 服务器，提供多语言界面，可部署、配置和监控多种代理与 VPN 协议，从单台 VPS 到多节点部署均可胜任。

## 功能

- **多协议入站** — VLESS、VMess、Trojan、Shadowsocks、WireGuard、AmneziaWG、TUIC v5、Hysteria2、MTProto、HTTP、SOCKS 和 TUN。
- **现代传输与安全** — TCP、WebSocket、gRPC、XHTTP、mKCP，配合 TLS 与 REALITY。
- **完整的客户端管理** — 流量配额、到期日期、IP 与设备限制、实时在线状态、分享链接、二维码与订阅。
- **多节点支持** — 在一个面板中管理多台服务器。
- **内置订阅服务器**、Telegram 与 Discord 机器人、完整的 REST API 和 14 种界面语言。

## 安装

```bash
bash <(curl -Ls https://raw.githubusercontent.com/tooti4270/pw-panel/main/install.sh)
```

安装程序将面板安装到 `/opt/pw-panel`，注册 `pw-panel.service` systemd 单元，并安装终端菜单命令 `pw-panel`。首次启动时，生成的管理员凭据会打印到面板日志中——请妥善保存并立即修改密码。

## 许可证

PW-Panel 基于 [GPL-3.0 许可证](/LICENSE) 发布。
