"""Isolated workflow for the automation desk. No installed service is controlled."""

import argparse
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer
import json
from pathlib import Path
from threading import Thread
from urllib.parse import urlsplit
import uuid

from playwright.sync_api import expect, sync_playwright

from netcenter import instance


class Receiver(BaseHTTPRequestHandler):
    token = str(uuid.uuid4())
    hits = 0

    def log_message(self, *args):
        pass

    def do_POST(self):
        if (self.path != "/ping/" + self.token or self.headers.get("Authorization")
                or self.headers.get("Content-Length") not in (None, "0")):
            return self.send_error(400)
        type(self).hits += 1
        self.send_response(200)
        self.end_headers()


def workflow(browser, base, auth, network_file, port, output):
    ctx = browser.new_context(reduced_motion="reduce", service_workers="block",
                              viewport={"width": 1320, "height": 905})
    ctx.set_default_timeout(10000)
    page = ctx.new_page()
    config = network_file.with_suffix("")
    errors = []
    page.on("pageerror", lambda exc: errors.append(str(exc)))
    heartbeat = f"http://127.0.0.1:{port}/ping/{Receiver.token}"

    def saved():
        return json.loads(config.read_text(encoding="utf-8"))

    def guard(route):
        req = route.request
        if not req.url.startswith(base + "/"):
            return route.abort()
        headers = {**req.headers, "authorization": auth}
        path = urlsplit(req.url).path
        if path == "/api/state":
            return route.fulfill(json={
                "config": saved(), "platform": "windows", "host": "Automation",
                "metrics": {"os": "Windows", "uptime": 330, "cpu": 17, "memory": 41, "disk": 52},
                "ports": [], "tail": {"online": False, "routes": []}, "states": {},
            })
        if req.method == "GET" and (not path.startswith("/api/") or path in (
                "/api/jobs", "/api/apps", "/api/operator")):
            return route.continue_(headers=headers)
        if req.method == "POST":
            body = req.post_data_json
            if path.startswith("/api/jobs/"):
                task = body.get("job")
                if task and not (task["kind"] == "snapshot" or (
                        task["kind"] == "heartbeat" and task["pingUrl"] in ("", heartbeat))):
                    errors.append("Unexpected task")
                    return route.abort()
                return route.continue_(headers=headers)
            if (path == "/api/action" and body["action"] == "save" and body["service"]["port"] == port
                    and not body["service"].get("unit") and not body.get("program")):
                return route.continue_(headers=headers)
        errors.append("Unexpected " + path)
        route.abort()

    ctx.route("**/*", guard)

    def set_address(name):
        service = dict(name=name, protocol="http", port=port, remote=port, unit="", icon="code")
        data = {"action": "save", "service": service, "port": port if saved()["services"] else 0}
        page.evaluate("data => api('action',data)", data)

    def click(action):
        page.locator(f'[data-job="{action}"]').first.click()

    def idle():
        page.wait_for_selector("#desk-automation:not([aria-busy])")

    def submit():
        page.click("dialog[open] [type=submit]")
        expect(page.locator("dialog[open]")).to_have_count(0)
        idle()

    def shot(name):
        assert page.evaluate("document.documentElement.scrollWidth <= innerWidth+1")
        assert page.locator("#desk-automation").evaluate("el=>el.scrollWidth <= el.clientWidth+1")
        if output:
            output.mkdir(exist_ok=True, parents=True)
            page.locator("#desk-automation").screenshot(path=str(output / (name + ".png")))

    page.goto(base + "/#automation")
    expect(page.locator(".jb-intro")).to_be_visible()
    set_address("First <name>")
    click("capture")
    expect(page.locator(".jb-snap")).to_have_count(1)
    idle()
    set_address("Second")
    click("preview")
    expect(page.locator(".jb-diff")).to_contain_text("First <name>")
    expect(page.locator(".jb-diff")).to_contain_text("Second")
    set_address("Changed during preview")
    page.check("dialog[open] .jb-preview input")
    page.click("dialog[open] [type=submit]")
    expect(page.locator("dialog .form-error")).not_to_be_empty()
    assert saved()["services"][0]["name"] == "Changed during preview"
    page.keyboard.press("Escape")
    click("preview")
    page.check("dialog[open] .jb-preview input")
    submit()
    expect(page.locator(".jb-snap")).to_have_count(2)
    assert saved()["services"][0]["name"] == "First <name>"

    click("new")
    page.fill("dialog [name=name]", "Weekly config")
    page.select_option("dialog [name=repeat]", "weekly")
    page.select_option("dialog [name=weekday]", "3")
    page.fill("dialog [name=at]", "15:20")
    expect(page.locator("dialog [name=enabled]")).not_to_be_checked()
    submit()
    expect(page.locator(".jb-toggle")).to_have_attribute("aria-checked", "false")
    click("toggle")
    submit()
    expect(page.locator(".jb-toggle")).to_have_attribute("aria-checked", "true")
    click("toggle")
    expect(page.locator(".jb-toggle")).to_have_attribute("aria-checked", "false")
    idle()
    click("run")
    submit()
    expect(page.locator(".jb-log .jb-ok")).to_have_count(1)
    expect(page.locator(".jb-snap")).to_have_count(3)

    click("new")
    page.fill("dialog [name=name]", "Healthchecks")
    page.select_option("dialog [name=kind]", "heartbeat")
    page.fill("dialog [name=pingUrl]", heartbeat)
    page.select_option("dialog [name=repeat]", "interval")
    page.fill("dialog [name=minutes]", "15")
    submit()
    assert Receiver.hits == 0
    assert Receiver.token not in page.evaluate("async()=>JSON.stringify(await api('jobs'))")
    row = page.locator(".jb-task[data-job-id]").filter(has_text="Healthchecks")
    row.locator("[data-job=run]").click()
    submit()
    expect(page.locator(".jb-log .jb-ok")).to_have_count(2)
    assert Receiver.hits == 1
    page.reload()
    expect(page.locator(".jb-log")).to_have_count(2)
    shot("jobs-browser")
    page.set_viewport_size({"width": 360, "height": 765})
    shot("jobs-mobile")
    row.locator("[data-job=edit]").click()
    expect(page.locator("dialog [name=pingUrl]")).to_have_value("")
    click("delete")
    submit()
    expect(row).to_have_count(0)
    assert Receiver.hits == 1
    assert not errors, errors
    ctx.close()


if __name__ == "__main__":
    parser = argparse.ArgumentParser()
    parser.add_argument("--exe", type=Path, default=Path(__file__).resolve().parents[1] / "Orbit.exe")
    parser.add_argument("--output", type=Path)
    args = parser.parse_args()
    with ThreadingHTTPServer(("127.0.0.1", 0), Receiver) as local, instance(args.exe) as setup:
        thread = Thread(target=local.serve_forever, daemon=True)
        thread.start()
        try:
            with sync_playwright() as pw:
                browser = pw.chromium.launch(channel="chrome", headless=True)
                try:
                    workflow(browser, *setup, local.server_port, args.output)
                finally:
                    browser.close()
        finally:
            local.shutdown()
            thread.join()
    print("PASS: isolated snapshot diff, stale preview rejection, restore guard, weekly task, "
          "enable/pause, manual execution, history, private loopback heartbeat and mobile layout")
