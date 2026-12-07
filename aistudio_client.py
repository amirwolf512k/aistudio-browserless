#!/usr/bin/env python3
# -*- coding: utf-8 -*-
"""
aistudio_client.py — کلاینت بدون مرورگر برای Google AI Studio (بدون API key)

این اسکریپت درخواست‌های GenerateContent را مستقیم به endpoint خصوصی AI Studio
(alkalimakersuite-pa.clients6.google.com) می‌فرستد. برای عبور از بررسی WAA
(Web Activity Assurance)، proof تازه را از دیمن waasolver می‌گیرد —
دیمنی که BotGuard رسمی گوگل را داخل SpiderMonkey (بدون مرورگر) اجرا می‌کند.

پیش‌نیاز:
    1) اجرای waasolver با کوکی‌های شما:
         ./waasolver -cookie-file cookies.txt -listen 127.0.0.1:8787
    2) اجرای همین اسکریپت:
         python aistudio_client.py "سلام، خودت را معرفی کن"
         python aistudio_client.py --model gemini-2.5-flash --system "You are helpful" "what is 2+2?"

مهم:
    - کلاینت با هر درخواست هدر «Cookie» را هم می‌فرستد. بدون این هدر، endpoint
      با HTTP 401 «CREDENTIALS_MISSING» جواب می‌دهد (این دقیقاً همان خطای قبلی
      بود: upstream AIStudio2API همیشه Cookie می‌فرستد).
    - UA درخواست‌ها فایرفاکس 158 است تا با اثرانگشت BotGuard/SpiderMonkey دیمن
      waasolver (که فایرفاکسی است) هم‌خوان بماند؛ upstream هم همین می‌فرستد.
    - کوکی‌ها را تازه از مرورگرتان (اکنون در AI Studio لاگین هستید) کپی کنید.
    - کلاینت Set-Cookie های چرخشی گوگل را خودکار اعمال و در session.json ذخیره می‌کند؛
      اگر session باز هم باطل شد، دوباره از مرورگر کوکی تازه بدهید.
    - اگر IP شما در منطقه پشتیبانی‌نشده AI Studio است (مثل ایران یا هنگ‌کنگ)،
      کلاینت را از همان خروجی VPN/پروکسی‌ای که مرورگر با آن کار می‌کند اجرا کنید.
"""

import argparse
import base64
import hashlib
import json
import os
import re
import sys
import time
import uuid

import requests

ORIGIN = "https://aistudio.google.com"
RPC_BASE = "https://alkalimakersuite-pa.clients6.google.com/$rpc/google.internal.alkali.applications.makersuite.v1.MakerSuiteService/"
GENERATE_URL = RPC_BASE + "GenerateContent"
LOGGING_CONTEXT_URL = RPC_BASE + "GetLoggingContext"
LIST_MODELS_URL = RPC_BASE + "ListModels"

# کلید عمومی صفحه AI Studio (WIu0Nc) — در صورت چرخش، از صفحه با کوکی خودتان بخوانید
DEFAULT_API_KEY = "AIzaSyDdP816MREB3SkjZO04QXbjsigfcI0GWOs"
# UA فایرفاکس، هم‌راستا با اثرانگشت SpiderMonkey/BotGuard دیمن waasolver
# (upstream AIStudio2API هم روی همه‌ی RPCها UA فایرفاکس می‌فرستد)
USER_AGENT = ("Mozilla/5.0 (Windows NT 10.0; Win64; x64; rv:158.0) Gecko/20100101 "
              "Firefox/158.0")

# پوشه‌ی همین فایل: کوکی‌ها و session کنارش می‌مانند
BASE_DIR = os.path.dirname(os.path.abspath(__file__))
DEFAULT_COOKIE_FILE = os.path.join(BASE_DIR, "cookies.txt")
DEFAULT_SESSION_FILE = os.path.join(BASE_DIR, "session.json")

SAFETY_DEFAULT = [[None, None, 7, 5], [None, None, 8, 5],
                  [None, None, 9, 5], [None, None, 10, 5]]


