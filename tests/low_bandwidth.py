"""Offline browser checks for per-browser remote data-saving preferences.

Only static UI files come from a disposable local Orbit instance. Status and
network API responses are fulfilled inside Playwright. Run with:
python -B tests/low_bandwidth.py --exe path/to/Orbit.exe
"""

import argparse
from contextlib import contextmanager
import os
from pathlib import Path
import socket
import subprocess
import tempfile
import time
from urllib.parse import urlsplit

from playwright.sync_api import expect, sync_playwright


HOST = "127.0.0.1"


@contextmanager
def instance(exe):
    with tempfile.TemporaryDirectory(prefix="orbit-low-") as tmp, socket.socket() as sock:
        config = Path(tmp) / "test.json"
        config.write_text('{"services":[]}', encoding="utf-8")
        sock.bind((HOST, 0))
        port = sock.getsockname()[1]
        sock.close()
        env = dict(os.environ)
        env.pop("ORBIT_PASSWORD", None)
        env.update(USERPROFILE=tmp, HOME=tmp, APPDATA=tmp, LOCALAPPDATA=tmp)
        proc = subprocess.Popen(
            [str(exe.resolve()), "--no-desktop", "--config", str(config),
             "--port", str(port)], cwd=tmp,
            env=env,
            stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL)
        try:
            for _ in range(100):
                if proc.poll() is not None:
                    raise RuntimeError("Test process exited unexpectedly")
                key_file = Path(tmp) / "operator.key"
                if key_file.is_file():
                    break
                time.sleep(0.1)
            else:
                raise RuntimeError("Test server unavailable")
            yield f"http://{HOST}:{port}"
        finally:
            proc.terminate()
            proc.wait(timeout=10)


def save_settings(page, bandwidth, seconds):
    page.click('[data-do="settings"]')
    page.select_option('dialog [name="lowBandwidth"]', str(int(bandwidth)))
    page.select_option('dialog [name="seconds"]', str(seconds))
    page.click('dialog[open] [type="submit"]')
    expect(page.locator("dialog[open]")).to_have_count(0)


def settings_value(page, name):
    page.click('[data-do="settings"]')
    value = page.locator(f'dialog [name="{name}"]').input_value()
    page.click('dialog [data-do="close"]')
    expect(page.locator("dialog[open]")).to_have_count(0)
    return value


def exercise(browser, base):
    ctx = browser.new_context(reduced_motion="reduce", service_workers="block",
                              viewport={"width": 1320, "height": 930})
    page = ctx.new_page()
    errors = []
    traffic = []
    page.on("pageerror", lambda error: errors.append(str(error)))

    def guard(route):
        req = route.request
        path = urlsplit(req.url).path
        if not req.url.startswith(base + "/"):
            return route.abort()
        if path == "/api/state":
            return route.fulfill(json={
                "platform": "windows", "host": "Local test",
                "metrics": {"os": "Windows", "uptime": 34567, "cpu": 12,
                            "memory": 38, "disk": 55},
                "config": {"services": [], "mounts": []}, "ports": [],
                "tail": {"online": False, "error": "", "routes": []},
            })
        if path == "/api/network/traffic":
            traffic.append(time.monotonic())
            sample = len(traffic)
            return route.fulfill(json={"at": 1000000 + sample * 10000, "ports": [
                {"name": "Wi-Fi", "kind": "Wi-Fi", "rx": 3456700,
                 "tx": 1240000, "up": True}]})
        if path == "/api/network":
            return route.fulfill(json={"authorized": False, "connected": False,
                "targets": [], "sites": [], "watch": False, "automatic": False,
                "rule": None, "warning": ""})
        if path == "/api/state/stream":
            return route.fulfill(status=503, body="")
        if path.startswith("/api/"):
            errors.append("Unexpected API request: " + path)
            return route.abort()
        return route.continue_()

    ctx.route("**/*", guard)
    page.goto(base + "/#network")
    expect(page.locator("#nc-live-state")).to_contain_text("每 2 秒更新")
    save_settings(page, True, 5)
    expect(page.locator("#nc-live-state")).to_contain_text("每 10 秒更新")
    expect(page.locator("footer")).to_contain_text("30 秒自动刷新")
    # bandwidthChanged takes one immediate sample. The next one must wait the
    # full low-bandwidth interval rather than inheriting the old two-second
    # timer or polling every two seconds in a second background loop.
    before = len(traffic)
    started = time.monotonic()
    page.wait_for_timeout(4500)
    assert before and len(traffic) == before, (before, len(traffic))
    deadline = time.monotonic() + 8
    while len(traffic) == before and time.monotonic() < deadline:
        page.wait_for_timeout(100)
    elapsed = time.monotonic() - started
    assert len(traffic) == before + 1, (before, len(traffic), elapsed)
    assert elapsed >= 9.5, elapsed
    assert settings_value(page, "lowBandwidth") == "1", "remote setting did not persist"
    assert settings_value(page, "seconds") == "5", "test should verify the low-bandwidth floor, not rewrite the user's choice"
    save_settings(page, True, 0)
    expect(page.locator("footer")).to_contain_text("手动刷新")
    page.reload()
    expect(page.locator("#nc-live-state")).to_contain_text("每 10 秒更新")
    assert settings_value(page, "lowBandwidth") == "1", "remote preference lost on reload"
    assert settings_value(page, "seconds") == "0", "manual refresh changed on reload"
    save_settings(page, False, 5)
    expect(page.locator("#nc-live-state")).to_contain_text("每 2 秒更新")
    before = len(traffic)
    started = time.monotonic()
    while len(traffic) < before + 2 and time.monotonic() - started < 8:
        page.wait_for_timeout(100)
    assert len(traffic) >= before + 2, (before, len(traffic))
    assert settings_value(page, "lowBandwidth") == "0", "cannot restore normal refresh"
    assert not errors, errors
    ctx.close()


if __name__ == "__main__":
    parser = argparse.ArgumentParser()
    parser.add_argument("--exe", type=Path,
                        default=Path(__file__).resolve().parents[1] / "Orbit.exe")
    args = parser.parse_args()
    with instance(args.exe) as base, sync_playwright() as pw:
        browser = pw.chromium.launch(channel="chrome", headless=True)
        try:
            exercise(browser, base)
        finally:
            browser.close()
    print("PASS: offline low-bandwidth preferences, reload, manual mode, and network cadence")
