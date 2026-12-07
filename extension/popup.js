// AI Studio Cookie Export — popup logic
// توابع خالص بالا (تست‌شده با Node)، وابسته به chrome پایین.

/* ---------- pure helpers (unit-testable) ---------- */

// کوکی‌های حیاتی برای لاگین AI Studio
function missingRequiredCookies(names) {
  const required = ["SID", "HSID", "SSID", "SAPISID"];
  return required.filter((name) => !names.includes(name));
}

// هدر Cookie یک‌خطی: name=value; name=value
function formatCookieHeader(cookies) {
  return cookies.map((c) => c.name + "=" + c.value).join("; ");
}

// قالب Netscape cookies.txt
// domain  TAB  includeSubdomains(TRUE/FALSE)  TAB  path  TAB  secure  TAB  expiry  TAB  name  TAB  value
function toNetscapeText(cookies) {
  const lines = ["# Netscape HTTP Cookie File", "# https://curl.se/docs/http-cookies.html", ""];
  for (const c of cookies) {
    const domain = c.hostOnly ? c.domain : "." + c.domain.replace(/^\./, "");
    const includeSubdomains = c.hostOnly ? "FALSE" : "TRUE";
    const secure = c.secure ? "TRUE" : "FALSE";
    const expiry = Math.floor(c.expirationDate || 0);
    lines.push(`${domain}\t${includeSubdomains}\t${c.path || "/"}\t${secure}\t${expiry}\t${c.name}\t${c.value}`);
  }
  return lines.join("\n") + "\n";
}

// قالب افزونه Cookie-Editor (JSON آرایه‌ای)
function toCookieEditorJSON(cookies) {
  return JSON.stringify(
    cookies.map((c) => ({
      name: c.name,
      value: c.value,
      domain: (c.hostOnly ? "" : ".") + c.domain.replace(/^\./, ""),
      path: c.path || "/",
      secure: !!c.secure,
      httpOnly: !!c.httpOnly,
      sameSite: c.sameSite === "no_restriction" ? "no_restriction" : "unspecified",
      expirationDate: c.expirationDate || null,
    })),
    null,
    2
  );
}

// فیلتر کوکی‌های بی‌ربط (تحلیل‌گرها و …) — همه نگه داشته می‌شوند، فقط برای شمارش دسته‌بندی
function countEssential(cookies) {
  const essential = ["SID", "HSID", "SSID", "SAPISID", "__Secure-1PAPISID", "__Secure-3PAPISID", "__Secure-ENID", "NID", "AEC", "LSID"];
  return cookies.filter((c) => essential.includes(c.name)).length;
}

/* ---------- tests when run under Node (node popup.js --test) ---------- */
if (typeof process !== "undefined" && process.argv && process.argv.includes("--test")) {
  const sample = [
    { name: "SID", value: "v1", domain: "google.com", hostOnly: false, path: "/", secure: true, httpOnly: true, expirationDate: 1893456000, sameSite: "no_restriction" },
    { name: "SAPISID", value: "v2", domain: "google.com", hostOnly: false, path: "/", secure: true, httpOnly: false, expirationDate: 1893456000 },
    { name: "AISTUDIO_HOST", value: "v3", domain: "aistudio.google.com", hostOnly: true, path: "/", secure: true, httpOnly: false, expirationDate: 1893456000 },
  ];
  const assert = require("assert");
  assert.strictEqual(formatCookieHeader(sample), "SID=v1; SAPISID=v2; AISTUDIO_HOST=v3");
  assert.deepStrictEqual(missingRequiredCookies(["SID", "SAPISID"]), ["HSID", "SSID"]);
  assert.deepStrictEqual(missingRequiredCookies(["SID", "HSID", "SSID", "SAPISID"]), []);
  const netscape = toNetscapeText(sample);
  assert.ok(netscape.startsWith("# Netscape HTTP Cookie File"));
  assert.ok(netscape.includes(".google.com\tTRUE\t/\tTRUE\t1893456000\tSID\tv1"));
  assert.ok(netscape.includes("aistudio.google.com\tFALSE\t/\tTRUE\t1893456000\tAISTUDIO_HOST\tv3"));
  const editorJSON = JSON.parse(toCookieEditorJSON(sample));
  assert.strictEqual(editorJSON.length, 3);
  assert.strictEqual(editorJSON[0].domain, ".google.com");
  assert.strictEqual(editorJSON[0].httpOnly, true);
  assert.strictEqual(editorJSON[2].domain, "aistudio.google.com");
  assert.strictEqual(countEssential(sample), 2);
  console.log("ALL POPUP.JS TESTS PASSED ✓");
}

