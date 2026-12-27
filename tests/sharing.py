"""Exercise external HTTPS checks without changing a real Serve configuration."""
import argparse
from pathlib import Path
from urllib.parse import parse_qs, urlsplit

from playwright.sync_api import expect, sync_playwright
from workflow import isolated_server


def exercise(browser, base, auth):
    errors, checks = [], []
    ctx = browser.new_context(reduced_motion="reduce", service_workers="block")
    p = ctx.new_page()
    p.set_default_timeout(6500)
    p.on('pageerror', lambda e: errors.append(str(e)))

    def guard(route):
        req = route.request
        url = urlsplit(req.url)
        if not req.url.startswith(base + '/'):
            return route.abort()
        if req.method != 'GET':
            errors.append("unexpected write " + url.path)
            return route.abort()
        if url.path == '/api/probe':
            q = parse_qs(url.query)
            checks.append(q)
            result = {"state": "auth", "code": 401, "message": "Private API"}
            if q.get('remote') == ['8445']:
                result = {"state": "error", "code": 502, "message": "Missing backend"}
            return route.fulfill(json=result)
        headers = dict(req.headers, authorization=auth)
        if url.path == '/api/state':
            d = route.fetch(headers=headers).json()
            d["ports"] = []
            d["warning"] = ""
            d["config"]["services"] = [
                dict(name='Fixtures', port=8080, remote=8444, protocol='http', path='/status', unit='', icon='globe')
            ]
            d["tail"] = dict(online=True, dns="demo.test", ip="100.64.0.1", error="", routes=[
                dict(local=8080 if n!=8445 else 52000, remote=n, simple=n!=8445,
                     tcp=False, url=f"https://demo.test:{n}") for n in (8443,8444,8445)
            ])
            return route.fulfill(json=d)
        return route.continue_(headers=headers)

    ctx.route('**/*', guard)
    p.goto(base + '/#tailscale')
    p.wait_for_selector('.row[data-remote]')
    expect(p.locator('.row [data-do=check]')).to_have_count(3)
    for width in (1360,390,320):
        p.set_viewport_size(dict(width=width,height=900))
        assert p.evaluate('document.documentElement.scrollWidth <= innerWidth'), width
    for port, result, suffix in ((8444,'401','/status'), (8445,'502','')):
        r = p.locator(f'.row[data-remote="{port}"]')
        expect(r.locator('a')).to_have_attribute('href',f'https://demo.test:{port}'+suffix)
        r.locator('[data-do=check]').click()
        expect(p.locator('#probe-status')).to_contain_text(result)
        assert p.locator('dialog [data-do=lease],dialog [data-do=toggle],#guard-action').count()==0
        assert p.evaluate('document.querySelector("dialog").scrollWidth<=document.querySelector("dialog").clientWidth+1')
        p.keyboard.press("Escape")
    assert checks==[{"remote":["8444"],"port":["8080"]},{"remote":["8445"],"port":["52000"]}]
    assert not errors, errors
    ctx.close()


if __name__=='__main__':
    parser=argparse.ArgumentParser()
    parser.add_argument('--exe',type=Path,default=Path('Orbit.exe'))
    with isolated_server(parser.parse_args().exe) as (base, auth, _), sync_playwright() as pw:
        b=pw.chromium.launch(channel='chrome',headless=True)
        try:
            exercise(b,base,auth)
        finally:
            b.close()
    print("PASS: external HTTPS checks, exact service paths, private data and broken upstream status, mobile layout")
