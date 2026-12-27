"""Isolated browser workflow for Orbit's network page.

The controller below never relays requests. Public checks and Tailscale commands
are blocked at the browser boundary. Their Go tests use injected transports.
"""

import argparse
import base64
from contextlib import contextmanager
from http.client import HTTPConnection
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer
import json
import os
from pathlib import Path
import secrets
import socket
import subprocess
import tempfile
from threading import Thread
import time
from urllib.parse import parse_qs, unquote, urlsplit

from playwright.sync_api import expect, sync_playwright


HOST = "127.0.0.1"
GROUP = "开发 <测试>"
CURRENT = "Tokyo"
OTHER = "Hong Kong & Co"
KEY = secrets.token_hex(16)


class Controller(BaseHTTPRequestHandler):
    current = CURRENT
    events = []

    def log_message(self, *args):
        pass

    def response(self, value):
        self.send_response(200)
        self.send_header("Content-Type", "application/json")
        self.end_headers()
        self.wfile.write(json.dumps(value).encode())

    def do_GET(self):
        if self.headers.get("Authorization") != "Bearer " + KEY:
            return self.send_error(401)
        url = urlsplit(self.path)
        path = unquote(url.path)
        if path == "/proxies":
            return self.response({"proxies": {
                GROUP: {"type": "Selector", "all": [CURRENT, OTHER, "Auto"], "now": self.current},
                "Auto": {"type": "URLTest", "all": [CURRENT, OTHER]},
                CURRENT: {"type": "Shadowsocks"},
                OTHER: {"type": "VMess"},
            }})
        if path in (f"/proxies/{CURRENT}/delay", f"/proxies/{OTHER}/delay"):
            self.events.append(("test", path.split("/")[2], parse_qs(url.query)["url"][0]))
            return self.response({"delay": 83 if CURRENT in path else 44})
        self.events.append(("unexpected", path))
        self.send_error(404)

    def do_PUT(self):
        if (self.headers.get("Authorization") != "Bearer " + KEY
                or unquote(self.path) != "/proxies/" + GROUP):
            return self.send_error(403)
        name = json.loads(self.rfile.read(int(self.headers["Content-Length"])))["name"]
        self.events.append(("select", name))
        type(self).current = name
        self.send_response(204)
        self.end_headers()


@contextmanager
def instance(exe):
    with tempfile.TemporaryDirectory(prefix="orbit-net-") as tmp, socket.socket() as sock:
        config = Path(tmp) / "test.json"
        config.write_text('{"services":[]}', encoding="utf-8")
        sock.bind((HOST, 0))
        port = sock.getsockname()[1]
        sock.close()
        password = secrets.token_urlsafe(24)
        auth = "Basic " + base64.b64encode(f"orbit:{password}".encode()).decode()
        proc = subprocess.Popen(
            [str(exe.resolve()), "--no-desktop", "--config", str(config), "--port", str(port)],
            cwd=tmp, env=dict(os.environ, ORBIT_PASSWORD=password),
            stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL,
        )
        try:
            for _ in range(100):
                if proc.poll() is not None:
                    raise RuntimeError("Test process exited unexpectedly")
                conn = HTTPConnection(HOST, port, timeout=1)
                try:
                    conn.request("GET", "/", headers={"Authorization": auth})
                    if conn.getresponse().status == 200:
                        break
                except OSError:
                    time.sleep(0.05)
                finally:
                    conn.close()
            else:
                raise RuntimeError("Test server unavailable")
            yield f"http://{HOST}:{port}", auth, Path(str(config) + ".network")
        finally:
            proc.terminate()
            proc.wait(timeout=10)


