"""Exercise the embedded device center with an isolated, password-protected Orbit.

Run python -B tests/fleet.py --exe path/to/Orbit.exe. Only create/edit/remove
of an unscheduled, wake-only fixture reach the local test instance. All probes,
wake packets, pairing, power operations and the phone gateway are mocked.
"""
import argparse
from contextlib import ExitStack
import json
import os
from pathlib import Path
from unittest.mock import patch
from urllib.parse import urlsplit

from playwright.sync_api import expect, sync_playwright

from workflow import isolated_server


ROOT = Path(__file__).resolve().parents[1]
PHONE = "https://fixture.test.ts.net:8443"
TOKEN = "mobile-fixture-only"
TARGET = "书房 Windows 电脑"


def exercise(browser, base, auth, config, screenshots):
    context = browser.new_context(reduced_motion="reduce", service_workers="block")
    context.set_default_timeout(10000)
    context.add_init_script("if(location.protocol==='http:')localStorage.orbitInterval='0'")
    errors, writes, commands = [], [], []
    context.on("weberror", lambda exc: errors.append(str(exc.error)))
    fake = None
    steps = []
    published = False

    def guard(route):
        nonlocal published
        req = route.request
        path = urlsplit(req.url).path
        portal = req.url.startswith(PHONE + "/")
        if portal:
            if path == "/":
                # Same shell as the embedded Go response without binding 9798.
                code = (ROOT / "fleet.go").read_text(encoding="utf-8")
                html = code.split("const fleetMobileHTML = `")[1].split("`")[0]
                return route.fulfill(content_type="text/html; charset=utf-8", body=html)
            if path in ("/fleet.css", "/fleet.js", "/fleet-mobile.js", "/style.css", "/icons.js", "/orbit.svg"):
                return route.fulfill(path=ROOT / "web" / path[1:])
            if req.headers.get("authorization") != "Bearer " + TOKEN:
                return route.fulfill(status=403, body="访问密钥无效或已撤销")
        if not portal and not req.url.startswith(base + "/"):
            return route.abort()
        if fake and path == "/api/fleet" and req.method == "GET":
            return route.fulfill(json=fake)
        if fake and path == "/api/fleet/action" and req.method == "POST":
            body = req.post_data_json
            commands.append(body)
            if body.get("ticket"):
                assert body["ticket"] == "simulated"
                return route.fulfill(json={"message": "模拟操作已提交"})
            return route.fulfill(json={"ticket": "simulated"})
        if not portal:
            headers = {**req.headers, "authorization": auth}
            if fake and path == "/api/fleet/mobile" and req.method == "POST":
                body = req.post_data_json
                if body.get("disable"):
                    assert not published and body["portalID"] == "fixture-portal"
                    del fake["mobile"], fake["portalID"]
                    steps.append("disable")
                    return route.fulfill(json={})
                assert body["mobile"] == {"host": "fixture.test.ts.net:10443", "login": "test@example.org"}
                fake.update(mobile=body["mobile"], portalID="fixture-portal")
                steps.append("create")
                return route.fulfill(json={"code": TOKEN, "portalID": "fixture-portal"})
            if fake and path == "/api/fleet/serve" and req.method == "POST":
                body = req.post_data_json
                op = body["op"]
                assert body["id"] == "fixture-portal"
                assert body.get("confirm", False) == (op in ("open", "close", "revoke"))
                if op == "open":
                    assert not published
                    published = True
                elif op == "close":
                    assert published
                    published = False
                elif op == "revoke":
                    fake["revoked"] = True
                else:
                    assert op in ("status", "verify")
                steps.append(op)
                return route.fulfill(json={"state": "owned" if published else "free",
                                           "message": "HTTPS 可达" if published else "空闲",
                                           "canDisable": not published})
            if fake and path == "/api/state" and req.method == "GET":
                state = route.fetch(headers=headers).json()
                state["tail"] = {"online": True, "dns": "fixture.test.ts.net", "ip": "100.88.1.3",
                                 "routes": [{"remote": 8443}, {"remote": 9443}], "error": ""}
                return route.fulfill(json=state)
            if req.method == "GET" and (not path.startswith("/api/") or path in ("/api/state", "/api/fleet")):
                return route.continue_(headers=headers)
            if req.method == "POST" and path in ("/api/fleet/save", "/api/fleet/remove"):
                body = req.post_data_json
                device = body["device"]
                if (not any(device.get(k) for k in ("rdp", "dev", "at")) and
                        not body.get("pairing") and not device.get("pair")):
                    writes.append(path)
                    return route.continue_(headers=headers)
        errors.append(f"Unexpected request to {path}")
        return route.abort()

    context.route("**/*", guard)
    page = context.new_page()
    page.goto(base + "/#devices")
    root = page.locator("#desk-devices")

    def snap(name):
        if screenshots:
            screenshots.mkdir(parents=True, exist_ok=True)
            page.screenshot(path=screenshots / ("fleet-" + name + ".png"))

    def action(key):
        page.click(f'[data-fleet="{key}"]')

    def submit():
        page.click("dialog[open] [type=submit]")

    def records():
        db = json.loads(Path(str(config) + ".fleet").read_text(encoding="utf-8"))
        assert not db.get("receiver") and not db.get("mobile")
        return db.get("devices") or []

    expect(root.locator(".fleet-empty")).to_be_visible()
    snap("empty")
    action("add")
    page.fill('dialog [name=name]', "演示设备")
    page.fill('dialog [name=ip]', "192.168.52.2")
    page.fill('dialog [name=mac]', "02:12:34:56:78:90")
    submit()
    expect(root.locator(".fleet-row")).to_contain_text("演示设备")
    first, = records()
    action("edit")
    page.fill('dialog [name=name]', '本机 <demo> & "test"')
    submit()
    expect(root.locator(".fleet-row")).to_contain_text('本机 <demo> & "test"')
    assert first["id"] != records()[0]["id"]
    page.reload()
    expect(root.locator(".fleet-row")).to_have_count(1)
    action("edit")
    page.click(".fleet-delete")
    submit()
    expect(root.locator(".fleet-row")).to_have_count(0)
    assert not records()
    assert writes == ["/api/fleet/save", "/api/fleet/save", "/api/fleet/remove"]

    fake = {
        "devices": [
            {"id": "fixture", "name": TARGET, "ip": "100.88.1.2", "canWake": True, "paired": True,
             "at": "08:30", "days": [1, 2, 3, 4, 5], "state": "online", "rdp": 3389, "rdpOpen": True,
             "dev": 3000, "devOpen": False, "checked": 1795032836,
             "info": {"power": True, "scenes": [{"name": "测试项目", "id": "ws1"}],
                      "metrics": {"cpu": 12, "memory": 43, "disk": 52, "uptime": 86400, "os": "Windows"}}},
            {"id": "offline", "name": "客厅电脑", "ip": "192.168.1.20", "dev": 8080,
             "state": "unreachable", "checked": 1795032836}
        ],
        "events": [{"time": "2026-01-01T01:01:01Z", "text": "设备可达 · " + TARGET}],
        "zone": "CST +08:00",
    }
    page.reload()
    expect(root.locator(".fleet-row")).to_have_count(2)
    expect(root.locator(".fleet-port.is-up")).to_have_count(1)
    snap("list")
    action("mobile")
    expect(page.locator('dialog [name=https]')).to_have_value("10443")
    page.fill('dialog [name=login]', 'test@example.org')
    page.check("dialog .fleet-choice input")
    submit()
    def gateway(key):
        page.click(f'dialog [data-portal="{key}"]')
    expect(page.locator("dialog .fleet-form input")).to_have_value(TOKEN)
    expect(page.locator("dialog .fleet-serve")).to_contain_text("空闲")
    assert steps == ["create", "status"]
    page.click("dialog .fleet-serve summary")
    expect(page.locator("dialog .fleet-serve")).to_contain_text("--https=10443")
    gateway("open")
    gateway("cancel")
    assert not published
    gateway("open")
    gateway("confirm-open")
    expect(page.locator("dialog .fleet-serve")).to_contain_text("HTTPS 可达")
    expect(page.locator("dialog .fleet-form input")).to_have_value(TOKEN)
    page.keyboard.press("Escape")
    expect(page.locator("dialog .fleet-form input")).to_have_value("")
    action("mobile")
    expect(page.locator("dialog [type=submit]")).to_be_disabled()
    gateway("verify")
    expect(page.locator("dialog .fleet-serve")).to_contain_text("HTTPS 可达")
    page.set_viewport_size({"width": 360, "height": 800})
    assert page.locator("dialog").evaluate("node => node.scrollWidth <= node.clientWidth + 1")
    snap("serve")
    gateway("revoke")
    gateway("confirm-revoke")
    expect(page.locator("dialog .fleet-serve")).to_contain_text("令牌已撤销")
    gateway("close")
    gateway("confirm-close")
    expect(page.locator("dialog [type=submit]")).to_be_enabled()
    submit()
    expect(page.locator("dialog")).to_be_hidden()
    assert steps == ["create", "status", "open", "status", "verify", "revoke", "status", "close", "disable"]
    assert not records()
    for width in (320, 360, 390, 640, 820, 1200):
        page.set_viewport_size({"width": width, "height": 850})
        assert root.evaluate("node=>node.scrollWidth<=node.clientWidth+1"), width
    action("wake")
    expect(page.locator("#toasts")).to_contain_text("模拟操作已提交")
    assert [cmd["action"] for cmd in commands] == ["wake", "wake"]

    page.set_viewport_size({"width": 375, "height": 810})
    page.goto(PHONE + "/")
    token = page.locator(".fleet-login input")
    token.fill("wrong")
    page.click(".fleet-login button")
    expect(page.locator(".form-error")).to_contain_text("密钥无效")
    token.fill(TOKEN)
    page.click(".fleet-login button")
    expect(page.locator(".fleet-row")).to_have_count(2)
    expect(page.locator("[data-fleet=edit], [data-fleet=add], [data-fleet=receiver]")).to_have_count(0)
    snap("phone")
    action("control")
    page.select_option("dialog [name=op]", label="定时关机")
    page.select_option("dialog [name=minutes]", "30")
    submit()
    page.fill("dialog [name=confirm]", "错误名称")
    submit()
    expect(page.locator(".form-error")).to_contain_text("名称不匹配")
    assert len(commands) == 3
    page.fill("dialog [name=confirm]", TARGET)
    submit()
    expect(page.locator("dialog")).to_be_hidden()
    assert len(commands) == 4
    assert commands[-1] == {"id": "fixture", "action": "schedule", "ticket": "simulated",
                             "confirm": TARGET, "minutes": 30}
    action("control")
    page.select_option("dialog [name=op]", label="启动场景 · 测试项目")
    submit()
    expect(page.locator(".dialogTitle")).to_contain_text("启动场景")
    submit()
    expect(page.locator("dialog")).to_be_hidden()
    assert commands[-1]["scene"] == "ws1" and commands[-1]["action"] == "run"
    action("logout")
    expect(token).to_have_value("")
    assert page.evaluate("!localStorage.length && !sessionStorage.length")
    assert not errors, errors
    context.close()


if __name__ == "__main__":
    parser = argparse.ArgumentParser()
    parser.add_argument("--exe", type=Path, default=ROOT / "Orbit.exe")
    parser.add_argument("--screenshots", type=Path)
    args = parser.parse_args()
    with ExitStack() as stack:
        with patch.dict(os.environ, PATH=""):
            server = stack.enter_context(isolated_server(args.exe))
        with sync_playwright() as pw:
            chrome = pw.chromium.launch(channel="chrome", headless=True)
            try:
                exercise(chrome, *server, args.screenshots)
            finally:
                chrome.close()
    print("PASS: isolated device CRUD, simulated Serve lifecycle, readiness display, phone access, simulated wake, scene and power confirmation")
