"""Run with python tests/scenes.py [--exe path/to/Orbit.exe].

Both scene steps use ephemeral loopback listeners. Only the temporary Orbit
instance receives credentials, and no service control or sharing is allowed.
"""

import argparse
from contextlib import ExitStack, contextmanager
from http.server import ThreadingHTTPServer
import json
import os
from pathlib import Path
from threading import Thread
from unittest.mock import patch
from urllib.parse import parse_qs, urlsplit

from playwright.sync_api import expect, sync_playwright

from workflow import Sample, isolated_server


@contextmanager
def listener():
    with ThreadingHTTPServer(("127.0.0.1", 0), Sample) as server:
        thread = Thread(target=server.serve_forever, daemon=True)
        thread.start()
        try:
            yield server.server_port
        finally:
            server.shutdown()
            thread.join()


def exercise(browser, base, auth, config, web, dependency):
    context = browser.new_context(reduced_motion="reduce", service_workers="block")
    context.set_default_timeout(10000)
    context.add_init_script(f"if (location.origin === '{base}') localStorage.orbitInterval = '0'")
    headers = {"Authorization": auth, "X-Orbit": "1"}
    target = f"http://127.0.0.1:{web}/dashboard?view=all"
    checks, visits, writes, errors = [], [], [], []

    def guard(route):
        req = route.request
        url = urlsplit(req.url)
        if req.url == target and req.method == "GET" and "authorization" not in req.headers:
            visits.append(req.url)
            return route.continue_()
        if req.url.startswith(base + "/"):
            forward = {**req.headers, "authorization": auth}
            if req.method == "GET":
                if url.path == "/api/ready":
                    query = parse_qs(url.query)
                    port = int(query["port"][0])
                    if port in (web, dependency):
                        checks.append((query["workspace"][0], port))
                        return route.continue_(headers=forward)
                elif not url.path.startswith("/api/") or url.path == "/api/state":
                    return route.continue_(headers=forward)
            if req.method == "POST" and url.path == "/api/action":
                action = req.post_data_json["action"]
                if action in ("saveWorkspace", "removeWorkspace"):
                    writes.append(action)
                    return route.continue_(headers=forward)
        if req.method != "GET" or url.path.startswith("/api/") or req.is_navigation_request():
            errors.append(f"Unexpected {req.method} {req.url}")
        return route.abort()

    context.route("**/*", guard)
    context.on("weberror", lambda exc: errors.append(str(exc.error)))
    for port, protocol, path in [(web, "http", "/dashboard?view=all"), (dependency, "tcp", "")]:
        service = dict(port=port, remote=port, protocol=protocol, icon="code",
                       name="Fixture " + protocol, unit="", path=path)
        res = context.request.post(base + "/api/action", headers=headers,
                                   data={"action": "save", "service": service})
        assert res.ok, res.text()

    def persisted():
        return json.loads(config.read_text(encoding="utf-8")).get("workspaces") or []

    page = context.new_page()

    def submit():
        with page.expect_response(base + "/api/action") as result:
            page.click("dialog[open] [type=submit]")
        assert result.value.ok, result.value.text()
        expect(page.locator("[data-scene=add]")).to_be_visible()

    page.goto(base)
    expect(page.locator(".card")).to_have_count(2)
    page.click("[data-do=scenes]")
    page.click("[data-scene=add]")
    page.fill("dialog [name=name]", "本机预览")
    for port in (web, dependency):
        page.select_option("dialog select", str(port))
    page.locator("[data-scene=up]").last.click()
    checkbox = page.locator("dialog input[type=checkbox]")
    expect(checkbox).to_have_count(1)
    checkbox.uncheck()
    submit()
    old, = persisted()
    assert old["name"] == "本机预览" and old["id"]
    assert old["steps"] == [{"port": dependency, "open": False}, {"port": web, "open": False}]
    page.click("[data-scene=run]")
    ready = page.locator('.scene-run [data-state="ready"]')
    expect(ready).to_have_count(2)
    assert checks == [(old["id"], dependency), (old["id"], web)]
    assert not visits
    page.click(".scene-run .dialogActions button")

    # Keep a second tab on the old revision, just like two open dashboards.
    stale = context.new_page()
    stale.goto(base)
    expect(stale.locator(".card")).to_have_count(2)
    stale.click("[data-do=scenes]")
    expect(stale.locator("[data-scene=run]")).to_be_visible()
    page.click("[data-do=scenes]")
    page.click("[data-scene=edit]")
    page.fill("dialog [name=name]", "项目启动")
    checkbox.check()
    submit()
    updated, = persisted()
    assert updated["name"] == "项目启动" and updated["id"] != old["id"]
    assert updated["steps"] == [{"port": dependency, "open": False}, {"port": web, "open": True}]
    checks.clear()
    with stale.expect_response(base + "/api/ready?*") as rejected:
        stale.click("[data-scene=run]")
    assert rejected.value.status == 409
    expect(stale.locator(".scene-error")).to_contain_text("场景已变化")
    assert checks == [(old["id"], dependency)] and not visits
    stale.close()
    for action in ("saveWorkspace", "removeWorkspace"):
        res = context.request.post(base + "/api/action", headers=headers,
                                   data={"action": action, "workspace": old})
        assert res.status == 400 and "场景已被修改" in res.text()
    assert persisted() == [updated]

    checks.clear()
    page.reload()
    expect(page.locator(".card")).to_have_count(2)
    page.keyboard.press("Control+k")
    page.fill("#quick-query", updated["name"])
    expect(page.locator("#quick-results [role=option]")).to_contain_text("启动场景")
    with page.expect_popup() as popup:
        page.keyboard.press("Enter")
    expect(ready).to_have_count(2)
    expect(popup.value).to_have_url(target)
    expect(popup.value.locator("body")).to_contain_text("Orbit test listener")
    assert popup.value.evaluate("window.opener === null")
    popup.value.close()
    assert checks == [(updated["id"], dependency), (updated["id"], web)]
    assert visits == [target]

    page.click(".scene-run .dialogActions button")
    page.click("[data-do=scenes]")
    page.click("[data-scene=delete]")
    submit()
    expect(page.locator("[data-scene=run]")).to_have_count(0)
    assert not persisted()
    assert writes == ["saveWorkspace", "saveWorkspace", "removeWorkspace"]
    assert not errors, errors
    context.close()


if __name__ == "__main__":
    parser = argparse.ArgumentParser()
    parser.add_argument("--exe", type=Path, default=Path(__file__).resolve().parents[1] / "Orbit.exe")
    args = parser.parse_args()
    with listener() as web, listener() as dependency, ExitStack() as stack:
        # Hide Tailscale from this process, including read-only status probes.
        with patch.dict(os.environ, PATH=""):
            server = stack.enter_context(isolated_server(args.exe))
        with sync_playwright() as pw:
            chrome = pw.chromium.launch(channel="chrome", headless=True)
            try:
                exercise(chrome, *server, web, dependency)
            finally:
                chrome.close()
    print("PASS: isolated scene order, readiness, edit, stale ID rejection, Ctrl+K, local page and deletion")
