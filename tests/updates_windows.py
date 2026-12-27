"""Exercise real version changes only under a throwaway Windows Job and temp directory.
Requires Windows x64, pywin32, Playwright Chrome and Go. Build two local test
copies with -ldflags "-X main.buildVersion=fixture-a" and ...fixture-b.
"""
import argparse
import base64
import hashlib
from http.client import HTTPConnection
import json
import os
from pathlib import Path
import secrets
import shutil
import socket
import subprocess
from tempfile import TemporaryDirectory
import time
from urllib.parse import urlsplit
import win32job
from playwright.sync_api import expect, sync_playwright


def test(old, new):
    with TemporaryDirectory(prefix='orbit-updates-') as tmp:
        path = Path(tmp)
        binary = path / 'Orbit.exe'
        incoming = path / 'updates' / 'incoming'
        incoming.mkdir(parents=True)
        config = path / 'services.json'
        config.write_text('{"services":[]}', encoding='utf8')
        shutil.copyfile(old, binary)
        bundle = incoming / 'Orbit-windows-amd64.exe'

        def stage(source):
            shutil.copyfile(source, bundle)
            digest = hashlib.sha256(bundle.read_bytes()).hexdigest()
            (incoming / 'SHA256SUMS').write_text(f'{digest}  {bundle.name}\n', encoding='ascii')
            return digest

        target = stage(new)
        # A valid Go/Orbit executable that exits before serving a single request.
        broken = path / 'broken.exe'
        (path / 'go.mod').write_text('module orbit\n\ngo 1.26.1\n', encoding='ascii')
        (path / 'main.go').write_text('package main\nfunc main(){}\n', encoding='ascii')
        subprocess.run(['go', 'build', '-o', str(broken), '.'], cwd=path, check=True)
        with socket.socket() as sock:
            sock.bind(('127.0.0.1', 0))
            port = sock.getsockname()[1]
        password = secrets.token_urlsafe(24)
        auth = 'Basic ' + base64.b64encode(f'orbit:{password}'.encode()).decode()
        headers = {'Authorization': auth, 'X-Orbit': '1', 'Content-Type': 'application/json'}

        def call(payload=None):
            conn = HTTPConnection('127.0.0.1', port, timeout=12)
            try:
                conn.request('GET' if payload is None else 'POST', '/api/update',
                             headers=headers, body=None if payload is None else json.dumps(payload))
                response = conn.getresponse()
                data = response.read().decode()
                assert response.status == 200, data
                return json.loads(data)
            finally:
                conn.close()

        def wait_for(status, task=None):
            deadline = time.monotonic() + 45
            last = {}
            while time.monotonic() < deadline:
                try:
                    info = call()
                    last = info['last']
                    if last['status'] == status and (not task or last['id'] == task):
                        return info
                    if last['status'] == 'failed':
                        break
                except OSError:
                    pass
                time.sleep(.5)
            raise AssertionError((last, list((path/'updates').iterdir())))

        job = win32job.CreateJobObject(None, 'orbit-update-test-' + secrets.token_hex(16))
        info = win32job.QueryInformationJobObject(job, win32job.JobObjectExtendedLimitInformation)
        info['BasicLimitInformation']['LimitFlags'] |= win32job.JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE
        win32job.SetInformationJobObject(job, win32job.JobObjectExtendedLimitInformation, info)
        process = subprocess.Popen([str(binary), '-config', str(config), '-no-desktop', '-port', str(port)],
                                   env=dict(os.environ, ORBIT_PASSWORD=password),
                                   cwd=path, stderr=subprocess.DEVNULL)
        try:
            win32job.AssignProcessToJobObject(job, int(process._handle))
            a = wait_for('')
            assert a.get('install') == target, a
            original = hashlib.sha256(binary.read_bytes()).hexdigest()
            errors = []
            base = f'http://127.0.0.1:{port}'

            def guard(route):
                req = route.request
                url = urlsplit(req.url)
                if url.netloc != urlsplit(base).netloc:
                    return route.abort()
                if req.method != 'GET' and not (url.path == '/api/update' and req.post_data_json ==
                                              {'op': 'install', 'sha256': target, 'confirm': True}):
                    errors.append('unexpected request ' + req.url)
                    return route.abort()
                return route.continue_(headers={**req.headers, 'Authorization': auth})

            with sync_playwright() as pw:
                browser = pw.chromium.launch(channel='chrome', headless=True)
                p = browser.new_page(reduced_motion='reduce')
                p.set_default_timeout(12000)
                p.on('pageerror', lambda e: errors.append(str(e)))
                p.route('**/*', guard)
                p.goto(base)
                p.wait_for_selector(".hostname")
                p.click('.tools [data-do=settings]')
                p.click('[data-pref-tab=account]')
                p.click('[data-pref=updates]')
                expect(p.locator('[data-update=install]')).to_be_visible()
                for width in (1280, 390, 320):
                    p.set_viewport_size(dict(width=width, height=780))
                    assert p.locator('dialog[open]').evaluate('d=>d.scrollWidth<=d.clientWidth+1')
                p.click('[data-update=install]')
                expect(p.locator('dialog code')).to_have_text(target)
                p.click('dialog [type=submit]')
                expect(p.locator('[data-update=reload]')).to_be_visible(timeout=45000)
                expect(p.locator('dialog')).to_contain_text('启动检查通过')
                browser.close()
            assert not errors, errors
            b = wait_for('done')
            assert b['rollback'] == original and b['version'] != a['version'], b
            task = call(dict(op='rollback', sha256=original, confirm=True))['id']
            c = wait_for('done', task)
            assert c['version'] == a['version'] and c['rollback'] == target, c
            task = call(dict(op='install', sha256=stage(broken), confirm=True))['id']
            d = wait_for('restored', task)
            assert d['version'] == a['version'] and d['rollback'] == target, d
            assert hashlib.sha256(binary.read_bytes()).hexdigest() == original
            assert json.loads(config.read_text(encoding='utf8')) == {'services': []}
        finally:
            job.Close()
            if process.poll() is None:
                process.terminate()
            process.wait(timeout=5)
            time.sleep(.4)
        print('PASS: desktop/mobile settings, real Windows install, explicit rollback, '
              'failed boot automatically restored, password and config preserved')


if __name__ == '__main__':
    parser = argparse.ArgumentParser()
    parser.add_argument('old', type=Path)
    parser.add_argument('new', type=Path)
    args = parser.parse_args()
    test(args.old, args.new)
