"""Read-only Orbit interaction checks. Run with Python, Playwright and Chrome."""

import argparse
from pathlib import Path
from urllib.parse import urlsplit

from playwright.sync_api import sync_playwright

BASE = "http://127.0.0.1:9780/"
WEB = Path(__file__).resolve().parents[1] / "web"

# Sample just the click region in backing pixels, including on high-DPI displays.
PROBE = """([x, y]) => {
    const canvas = document.querySelector('#orbit-fx')
    if (!canvas || !canvas.width || !canvas.height) return false
    const box = canvas.getBoundingClientRect()
    if (!box.width || !box.height) return false
    const sx = canvas.width / box.width, sy = canvas.height / box.height
    const data = canvas.getContext('2d').getImageData(
        (x - box.left - 55) * sx, (y - box.top - 55) * sy, 110 * sx, 110 * sy
    ).data
    for (let i = 3; i < data.length; i += 4) if (data[i]) return true
    return false
}"""


def check(browser, live, mobile=False):
    page = browser.new_page(
        viewport={"width": 390 if mobile else 1366, "height": 844},
        has_touch=mobile, is_mobile=mobile, device_scale_factor=2 if mobile else 1,
        reduced_motion="no-preference",
    )
    errors = []
    page.on("pageerror", lambda exc: errors.append(str(exc)))
    page.on("console", lambda msg: errors.append(msg.text) if msg.type == "error" else None)

    def serve(route):
        request = route.request
        if request.method != "GET":
            errors.append(f"Blocked unexpected {request.method} request to Orbit")
            return route.abort()
        path = urlsplit(request.url).path.lstrip("/")
        if live or path.startswith("api/"):
            return route.continue_()
        route.fulfill(path=WEB / (path or "index.html"))

    page.route(BASE + "**", serve)
    page.set_default_timeout(8000)
    page.goto(BASE)
    page.wait_for_selector('html[data-motion="full"] .hostname')

    def press(selector=None, animated=True):
        # Mobile Chromium may redirect a tap in a narrow gutter to a nearby
        # service button. Use the noninteractive part of the page heading.
        heading = page.locator("h1").bounding_box()
        pos = [round(heading["x"] + heading["width"]/3), round(heading["y"] + heading["height"]/2)]
        if selector:
            target = page.locator(selector)
            target.wait_for()
            target.scroll_into_view_if_needed()
            box = target.bounding_box()
            pos = [round(box["x"] + box["width"] / 2), round(box["y"] + box["height"] / 2)]
        idle = f"point => !({PROBE})(point)"
        page.wait_for_function(idle, arg=pos, polling=80)
        if animated:
            # Sample frames in the renderer so a busy browser or delayed
            # driver roundtrip cannot skip the entire short animation.
            page.evaluate("""point => {
              const probe = """ + PROBE + """
              window.fxSeen = false
              window.addEventListener("click", () => {
                const until = performance.now() + 4000
                const check = () => {
                  if (probe(point)) window.fxSeen = true
                  else if (performance.now() < until) requestAnimationFrame(check)
                }
                requestAnimationFrame(check)
              }, {once: true})
            }""", pos)
        if mobile:
            page.touchscreen.tap(*pos)
        else:
            page.mouse.click(*pos)
        if animated:
            page.wait_for_function("() => window.fxSeen", timeout=4500)
            page.wait_for_function(idle, arg=pos, polling=80)
        else:
            for _ in range(8):
                assert not page.evaluate(PROBE, pos), "Motion was disabled but pixels appeared"
                page.wait_for_timeout(50)

    press()
    press('#views [data-do="list"]')
    assert page.locator('#views [data-do="list"]').evaluate("el => el.classList.contains('active')")
    page.fill("#query", "zz-no-such-orbit-service-86531")
    page.click('[data-do="clear"]')
    assert page.input_value("#query") == ""
    page.click("#add")
    page.wait_for_selector("dialog[open] [name=port]")
    page.keyboard.press("Escape")
    page.wait_for_selector("dialog", state="hidden")
    page.click('nav a[href="#history"]')
    page.wait_for_selector('nav a.selected[href="#history"]')
    press(".brand")
    page.wait_for_selector('nav a.selected[href="#home"]')
    assert page.evaluate("document.documentElement.scrollWidth <= innerWidth")

    page.click('#views [data-do="atlas"]')
    page.wait_for_selector(".atlas")
    if page.locator(".satellite").count():
        page.locator(".satellite").first.click()
        page.wait_for_selector("dialog[open] .serviceHero")
        page.keyboard.press("Escape")
        page.wait_for_selector("dialog", state="hidden")
        if page.locator('.pages [data-do="next"]').count():
            page.click('.pages [data-do="next"]')
            page.click('.pages [data-do="prev"]')
    page.click('#views [data-do="list"]')
    page.click("[data-do=settings]")
    page.click('[data-surface-choice="classic"]')
    page.click('[data-click-choice="pixel"]')
    page.click("dialog [type=submit]")
    page.reload()
    page.wait_for_selector('html[data-surface="classic"] .hostname')
    assert page.evaluate("localStorage.orbitClicks") == "pixel"
    press()
    page.click("[data-do=settings]")
    page.click('[data-surface-choice="glass"]')
    page.click('[data-click-choice="drop"]')
    page.click("dialog [type=submit]")
    page.wait_for_selector('html[data-surface="glass"] #silk')
    assert page.evaluate("localStorage.orbitClicks") == "drop"

    for mode in ("off", "full"):
        page.click("[data-do=settings]")
        page.click(f"dialog [data-motion-choice={mode}]")
        page.click("dialog [type=submit]")
        page.wait_for_selector(f'html[data-motion="{mode}"] .hostname')
        if mode == "off":
            press(animated=False)
    page.emulate_media(reduced_motion="reduce")
    page.wait_for_selector('html[data-motion="off"] .hostname')
    press('#views [data-do="list"]', animated=False)
    assert page.locator('#views [data-do="list"].active').is_visible()
    assert not errors, errors
    page.close()


if __name__ == "__main__":
    parser = argparse.ArgumentParser()
    parser.add_argument("--live", action="store_true", help="Test embedded front-end assets")
    args = parser.parse_args()
    with sync_playwright() as pw:
        chrome = pw.chromium.launch(channel="chrome", headless=True)
        check(chrome, args.live)
        check(chrome, args.live, mobile=True)
        chrome.close()
    print("PASS: click and tap effects, search, glass themes, atlas, views, dialogs, logo, disabled and reduced motion")
