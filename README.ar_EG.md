[English](/README.md) | [فارسی](/README.fa_IR.md) | [العربية](/README.ar_EG.md) | [中文](/README.zh_CN.md) | [Español](/README.es_ES.md) | [Русский](/README.ru_RU.md) | [Türkçe](/README.tr_TR.md)

# PW-Panel

**PW-Panel** لوحة تحكم ويب متقدمة ومفتوحة المصدر لإدارة خوادم [Xray-core](https://github.com/XTLS/Xray-core)، بواجهة متعددة اللغات لنشر وتكوين ومراقبة مجموعة واسعة من بروتوكولات البروكسي والـ VPN، من خادم واحد إلى عدة عقد.

## المميزات

- **اتصالات واردة متعددة البروتوكولات** — VLESS وVMess وTrojan وShadowsocks وWireGuard وAmneziaWG وTUIC v5 وHysteria2 وMTProto وHTTP وSOCKS وTUN.
- **نقل وأمان حديثان** — TCP وWebSocket وgRPC وXHTTP وmKCP مع TLS وREALITY.
- **إدارة كاملة للعملاء** — حصص مرور وتواريخ انتهاء وحدود IP وأجهزة وحالة اتصال مباشرة وروابط اشتراك وQR.
- **دعم متعدد العقد** من لوحة واحدة.
- **خادم اشتراك مدمج** وبوتات Telegram وDiscord وواجهة API كاملة و14 لغة للواجهة.

## التثبيت

```bash
bash <(curl -Ls https://raw.githubusercontent.com/tooti4270/pw-panel/main/install.sh)
```

يثبّت المثبّت اللوحة في `/opt/pw-panel` ويسجّل وحدة systemd باسم `pw-panel.service` ويضيف أمر القائمة الطرفية `pw-panel`. عند أول تشغيل تُطبع بيانات اعتماد المسؤول المولّدة في سجل اللوحة؛ احفظها وغيّر كلمة المرور فورًا.

## الترخيص

يُنشَر PW-Panel بموجب [ترخيص GPL-3.0](/LICENSE).
