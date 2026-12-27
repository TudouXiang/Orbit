"""Live status over local SSE, using a disposable panel and service entry.

Run python tests/state_stream.py --exe path/to/Orbit.exe. No service lifecycle,
Tailscale changes or external requests are allowed in the browser.
"""

import argparse
from pathlib import Path
from time import monotonic
from urllib.parse import urlsplit

from playwright.sync_api import sync_playwright

from workflow import isolated_server


def check(browser, base, auth):
    context = browser.new_context(reduced_motion="reduce", service_workers="block")
    context.set_default_timeout(14000)
    context.add_init_script("localStorage.orbitInterval='5'")
    page = context.new_page()
    errors, states, streams = [], [], []
    page.on("pageerror", lambda exc: errors.append(str(exc)))

    def guard(route):
        request = route.request
        path = urlsplit(request.url).path
        if not request.url.startswith(base + "/"):
            # Some local antivirus tools inject extra requests in Chrome.
            return route.abort()
        allowed = False
        if request.method == "POST" and path == "/api/action":
            body = request.post_data_json
            allowed = body["action"] == "save" and body["port"] == 0 and body["service"]["port"] == 19999
        else:
            allowed = request.method == "GET"
        if not allowed:
            errors.append("unexpected " + path)
            return route.abort()
        if path == "/api/state":
            states.append(request.url)
        if path == "/api/state/stream":
            streams.append(request.url)
            assert request.headers.get("x-orbit") == "1" and "x-orbit-key" not in request.headers
        route.continue_(headers={**request.headers, "authorization": auth})

    context.route("**/*", guard)
    def wait(expression):
        deadline = monotonic() + 14
        while monotonic() < deadline:
            if page.evaluate(expression):
                return
            page.wait_for_timeout(80)
        raise AssertionError((expression, errors, len(states), len(streams)))

    page.goto(base, wait_until="domcontentloaded")
    wait("streamConnected && document.querySelector('footer').textContent.includes('实时同步')")
    page.evaluate("window.firstStamp = state.collectedAt")
    wait("window.firstStamp !== state.collectedAt")
    assert len(states) == len(streams) == 1
    # Mutating only the disposable config should invalidate the current SSE
    # snapshot and add the service without a second explicit state read.
    page.evaluate("""api('action',{action:'save', port:0,
      service:{name:'测试服务',icon:'globe', port:19999, remote:19999,protocol:'http'}})""")
    page.wait_for_selector('.card[data-port="19999"]')
    assert len(states) == len(streams) == 1

    page.locator(".tools [data-do=refresh]").first.click()
    wait("streamConnected && !loading")
    assert len(streams) == 2 and len(states) == 2 and "fresh=1" in states[-1]
    page.evaluate("streamController.abort()")
    wait("!streamController && retryStreamAt > Date.now()")
    page.wait_for_timeout(5800)
    assert len(states) == 3 and len(streams) == 2
    page.evaluate("retryStreamAt=0; schedule()")
    wait("streamConnected")
    assert len(streams) == 3
    page.evaluate("""Object.defineProperty(document,'hidden',{configurable: true, value: true})
      document.dispatchEvent(new Event('visibilitychange'))""")
    assert page.evaluate("!streamController")
    page.wait_for_timeout(5300)
    assert len(states) == len(streams) == 3
    page.evaluate("""delete document.hidden
      document.dispatchEvent(new Event('visibilitychange'))""")
    wait("streamConnected")
    assert len(states) == len(streams) == 4
    page.evaluate("localStorage.orbitInterval='0'; schedule(); showTime()")
    assert page.evaluate("!streamController && document.querySelector('footer').textContent.includes('手动刷新')")
    assert not errors, errors
    context.close()


if __name__ == "__main__":
    parser = argparse.ArgumentParser()
    parser.add_argument("--exe", type=Path, default=Path(__file__).resolve().parents[1] / "Orbit.exe")
    with isolated_server(parser.parse_args().exe) as (base, auth, _), sync_playwright() as pw:
        browser = pw.chromium.launch(channel="chrome", headless=True)
        check(browser, base, auth)
        browser.close()
    print("PASS: live updates, config invalidation, manual refresh, fallback, recovery, visibility, opt-out")