def parse_cookie_header(header: str) -> dict:
    """کوکی‌ها را از سه فرمت می‌خواند (مثل waasolver):
    ۱) هدر خام Cookie:  name=value; name2=value2
    ۲) فایل Netscape cookies.txt (خروجی افزونه‌ی «Get cookies.txt»)
    ۳) JSON افزونه‌ی Cookie-Editor
    """
    text = (header or "").strip()
    if not text:
        return {}

    # ۱) JSON افزونه‌ی Cookie-Editor
    if text.startswith("[") or text.startswith("{"):
        try:
            data = json.loads(text)
        except ValueError:
            raise SystemExit("خطا: فایل کوکی JSON است ولی معتبر نیست — دوباره از افزونه خروجی بگیرید")
        if isinstance(data, dict):  # برخی خروجی‌ها {cookies: [...]} اند
            data = data.get("cookies", [])
        if not isinstance(data, list):
            raise SystemExit("خطا: ساختار JSON کوکی شناسایی نشد")
        cookies = {}
        for item in data:
            if isinstance(item, dict) and item.get("name") and item.get("value") is not None:
                cookies[item["name"]] = item["value"]
        if not cookies:
            raise SystemExit("خطا: در فایل JSON هیچ کوکی‌ای پیدا نشد")
        return cookies

    # ۲) فایل Netscape: هر خط ۷ ستون جداشده با tab
    #    domain  include_subdomains  path  secure  expiry  name  value
    rows = []
    for line in text.splitlines():
        s = line.strip()
        if not s or (s.startswith("#") and not s.startswith("#HttpOnly_")):
            continue  # خط خالی یا کامنت ساده
        if s.startswith("#HttpOnly_"):
            s = s[len("#HttpOnly_"):]
        fields = s.split("\t")
        if len(fields) >= 7:
            rows.append(fields)
    if rows:
        # اگر کوکیِ چند دامنه در فایل است، فقط دامنه‌های گوگل را نگه دار
        google_rows = [f for f in rows if "google.com" in f[0]]
        cookies = {}
        for f in (google_rows or rows):
            name, value = f[5].strip(), f[6].strip()
            if name:
                cookies[name] = value
        return cookies

    # ۳) هدر خام Cookie
    cookies = {}
    for part in text.replace("\n", " ").split(";"):
        part = part.strip()
        if not part or "=" not in part:
            continue
        name, _, value = part.partition("=")
        cookies[name.strip()] = value.strip()
    return cookies


class CookieState:
    """حالت کوکی با اعمال خودکار Set-Cookie برای جلوگیری از باطل شدن session."""

    REQUIRED = ("SAPISID", "__Secure-1PSID", "__Secure-3PSID")

    def __init__(self, initial: dict, path: str = DEFAULT_SESSION_FILE, source: str = None):
        self.cookies = dict(initial)
        self.path = path
        # مسیر فایل کوکی (اگر کوکی از فایل خوانده شده) برای مقایسه‌ی تازگی با session.json
        self.source = source
        self._load(path)

    def _load(self, path):
        if not os.path.exists(path):
            return
        try:
            with open(path, "r", encoding="utf-8") as f:
                saved = json.load(f)
        except Exception:
            return
        if not isinstance(saved, dict):
            return
        # session.json فقط وقتی اعمال می‌شود که از فایل کوکی تازه‌تر باشد؛
        # وگرنه بعد از تعویض کوکی، مقادیر کهنه‌ی session.json روی کوکیِ تازه
        # می‌نشیند و session همچنان باطل دیده می‌شود (فایل منبع حقیقت است).
        if self.source and os.path.exists(self.source) and \
                os.path.getmtime(path) <= os.path.getmtime(self.source):
            return
        self.cookies.update(saved)

    def save(self):
        try:
            with open(self.path, "w", encoding="utf-8") as f:
                json.dump(self.cookies, f, indent=2, ensure_ascii=False)
        except Exception:
            pass

    def merge_set_cookies(self, set_cookie_headers):
        for header in set_cookie_headers or []:
            first = header.split(";", 1)[0]
            name, sep, value = first.partition("=")
            if not sep:
                continue
            self.cookies[name.strip()] = value.strip()
        if set_cookie_headers:
            self.save()

    def header(self) -> str:
        return "; ".join(f"{k}={v}" for k, v in self.cookies.items())

    def value(self, name):
        return self.cookies.get(name)

    def validate(self):
        missing = [n for n in self.REQUIRED if not self.value(n)]
        if missing:
            raise SystemExit(f"خطا: کوکی‌های لازم پیدا نشد: {', '.join(missing)}\n"
                             "از مرورگري که همین حالا در AI Studio لاگین است، "
                             "کل هدر Cookie را کپی کنید.")


