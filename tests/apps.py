"""Isolated real UI/API round trips with a local, deterministic ntfy endpoint."""
import argparse, json, os
from http.server import BaseHTTPRequestHandler,ThreadingHTTPServer
from pathlib import Path
from threading import Thread
from urllib.parse import urlsplit
from playwright.sync_api import sync_playwright,expect
from workflow import isolated_server

out=Path(os.environ.get('BB_THREAD_STORAGE','.'))
sent=[]
class FakeNotify(BaseHTTPRequestHandler):
    def log_message(self,*_):pass
    def do_GET(self):
        ok=self.path=='/v1/health' and self.headers.get('Authorization')=='Bearer fixture-key'
        self.send_response(200 if ok else 401)
        self.end_headers()
        self.wfile.write(b'{"healthy":true}')
    def do_POST(self):
        if self.headers.get('Authorization')!='Bearer fixture-key':
            self.send_error(403)
            return
        sent.append(json.loads(self.rfile.read(int(self.headers['Content-Length']))))
        self.send_response(200)
        self.end_headers()
        self.wfile.write(b'{"id":"ok"}')

def exercise(browser,base,auth,config,notify):
    ctx=browser.new_context(reduced_motion="reduce")
    ctx.set_default_timeout(8000)
    errors=[]
    def route(r):
        req=r.request
        if urlsplit(req.url).netloc!=urlsplit(base).netloc:
            # Block browser/OS-injected resource requests without forwarding credentials.
            if not (req.method=='GET' and req.resource_type=='script' and urlsplit(req.url).path.endswith('/main.js')):
                errors.append("unexpected external request")
            return r.abort()
        if req.method!='GET' and '/api/apps/' not in req.url:
            errors.append([req.method,urlsplit(req.url).scheme,req.resource_type,urlsplit(req.url).path[:75]])
            return r.abort()
        return r.continue_(headers={**req.headers,"Authorization":auth})
    ctx.route('**/*',route)
    p=ctx.new_page()
    p.on('pageerror',lambda e:errors.append(str(e)))
    p.goto(base)
    p.wait_for_selector('.hostname')
    assert not any('/integrations.js' in u for u in p.evaluate('performance.getEntriesByType("resource").map(r=>r.name)'))
    p.click('nav [href="#integrations"]')
    expect(p.locator('.app-line')).to_have_count(27)
    p.screenshot(path=out/'orbit-apps.png')
    for width in (1440,1000,825,781,610,414,360,320):
        p.set_viewport_size(dict(width=width,height=870))
        assert p.evaluate("document.documentElement.scrollWidth<=innerWidth"),width
    p.screenshot(path=out/'orbit-apps-narrow.png')
    p.fill('#app-search','ntfy')
    p.locator('[data-type=ntfy] [data-app=add]').last.click()
    p.fill('dialog [name=base]',notify)
    p.fill('dialog [name=secret]','fixture-key')
    p.fill('dialog [name=param]','my-test')
    p.click('dialog [type=submit]')
    expect(p.locator('.app-status')).to_have_attribute('data-state','ok')
    assert 'fixture-key' not in p.evaluate('async()=>JSON.stringify(await api("apps"))')
    p.reload()
    p.locator('.linked [data-app=info]').first.click()
    p.click('dialog [data-app=run]')
    p.fill('dialog [name=text]','本机模拟测试')
    p.click('dialog [type=submit]')
    expect(p.locator('dialog')).to_be_hidden()
    assert sent==[dict(topic='my-test',message='本机模拟测试',title='Orbit')],sent
    p.click('nav [href="#history"]')
    expect(p.locator('.event')).to_contain_text('发送消息')
    p.select_option('#journal-source','automation')
    expect(p.locator('.event')).to_have_count(0)
    p.select_option('#journal-source','integrations')
    expect(p.locator('.event')).to_have_count(1)
    assert '本机模拟测试' not in p.locator('#content').inner_text()
    p.keyboard.press('Control+k')
    p.fill('#quick-query','ntfy 详情')
    expect(p.locator('#quick-results [role=option]')).to_have_count(1)
    p.keyboard.press('Enter')
    p.click('dialog [data-app=remove]')
    p.click('dialog [type=submit]')
    expect(p.locator('.linked')).to_have_count(0)
    p.click('nav [href="#home"]')
    expect(p.locator('#desk')).to_be_hidden()
    p.keyboard.press('Control+k')
    p.fill('#quick-query','接入 Forgejo')
    expect(p.locator('#quick-results [role=option]')).to_have_count(1)
    p.keyboard.press('Enter')
    expect(p.locator('dialog [name=kind]')).to_have_value('forgejo')
    assert not errors,errors
    ctx.close()
if __name__=='__main__':
    args=argparse.ArgumentParser()
    args.add_argument('--exe',type=Path,default=Path('Orbit.exe'))
    with ThreadingHTTPServer(('127.0.0.1',0),FakeNotify) as srv,isolated_server(args.parse_args().exe) as server,sync_playwright() as pw:
        Thread(target=srv.serve_forever,daemon=True).start()
        browser=pw.chromium.launch(channel='chrome',headless=True)
        try:exercise(browser,*server,'http://127.0.0.1:'+str(srv.server_port))
        finally:
            browser.close()
            srv.shutdown()
    print("PASS: 27 integrations, lazy loading, responsive, ntfy fixture, save / reload / execute / remove and secret handling")
