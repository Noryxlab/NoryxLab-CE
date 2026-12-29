#!/usr/bin/env python3
"""Open an editor in a real browser engine and prove that an extension's panel
actually renders - not that the extension is installed, not that its files
are served, but that a person clicking its icon sees something.

    python3 scripts/ops/webview_probe.py https://sandbox.example.org/workspaces/<id>/ \
        --engine webkit --view Continue --expect "Select model"

Exit status is 0 when the panel's inner frame has content (and carries the
expected text, when one is given), 1 otherwise. On failure it prints every
console error, page error and failed request from every frame, including the
webview's own cross-origin frame, which no console shortcut shows a person.

Why this exists. On 2026-12-29 the Continue panel was blank in Safari for
every workspace. Every control the platform had answered "fine": the
extension was installed, activated, its 4 MB of interface served with a 200.
The defect lived in the browser - WebKit does not route module loads from a
webview through its service worker - and nothing we ran ever looked there. A
whole evening of wrong conclusions followed, including probes that opened the
command palette and typed into VS Code's built-in Chat, mistaking it for the
panel under test. Hence: click the icon, read the frame, in both engines.

Needs Playwright with its WebKit build; Chrome is used through the installed
Google Chrome ("chrome" channel):

    python3 -m venv .venv && .venv/bin/pip install playwright
    .venv/bin/playwright install webkit
"""
import argparse
import json
import sys

from playwright.sync_api import sync_playwright


def main() -> int:
    parser = argparse.ArgumentParser(description=__doc__.split("\n\n")[0])
    parser.add_argument("url", help="the editor's address, with its base path")
    parser.add_argument("--engine", choices=("chrome", "webkit"), default="webkit")
    parser.add_argument("--view", default="Continue",
                        help="activity-bar icon to click, matched on its aria-label")
    parser.add_argument("--expect", default=None,
                        help="text that must appear in the panel once rendered")
    parser.add_argument("--settle", type=int, default=15, help="seconds to let the workbench load")
    parser.add_argument("--wait", type=int, default=25, help="seconds to let the panel render")
    parser.add_argument("--screenshot", default=None, help="write a PNG of the final state here")
    args = parser.parse_args()

    console, errors, failed = [], [], []
    with sync_playwright() as p:
        if args.engine == "chrome":
            browser = p.chromium.launch(channel="chrome", headless=True)
        else:
            browser = p.webkit.launch()
        page = browser.new_context(viewport={"width": 1400, "height": 900}).new_page()
        page.on("console", lambda m: m.type in ("error", "warning") and console.append(f"[{m.type}] {m.text[:300]}"))
        page.on("pageerror", lambda e: errors.append(str(e)[:400]))
        page.on("requestfailed", lambda r: failed.append(f"{r.failure} {r.url[:160]}"))

        page.goto(args.url, wait_until="domcontentloaded", timeout=90000)
        page.wait_for_timeout(args.settle * 1000)
        icon = page.locator(f'.activitybar [aria-label*="{args.view}" i]').first
        if icon.count() == 0:
            print(f"FAIL: no activity-bar icon matches {args.view!r}", file=sys.stderr)
            browser.close()
            return 1
        icon.click(timeout=10000)
        page.wait_for_timeout(args.wait * 1000)

        # The panel's content lives in the innermost webview frame: the one
        # whose document owns a #root (or at least a body with text).
        panel = None
        for frame in page.frames:
            try:
                info = frame.evaluate("""() => {
                    const root = document.getElementById('root');
                    return {hasRoot: !!root,
                            children: root ? root.childElementCount : document.body ? document.body.childElementCount : 0,
                            text: (document.body && document.body.innerText || '').replace(/\\s+/g, ' ').slice(0, 300)}}""")
            except Exception:
                continue
            if info["hasRoot"]:
                panel = info
                break
        if args.screenshot:
            page.screenshot(path=args.screenshot)
        browser.close()

    ok = bool(panel) and panel["children"] > 0 and (args.expect is None or args.expect in panel["text"])
    verdict = "OK" if ok else "FAIL"
    print(f"{verdict} [{args.engine}] {args.view}: " + (
        f"{panel['children']} element(s) under #root; text: {panel['text'][:120]!r}" if panel
        else "no frame with a #root was found - the webview never produced a document"))
    if not ok:
        for label, rows in (("page errors", errors), ("failed requests", failed), ("console", console)):
            print(f"--- {label} ({len(rows)})")
            for row in dict.fromkeys(rows):
                print("   ", row)
    return 0 if ok else 1


if __name__ == "__main__":
    sys.exit(main())
