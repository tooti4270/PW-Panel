[English](/README.md) | [فارسی](/README.fa_IR.md) | [العربية](/README.ar_EG.md) | [中文](/README.zh_CN.md) | [Español](/README.es_ES.md) | [Русский](/README.ru_RU.md) | [Türkçe](/README.tr_TR.md)

# PW-Panel

**PW-Panel** یک پنل وب متن‌باز و پیشرفته برای مدیریت سرورهای [Xray-core](https://github.com/XTLS/Xray-core) است؛ با رابط کاربری چندزبانه برای ساخت، پیکربندی و پایش طیف گسترده‌ای از پروتکل‌های پروکسی و VPN، از یک سرور تنها تا چندین نود.

## امکانات

- **اینباندهای چندپروتکلی** — VLESS، VMess، Trojan، Shadowsocks، WireGuard، AmneziaWG، TUIC v5، Hysteria2، MTProto، HTTP، SOCKS و TUN.
- **ترنسپورت و امنیت مدرن** — TCP، WebSocket، gRPC، XHTTP و mKCP با TLS و REALITY.
- **مدیریت کامل کاربر** — سقف حجم، تاریخ انقضا، محدودیت IP و دستگاه، وضعیت آنلاین زنده، لینک اشتراک و QR.
- **چندنودی** — مدیریت چند سرور از یک پنل.
- **سرور اشتراک داخلی**، بات تلگرام و دیسکورد، API کامل و رابط کاربری ۱۴ زبانه.

## نصب

```bash
bash <(curl -Ls https://raw.githubusercontent.com/tooti4270/pw-panel/main/install.sh)
```

نصاب پنل را در `/opt/pw-panel` نصب می‌کند، سرویس systemd به نام `pw-panel.service` می‌سازد و دستور منوی ترمینال `pw-panel` را نصب می‌کند. در اولین اجرا، نام کاربری و رمز مدیر ساخته‌شده در لاگ پنل چاپ می‌شود؛ آن را نگه دارید و رمز را فوراً عوض کنید.

## مجوز

PW-Panel تحت [مجوز GPL-3.0](/LICENSE) منتشر می‌شود.
