# AI Studio بدون مرورگر — بدون API Key

مستقیم به **Google AI Studio** (همان که در مرورگر استفاده می‌کنید) درخواست بزنید — **بدون مرورگر و بدون API key**.

از سورس [AIStudio2API](https://github.com/Mag1cFall/AIStudio2API) (MIT) ساخته شده و فقط بخش لازم برای تولید **WAA proof** را به شکل یک دیمن سبک جدا کرده است.

---

## دانلود — همه پلتفرم‌ها

از صفحه‌ی [**Releases**](../../releases) فایل خودتان را بردارید:

| فایل | پلتفرم | معماری |
| --- | --- | --- |
| `waasolver-windows-amd64.exe` | ویندوز ۷ به بعد | x86 / x64 (amd64) |
| `waasolver-linux-amd64` | لینوکس (دسکتاپ/سرور) | x86_64 (amd64) |
| `waasolver-linux-arm64` | لینوکس + **اندروید (Termux)** | ARM 64-bit (arm64/aarch64) |

> - هر سه باینری **completely static** هستند (نیازی به نصب هیچ کتابخانه‌ای نیست).
> - از **v1.0.2** باینری‌ها با UPX فشرده می‌شوند — حدود **۶۳٪ سبک‌تر** (ویندوز: ~۵۸MB → ~۲۲MB). اگر آنتی‌ویروس روی نسخه‌ی فشرده خطای مثبت کاذب داد، فایل `-full` (بدون فشرده‌سازی) را از همان Release بردارید.
> - **افزونه‌ی مرورگر:** `aistudio-cookie-extension.zip` را هم از Releases بگیرید (کوکی‌گیر با یک کلیک — راهنمای پایین).
> - برای **اندروید**: نسخه‌ی `linux-arm64` را در Termux اجرا کنید (راهنمای پایین).
> - معماری‌های `arm` (32 بیتی)، `386` (x86 قدیمی) و `windows-arm64` مقدور نیستند چون کتابخانه‌ی پیش‌ساخته‌ی SpiderMonkey برای آن‌ها منتشر نشده (توضیح پایین).
> - `darwin-arm64` هم همین‌طور — برای مک، upstream روی خود macOS بیلد می‌کند.

## چرا درخواست مستقیم قبلاً کار نمی‌کرد؟ (خلاصه فنی)

AI Studio برای هر درخواست `GenerateContent` چند لایه محافظت دارد:

1. **کوکی‌های لاگین** (`SAPISID`, `SID`, ...) + هدر `Authorization` سه‌تکه‌ی `SAPISIDHASH` با فرمول `SHA1(زمان + مقدار SAPISID + https://aistudio.google.com)`.
2. **WAA proof** (field پنجم درخواست، رشته‌ای که با `!` شروع می‌شود): خروجی ماشین مجازی **BotGuard** گوگل که به SHA-256 متن درخواست **bind** می‌شود — برای هر پیام باید تازه ساخته شود.
3. برنامه‌ی BotGuard اثرانگشت موتور JavaScript را چک می‌کند؛ اجرای آن در Node.js (V8) رد می‌شود و باید در **SpiderMonkey** (موتور فایرفاکس) اجرا شود.

```
شما ──> aistudio_client.py ──> waasolver (مثلاً روی PC: 127.0.0.1:8787)
                                   │  Waa/Create ← challenge (چالش BotGuard)
                                   │  دانلود interpreter از google.com/js/bg/
                                   │  اجرای برنامه در SpiderMonkey + شبیه‌سازی صفحه
                                   └──> proof تازه (بسته به متن شما) برمی‌گردد
شما ──> alkalimakersuite-pa.clients6.google.com/.../GenerateContent
        (بدنه‌ی کامل + proof + کوکی‌ها + SAPISIDHASH)
```

دیمن را روی **یک** دستگاه اجرا کنید و از **همه‌ی دستگاه‌های دیگر** با `--solver http://IP-همان-دستگاه:8787` به آن وصل شوید — کلاینت خودش proof نمی‌سازد و به دیمن نیاز دارد.

---

## راه‌اندازی — ویندوز / لینوکس

### ۱) گرفتن کوکی تازه — با افزونه‌ی مرورگر (پیشنهادی)

سریع‌ترین راه، افزونه‌ی همین ریپو است (پوشه‌ی `extension/` یا فایل `aistudio-cookie-extension.zip` در Releases):

1. فایل zip را باز کنید و پوشه را جایی نگه دارید.
2. در Chrome/Edge به `chrome://extensions` بروید → **Developer mode** را روشن کنید → **Load unpacked** → پوشه را انتخاب کنید.
3. آیکون 🍪 را بزنید: اگر لاگین باشید، وضعیت سبز می‌شود و سه دکمه دارید:
   - **ارسال به waasolver** — کوکی را مستقیم به دیمنِ در حال اجرا می‌فرستد (تعویض زنده، بدون ری‌استارت) ✨
   - **کپی هدر Cookie** / **دانلود cookies.txt** — برای اولین اجرا با `-cookie`/`-cookie-file`

**راه قدیمی (بدون افزونه):** در همان مرورگری که در AI Studio لاگین هستید: `F12` → تب **Network** → رفرش صفحه → روی اولین درخواست به `aistudio.google.com` کلیک کنید → مقدار کامل هدر `Cookie:` را کپی کنید و در فایل `cookies.txt` کنار waasolver ذخیره کنید (یک خط).

> ⚠️ کوکی تازه بگیرید. کلاینت چرخش Set-Cookie گوگل را خودکار اعمال و در `session.json` ذخیره می‌کند تا session نسوزد؛ ولی اگر یک snapshot کوکی را از IPهای مختلف زیاد مصرف کنید گوگل آن را باطل می‌کند — آن وقت با یک کلیکِ دکمه‌ی افزونه کوکی تازه بفرستید.

### ۲) اجرای دیمن proof

```bat
:: ویندوز
waasolver-windows-amd64.exe -cookie-file cookies.txt -listen 127.0.0.1:8787
```

```bash
# لینوکس
chmod +x waasolver-linux-amd64
./waasolver-linux-amd64 -cookie-file cookies.txt -listen 127.0.0.1:8787
```

وقتی این خط را دیدید آماده است:

```
msg="WAA VM ready" took=1.8s api_key=""
msg="waasolver ready" listen=127.0.0.1:8787 endpoints="GET /health, POST /proof, POST /prompt, POST /cookie"
```

> همه‌ی لاگ‌ها و پیام‌های خطا **انگلیسی** هستند؛ پیام‌های داخلی چینی از طریق کاتالوگ i18n خودکار ترجمه می‌شوند. با `-lang` می‌توانید زبان دیگری بگذارید (`zh-CN`, `en`, `ja`, ...).

### ۳) کلاینت پایتون

```bash
pip install requests
python aistudio_client.py "سلام، خودت را معرفی کن"
```

فایل `cookies.txt` کلاینت همان فایل دیمن است و هر سه فرمت را می‌خواند: هدر خام، Netscape `cookies.txt` (خروجی افزونه‌ی «Get cookies.txt») و JSON افزونه‌ی Cookie-Editor. اگر فایل شما `cookie.txt` (بدون s) نام دارد، کلاینت خودش آن را پیدا می‌کند.

پارامترها:

```bash
python aistudio_client.py --model gemini-4-hydrogen "چی می‌دونی؟"
python aistudio_client.py --system "شما یک مترجم هستید" "translate: hello"
python aistudio_client.py --models                     # فهرست مدل‌های حساب
python aistudio_client.py --raw "تست"                  # خروجی کامل JSON
python aistudio_client.py --solver http://192.168.1.10:8788 "سلام"   # دیمن روی دستگاه دیگر
```

> کلاینت فقط `requests` لازم دارد — روی هر پایتونی اجرا می‌شود (ویندوز/لینوکس/اندروید/iOS).

---

## اندروید (Termux)

1. [Termux را از F-Droid نصب کنید](https://f-droid.org/en/packages/com.termux/) (نسخه‌ی Play قدیمی است).
2. در Termux:

```bash
pkg update && pkg install python
# باینری را از Releases داخل Termux دانلود یا با termux-setup-storage کپی کنید
chmod +x waasolver-linux-arm64
./waasolver-linux-arm64 -cookie-file cookies.txt -listen 127.0.0.1:8787
```

3. در another session از Termux (سوایپ از چپ → New Session):

```bash
pip install requests
python aistudio_client.py "سلام از اندروید"
```

نکته‌ها:
- کوکی‌ها را روی گوشی چطور بگیرید؟ ساده‌ترین راه: افزونه را روی مرورگر دسکتاپ نصب کنید، کوکی بگیرید و با «ارسال به waasolver» به دیمنِ روی PC بفرستید — گوشی فقط کلاینت است و کوکی لازم ندارد. (اگر دیمن روی خود گوشی است: فایل `cookies.txt` را با `termux-setup-storage` از پوشه‌ی Download بخوانید.)
- اگر VPN لازم دارید، پرچم `-proxy socks5://127.0.0.1:PORT` (پورت VPN خودتان) را به هر دو ابزار بدهید.
- دیمن روی گوشی هم می‌تواند proof بدهد به کلاینت‌های دیگر دستگاه‌های هم‌شبکه — ولی عملاً بهتر است waasolver روی PC بماند و گوشی فقط کلاینت باشد (`--solver http://IP-PC:8787`)؛ باتری و پایداری.

## استفاده به‌صورت کتابخانه (چندتایی/استریم)

```python
from aistudio_client import AIStudioClient

client = AIStudioClient(cookie_file="cookies.txt")  # دیمن روی 127.0.0.1:8787

result = client.chat_text([{"role": "user", "content": "سلام"}], model="gemini-2.5-flash")
print(result["text"])

messages = [
    {"role": "user", "content": "دو به‌علاوه‌ی دو؟"},
    {"role": "model", "content": "چهار."},
    {"role": "user", "content": "حالا در سه ضرب کن"},
]
print(client.chat_text(messages, system="دقیق باش", temperature=0.7)["text"])

for delta in client.chat_stream([{"role": "user", "content": "یک شعر بگو"}]):
    print(delta["text"], end="", flush=True)
```

## پرچم‌های waasolver

| پرچم | پیش‌فرض | توضیح |
| --- | --- | --- |
| `-cookie` / `-cookie-file` | — | هدر Cookie یک‌خطی / فایل (هدر، JSON افزونه Cookie-Editor، یا Netscape cookies.txt) |
| `-state` | `<data>/auth/<label>/storage-state.json` | storage state آماده |
| `-model` | `gemini-2.5-flash` | مدل صفحه (فقط URL؛ هر مدل فهرست‌شده کار می‌کند) |
| `-proxy` | — | `http://...` یا `socks5://...` برای خروجی حساب |
| `-listen` | `127.0.0.1:8787` | آدرس HTTP دیمن (برای دسترسی LAN: `0.0.0.0:8787` — فقط در شبکه‌ی مطمئن!) |
| `-lang` | `en` | زبان لاگ‌ها و پیام‌های خطا: `en`, `zh-CN`, `zh-TW`, `ja`, `ko`, `fr`, `de` |
| `-locale` / `-timezone` | `en-US` / `UTC` | زبان/زمان‌بندی اثرانگشت Firefox حساب |
| `-label` / `-authuser` | `default` / `0` | نام پوشه‌ی حساب / شماره‌ی `/u/N` |
| `-skip-page` | خاموش | **فقط دیباگ** — proof ممکن است رد شود |

**اندپوینت‌های دیمن:**

| اندپوینت | کار |
| --- | --- |
| `GET /health` | `{"ok":true,"ready":true,"rebuilding":false,"error":""}` |
| `POST /proof` | proof برای بدنه‌ی کامل GenerateContent (کلاینت از همین استفاده می‌کند) |
| `POST /prompt` | proof برای یک متن ساده + digest دلخواه |
| `POST /cookie` | تعویض زنده‌ی کوکی بدون ری‌استارت — افزونه از همین استفاده می‌کند: `{"cookie":"SID=...; SAPISID=..."}` |

**دسترسی از راه دور:** اگر دیمن را روی `0.0.0.0` بگذارید هر کسی در شبکه می‌تواند با حساب شما proof بگیرد؛ ترجیحاً همان localhost + تونل (مثلاً `ssh -L`) استفاده کنید.

## عیب‌یابی

| نشانه | معنا و راه‌حل |
| --- | --- |
| `Isolated sign-in session expired` / ریدایرکت به `accounts.google.com` | کوکی‌ها باطل شده؛ با دکمه‌ی «ارسال به waasolver» افزونه کوکی تازه بفرستید (یا از DevTools) |
| HTTP 401 `CREDENTIALS_MISSING` | نسخه‌ی قدیمی کلاینت که هدر `Cookie` نمی‌فرستد — `aistudio_client.py` را از main (v1.0.2+) جایگزین کنید |
| HTTP 403 `Region not supported.` | IP در منطقه‌ی پشتیبانی‌نشده (ایران، هنگ‌کنگ، ...)؛ پروکسی منطقه‌ی مجاز بگذارید |
| HTTP 403 با کد ۷ | proof رد شد — یک بار دیگر تلاش کنید؛ اگر تکرار شد کوکی تازه بدهید |
| خطای waasolver در کلاینت | دیمن اجرا نیست؛ مرحله‌ی ۲ را اجرا کنید |
| `WAA VM is (re)starting, retry shortly` | دیمن در حال ساخت VM است (مثلاً همین الان کوکی عوض شده) — چند ثانیه بعد دوباره |
| بعد از ساعت‌ها کار | VM هر ۱۲ ساعت خودش را بازسازی می‌کند؛ اگر خطا ماند دیمن را ری‌استارت کنید |

## محدودیت‌ها

- کلاینت فقط **متن** می‌فرستد (پیوست/عکس نه — solver پشتیبانی می‌کند ولی کلاینت ساده است)
- proof به متن درخواست bind است؛ هر پیام = proof جدید (خودکار)
- معماری‌های arm32/386/windows-arm64: بدون کتابخانه‌ی SpiderMonkey قابل build نیستند — این محدودیت upstream است، نه این ریپو
- اجرای `waasolver` روی دستگاهی که به VPN مجاز وصل است + کلاینت از هر جای دیگر

## بازسازی از سورس

فایل‌های `src/` دو فایل جدید روی سورس AIStudio2API هستند:

```bash
git clone https://github.com/Mag1cFall/AIStudio2API
cp src/waasolver.go     AIStudio2API/internal/aistudio/waasolver.go
mkdir -p AIStudio2API/cmd/waasolver
cp src/waasolver-main.go AIStudio2API/cmd/waasolver/main.go
```

سپس با zig/llvm-mingw و کتابخانه‌های پیش‌ساخته‌ی SpiderMonkey (مثل workflow همین ریپو):
`.github/workflows/build.yml` را ببینید — روی GitHub Actions خودش همه‌ی نسخه‌ها را می‌سازد و با UPX فشرده می‌کند؛ برای build محلی همان دستورها را بدون Actions اجرا کنید و در پایان اختیاری `upx --best waasolver-...` بزنید.

نسخه‌ی تست‌شده: AIStudio2API v0.3.17 (main @ Dec 2026) + `spidermonkey-v158.0.1-aistudio2api.2` — فایل `src/UPSTREAM-COMMIT` را ببینید.

## گزینه‌ی سرور کامل

اگر سرور همیشگی با API سازگار با OpenAI می‌خواهید، خودِ [AIStudio2API](https://github.com/Mag1cFall/AIStudio2API) از نسخه‌های جدید به‌طور پیش‌فرض بدون مرورگر است (بک‌اند SpiderMonkey) و حساب را با `aistudio2api setup --cookie "<کوکی>"` بدون مرورگر اضافه می‌کنید.

---

## License / لایسنس

MIT — بر پایه‌ی [AIStudio2API](https://github.com/Mag1cFall/AIStudio2API) (Copyright (c) 2026 Mag1cFall, MIT).

---

## English quick notes

Browserless client for Google AI Studio (no API key). Run `waasolver` (SpiderMonkey BotGuard WAA-proof daemon) with your `cookies.txt`, then use `aistudio_client.py`. Binaries: `windows-amd64`, `linux-amd64`, `linux-arm64` (also Android via Termux). arm32/386/windows-arm64 are impossible until upstream publishes SpiderMonkey builds for them.

All daemon logs and error messages are in **English** (internal Chinese strings are auto-translated via the embedded i18n catalog; `-lang` switches the locale).

The **browser extension** (`extension/` folder, Chrome/Edge Manifest V3) reads the AI Studio login cookies with one click — copy the `Cookie` header, download `cookies.txt` (Netscape), or push them straight into the running daemon (`POST /cookie`, hot swap, no restart). Details in the Persian sections above.
