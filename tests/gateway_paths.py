"""Offline browser regression for SmartClash gateway drafts in either host."""
import argparse
import json
from contextlib import ExitStack
from tempfile import TemporaryDirectory
from pathlib import Path
from urllib.parse import urlsplit

from playwright.sync_api import expect, sync_playwright
from smartclash import API, orbit, standalone
from wardrobe import snapshot
from smartclash_shared import Host


def exercise(browser, base, auth, out):
    errors, writes = [], []
    ctx = browser.new_context(viewport=dict(width=1440, height=940), locale='zh-CN',
                              reduced_motion='reduce', service_workers='block')
    ctx.set_default_timeout(8000)
    page = ctx.new_page()
    page.on('pageerror', lambda e: errors.append(str(e)))

    def guard(route):
        req = route.request
        url = urlsplit(req.url)
        if url.scheme != 'http' or url.netloc != urlsplit(base).netloc:
            if url.hostname != 'gc.kis.v2.scr.kaspersky-labs.com':
                errors.append('external request blocked')
            return route.abort()
        if req.method != 'GET':
            draft = url.query == 'dnsPlan=1'
            if req.method != 'POST' or url.path != API or (not draft and req.post_data_json.get('op') != 'settings'):
                errors.append('unexpected write')
                return route.abort()
            writes.append('draft' if draft else 'settings')
        if auth and url.path == '/api/state':
            fake = snapshot()
            fake['pairedByLogin'] = True
            return route.fulfill(json=fake)
        if url.path.startswith('/api/') and url.path != API:
            errors.append('unexpected endpoint ' + url.path)
            return route.abort()
        return route.continue_(headers={**req.headers, 'authorization': auth} if auth else req.headers)

    ctx.route('**/*', guard)
    tab = lambda key: page.locator(f'[data-sc=tab][data-id={key}]').first.click()
    field = page.locator('.sc-path-tools [name=domain]')
    device = page.locator('.sc-path-tools [name=device]')
    preview = page.locator('#sc-path-preview')
    rows = page.locator('#sc-path-list .sc-path-row')
    entry = base + ('/#smartclash' if auth else '/')
    host = 'orbit' if auth else 'app'
    try:
        page.goto(entry)
        tab('paths')
        expect(preview).to_contain_text('手机直接连接')
        for bad in ['https://github.com', '100.64.0.1', 'host:80', '*.net', 'a..com']:
            field.fill(bad)
            expect(preview).to_contain_text('请输入域名')
        for name in ['nas.ts.net', 'nas', 'router.lan', 'admin.tailscale.com']:
            field.fill(name)
            expect(preview).to_contain_text('私域保护')
            expect(page.locator('[data-sc=path-add]')).to_have_count(0)
        assert not writes
        for n, (name, kind) in enumerate([('GITHUB.com.', 'gatewayDomains'), ('corp.example.org', 'privateDomains')], 1):
            field.fill(name)
            page.locator(f'[data-sc=path-add][data-id={kind}]').click()
            expect(rows).to_have_count(n)
        field.fill('git.corp.example.org')
        expect(preview).to_contain_text('私域保护')
        field.fill('api.github.com')
        expect(preview).to_contain_text('网关选线')
        device.select_option('exit')
        expect(preview).to_contain_text('出口侧出网')
        device.select_option('desk')
        expect(preview).to_contain_text('直连优先')
        device.select_option('phone')
        for width in [1440, 820, 390, 320]:
            page.set_viewport_size(dict(width=width, height=940))
            assert page.evaluate('document.documentElement.scrollWidth <= innerWidth + 1'), (host, width)
            if out and width in (1440, 390):
                page.mouse.move(1, 1)
                page.evaluate('window.scrollTo(0, 0)')
                page.screenshot(path=out / f'paths-{host}-{width}.png', full_page=True)
        with page.expect_download() as download:
            page.locator('[data-sc=path-export]').click()
        policy = json.loads(download.value.path().read_text('utf-8'))
        assert policy == dict(version=1, gatewayDomains=['github.com'], privateDomains=['corp.example.org'])
        if out:
            download.value.save_as(out / 'stage2-policy.json')
        tab('settings')
        page.locator('label:has([name=followExit])').click()
        with page.expect_response(lambda r: r.request.method == 'POST' and r.url.endswith(API)) as result:
            page.locator('.sc-settings button[type=submit]').click()
        assert result.value.ok
        page.reload()
        tab('settings')
        expect(page.locator('[name=followExit]')).to_be_checked()
        tab('paths')
        expect(rows).to_have_count(2)
        expect(preview).to_contain_text('网关选线')
        page.locator('.sc-path-choices [data-sc=path-remove]').click()
        expect(rows).to_have_count(1)
        expect(preview).to_contain_text('手机直接连接')
        assert writes == ['draft', 'draft', 'settings', 'draft'], writes
        assert not errors, errors
        print('PASS', host, 'offline paths, export, persistence, exit toggle, four viewport widths')
    except Exception:
        if out:
            page.screenshot(path=out / f'paths-{host}-error.png', full_page=True)
        print(host, 'errors', errors, 'writes', writes)
        raise
    finally:
        ctx.close()


def shared(exe, web, reverse):
    with ExitStack() as stack:
        home = Path(stack.enter_context(TemporaryDirectory(prefix='orbit-paths-')))
        a, b = Host('Orbit', exe, home), Host('Web', web, home)
        if reverse:
            a, b = b, a
        a.start()
        stack.callback(a.stop)
        b.start()
        stack.callback(b.stop)
        path = API + '?dnsPlan=1'
        first = b.call(path)
        assert first == a.call(path)
        policy = dict(version=1, gatewayDomains=['github.com'], privateDomains=['corp.example.org'])
        saved = a.call(path, revision=first['revision'], policy=policy)
        assert b.call(path) == saved and saved['policy'] == policy
        b.call(path, expect=409, revision=first['revision'], policy=policy)
        policy['gatewayDomains'].append('google.com')
        edited = b.call(path, revision=saved['revision'], policy=policy)
        assert a.call(path) == edited and edited['policy'] == policy
        before = a.call()
        updated = b.edit(before, 'settings', preferences=dict(before['preferences'], followExit=True, lowBandwidth=True))
        assert a.call()['preferences'] == updated['preferences'] and updated['preferences']['followExit']
        assert not updated['running'] and not updated['exitRoute']['active']
        assert 'corp.example.org' not in json.dumps(a.call(API+'?live=1'))
        a.stop()
        assert b.call(path) == edited
        print('PASS', a.name, 'first, shared drafts, stale writes, exit flag and host failover')


if __name__ == '__main__':
    parser = argparse.ArgumentParser()
    parser.add_argument('--exe', type=Path)
    parser.add_argument('--web', type=Path)
    parser.add_argument('--out', type=Path)
    args = parser.parse_args()
    if not (args.exe or args.web):
        parser.error('provide --exe or --web')
    if args.out:
        args.out.mkdir(exist_ok=True, parents=True)
    with sync_playwright() as pw:
        browser = pw.chromium.launch(channel='chrome', headless=True,
                                     args=['--no-proxy-server', '--disable-background-networking'])
        for exe, run in [(args.web, standalone), (args.exe, orbit)]:
            if exe:
                with run(exe) as endpoint:
                    exercise(browser, *endpoint, args.out)
        browser.close()
    if args.web and args.exe:
        for order in (False, True):
            shared(args.exe, args.web, order)