class AIEncoding:
    """کدگذاری JSPB برای هدر x-goog-ext-519733851-bin (از GetLoggingContext)."""

    @staticmethod
    def _varint(value: int) -> bytes:
        out = b""
        while True:
            bits = value & 0x7F
            value >>= 7
            out += bytes([bits | (0x80 if value else 0)])
            if not value:
                return out

    @classmethod
    def encode_fields(cls, fields) -> bytes:
        """آرایه‌ی JSON پاسخ GetLoggingContext را به protobuf باینری کد می‌کند."""
        out = b""
        for index, field in enumerate(fields):
            number = index + 1
            if field is None:
                continue
            if isinstance(field, str):
                payload = field.encode("utf-8")
                out += cls._varint(number << 3 | 2) + cls._varint(len(payload)) + payload
            elif isinstance(field, bool):
                out += cls._varint(number << 3) + cls._varint(1 if field else 0)
            elif isinstance(field, int):
                out += cls._varint(number << 3) + cls._varint(field)
        return out


class AIStudioClient:
    def __init__(self, cookie_header=None, cookie_file=None,
                 solver="http://127.0.0.1:8787", api_key=DEFAULT_API_KEY,
                 proxy=None, timeout=180):
        source = cookie_header
        loaded_from = None
        if not source and cookie_file:
            if not os.path.exists(cookie_file):
                # نام رایج دیگر (cookie.txt) هم امتحان شود
                fallback = os.path.join(os.path.dirname(cookie_file) or ".", "cookie.txt")
                if os.path.exists(fallback):
                    cookie_file = fallback
            if os.path.exists(cookie_file):
                with open(cookie_file, "r", encoding="utf-8") as f:
                    source = f.read()
                loaded_from = cookie_file
        if not source:
            raise SystemExit(
                f"خطا: کوکی داده نشد — فایل «{os.path.basename(cookie_file)}» کنار اسکریپت نیست.\n"
                "یا فایل کوکی را «cookies.txt» نام‌گذاری کنید، یا با --cookie-file بدهید،"
                " یا با افزونه‌ی مرورگر --cookie بفرستید.")
        self.state = CookieState(parse_cookie_header(source), source=loaded_from)
        self.state.validate()
        self.solver = solver.rstrip("/")
        self.api_key = api_key
        self.timeout = timeout
        self.session = requests.Session()
        if proxy:
            self.session.trust_env = False
            self.session.proxies = {"http": proxy, "https": proxy}
        self._ext_header = None

    # ---------------------------------------------------------------- auth

    def auth_header(self) -> str:
        """هدر Authorization سه‌تکه‌ی AI Studio با زمان جاری."""
        ts = int(time.time())
        parts = []
        for label, name in (("SAPISIDHASH", "SAPISID"),
                            ("SAPISID1PHASH", "__Secure-1PAPISID"),
                            ("SAPISID3PHASH", "__Secure-3PAPISID")):
            value = self.state.value(name) or self.state.value("SAPISID")
            digest = hashlib.sha1(f"{ts} {value} {ORIGIN}".encode()).hexdigest()
            parts.append(f"{label} {ts}_{digest}")
        return " ".join(parts)

    @staticmethod
    def visit_id() -> str:
        """شناسه‌ی بازدید صفحه، مثل خود صفحه: v1_ + base64(uuid4)."""
        return "v1_" + base64.b64encode(str(uuid.uuid4()).encode()).decode()

    def _base_headers(self, visit_id=None) -> dict:
        # هدر cookie مثل مرورگر با هر RPC فرستاده می‌شود — بدون آن endpoint با
        # HTTP 401 «CREDENTIALS_MISSING» جواب می‌دهد (upstream هم همیشه Cookie
        # می‌فرستد؛ SAPISIDHASH به‌تنهایی کافی نیست).
        headers = {
            "accept": "*/*",
            "accept-language": "en-US,en;q=0.5",
            "authorization": self.auth_header(),
            "content-type": "application/json+protobuf",
            "cookie": self.state.header(),
            "origin": ORIGIN,
            "referer": ORIGIN + "/",
            "sec-fetch-dest": "empty",
            "sec-fetch-mode": "cors",
            "sec-fetch-site": "same-site",
            "user-agent": USER_AGENT,
            "x-goog-api-key": self.api_key,
            "x-goog-authuser": "0",
            "x-user-agent": "grpc-web-javascript/0.1",
            "x-aistudio-visit-id": visit_id or self.visit_id(),
        }
        return headers

    def _post_rpc(self, url, body, headers):
        response = self.session.post(url, headers=headers,
                                     data=body.encode("utf-8"),
                                     timeout=self.timeout, stream=True)
        self.state.merge_set_cookies(response.headers.get("Set-Cookie"))
        return response

    # ------------------------------------------------------ logging context

    def ext_header(self, force=False):
        """هدر x-goog-ext-519733851-bin از GetLoggingContext (اختیاری ولی توصیه‌شده)."""
        if self._ext_header is not None and not force:
            return self._ext_header
        try:
            response = self._post_rpc(LOGGING_CONTEXT_URL, "[]", self._base_headers())
            if response.status_code == 200:
                body = json.loads(response.content.decode("utf-8"))
                encoded = AIEncoding.encode_fields(body)
                self._ext_header = base64.b64encode(encoded).decode()
        except Exception:
            self._ext_header = ""
        return self._ext_header

    # ------------------------------------------------------------- builders

    @staticmethod
    def _contents(messages):
        """[{role, content}] → شکل wire مربوط به field 2."""
        contents = []
        for message in messages:
            role = "model" if message.get("role") in ("model", "assistant") else "user"
            text = message.get("content", "")
            if not isinstance(text, str):
                raise SystemExit("خطا: content هر پیام باید متن باشد")
            contents.append([[[None, text]], role])
        return contents

    def build_body(self, messages, model, system=None, temperature=1.0,
                   max_output_tokens=32768, top_p=0.95, top_k=64, include_proof=True):
        """بدنه‌ی کامل GenerateContent؛ proof در field 5 (ایندکس 4) نوشته می‌شود."""
        contents = self._contents(messages)
        config = [None, None, None, max_output_tokens, temperature,
                  top_p, top_k, None, None, None, None, None, None, 1]
        body = [f"models/{model}", contents, SAFETY_DEFAULT, config, None]
        if system and system.strip():
            body.append([[[None, system]], "user"])
        else:
            body.append(None)
        while len(body) < 11:
            body.append(None)
        body[10] = 1
        if include_proof:
            body[4] = self.fetch_proof(body)
        return body

    # ---------------------------------------------------------------- proof

    def fetch_proof(self, body):
        """گرفتن proof تازه از دیمن waasolver برای همین بدنه."""
        payload = json.dumps({"body": body}, ensure_ascii=False).encode()
        try:
            response = requests.post(self.solver + "/proof", data=payload,
                                     headers={"content-type": "application/json"},
                                     timeout=300)
            if response.status_code != 200:
                raise SystemExit(f"خطای waasolver ({response.status_code}): {response.text[:300]}")
            proof = response.json().get("proof", "")
            if not proof.startswith("!"):
                raise SystemExit("خطای waasolver: proof نامعتبر")
            return proof
        except requests.ConnectionError:
            raise SystemExit("خطا: دیمن waasolver در حال اجرا نیست.\n"
                             f"اول اجرا کنید: ./waasolver -cookie-file cookies.txt -listen {self.solver}")

    # ----------------------------------------------------------------- chat

    def chat_text(self, messages, model="gemini-2.5-flash", system=None,
                  temperature=1.0, max_output_tokens=32768, top_p=0.95, top_k=64):
        """یک درخواست کامل؛ خروجی: dict با text/thoughts/usage/finish/response_id."""
        result = None
        for result in self.chat_stream(messages, model=model, system=system,
                                       temperature=temperature,
                                       max_output_tokens=max_output_tokens,
                                       top_p=top_p, top_k=top_k):
            pass
        if result is None:
            raise RuntimeError("پاسخی از AI Studio دریافت نشد")
        return result

    def chat_stream(self, messages, model="gemini-2.5-flash", system=None,
                    temperature=1.0, max_output_tokens=32768, top_p=0.95, top_k=64):
        """درخواست استریمی؛ فریم‌های کامل‌شده را به‌تدریج برمی‌گرداند."""
        body = self.build_body(messages, model, system=system,
                               temperature=temperature,
                               max_output_tokens=max_output_tokens,
                               top_p=top_p, top_k=top_k)
        headers = self._base_headers()
        ext = self.ext_header()
        if ext:
            headers["x-goog-ext-519733851-bin"] = ext
        response = self._post_rpc(GENERATE_URL,
                                  json.dumps(body, ensure_ascii=False), headers)
        if response.status_code != 200:
            raise RuntimeError(f"HTTP {response.status_code}: {response.text[:400]}")
        texts, thoughts, usage, finish, response_id = "", "", None, None, None
        for frame in self._stream_frames(response):
            text, thought = self._frame_text(frame)
            texts += text
            thoughts += thought
            if isinstance(frame, list) and len(frame) > 2 and isinstance(frame[2], list):
                usage = frame[2]
            if finish is None and isinstance(frame, list) and frame:
                for candidate in (frame[0] if isinstance(frame[0], list) else []):
                    if isinstance(candidate, list) and len(candidate) > 1 and isinstance(candidate[1], int):
                        finish = candidate[1]
                        break
            if response_id is None and isinstance(frame, list) and len(frame) > 7 and isinstance(frame[7], str):
                response_id = frame[7]
            yield {
                "text": texts, "thoughts": thoughts, "usage": usage,
                "finish_reason": finish, "response_id": response_id,
            }

    # -------------------------------------------------------------- parsing

    @staticmethod
    def parse_response(raw: bytes):
        """پاسخ کامل GenerateContent را به text/thoughts/usage تبدیل می‌کند."""
        try:
            root = json.loads(raw.decode("utf-8", "replace"))
        except json.JSONDecodeError:
            return {"text": raw.decode("utf-8", "replace"), "thoughts": "",
                    "usage": None, "finish_reason": None, "response_id": None}
        texts, thoughts = [], []
        usage = None
        finish_reason = None
        response_id = None
        for frame in (root[0] if root and isinstance(root[0], list) else []):
            if not isinstance(frame, list) or not frame:
                continue
            candidates = frame[0]
            if isinstance(candidates, list):
                for candidate in candidates:
                    if not isinstance(candidate, list) or not candidate:
                        continue
                    content = candidate[0]
                    if isinstance(content, list) and content:
                        parts = content[0]
                        if isinstance(parts, list):
                            for part in parts:
                                if isinstance(part, list) and len(part) > 1 and isinstance(part[1], str):
                                    is_thought = len(part) > 11 and part[11] == 1
                                    (thoughts if is_thought else texts).append(part[1])
                    if len(candidate) > 1 and isinstance(candidate[1], int) and finish_reason is None:
                        finish_reason = candidate[1]
            if len(frame) > 2 and isinstance(frame[2], list):
                usage = frame[2]
            if len(frame) > 7 and isinstance(frame[7], str):
                response_id = frame[7]
        return {
            "text": "".join(texts),
            "thoughts": "".join(thoughts),
            "usage": usage,
            "finish_reason": finish_reason,
            "response_id": response_id,
        }

    def _stream_frames(self, response):
        """فریم‌های کامل‌شده را به‌صورت تدریجی برمی‌گرداند (تعداد دیده‌شده را می‌شمارد)."""
        seen = 0
        buffer = b""
        for chunk in response.iter_content(chunk_size=8192):
            if not chunk:
                continue
            buffer += chunk
            try:
                root = json.loads(buffer.decode("utf-8", "replace"))
            except json.JSONDecodeError:
                continue
            frames = root[0] if root and isinstance(root[0], list) else []
            while seen < len(frames):
                frame = frames[seen]
                seen += 1
                yield frame

    @staticmethod
    def _frame_text(frame):
        """متن/تفکر یک فریم را جدا می‌کند."""
        text, thought = "", ""
        if isinstance(frame, list) and frame and isinstance(frame[0], list):
            for candidate in frame[0]:
                if not isinstance(candidate, list) or not candidate:
                    continue
                content = candidate[0]
                if isinstance(content, list) and content and isinstance(content[0], list):
                    for part in content[0]:
                        if isinstance(part, list) and len(part) > 1 and isinstance(part[1], str):
                            is_thought = len(part) > 11 and part[11] == 1
                            if is_thought:
                                thought += part[1]
                            else:
                                text += part[1]
        usage = frame[2] if isinstance(frame, list) and len(frame) > 2 and isinstance(frame[2], list) else None
        return {"text": text, "thoughts": thought, "usage": usage}

    # ---------------------------------------------------------------- models

    def models(self):
        """فهرست شناسه‌ی مدل‌های قابل استفاده برای حساب."""
        headers = self._base_headers()
        response = self._post_rpc(LIST_MODELS_URL, "[]", headers)
        if response.status_code != 200:
            raise RuntimeError(f"ListModels HTTP {response.status_code}: {response.text[:300]}")
        root = json.loads(response.content.decode("utf-8", "replace"))
        rows = root[0] if root and isinstance(root[0], list) else []
        model_ids = []
        for row in rows:
            if isinstance(row, list) and row and isinstance(row[0], str):
                model_ids.append(row[0])
        return model_ids


