"""Exercise program management against a throwaway Orbit server in headless Chrome.

Run as a non-elevated user with python tests/managed.py [--exe path/to/Orbit.exe].
Only the temporary HTTP fixture may be configured, started, restarted or stopped.
"""

import argparse
from contextlib import contextmanager
from http.client import HTTPConnection
import json
import os
from pathlib import Path
import socket
import subprocess
import sys
import tempfile
import time
from urllib.parse import urlsplit

from playwright.sync_api import expect, sync_playwright


HOST = "127.0.0.1"
ARGUMENT = 'Sample <output> & "two words"'
FIXTURE = """from http.server import HTTPServer, BaseHTTPRequestHandler
from pathlib import Path
import os, sys

assert Path.cwd().resolve() == Path(__file__).resolve().parent
assert 'ORBIT_PASSWORD' not in os.environ

class Handler(BaseHTTPRequestHandler):
    def do_GET(self):
        self.send_response(200)
        self.send_header("Content-Type", "text/plain")
        self.end_headers()
        self.wfile.write(("Fixture " + str(os.getpid())).encode())

with HTTPServer(("127.0.0.1", int(sys.argv[1])), Handler) as server:
    print("Fixture ready", sys.argv[2])
    server.serve_forever()
"""


def get(port, path, key=""):
    conn = HTTPConnection(HOST, port, timeout=10)
    try:
        conn.request("GET", path, headers={"X-Orbit": "1", "X-Orbit-Key": key})
        res = conn.getresponse()
        return res.status, res.read()
    finally:
        conn.close()


@contextmanager
def isolated_server(exe, config):
    with socket.socket() as sock:
        sock.bind((HOST, 0))
        port = sock.getsockname()[1]
    env = dict(os.environ)
    env.pop("ORBIT_PASSWORD", None)
    proc = subprocess.Popen(
        [str(exe.resolve()), "--port", str(port), "--config", str(config), "--no-desktop"],
        env=env, cwd=config.parent, stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL,
    )
    try:
        deadline = time.monotonic() + 15
        while time.monotonic() < deadline:
            if proc.poll() is not None:
                raise RuntimeError("Temporary Orbit exited during startup")
            try:
                status, _ = get(port, "/api/operator")
            except OSError:
                time.sleep(0.05)
                continue
            if status == 401:
                raise RuntimeError("The operator.key flow requires a non-elevated account")
            assert status == 200
            break
        else:
            raise RuntimeError("Temporary Orbit did not start")
        yield port
    finally:
        proc.terminate()
        try:
            proc.wait(timeout=10)
        except subprocess.TimeoutExpired:
            proc.kill()
            proc.wait()


