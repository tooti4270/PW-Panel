[English](/README.md) | [فارسی](/README.fa_IR.md) | [العربية](/README.ar_EG.md) | [中文](/README.zh_CN.md) | [Español](/README.es_ES.md) | [Русский](/README.ru_RU.md) | [Türkçe](/README.tr_TR.md)

# PW-Panel

**PW-Panel** — продвинутая веб-панель управления серверами [Xray-core](https://github.com/XTLS/Xray-core) с открытым исходным кодом. Многоязычный интерфейс для развёртывания, настройки и мониторинга широкого спектра прокси- и VPN-протоколов — от одного VPS до множества узлов.

## Возможности

- **Мультипротокольные входящие подключения** — VLESS, VMess, Trojan, Shadowsocks, WireGuard, AmneziaWG, TUIC v5, Hysteria2, MTProto, HTTP, SOCKS и TUN.
- **Современные транспорты и безопасность** — TCP, WebSocket, gRPC, XHTTP и mKCP с TLS и REALITY.
- **Полное управление клиентами** — квоты трафика, сроки действия, лимиты IP и устройств, онлайн-статус в реальном времени, ссылки, QR-коды и подписки.
- **Поддержка нескольких узлов** из одной панели.
- **Встроенный сервер подписок**, боты Telegram и Discord, полноценный REST API и 14 языков интерфейса.

## Установка

```bash
bash <(curl -Ls https://raw.githubusercontent.com/tooti4270/pw-panel/main/install.sh)
```

Установщик размещает панель в `/opt/pw-panel`, регистрирует юнит systemd `pw-panel.service` и устанавливает команду терминального меню `pw-panel`. При первом запуске сгенерированные данные администратора выводятся в журнал панели — сохраните их и сразу смените пароль.

## Лицензия

PW-Panel распространяется по [лицензии GPL-3.0](/LICENSE).
