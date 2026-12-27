"""Read-only diagnostics and temporary policies. Never stops or restarts a real process."""
import argparse,json,os
from pathlib import Path
from http.server import ThreadingHTTPServer
from threading import Thread
from playwright.sync_api import sync_playwright,expect
from workflow import isolated_server,Sample
from urllib.parse import urlsplit

def check(browser,base,auth,config,port):
    context=browser.new_context(reduced_motion="reduce")
    errors=[]
    def route(r):
        q=r.request
        url=urlsplit(q.url)
        if url.netloc!=urlsplit(base).netloc:
            return r.abort()
        if q.method!='GET':
            body=q.post_data_json
            if not ((url.path=='/api/action' and body['action']=='save' and body['service']['port']==port and not body['service'].get('unit')) or (url.path=='/api/health' and body['op'] in ('save','pause','resume','remove') and not body['rule'].get('heal'))):
                errors.append('blocked write')
                return r.abort()
        return r.continue_(headers={**q.headers,'Authorization':auth})
    context.route('**/*',route)
    p=context.new_page()
    p.set_default_timeout(8000)
    p.on('pageerror',lambda e:errors.append(str(e)))
    p.goto(base)
    p.wait_for_selector('.hostname')
    p.click('#add')
    p.fill('dialog [name=name]','Temporary endpoint')
    p.fill('dialog [name=port]',str(port))
    p.click('dialog [type=submit]')
    p.wait_for_selector('body:not(.waiting)')
    p.click('.card .more')
    p.click('#menu [data-do=diagnose]')
    expect(p.locator('#diag-result')).to_contain_text("可连接")
    p.click('dialog [data-health=rule]')
    expect(p.locator('[name=heal]')).to_be_disabled()
    p.click('dialog [type=submit]')
    expect(p.locator('.diag-row')).to_contain_text('Temporary endpoint')
    p.click('[data-health=pause]')
    expect(p.locator('.diag-row')).to_contain_text("已暂停")
    p.reload()
    p.click('[data-health=resume]')
    expect(p.locator('.diag-row')).to_contain_text("等待采样")
    for width in [1440,781,480,320]:
        p.set_viewport_size(dict(width=width,height=870))
        assert p.evaluate("document.documentElement.scrollWidth<=innerWidth"),width
    p.click('.diag-buttons [data-health=edit]')
    p.click('dialog [data-health=remove]')
    p.click('dialog [type=submit]')
    expect(p.locator('.diag-row')).to_have_count(0)
    p.click('[data-health=new]')
    p.select_option('dialog [name=port]','memory')
    expect(p.locator('dialog [name=heal]')).to_be_disabled()
    p.fill('dialog [name=limit]','99')
    p.click('dialog [type=submit]')
    expect(p.locator('.diag-row')).to_contain_text('99%')
    p.click('.diag-buttons [data-health=edit]')
    p.click('dialog [data-health=remove]')
    p.click('dialog [type=submit]')
    expect(p.locator('.diag-row')).to_have_count(0)
    p.click('nav [href="#home"]')
    p.keyboard.press('Control+k')
    p.fill('#quick-query',str(port)+' 打不开')
    p.keyboard.press('Enter')
    expect(p.locator('#diag-result')).to_contain_text("可连接")
    assert not errors,errors
    context.close()

if __name__=='__main__':
    parser=argparse.ArgumentParser()
    parser.add_argument('--exe',type=Path,default=Path('Orbit.exe'))
    with ThreadingHTTPServer(('127.0.0.1',0),Sample) as httpd,isolated_server(parser.parse_args().exe) as server,sync_playwright() as pw:
        Thread(target=httpd.serve_forever,daemon=True).start()
        browser=pw.chromium.launch(channel='chrome',headless=True)
        try:check(browser,*server,httpd.server_port)
        finally:
            browser.close()
            httpd.shutdown()
    print('PASS: inspect live TCP, policy add/pause/reload/resume/remove, mobile, resource threshold, Ctrl+K diagnosis, monitoring-only actions')