def exercise(browser, base, auth, config, port, output):
    ctx = browser.new_context(reduced_motion="reduce", service_workers="block",
                              viewport={"width": 1320, "height": 930})
    ctx.set_default_timeout(9000)
    page = ctx.new_page()
    errors, traffic, requests = [], [], []
    page.on("pageerror", lambda exc: errors.append(str(exc)))

    def guard(route):
        req = route.request
        path = urlsplit(req.url).path
        if not req.url.startswith(base + "/"):
            return route.abort()
        headers = {**req.headers, "authorization": auth}
        if path == "/api/state":
            return route.fulfill(json={"platform": "windows", "host": "Local test",
                "metrics": {"os": "Windows", "uptime": 34567, "cpu": 12, "memory": 38, "disk": 55},
                "config": {"services": [], "mounts": []}, "ports": [],
                "tail": {"online": False, "error": "", "routes": []}})
        if path == "/api/network/traffic":
            traffic.append(time.monotonic())
            i = len(traffic)
            return route.fulfill(json={"at": 1000000 + i * 2000, "ports": [
                {"name": name, "kind": kind, "rx": 3456700 + i * i * 48000,
                 "tx": 1240000 + i * i * 17000, "up": n != 3}
                for n, (name, kind) in enumerate([("Ethernet", "有线"), ("Wi-Fi", "Wi-Fi"),
                                                   ("Tailscale", "Tailscale"), ("Office", "虚拟")])
            ]})
        if req.method == "GET" and (not path.startswith("/api/") or path in ("/api/operator", "/api/network")):
            return route.continue_(headers=headers)
        if req.method == "POST":
            action = path.removeprefix("/api/network/")
            data = req.post_data_json
            requests.append(action)
            if action == "peers":
                return route.fulfill(json=[{"name": "Lab", "online": True, "ip": "100.64.0.5"}])
            if action == "ping" and data == {"ip": "100.64.0.5"}:
                return route.fulfill(json={"mode": "直连", "ms": 18, "received": 2, "sent": 2})
            if action == "check":
                return route.fulfill(json=[])
            if action in ("connect", "measure", "switch", "auto", "groups", "disconnect"):
                if action not in ("groups", "disconnect") and data.get("port") != port:
                    errors.append("Unexpected controller address")
                    return route.abort()
                return route.continue_(headers=headers)
        errors.append("Blocked " + path)
        return route.abort()

    ctx.route("**/*", guard)

    def click(key):
        page.click(f'[data-net="{key}"]')

    def idle():
        page.wait_for_selector("#desk-network:not([aria-busy])")

    def submit():
        page.click("dialog[open] [type=submit]")
        expect(page.locator("dialog[open]")).to_have_count(0)
        idle()

    def snapshot(name):
        assert page.evaluate("document.documentElement.scrollWidth <= innerWidth + 1"), name
        assert page.locator("#desk-network").evaluate("el=>el.scrollWidth <= el.clientWidth+1"), name
        if output:
            output.mkdir(parents=True, exist_ok=True)
            page.locator("#desk-network").screenshot(path=str(output / (name + ".png")))

    page.goto(base + "/#network")
    expect(page.locator("#nc-sites .nc-sites-row")).to_have_count(5)
    expect(page.locator("#nc-adapters button")).to_have_count(3)
    expect(page.locator("#nc-rx")).not_to_have_text("—", timeout=6000)
    assert not requests
    click("interfaces")
    expect(page.locator("#nc-adapters button")).to_have_count(4)
    page.click('[data-name="Tailscale"]')
    expect(page.locator("#nc-name")).to_have_text("Tailscale")
    click("interfaces")
    snapshot("network-overview")
    click("report")
    expect(page.locator(".nc-report")).to_be_visible()
    page.keyboard.press("Escape")
    click("check")
    page.keyboard.press("Escape")
    click("watch")
    page.keyboard.press("Escape")
    assert not requests
    click("connect")
    page.wait_for_selector('dialog [name="port"]')
    pipe = page.locator('dialog [name="pipe"]')
    if pipe.count():
        expect(page.locator('dialog [name="port"]')).to_be_disabled()
        pipe.uncheck()
    page.fill('dialog [name="port"]', str(port))
    page.fill('dialog [name="secret"]', KEY)
    submit()
    expect(page.locator(".nc-node[data-index]")).to_have_count(2)
    assert not page.locator("body").evaluate("(el,k)=>el.innerHTML.includes(k)", KEY)
    page.select_option("#nc-target", "github")
    page.check('[data-pick="1"]')
    click("measure")
    submit()
    expect(page.locator(".nc-node[data-index]").first).to_contain_text(OTHER)
    assert sorted(Controller.events) == sorted([("test", n, "https://api.github.com/") for n in (CURRENT, OTHER)])
    assert Controller.current == CURRENT
    click("auto")
    page.check('dialog [name="confirm"]')
    submit()
    expect(page.locator(".nc-rule")).to_be_visible()
    click("disable")
    expect(page.locator(".nc-rule")).to_have_count(0)
    idle()
    click("select")
    submit()
    assert Controller.current == OTHER
    assert Controller.events[-1] == ("select", OTHER)
    click("peers")
    expect(page.locator("#nc-peer")).to_be_visible()
    idle()
    click("ping")
    expect(page.locator(".nc-ping-result")).to_contain_text("18 ms")
    snapshot("network-controller")
    page.set_viewport_size({"width": 360, "height": 800})
    snapshot("network-phone")
    page.set_viewport_size({"width": 1280, "height": 900})
    click("connect")
    click("disconnect")
    submit()
    assert KEY not in config.read_text(encoding="utf-8")
    page.click('nav a[href="#home"]')
    page.wait_for_selector("#desk-network", state="detached")
    before = len(traffic)
    page.wait_for_timeout(2200)
    assert len(traffic) == before
    assert not errors, errors
    ctx.close()


if __name__ == "__main__":
    parser = argparse.ArgumentParser()
    parser.add_argument("--exe", type=Path, default=Path(__file__).resolve().parents[1] / "Orbit.exe")
    parser.add_argument("--output", type=Path)
    args = parser.parse_args()
    with ThreadingHTTPServer((HOST, 0), Controller) as fake, instance(args.exe) as setup:
        worker = Thread(target=fake.serve_forever, daemon=True)
        worker.start()
        try:
            with sync_playwright() as pw:
                browser = pw.chromium.launch(channel="chrome", headless=True)
                try:
                    exercise(browser, *setup, fake.server_port, args.output)
                finally:
                    browser.close()
        finally:
            fake.shutdown()
            worker.join()
    print("PASS: network dashboard, local controller fixture, endpoint selection, ranking, "
          "automation consent, manual selection, credentials, ping UI, mobile layout and polling cleanup")
