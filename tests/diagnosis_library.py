"""Run an isolated Orbit binary with synthetic incidents. No active monitors or real services."""
import argparse
import base64
import secrets
from contextlib import contextmanager
import json
import os
from pathlib import Path
import socket
import subprocess
import tempfile
import time
from urllib.parse import urlsplit

from playwright.sync_api import expect, sync_playwright


@contextmanager
def fixture(exe):
    with tempfile.TemporaryDirectory(prefix='orbit-health-') as tmp:
        config = Path(tmp) / 'services.json'
        config.write_text('{"services":[]}', encoding='utf8')
        stages = ['异常前', '首次异常', '确认异常', '持续异常', '恢复正常']
        points = [dict(at=1800000000 + i * 15, cpu=11 + i, memory=55, disk=68, stage=stage)
                  for i, stage in enumerate(stages)]
        base = dict(label='Local <Example>', port=4040, cause='本机端口无法连接', hints=['检查配置'])
        cases = [dict(base, id='new', at=1800001000, note='待复核'),
                 dict(base, id='ok', at=points[2]['at'], end=points[-1]['at'], closed='已恢复',
                      note='更新配置', samples=points, milestones=points)]
        Path(str(config) + '.health').write_text(json.dumps(dict(cases=cases)), encoding='utf8')
        with socket.socket() as sock:
            sock.bind(('127.0.0.1', 0))
            port = sock.getsockname()[1]
        password = secrets.token_urlsafe(24)
        auth = 'Basic ' + base64.b64encode(f'orbit:{password}'.encode()).decode()
        env = dict(os.environ, ORBIT_PASSWORD=password)
        proc = subprocess.Popen([str(exe.resolve()), '-no-desktop', '-port', str(port),
                                 '-config', str(config)], env=env, cwd=tmp, stderr=subprocess.DEVNULL)
        try:
            for _ in range(120):
                if proc.poll() is not None:
                    raise RuntimeError('Orbit exited')
                try:
                    with socket.create_connection(('127.0.0.1', port), timeout=1):
                        break
                except OSError:
                    time.sleep(.05)
            else:
                raise TimeoutError()
            yield f'http://127.0.0.1:{port}', auth
        finally:
            proc.terminate()
            proc.wait(timeout=6)


def check(browser, base, auth):
    context = browser.new_context(reduced_motion='reduce', service_workers='block')
    page = context.new_page()
    errors = []
    page.on('pageerror', lambda e: errors.append(str(e)))

    def route(r):
        q = r.request
        u = urlsplit(q.url)
        if u.netloc != urlsplit(base).netloc:
            return r.abort()
        if q.method != 'GET' and not (u.path == '/api/health' and q.post_data_json['op'] in
                                       ('guide', 'remove-guide', 'note', 'delete')):
            errors.append('unexpected request ' + q.url)
            return r.abort()
        return r.continue_(headers={**q.headers, 'Authorization': auth})

    context.route('**/*', route)
    page.set_default_timeout(8500)
    page.goto(base + '/#diagnosis')

    def fits():
        for width in (1340, 390, 320):
            page.set_viewport_size(dict(width=width, height=800))
            assert page.evaluate("""() => [document.documentElement, ...document.querySelectorAll('dialog[open]')]
                .every(x => x.scrollWidth <= x.clientWidth + 1)"""), width

    def submit():
        page.click('dialog [type=submit]')

    def close():
        page.click('dialog .dialogTitle button')
        expect(page.locator('dialog[open]')).to_have_count(0)

    expect(page.locator('.diag-case')).to_have_count(2)
    fits()
    page.click('[data-case=ok]')
    expect(page.locator('.diag-shots tbody tr')).to_have_count(5)
    fits()
    page.fill('[name=note]', '草稿')
    page.click('[data-health=guide]')
    expect(page.locator('[name=steps]')).to_have_value('草稿')
    steps = '修复 4040 <img src=x onerror=alert(1)>'
    page.fill('[name=steps]', steps)
    fits()
    submit()
    expect(page.locator('[data-health=guide]')).to_contain_text('编辑方案')
    expect(page.locator('[name=note]')).to_have_value('草稿')
    page.click('[data-health=delete]')
    submit()
    expect(page.locator('.diag-case')).to_have_count(1)
    page.click('[data-case=new]')
    expect(page.locator('[data-health=guide]')).to_have_count(0)
    expect(page.locator('.diag-match pre')).to_have_text(steps)
    expect(page.locator('.diag-match img')).to_have_count(0)
    page.click('[data-health=reuse]')
    expect(page.locator('[name=note]')).to_have_value('待复核\n' + steps)
    submit()
    page.click('[data-health=library]')
    query = page.locator('dialog input[type=search]')
    query.fill('无匹配')
    expect(page.locator('.diag-library button')).to_have_count(0)
    query.fill('修复 Local')
    expect(page.locator('.diag-library button')).to_have_count(1)
    fits()
    page.click('.diag-library button')
    page.fill('[name=steps]', '修复 Local 服务')
    submit()
    expect(query).to_have_value('修复 Local')
    page.click('.diag-library button')
    expect(page.locator('[name=steps]')).to_have_value('修复 Local 服务')
    page.click('[data-health=forget]')
    submit()
    expect(page.locator('.diag-library')).to_contain_text('收录方案')
    close()
    assert not errors, errors
    context.close()


if __name__ == '__main__':
    parser = argparse.ArgumentParser()
    parser.add_argument('--exe', type=Path, default=Path('Orbit.exe'))
    with fixture(parser.parse_args().exe) as base, sync_playwright() as pw:
        browser = pw.chromium.launch(channel='chrome', headless=True)
        try:
            check(browser, *base)
        finally:
            browser.close()
    print('PASS: isolated real HTTP, 5 milestones, note drafts, guide search/edit/remove, '
          'matching after incident deletion, safe text reuse, 1340/390/320 widths')
