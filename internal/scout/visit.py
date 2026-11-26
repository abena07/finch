"""Opens one link in a fresh headless browser and reports what the page does.

Runs on the scout sprite, which has internet but holds no secrets and is
restored to a clean checkpoint after every visit. Usage: python3 - <url>,
with this file on stdin. Prints one JSON object.
"""
import base64
import json
import re
import signal
import sys
from urllib.parse import urlsplit

signal.signal(signal.SIGALRM, lambda *_: (print(json.dumps({"error": "the page took too long"})), sys.exit(0)))
signal.alarm(45)

from playwright.sync_api import sync_playwright  # noqa: E402

PHONE = ("Mozilla/5.0 (Linux; Android 14; Pixel 8) AppleWebKit/537.36 "
         "(KHTML, like Gecko) Chrome/131.0.0.0 Mobile Safari/537.36")
FIELDS = r"""() => [...document.querySelectorAll('input, select, textarea')].map(e => {
  const label = e.labels && e.labels[0] ? e.labels[0].innerText : '';
  return [e.type || '', e.name || '', e.id || '', e.placeholder || '', e.autocomplete || '',
          e.getAttribute('aria-label') || '', label, e.inputMode || ''].join(' ').toLowerCase();
})"""
KINDS = {
    "pin": r"\bpin\b|passcode|mpin|momo pin|wallet pin",
    "password": r"password|passwd|\bpass\b",
    "one-time code": r"\botp\b|one.time|verification code|sms code",
    "card number": r"card.?num|cc-?number|cardnumber|card no|\bpan\b",
    "card security code": r"\bcvv\b|\bcvc\b|security code|cc-csc",
}


def main():
    url = sys.argv[1].strip()
    if not re.match(r"^https?://", url, re.I):
        url = "https://" + url
    if urlsplit(url).scheme not in ("http", "https"):
        print(json.dumps({"error": "not a web link"}))
        return
    out = {"url": url, "hops": [], "asks_for": [], "download": None}
    with sync_playwright() as p:
        browser = p.chromium.launch()
        ctx = browser.new_context(user_agent=PHONE, viewport={"width": 390, "height": 760},
                                  ignore_https_errors=True, accept_downloads=True)
        page = ctx.new_page()

        def on_download(d):
            out["download"] = d.suggested_filename
            d.cancel()
        page.on("download", on_download)
        try:
            res = page.goto(url, timeout=25000, wait_until="domcontentloaded")
        except Exception as e:  # unreachable, refused, or a download instead of a page
            if not out["download"]:
                out["error"] = "could not open it: " + str(e).splitlines()[0][:160]
            print(json.dumps(out))
            return
        req = res.request if res else None
        while req is not None:
            out["hops"].insert(0, req.url)
            req = req.redirected_from
        page.wait_for_timeout(2500)
        out["final_url"] = page.url
        out["status"] = res.status if res else None
        out["title"] = (page.title() or "")[:160]
        fields = []
        for frame in page.frames:
            try:
                fields += frame.evaluate(FIELDS)
            except Exception:
                pass
        # each box counts once, as the first kind it matches; a hidden-typing box
        # with no other clue is a password
        for f in fields:
            kind = next((k for k, pattern in KINDS.items() if re.search(pattern, f.split(" ", 1)[1] if " " in f else "")), None)
            if kind is None and f.startswith("password "):
                kind = "password"
            if kind and kind not in out["asks_for"]:
                out["asks_for"].append(kind)
        try:
            out["text"] = re.sub(r"\s+", " ", page.inner_text("body"))[:600]
        except Exception:
            out["text"] = ""
        shot = page.screenshot(type="jpeg", quality=55)
        out["screenshot"] = base64.b64encode(shot).decode()
        browser.close()
    print(json.dumps(out))


main()
