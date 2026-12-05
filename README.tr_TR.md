[English](/README.md) | [فارسی](/README.fa_IR.md) | [العربية](/README.ar_EG.md) | [中文](/README.zh_CN.md) | [Español](/README.es_ES.md) | [Русский](/README.ru_RU.md) | [Türkçe](/README.tr_TR.md)

# PW-Panel

**PW-Panel**, [Xray-core](https://github.com/XTLS/Xray-core) sunucularını yönetmek için gelişmiş, açık kaynaklı bir web kontrol panelidir. Tek bir VPS'ten çok düğümlü kurulumlara kadar geniş bir proxy ve VPN protokolü yelpazesini dağıtmak, yapılandırmak ve izlemek için çok dilli bir arayüz sunar.

## Özellikler

- **Çok protokollü gelen bağlantılar** — VLESS, VMess, Trojan, Shadowsocks, WireGuard, AmneziaWG, TUIC v5, Hysteria2, MTProto, HTTP, SOCKS ve TUN.
- **Modern taşıma ve güvenlik** — TLS ve REALITY ile TCP, WebSocket, gRPC, XHTTP ve mKCP.
- **Eksiksiz istemci yönetimi** — trafik kotaları, sona erme tarihleri, IP ve cihaz sınırları, canlı çevrimiçi durumu, paylaşım bağlantıları, QR kodları ve abonelikler.
- **Çok düğüm desteği** tek panelden.
- **Yerleşik abonelik sunucusu**, Telegram ve Discord botları, tam REST API ve 14 arayüz dili.

## Kurulum

```bash
bash <(curl -Ls https://raw.githubusercontent.com/tooti4270/pw-panel/main/install.sh)
```

Kurulum programı paneli `/opt/pw-panel` dizinine yerleştirir, `pw-panel.service` systemd birimini kaydeder ve `pw-panel` terminal menü komutunu kurar. İlk çalıştırmada oluşturulan yönetici kimlik bilgileri panel günlüğüne yazdırılır; bunları saklayın ve parolayı hemen değiştirin.

## Lisans

PW-Panel, [GPL-3.0 lisansı](/LICENSE) altında yayımlanır.
