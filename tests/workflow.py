"""Chrome end-to-end checks against a throwaway, password-protected Orbit instance.

Run with python tests/workflow.py [--exe path/to/Orbit.exe]. Only save/remove
for the temporary listener reach the action API. Unit and Serve examples are
fixtures and no system service or Tailscale rule is ever changed.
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
from urllib.parse import urlsplit

from playwright.sync_api import expect, sync_playwright


class Sample(BaseHTTPRequestHandler):
    def do_GET(self):
        self.send_response(200)
        self.send_header("Content-Type", "text/plain")
        self.end_headers()
        self.wfile.write(b"Orbit test listener")

    def log_message(self, *args):
        pass


@contextmanager
def isolated_server(exe):
    with tempfile.TemporaryDirectory(prefix="orbit-test-") as tmp:
        config = Path(tmp) / "services.json"
        config.write_text('{"services":[]}', encoding="utf-8")
        with socket.socket() as sock:
            sock.bind(("127.0.0.1", 0))
            port = sock.getsockname()[1]
        password = secrets.token_urlsafe(24)
        auth = "Basic " + base64.b64encode(f"orbit:{password}".encode()).decode()
        proc = subprocess.Popen(
            [str(exe.resolve()), "-port", str(port), "-config", str(config)],
            env=dict(os.environ, ORBIT_PASSWORD=password),
            cwd=tmp, stderr=subprocess.DEVNULL,
        )
        try:
            deadline = time.monotonic() + 15
            while time.monotonic() < deadline:
                if proc.poll() is not None:
                    raise RuntimeError(f"Orbit exited with status {proc.returncode}")
                conn = HTTPConnection("127.0.0.1", port, timeout=1)
                try:
                    conn.request("GET", "/", headers={"Authorization": auth})
                    if conn.getresponse().status == 200:
                        break
                except OSError:
                    time.sleep(0.05)
                finally:
                    conn.close()
            else:
                raise RuntimeError("Orbit did not start")
            yield f"http://127.0.0.1:{port}", auth, config
        finally:
            proc.terminate()
            proc.wait(timeout=5)


def workflow(browser, base, auth, config, port):
    context = browser.new_context(reduced_motion="reduce", service_workers="block")
    context.add_init_script("""let testClipboard=''
    Object.defineProperty(navigator,'clipboard',{value:{
        writeText: async t=>{testClipboard=t},readText:async ()=>testClipboard
    }})""")
    context.set_default_timeout(10000)
    page = context.new_page()
    errors, writes, simulated = [], [], []
    external, mounted = False, False
    page.on("pageerror", lambda exc: errors.append(str(exc)))
    sample = f"http://127.0.0.1:{port}"
    fixtures = [
        {"name": "demo-a.service", "title": "Sample A", "state": "running"},
        {"name": "demo-b.service", "title": "Sample B", "state": "stopped"},
    ]

    def guard(route):
        nonlocal mounted
        req = route.request
        path = urlsplit(req.url).path
        headers = {**req.headers, "authorization": auth}
        if req.method == "GET":
            if path == "/api/probe":
                return route.fulfill(json={"state":"ok","code":200,"message":"HTTPS OK"})
            if path == "/api/units":
                return route.fulfill(json=fixtures)
            if path == "/api/state":
                data = route.fetch(headers=headers).json()
                data["tail"] = {"online": True, "dns": "demo.test", "ip": "100.64.0.1",
                                "error": "", "routes": []}
                if mounted or external:
                    remote = port if mounted else 8443
                    data["tail"]["routes"].append({
                        "local": port, "remote": remote, "simple": mounted,
                        "tcp": False, "url": f"https://demo.test:{remote}",
                    })
                if mounted:
                    data["config"]["mounts"] = [
                        {"local": port, "remote": port, "dns": "demo.test", "tcp": False}
                    ]
                return route.fulfill(json=data)
            return route.continue_(headers=headers)
        if req.method == "POST" and path == "/api/action":
            body = req.post_data_json
            if (body["action"] in ("mount", "unmount") and body["port"] == port
                    and body["dns"] == "demo.test" and body["service"]["remote"] == port):
                # Never forward a mount or unit action to the instance.
                simulated.append(body["action"])
                mounted = body["action"] == "mount"
                return route.fulfill(json={})
            if (body["action"] in ("save", "remove") and body["port"] in (0, port)
                    and body["service"]["port"] == port):
                writes.append(body["action"])
                return route.continue_(headers=headers)
        errors.append(f"Blocked unexpected {req.method} to {path}")
        route.abort()

    context.route(base + "/**", guard)

    def persisted():
        return json.loads(config.read_text(encoding="utf-8"))["services"] or []

    def idle():
        page.wait_for_selector("body:not(.waiting)")

    def submit():
        page.click("dialog [type=submit]")
        expect(page.locator("dialog")).to_be_hidden()
        idle()

    def cancel():
        page.keyboard.press("Escape")
        expect(page.locator("dialog")).to_be_hidden()

    page.goto(base)
    page.wait_for_selector(".hostname")
    row = page.locator(f'.card[data-port="{port}"]')
    expect(page.locator(".card")).to_have_count(0)
    page.click("#add")
    page.fill('dialog [name=name]', 'Orbit <A> & "B"')
    page.fill('dialog [name=port]', str(port))
    page.select_option('dialog [name=protocol]', "http")
    submit()
    expect(row).to_contain_text('Orbit <A> & "B"')
    assert persisted()[0]["remote"] == port
    assert persisted()[0]["unit"] == ""
    page.fill("#query", "no-matching-service")
    expect(row).to_have_count(0)
    page.fill("#query", str(port))
    expect(row).to_be_visible()
    page.fill("#query", "")
    row.locator('[data-do=inspect]').first.click()
    page.click('dialog [data-do=copy]')
    page.wait_for_function("async url => (await navigator.clipboard.readText()) === url", arg=sample)
    with page.expect_popup() as popup:
        page.locator(f'dialog a[href="{sample}"]').click()
    expect(popup.value.locator("body")).to_contain_text("Orbit test listener")
    popup.value.close()
    cancel()

    for action in ("mount", "unmount"):
        with page.expect_response(lambda res: urlsplit(res.url).path == "/api/state"):
            row.locator('[data-do=toggle]').click()
        idle()
        if action == "mount":
            expect(row.locator('[data-do=check]')).to_contain_text("已响应")
        assert simulated[-1] == action
        expect(row.locator('[data-do=toggle]')).to_have_attribute(
            "aria-checked", "true" if action == "mount" else "false"
        )
    assert simulated == ["mount", "unmount"]

    row.locator('[data-do=more]').click()
    page.click('#menu [data-do=edit]')
    page.fill('dialog [name=name]', "Updated demo")
    advanced = page.locator("dialog details.advanced:not([open]) summary")
    if advanced.count():
        advanced.click()
    remote = 4443 if port != 4443 else 4444
    page.fill('dialog [name=remote]', str(remote))
    submit()
    page.reload()
    expect(row).to_contain_text("Updated demo")
    assert persisted()[0]["remote"] == remote
    external = True
    with page.expect_response(lambda res: urlsplit(res.url).path == "/api/state") as response:
        page.click('.tools [data-do=refresh]')
    assert response.value.ok
    expect(page.locator('.tools [data-do=refresh].spin')).to_have_count(0)

    page.click('nav a[href="#tailscale"]')
    rule = page.locator('[data-remote="8443"]')
    expect(rule).to_contain_text("Updated demo")
    expect(rule.locator('[data-do=toggle]')).to_have_count(0)
    rule.locator('[data-do=remote]').click()
    page.wait_for_function("async () => (await navigator.clipboard.readText()) === 'https://demo.test:8443'")
    page.click('nav a[href="#discover"]')
    page.click('a[href="#units"]')
    for name, action in (("a", "stop"), ("a", "restart"), ("b", "start")):
        unit = f"demo-{name}.service"
        page.click(f'[data-unit="{unit}"] [data-do={action}]')
        expect(page.locator("dialog[open]")).to_contain_text(unit)
        cancel()

    page.click('nav a[href="#home"]')
    for remove in (False, True):
        row.locator('[data-do=more]').click()
        page.click('#menu [data-do=remove]')
        expect(page.locator("dialog[open]")).to_contain_text("Updated demo")
        if remove:
            submit()
        else:
            cancel()
            assert len(persisted()) == 1
    expect(row).to_have_count(0)
    assert not persisted()
    page.click('nav a[href="#history"]')
    expect(page.locator(".event")).to_have_count(3)
    assert writes == ["save", "save", "remove"], writes
    assert not errors, errors
    context.close()


if __name__ == "__main__":
    parser = argparse.ArgumentParser()
    parser.add_argument("--exe", type=Path, default=Path(__file__).resolve().parents[1] / "Orbit.exe")
    args = parser.parse_args()
    with ThreadingHTTPServer(("127.0.0.1", 0), Sample) as listener, isolated_server(args.exe) as server:
        thread = Thread(target=listener.serve_forever, daemon=True)
        thread.start()
        try:
            with sync_playwright() as pw:
                chrome = pw.chromium.launch(channel="chrome", headless=True)
                workflow(chrome, *server, listener.server_port)
                chrome.close()
        finally:
            listener.shutdown()
            thread.join()
    print("PASS: isolated add, edit, search, copy, open, refresh, simulated Tailscale switches, "
          "read-only routes, unit dialogs, remove, history")
