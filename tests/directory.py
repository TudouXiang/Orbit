"""Read-only UI checks for filtering, sorting and very long service lists."""
from playwright.sync_api import sync_playwright, expect
from urllib.parse import urlsplit
from pathlib import Path
import argparse

WEB = Path(__file__).resolve().parents[1] / "web"
BASE = "http://127.0.0.1:9780/"

def check(browser, live):
    p=browser.new_page(viewport={"width":1440, "height":900}, reduced_motion="reduce")
    errors=[]
    p.on("pageerror", lambda exc: errors.append(str(exc)))
    p.set_default_timeout(7000)
    attempts=[]
    def intercept(route):
        req=route.request
        path=urlsplit(req.url).path
        if req.method!="GET":
            errors.append("Unexpected write")
            return route.abort()
        if path=="/api/state":
            attempts.append(req.url)
            data={
               "config":{"services":[dict(name=name, icon="server",port=port,protocol="http",unit=unit,remote=port)
                  for port,name,unit in [(9999,"Service 10","alpha"), (88,"Service 2","beta"),(8001,"长服务名称"*6,"")]],
                         "mounts":[], "events":[]},
               "host":"workstation-with-a-very-long-host-name","platform":"windows",
               "metrics":{"uptime":86401,"cpu":5,"disk":95,"memory":15,"os":"Windows 11"},
               "ports":[{"port":9999,"process":"server.exe","unit":"alpha"}],
               "warning":"","states":{"alpha":"running","beta":"stopped"},
               "collectedAt":"2026-05-01T09:05:06Z",
               "tail":{"online":True,"dns":"demo.test","ip":"100.64.0.1","error":"","routes":[
                 {"local":9999,"remote":443,"simple":False,"tcp":False,"url":"https://demo.test"}]}}
            return route.fulfill(json=data)
        if path=="/api/units":
            return route.fulfill(json=[dict(name="server-"+str(i),title="Process "+str(i),state="running" if i%2 else "stopped") for i in range(501)])
        if live: return route.continue_()
        route.fulfill(path=WEB/(path.lstrip("/") or "index.html"))

    p.route(BASE+"**",intercept)
    p.goto(BASE)
    rows=p.locator(".service-list article")
    expect(rows).to_have_count(3)
    def order():
        return rows.evaluate_all("rows=>rows.map(r=>+r.dataset.port)")
    time=p.locator('footer').inner_text()
    for ids in [[88,8001,9999], [9999,8001,88], [9999,88,8001]]:
        p.click('[data-sort=port]')
        assert order()==ids
    for name,ids in [('running',[9999]), ('inactive',[88,8001]), ('managed',[9999,88]),('shared',[9999]),('all',[9999,88,8001])]:
        p.select_option('#scope-select',name)
        assert order()==ids
    p.fill('#query','service 88')
    assert order()==[88]
    p.fill('#query','unmatched')
    p.click('[data-do=clear]')
    assert order()==[9999,88,8001]
    assert time==p.locator('footer').inner_text()
    assert rows.locator('[data-do=toggle]').count()==2
    expect(rows.first.locator('.external-route')).to_be_visible()
    p.click('.tools [data-do=refresh]')
    expect(p.locator('.spin')).to_have_count(0)
    assert attempts[-1].endswith('fresh=1')
    for width in (320,360,375,390,480,600,640,700,768,781,900,1024,1366,1920):
        p.set_viewport_size(dict(width=width,height=825))
        assert p.evaluate('document.documentElement.scrollWidth <= innerWidth'), width
        assert p.evaluate("""() => {
            const host=document.querySelector('.hostname').getBoundingClientRect()
            const meters=document.querySelector('.meters').getBoundingClientRect()
            const name=document.querySelector('.card .identity').getBoundingClientRect()
            const ts=document.querySelector('.sharing').getBoundingClientRect()
            const button=document.querySelector('#add').getBoundingClientRect()
            const title=document.querySelector('.heading').getBoundingClientRect()
            return host.bottom<meters.top && name.right<=ts.left && title.right+1<button.left
        }"""),width
    p.click('nav a[href="#discover"]')
    p.click('a[href="#units"]')
    expect(p.locator('h1 span')).to_have_text('501')
    p.fill('#query','server-500')
    expect(p.locator('.unit')).to_have_count(1)
    p.fill('#query','')
    for _ in range(15):
        count=p.locator('.unit').count()
        if count==501: break
        p.evaluate('window.scrollTo(0,document.body.scrollHeight)')
        p.wait_for_function("n=>document.querySelectorAll('.unit').length>n",arg=count)
    expect(p.locator('.unit')).to_have_count(501)
    p.fill('#query','server-500')
    expect(p.locator('.unit')).to_have_count(1)
    assert not errors,errors
    p.close()

if __name__=='__main__':
    parser=argparse.ArgumentParser()
    parser.add_argument('--live',action='store_true')
    args=parser.parse_args()
    with sync_playwright() as pw:
        browser=pw.chromium.launch(channel='chrome',headless=True)
        check(browser,args.live)
        browser.close()
    print('PASS: sort, status filters, full inventory search, 501 units, fetch, timestamps, responsive layout')
