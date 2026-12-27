"""Disposable desktop/mobile settings and native account regression.
Run from orbit with python tests/settings.py --exe ./Orbit.exe.
"""
import argparse
from contextlib import contextmanager
import json
import os
from pathlib import Path
import secrets
import shutil
import subprocess
import tempfile
import time
import urllib.request as u
from urllib.error import HTTPError

from playwright.sync_api import sync_playwright
from plugin_views import free_port


@contextmanager
def sandbox(exe):
    with tempfile.TemporaryDirectory(prefix='orbit-settings-') as tmp:
        root = Path(tmp).resolve()
        config = root/'services.json'
        config.write_text('{"services":[]}')
        for name in ['ntfy', 'filebrowser']:
            source = Path(os.environ['APPDATA'])/'Orbit'/'tools'/'bin'/name
            shutil.copytree(source, root/'tools'/'bin'/name)
        env = dict(os.environ)
        env.pop('ORBIT_PASSWORD', None)
        for k in ('USERPROFILE','HOME','APPDATA','LOCALAPPDATA','PROGRAMDATA','TMP','TEMP'):
            env[k] = tmp
        port = free_port()
        origin = 'http://127.0.0.1:'+str(port)
        proc = subprocess.Popen([str(exe.resolve()),'-no-desktop','-port',str(port),'-config',str(config)],env=env,cwd=tmp,stdout=subprocess.DEVNULL,stderr=subprocess.DEVNULL)
        try:
            for _ in range(150):
                if (root/'operator.key').exists():
                    break
                time.sleep(.1)
            yield origin,(root/'operator.key').read_text().strip(),root
        finally:
            if proc.poll() is None:
                proc.terminate()
            proc.wait(timeout=12)


def run(exe, shots):
    with sandbox(exe) as (origin,key,root), sync_playwright() as pw:
        b = pw.chromium.launch(channel='chrome',headless=True,args=['--no-proxy-server'])
        p = b.new_page(viewport={'width':1360,'height':865},reduced_motion='reduce')
        p.set_default_timeout(9000)
        errors = []
        p.on('pageerror',lambda e:errors.append(str(e)))
        p.goto(origin)
        p.wait_for_selector('.hostname')
        p.evaluate("k=>sessionStorage.orbitOperator=k",key)
        call = lambda path,body=None:p.evaluate('async ([path,body])=>api(path,body)',[path,body])
        runtimes=call('tool-services')['runtimes']
        for id in ['ntfy','filebrowser']:
            exe_path=next(t['executable'] for t in runtimes if t['id']==id)
            assert Path(exe_path).parent==root/'tools'/'bin'/id
            call('tool-services', dict(id=id,port=free_port(),executable=exe_path,confirm=True))
        p.reload()
        p.wait_for_selector('.service-list .card')
        click=p.click
        def tab(name):
            click('[data-pref-tab='+name+']')
        def pref(name):
            click('dialog [data-pref="'+name+'"]')
        def shot(name):
            if shots:
                p.locator('dialog').screenshot(path=str(shots/('orbit-settings-'+name+'.png')))
        click('.tools [data-do=settings]')
        shot('appearance')
        tab('design')
        shot('design')
        tab('account')
        p.wait_for_selector('input[name=enabled]',state='attached')
        assert not p.is_checked('input[name=enabled]')
        tab('plugins')
        p.wait_for_selector('.pf-plugin')
        shot('plugins')
        click('.pf-plugin[data-id=ntfy]')
        shot('ntfy')
        pref('users')
        pref('add-user')
        p.fill('.prefs [name=username]','tester')
        password=secrets.token_urlsafe(20)
        for name in ['password','confirmPassword']:
            p.fill('.prefs [name='+name+']',password)
        pref('save-user')
        p.wait_for_selector('.pf-line:has-text("tester")')
        pref('add-user')
        p.fill('.prefs [name=username]','reader')
        for name in ['password','confirmPassword']:
            p.fill('.prefs [name='+name+']',password)
        pref('save-user')
        click('.pf-line:has-text("reader") [data-pref=user]')
        p.fill('[name=topic]','notify-*')
        p.select_option('[name=access]','read-only')
        pref('save-rule')
        p.wait_for_selector('.pf-line:has-text("notify-*")')
        print('ntfy topic rule persisted',flush=True)
        tab('plugins')
        click('.pf-plugin[data-id=filebrowser]')
        click('.pf-toggle:has([name=skin])')
        assert p.evaluate('localStorage.getItem("orbitSkin:filebrowser")')=='off'
        click('.pf-toggle:has([name=skin])')
        for width in [390,320]:
            p.set_viewport_size({'width':width,'height':790})
            for name in ['appearance','account','plugins','design']:
                tab(name)
                if name=='plugins':
                    p.wait_for_selector('.pf-plugin')
                if name=='account':
                    p.wait_for_selector('input[name=enabled]',state='attached')
                p.wait_for_timeout(130)
                overflow=p.evaluate("()=>[...document.querySelectorAll('dialog,.pref-tabs,.pref-body:not([hidden])')].filter(el=>el.scrollWidth>el.clientWidth+2).map(el=>[el.className,el.scrollWidth-el.clientWidth])")
                assert not overflow,(name,width,overflow)
                if width==390:
                    shot('phone-'+name)
        tab('account')
        click('.pf-toggle:has([name=enabled])')
        p.fill('.prefs [name=username]','testlogin')
        for name in ['password','confirmPassword']:
            p.fill('.prefs [name='+name+']',password)
        with p.expect_response('**/api/settings/account') as changed:
            pref('save-panel')
        assert changed.value.status==200
        client=u.build_opener(u.ProxyHandler({}))
        try:
            client.open(origin,timeout=5)
            raise AssertionError('anonymous access after enabling')
        except HTTPError as e:
            assert e.code==401
        q=b.new_page(http_credentials={'origin':origin,'username':'testlogin','password':password})
        q.goto(origin)
        q.wait_for_selector('.hostname')
        assert q.evaluate("async()=> (await api('operator')).allowed")
        q.click('.tools [data-do=settings]')
        q.click('[data-pref-tab=account]')
        q.click('.pf-toggle:has([name=enabled])')
        with q.expect_response('**/api/settings/account') as saved:
            q.click('[data-pref=save-panel]')
        assert saved.value.status==200
        assert client.open(origin,timeout=5).status==200
        assert not (root/'services.json.account').exists()
        assert not errors,errors
        b.close()
        print('desktop, mobile, appearance, native accounts and optional login passed',flush=True)


if __name__=='__main__':
    parser=argparse.ArgumentParser()
    parser.add_argument('--exe',type=Path,required=True)
    parser.add_argument('--shots',type=Path)
    args=parser.parse_args()
    run(args.exe,args.shots)