/* ---------- chrome glue (extension runtime only) ---------- */
if (typeof chrome !== "undefined" && chrome.cookies) {
  const AI_STUDIO_URL = "https://aistudio.google.com/";
  const WAASOLVER = "http://127.0.0.1:8787";

  const $ = (id) => document.getElementById(id);
  let currentCookies = [];

  function setStatus(kind, title, detail) {
    $("statusDot").className = "dot " + kind;
    $("statusTitle").textContent = title;
    $("statusDetail").textContent = detail || "";
  }

  function toast(message, isError) {
    const el = $("toast");
    el.textContent = message;
    el.className = isError ? "err" : "";
    setTimeout(() => el.classList.add("hidden"), 3500);
  }

  function refresh() {
    chrome.cookies.getAll({ url: AI_STUDIO_URL }, (cookies) => {
      currentCookies = cookies || [];
      const names = currentCookies.map((c) => c.name);
      const missing = missingRequiredCookies(names);

      if (currentCookies.length === 0) {
        setStatus("bad", "کوکی‌ای پیدا نشد", "اول وارد aistudio.google.com شوید، بعد این پنجره را دوباره باز کنید.");
      } else if (missing.length > 0) {
        setStatus("bad", "لاگین کامل نیست", "این کوکی‌ها موجود نیستند: " + missing.join(", "));
      } else {
        setStatus("ok", "لاگین شناسایی شد ✓", currentCookies.length + " کوکی آماده است — همه‌ی دکمه‌ها فعال‌اند.");
      }

      $("cookieList").classList.toggle("hidden", currentCookies.length === 0);
      $("cookieCount").textContent = String(currentCookies.length);
      $("requiredOk").textContent = missing.length === 0 ? "همه موجود ✓" : missing.length + " مورد کم دارد";
      $("missingHint").textContent = missing.length ? "کوکی‌های ناقص: " + missing.join(", ") : "";

      const ready = currentCookies.length > 0 && missing.length === 0;
      $("btnSend").disabled = !ready;
      $("btnCopy").disabled = currentCookies.length === 0;
      $("btnDownload").disabled = currentCookies.length === 0;
      $("btnJson").disabled = currentCookies.length === 0;
    });
  }

  function copyText(text, okMessage) {
    navigator.clipboard.writeText(text).then(
      () => toast(okMessage),
      () => toast("کپی ناموفق بود", true)
    );
  }

  $("btnCopy").addEventListener("click", () => {
    copyText(formatCookieHeader(currentCookies), "هدر Cookie کپی شد ✓");
  });

  $("btnJson").addEventListener("click", () => {
    copyText(toCookieEditorJSON(currentCookies), "JSON کپی شد ✓");
  });

  $("btnDownload").addEventListener("click", () => {
    const blob = new Blob([toNetscapeText(currentCookies)], { type: "text/plain" });
    const url = URL.createObjectURL(blob);
    chrome.downloads.download(
      { url, filename: "cookies.txt", saveAs: true },
      (id) => {
        if (id === undefined) toast("دانلود ناموفق بود", true);
        setTimeout(() => URL.revokeObjectURL(url), 10000);
      }
    );
  });

  $("btnOpen").addEventListener("click", () => {
    chrome.tabs.create({ url: AI_STUDIO_URL });
  });

  $("btnSend").addEventListener("click", () => {
    const button = $("btnSend");
    button.disabled = true;
    setStatus("busy", "در حال ارسال به waasolver…", "کوکی ارسال شد؛ دیمن VM را از نو می‌سازد (تا ~۱ دقیقه).");
    const controller = new AbortController();
    const timer = setTimeout(() => controller.abort(), 180000);
    fetch(WAASOLVER + "/cookie", {
      method: "POST",
      headers: { "content-type": "application/json" },
      body: JSON.stringify({ cookie: formatCookieHeader(currentCookies) }),
      signal: controller.signal,
    })
      .then(async (response) => ({ status: response.status, body: await response.json().catch(() => ({})) }))
      .then(({ status, body }) => {
        clearTimeout(timer);
        if (status === 200 && body.ready) {
          setStatus("ok", "کوکی تازه شد ✓", "دیمن waasolver کوکی جدید را گرفت و VM را از نو ساخت.");
          toast("ارسال موفق ✓");
        } else {
          setStatus("bad", "waasolver خطا داد", (body && body.error) || "HTTP " + status);
        }
      })
      .catch((error) => {
        clearTimeout(timer);
        const message = error.name === "AbortError" ? "مهلت تمام شد" : "دیمن روی 127.0.0.1:8787 در دسترس نیست";
        setStatus("bad", "ارتباط برقرار نشد", message + " — با «کپی هدر» یا «دانلود cookies.txt» بفرستید.");
      })
      .finally(() => {
        button.disabled = false;
        refresh();
      });
  });

  refresh();
}