def main():
    parser = argparse.ArgumentParser(description="AI Studio بدون مرورگر و بدون API key")
    parser.add_argument("prompt", nargs="*", help="متن پیام")
    parser.add_argument("-m", "--model", default="gemini-2.5-flash")
    parser.add_argument("-s", "--system", default=None, help="دستورالعمل سیستم")
    parser.add_argument("--cookie", default=None, help="هدر Cookie به‌صورت یک خط")
    parser.add_argument("--cookie-file", default=DEFAULT_COOKIE_FILE,
                        help="فایل کوکی: هدر خام، Netscape cookies.txt یا JSON افزونه‌ی Cookie-Editor")
    parser.add_argument("--solver", default="http://127.0.0.1:8787")
    parser.add_argument("--proxy", default=None, help="مثلاً socks5h://127.0.0.1:1080")
    parser.add_argument("--temperature", type=float, default=1.0)
    parser.add_argument("--max-output-tokens", type=int, default=32768)
    parser.add_argument("--top-p", type=float, default=0.95)
    parser.add_argument("--top-k", type=int, default=64)
    parser.add_argument("--models", action="store_true", help="فهرست مدل‌ها")
    parser.add_argument("--raw", action="store_true", help="چاپ پاسخ خام JSON")
    args = parser.parse_args()

    client = AIStudioClient(cookie_header=args.cookie, cookie_file=args.cookie_file,
                            solver=args.solver, proxy=args.proxy)

    if args.models:
        for model_id in client.models():
            print(model_id)
        return

    prompt = " ".join(args.prompt).strip()
    if not prompt:
        prompt = "سلام، خودت را معرفی کن"

    started = time.time()
    result = client.chat_text(
        [{"role": "user", "content": prompt}],
        model=args.model, system=args.system,
        temperature=args.temperature,
        max_output_tokens=args.max_output_tokens,
        top_p=args.top_p, top_k=args.top_k)
    if args.raw:
        print(json.dumps(result, ensure_ascii=False, indent=2))
        return
    print(result["text"])
    if result["usage"]:
        print(f"\n[usage: {result['usage']} | finish: {result['finish_reason']} | "
              f"{time.time() - started:.1f}s]", file=sys.stderr)


if __name__ == "__main__":
    main()
