[English](/README.md) | [فارسی](/README.fa_IR.md) | [العربية](/README.ar_EG.md) | [中文](/README.zh_CN.md) | [Español](/README.es_ES.md) | [Русский](/README.ru_RU.md) | [Türkçe](/README.tr_TR.md)

# PW-Panel

**PW-Panel** es un panel de control web avanzado y de código abierto para gestionar servidores [Xray-core](https://github.com/XTLS/Xray-core). Ofrece una interfaz multilingüe para desplegar, configurar y supervisar una amplia gama de protocolos proxy y VPN, desde un solo VPS hasta despliegues multinodo.

## Características

- **Entradas multiprotocolo** — VLESS, VMess, Trojan, Shadowsocks, WireGuard, AmneziaWG, TUIC v5, Hysteria2, MTProto, HTTP, SOCKS y TUN.
- **Transportes y seguridad modernos** — TCP, WebSocket, gRPC, XHTTP y mKCP con TLS y REALITY.
- **Gestión completa de clientes** — cuotas de tráfico, fechas de caducidad, límites de IP y dispositivos, estado en línea en vivo, enlaces para compartir, códigos QR y suscripciones.
- **Soporte multinodo** desde un único panel.
- **Servidor de suscripciones integrado**, bots de Telegram y Discord, API REST completa y 14 idiomas de interfaz.

## Instalación

```bash
bash <(curl -Ls https://raw.githubusercontent.com/tooti4270/pw-panel/main/install.sh)
```

El instalador coloca el panel en `/opt/pw-panel`, registra la unidad systemd `pw-panel.service` e instala el comando de menú de terminal `pw-panel`. En el primer arranque, las credenciales de administrador generadas se imprimen en el registro del panel; guárdalas y cambia la contraseña de inmediato.

## Licencia

PW-Panel se publica bajo la [licencia GPL-3.0](/LICENSE).
