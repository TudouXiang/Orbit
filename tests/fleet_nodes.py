"""Offline Chrome regression for the device switcher. No peer, unit or WOL access."""
import argparse
from contextlib import ExitStack
import os
from pathlib import Path
from unittest.mock import patch
from urllib.parse import urlsplit

from playwright.sync_api import expect, sync_playwright

from workflow import isolated_server


ROOT = Path(__file__).resolve().parents[1]


def exercise(browser, base, auth, config, screenshots=None):
    context = browser.new_context(reduced_motion="reduce", service_workers="block")
    context.set_default_timeout(10000)
    context.add_init_script("if(location.protocol==='http:')localStorage.orbitInterval='0'")
    errors, requests, commands, wakes = [], [], [], []
    context.on("weberror", lambda exc: errors.append(str(exc.error)))
    peer = {"id": "p" * 43, "ip": "100.77.1.2", "dns": "lubancat.lab.ts.net", "online": True}
    sleep = {"id": "w" * 43, "ip": "100.77.1.3", "dns": "desktop.lab.ts.net", "online": False}
    saved = {"id": "saved", "ip": sleep["ip"], "name": "Windows", "canWake": True}
    unit = {"name": '终端 <local> & "logs"', "port": 7788, "revision": "r" * 43,
            "state": "stopped", "actions": ["start"]}
    denied = False
    inventory = [peer, sleep] + [
        {"id": f"dummy-{n}", "dns": f"lab-{n}.lab.ts.net", "online": True,
         "ip": f"100.77.2.{n}"} for n in range(1, 99)
    ]

    def guard(route):
        req = route.request
        path = urlsplit(req.url).path
        if not req.url.startswith(base + "/"):
            if (urlsplit(req.url).hostname or "").endswith(".ts.net"):
                errors.append("browser contacted a Tailscale host directly")
            return route.abort()
        if path == "/api/fleet" and req.method == "GET":
            return route.fulfill(json={"devices": [saved], "zone": "Shanghai"})
        if path == "/api/fleet/nodes":
            requests.append(req.url)
            if req.method == "GET":
                return route.fulfill(json={"peers": inventory})
            cmd = req.post_data_json
            commands.append(cmd)
            if cmd["id"] not in ("local", peer["id"]):
                errors.append("contacted offline or unknown peer")
                return route.abort()
            if cmd["action"] == "status":
                if denied:
                    return route.fulfill(status=403, body="目标节点拒绝访问")
                local = cmd["id"] == "local"
                return route.fulfill(json={"id": cmd["id"], "report": {
                    "host": "本机 Windows" if local else "LubanCat",
                    "metrics": {"cpu": 12, "memory": 31, "disk": 25, "os": "Windows" if local else "Linux"},
                    "services": [] if local else [unit, {"name": "只读", "port": 8181, "state": "running"}],
                    "collectedAt": "2026-12-25T08:15:31Z"}})
            if cmd.get("ticket"):
                assert cmd == {**commands[-2], "ticket": "challenge"}
                assert cmd["action"] == "start" and cmd["revision"] == unit["revision"]
                unit.update(state="running", actions=["stop", "restart"])
                return route.fulfill(json={"id": cmd["id"], "ok": True})
            return route.fulfill(json={"id": cmd["id"], "ticket": "challenge"})
        if path == "/api/fleet/action":
            wakes.append(req.post_data_json)
            return route.fulfill(json={"message": "已发送"} if wakes[-1].get("ticket") else {"ticket": "wake"})
        if req.method == "GET" and (not path.startswith("/api/") or path == "/api/state"):
            return route.continue_(headers={**req.headers, "authorization": auth})
        errors.append(f"Unexpected request to {path}")
        return route.abort()

    context.route("**/*", guard)
    page = context.new_page()
    page.goto(base + "/#devices")
    panel = page.locator(".fleet-nodes")

    def action(op):
        page.click(f'[data-fleet="{op}"]')

    def select(node):
        panel.locator('[data-node="' + node["id"] + '"]').click()

    def snap(name):
        if screenshots:
            screenshots.mkdir(parents=True, exist_ok=True)
            page.screenshot(path=screenshots / ("fleet-nodes-" + name + ".png"), full_page=True)

    expect(page.locator('[data-fleet="nodes"]')).to_be_visible()
    assert not requests
    action("nodes")
    expect(panel).to_contain_text("本机 Windows")
    assert commands == [{"id": "local", "action": "status"}]
    select(peer)
    expect(panel).to_contain_text(unit["name"])
    expect(panel).to_contain_text("内存 31%")
    expect(panel.locator("local")).to_have_count(0)
    expect(panel.locator('[data-service="8181"] button')).to_have_count(0)
    # A fresh report should only update resource counters. Tab and row nodes
    # stay connected even for a large tailnet, with just one inventory read.
    row = panel.locator('[data-service="7788"]').element_handle()
    tab = panel.locator('[data-node="local"]').element_handle()
    with page.expect_response(lambda res: res.url.endswith("/api/fleet/nodes") and
                              res.request.method == "POST"):
        page.evaluate("document.dispatchEvent(new Event('visibilitychange'))")
    expect(panel).to_have_attribute("aria-busy", "false")
    assert row.evaluate("(e) => e.isConnected") and tab.evaluate("(e) => e.isConnected")
    assert len(requests) - len(commands) == 1
    snap("desktop")
    action("node-setup")
    expect(page.locator('dialog [name=ip]')).to_have_value(peer["ip"])
    page.keyboard.press("Escape")
    action("node-start")
    expect(page.locator("dialog")).to_contain_text(peer["dns"])
    expect(page.locator("dialog")).to_contain_text(unit["name"])
    page.keyboard.press("Escape")
    assert commands[-1]["action"] == "start" and "ticket" not in commands[-1]
    action("node-start")
    page.click("dialog[open] [type=submit]")
    expect(panel.locator('[data-service="7788"]')).to_contain_text("运行中")
    expect(panel.locator('[data-fleet="node-restart"]')).to_be_visible()
    assert sum("ticket" in c for c in commands) == 1
    page.set_viewport_size({"width": 320, "height": 760})
    assert panel.evaluate("(e) => e.scrollWidth <= e.clientWidth + 1")
    expect(page.locator("dialog[open]")).to_have_count(0)
    expect(page.locator("#toasts > div")).to_have_count(0)
    snap("phone")
    select(sleep)
    expect(panel).to_contain_text("设备离线")
    panel.locator('[data-fleet="wake"]').click()
    expect(panel.locator('[data-fleet="wake"]')).to_be_enabled()
    assert wakes == [{"id": "saved", "action": "wake"},
                     {"id": "saved", "action": "wake", "ticket": "wake"}]
    denied = True
    select(peer)
    expect(panel).to_contain_text("目标节点拒绝访问")
    expect(panel.locator("[data-service]")).to_have_count(0)
    denied = False
    action("node-refresh")
    expect(panel).to_contain_text("LubanCat")
    assert any("?fresh=1" in url for url in requests)
    action("nodes")
    expect(panel).to_have_count(0)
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
    print("PASS: isolated Chrome node picker, resource report, escaped names, confirmation, read-only rows, offline WOL, 320px layout, retry")
