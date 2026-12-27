"""Run with Python + Playwright and Chrome while Orbit is listening on port 9780."""

import argparse
from pathlib import Path
from urllib.parse import urlsplit

from playwright.sync_api import sync_playwright

BASE = "http://127.0.0.1:9780/"
WEB = Path(__file__).resolve().parents[1] / "web"


def test_effects(browser, live):
    page = browser.new_page(reduced_motion="no-preference")
    errors = []
    page.on("pageerror", lambda exc: errors.append(str(exc)))
    page.on("console", lambda msg: errors.append(msg.text) if msg.type == "error" else None)

    def serve(route):
        req = route.request
        if req.method != "GET":
            errors.append(f"Blocked unexpected {req.method} request to Orbit")
            return route.abort()
        path = urlsplit(req.url).path.lstrip("/")
        if live or path.startswith("api/"):
            return route.continue_()
        route.fulfill(path=WEB / (path or "index.html"))

    # Scope the read-only guard to Orbit, leaving browser and OS integrations alone.
    page.route(BASE + "**", serve)
    page.set_default_timeout(8000)

    def check(mode, animated=None):
        page.wait_for_selector(f'html[data-motion="{mode}"] .hostname')
        if animated is None:
            return
        page.wait_for_timeout(250)
        changed = page.locator("#dusk").evaluate("""async canvas => {
            const first = canvas.toDataURL()
            for (let i = 0; i < 4; i++) {
                await new Promise(resolve => setTimeout(resolve, 210))
                if (canvas.toDataURL() !== first) return true
            }
            return false
        }""")
        assert changed == animated, f"Unexpected canvas motion in {mode} mode"

    def choose(mode, save=True):
        page.click("[data-do=settings]")
        page.click(f"dialog [data-motion-choice={mode}]")
        page.click("dialog [type=submit]" if save else "dialog [data-do=close]")
        page.wait_for_selector("dialog", state="hidden")

    page.goto(BASE)
    check("full", True)
    page.locator("#stargaze").click()
    page.click("[data-do=settings]")
    page.click("[data-tone=night]")
    page.click("[data-weather-choice=snow]")
    page.click("dialog [type=submit]")
    page.reload()
    check("full", True)
    assert page.locator("html").get_attribute("data-sky") == "night"
    assert page.evaluate("localStorage.orbitWeather") == "snow"
    choose("lite")
    page.reload()
    check("lite")
    choose("off", save=False)
    check("lite")
    assert page.evaluate("localStorage.orbitMotion") == "lite"
    choose("off")
    page.reload()
    check("off", False)
    choose("full")
    page.emulate_media(reduced_motion="reduce")
    check("off", False)
    page.emulate_media(reduced_motion="no-preference")
    check("full", True)
    for width in (320, 390, 768, 1024, 1440):
        page.set_viewport_size({"width": width, "height": 830})
        page.wait_for_timeout(200)
        assert page.evaluate("document.documentElement.scrollWidth <= innerWidth"), width
    assert not errors, errors
    page.close()


if __name__ == "__main__":
    parser = argparse.ArgumentParser()
    parser.add_argument("--live", action="store_true", help="Use assets embedded in Orbit")
    args = parser.parse_args()
    with sync_playwright() as pw:
        chrome = pw.chromium.launch(channel="chrome", headless=True)
        test_effects(chrome, args.live)
        chrome.close()
    print("PASS: motion modes, persistence, cancel, reduced motion, responsive widths")
