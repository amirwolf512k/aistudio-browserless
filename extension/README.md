# AI Studio Cookie Export 🍪

افزونه‌ی کروم/ادج برای گرفتن کوکی‌های لاگین Google AI Studio با یک کلیک.

## نصب (Chrome / Edge)

1. این پوشه را یک‌جا داشته باشید (اگر zip دارید، extract کنید).
2. آدرس `chrome://extensions` را باز کنید (در Edge: `edge://extensions`).
3. **Developer mode** را روشن کنید.
4. **Load unpacked** را بزنید و همین پوشه را انتخاب کنید.

## استفاده

روی آیکون 🍪 کلیک کنید:

| دکمه | کار |
| --- | --- |
| **ارسال به waasolver** | کوکی تازه را مستقیم به دیمنِ در حال اجرا (`127.0.0.1:8787`) می‌فرستد — تعویض زنده بدون ری‌استارت |
| **کپی هدر Cookie** | رشته‌ی `name=value; ...` — برای `waasolver -cookie "..."` |
| **دانلود cookies.txt** | فایل Netscape — برای `waasolver -cookie-file cookies.txt` |
| **کپی JSON** | قالب Cookie-Editor — برای `-cookie-file cookies.json` |

- اگر وضعیت قرمز بود: اول در یک تب `aistudio.google.com` را باز کنید و وارد شوید، بعد پنجره‌ی افزونه را دوباره باز کنید.
- دکمه‌ی «ارسال به waasolver» فقط وقتی فعال است که کوکی‌های لازم (`SID`, `HSID`, `SSID`, `SAPISID`) موجود باشند.

## حریم خصوصی

- کوکی‌ها فقط محلی پردازش می‌شوند؛ افزونه هیچ درخواستی به هیچ سروری جز `127.0.0.1:8787` نمی‌فرستد.
- هیچ داده‌ای ذخیره یا ارسال نمی‌شود (فقط خودتان کپی/دانلود می‌کنید).

---
Grab Google AI Studio login cookies in one click (Chrome/Edge, Manifest V3).
No telemetry, no external servers — cookies stay on your machine.
