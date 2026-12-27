"""Check all themes and workbench sections using a throwaway server and sample host."""
from argparse import ArgumentParser
from contextlib import ExitStack
import os
from pathlib import Path
from unittest.mock import patch
from urllib.parse import urlsplit
from playwright.sync_api import sync_playwright
from workflow import isolated_server
from wardrobe import snapshot,STYLES

TABS = {
    'integrations': '.app-line',
    'plugins': '.pl-row',
    'network': '.nc-live',
    'tailnet': '#tn-exits [data-node="100.64.2.12"][aria-pressed="true"]',
    'mihomo': '.mh-console',
    'smartclash': '.sc-app',
    'devices': '.fleet-heading',
    'diagnosis': '.diag-history',
    'automation': '.jb-heading',
    'history': '#journal-source',
}

def exercise(browser, base, auth, config, shots):
    errors=[]
    if shots: shots.mkdir(parents=True,exist_ok=True)
    context=browser.new_context(viewport=dict(width=1440,height=920),reduced_motion="reduce",locale="zh-CN")
    context.set_default_timeout(7500)
    def intercept(route):
        req=route.request
        url=urlsplit(req.url)
        if url.netloc!=urlsplit(base).netloc:
            return route.abort()
        if req.method!='GET':
            errors.append("unexpected write "+url.path)
            return route.abort()
        if url.path=='/api/state':
            data=snapshot()
            data["pairedByLogin"]=True
            return route.fulfill(json=data)
        if url.path=='/api/tailscale':
            host = snapshot()
            return route.fulfill(json=dict(
                name=host['host'], os=host['platform'], dns=host['tail']['dns'], ip=host['tail']['ip'],
                ipv6='fd7a:115c:a1e0::27', state='Running', online=True, version='1.96.2',
                prefsKnown=True, exitNode='100.64.2.12', allowLAN=True, acceptDNS=True, acceptRoutes=True,
                peers=[
                    dict(name='Tokyo', os='linux', ip='100.64.2.12', online=True, exitNodeOption=True,
                         connection='direct', rxBytes=1251389054, txBytes=80195904),
                    dict(name='Seattle', os='linux', ip='100.64.2.60', online=False, exitNodeOption=True),
                    dict(name='Studio-Notebook', os='windows', ip='100.64.0.18', online=True,
                         connection='relay', relay='sin', rxBytes=36281210, txBytes=9520243),
                ]))
        if url.path=='/api/health':
            samples=[dict(at=1780000000+15*i,cpu=c,memory=29+i//3,disk=53) for i,c in enumerate(
                [5, 8, 29, 15, 17, 7, 60, 36, 51, 16, 26, 39, 17, 8, 12, 20, 8, 76, 28, 42, 32, 26, 13])]
            return route.fulfill(json=dict(samples=samples,rules=[],cases=[]))
        return route.continue_(headers={**req.headers,'Authorization':auth})
    context.route('**/*',intercept)
    p=context.new_page()
    p.on('pageerror',lambda e:errors.append(str(e)))
    p.goto(base+'/#integrations')
    for name in STYLES:
        p.evaluate("style=>localStorage.orbitWardrobe=JSON.stringify({style,light:'day'})",name)
        p.reload()
        if name!='original': p.wait_for_selector('html[data-wardrobe="'+name+'"]')
        for tab,selector in TABS.items():
            p.evaluate("tab=>location.hash=tab",tab)
            p.wait_for_selector(selector)
            for width in (1440, 990, 781, 390, 320):
                p.set_viewport_size(dict(width=width,height=920))
                if tab=="diagnosis":
                    assert p.evaluate("new Set([...document.querySelectorAll('.diag-history polyline')].map(e=>getComputedStyle(e).stroke)).size===3"),name
                if tab=='tailnet':
                    assert p.locator('#desk-tailnet').evaluate('el=>el.scrollWidth<=el.clientWidth+1'),(name,width)
                size=p.evaluate("()=>document.documentElement.scrollWidth")
                assert size<=width,(name,tab,width,size)
                if shots and width in (1440,390) and tab in ('integrations','diagnosis','tailnet'):
                    p.screenshot(path=shots/f'{name}-{tab}-{width}.png')
        p.set_viewport_size(dict(width=1440,height=920))
        p.evaluate("location.hash='integrations'")
        p.wait_for_selector('.app-line')
    p.evaluate("location.hash='home'")
    p.wait_for_selector('.service-list')
    assert not errors,errors
    context.close()

if __name__=='__main__':
    parser=ArgumentParser()
    parser.add_argument('--exe',type=Path,default=Path('Orbit.exe'))
    parser.add_argument('--shots',type=Path)
    args=parser.parse_args()
    with ExitStack() as stack:
        # Only the disposable server inherits an empty PATH. Never discover the host's CLI.
        with patch.dict(os.environ, PATH=""):
            server = stack.enter_context(isolated_server(args.exe))
        pw = stack.enter_context(sync_playwright())
        b=pw.chromium.launch(channel='chrome',headless=True)
        try:exercise(b,*server,args.shots)
        finally:b.close()
    print(f'PASS: {len(STYLES)} styles x {len(TABS)} sections x 5 widths, sample host, no writes')