def exercise(browser, server_port, reserved, config, program):
    port = reserved.getsockname()[1]
    base = f"http://{HOST}:{server_port}"
    key_file = config.parent / "operator.key"
    key = key_file.read_text(encoding="utf-8").strip()
    context = browser.new_context(reduced_motion="reduce", service_workers="block")
    # Test copy operations without touching the user's system clipboard.
    context.add_init_script("""Object.defineProperty(navigator, 'clipboard', {
        value: {writeText: async value => {window.testCopy = value}}
    })""")
    page = context.new_page()
    page.set_default_timeout(12000)
    errors, writes = [], []
    page.on("pageerror", lambda exc: errors.append(str(exc)))

    def guard(route):
        request = route.request
        path = urlsplit(request.url).path
        if request.url.startswith(base + "/"):
            if request.method == "GET":
                return route.continue_()
            if path == "/api/action" and request.method == "POST":
                body = request.post_data_json
                service = body.get("service", {})
                if (body.get("action") in ("save", "start", "restart", "stop")
                        and body.get("port") == port and service.get("port") == port
                        and not service.get("unit") and body.get("program") in (None, program)):
                    writes.append(body["action"])
                    return route.continue_()
        # Browser/antivirus integrations may try to inject external scripts.
        # Block those reads too, but only unexpected writes fail the workflow.
        if request.method != "GET":
            errors.append(f"Blocked unexpected {request.method} to {path}")
        return route.abort()

    context.route("**/*", guard)
    row = page.locator(f'.card[data-port="{port}"]')

    def more(action):
        row.locator('[data-do=more]').click()
        page.click(f'#menu [data-do="{action}"]')

    def submit():
        with page.expect_response(lambda res: res.url == base + "/api/action") as response:
            page.click("dialog[open] [type=submit]")
        assert response.value.ok, response.value.text()
        expect(page.locator("dialog[open]")).to_have_count(0)
        page.wait_for_selector("body:not(.waiting)")

    def read(endpoint):
        status, data = get(server_port, f"/api/{endpoint}?port={port}", key)
        assert status == 200
        return json.loads(data)

    def assert_online():
        deadline = time.monotonic() + 10
        while not read("ready")["ready"]:
            if time.monotonic() > deadline:
                raise AssertionError(read("logs")["status"])
            time.sleep(0.1)
        pid = read("logs")["status"]["pid"]
        assert pid > 0 and read("listener")["listener"]["pid"] == pid
        assert get(port, "/") == (200, f"Fixture {pid}".encode())
        return pid

    page.goto(base)
    more("program")
    page.fill(".program-unlock input[type=password]", "x" * len(key))
    page.click(".program-unlock [type=submit]")
    expect(page.locator(".program-unlock .form-error")).not_to_be_empty()
    page.set_input_files(".program-unlock [type=file]", key_file)
    page.fill("[name=executable]", program["executable"])
    page.fill("[name=dir]", program["dir"])
    page.fill("#program-args", "\n".join(program["args"]))
    page.check("[name=restart]")
    page.click(".program-format")
    assert json.loads(page.input_value("#program-args")) == program["args"]
    submit()
    assert read("program") == program
    assert get(server_port, f"/api/program?port={port}")[0] == 403
    assert get(server_port, f"/api/logs?port={port}")[0] == 403
    public = json.loads(get(server_port, "/api/state")[1])
    assert not public["config"].get("programs")
    assert key not in json.dumps(public)

    # A second process owns this port. Inspection must not adopt or stop it.
    reserved.listen()
    more("portinfo")
    expect(page.locator(".program-warning")).to_be_visible()
    expect(page.locator(".program-result")).to_contain_text(str(os.getpid()))
    page.click(".program-path-title button")
    page.wait_for_function("() => !!window.testCopy")
    assert Path(page.evaluate("window.testCopy")).samefile(sys.executable)
    page.keyboard.press("Escape")
    reserved.close()

    # Verify the manual key path before the first action in a fresh session.
    page.evaluate("sessionStorage.removeItem('orbitOperator')")
    row.locator('[data-do=start]').click()
    page.fill(".program-unlock input[type=password]", key)
    page.click(".program-unlock [type=submit]")
    expect(page.locator(".program-unlock")).to_have_count(0)
    submit()
    first = assert_online()
    more("logs")
    expect(page.locator(".program-logs pre")).to_contain_text(ARGUMENT)
    expect(page.locator(".program-logs pre output")).to_have_count(0)
    page.click(".program-pause")
    page.fill(".program-logs input", "fixture ready")
    page.click(".program-copy")
    page.wait_for_function("() => window.testCopy.includes('Fixture ready')")
    assert page.evaluate("window.testCopy").endswith(ARGUMENT)
    page.click(".program-pause")
    page.keyboard.press("Escape")
    more("restart")
    submit()
    second = assert_online()
    assert first != second
    row.locator('[data-do=stop]').click()
    submit()
    assert read("logs")["status"]["state"] == "stopped"
    assert not read("listener")["listener"]
    page.reload()
    more("program")
    expect(page.locator("#program-args")).to_have_value("\n".join(program["args"]))
    page.click(".program-detach")
    submit()
    persisted = json.loads(config.read_text(encoding="utf-8"))
    assert not persisted.get("programs") and not persisted["services"][0].get("managed")
    assert get(server_port, f"/api/logs?port={port}", key)[0] == 404
    assert writes == ["save", "start", "restart", "stop", "save"], writes
    assert not errors, errors
    context.close()


if __name__ == "__main__":
    parser = argparse.ArgumentParser()
    parser.add_argument("--exe", type=Path, default=Path(__file__).resolve().parents[1] / "Orbit.exe")
    args = parser.parse_args()
    with tempfile.TemporaryDirectory(prefix="orbit managed ") as tmp, socket.socket() as reserved:
        reserved.bind((HOST, 0))
        port = reserved.getsockname()[1]
        config = Path(tmp) / "services.json"
        service = dict(name="Managed test", protocol="http", icon="code", port=port, remote=port, unit="")
        config.write_text(json.dumps({"services": [service]}), encoding="utf-8")
        script = Path(tmp) / "demo server.py"
        script.write_text(FIXTURE, encoding="utf-8")
        program = dict(executable=sys.executable, dir=tmp, restart=True,
                       args=["-I", "-u", str(script), str(port), ARGUMENT])
        with isolated_server(args.exe, config) as server_port, sync_playwright() as pw:
            chrome = pw.chromium.launch(channel="chrome", headless=True)
            try:
                exercise(chrome, server_port, reserved, config, program)
            finally:
                chrome.close()
    print("PASS: operator key, managed config, port conflict, start, HTTP, logs, restart, stop and detach")
