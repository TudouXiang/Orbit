"""Temporary browser test, no real service actions, networking or clipboard changes."""
import argparse
import json
from pathlib import Path
from urllib.parse import urlsplit
from playwright.sync_api import expect, sync_playwright
from workflow import isolated_server


def exercise(browser,base,auth,config):
    context=browser.new_context(reduced_motion="reduce",service_workers="block")
    context.set_default_timeout(5000)
    context.add_init_script("""let clip=''
        Object.defineProperty(navigator,'clipboard',{value:{readText:async()=>clip,writeText:async t=>{clip=t}}})""")
    page=context.new_page()
    errors=[]
    page.on("pageerror",lambda e:errors.append(str(e)))
    def handle(route):
        req=route.request
        url=urlsplit(req.url)
        if url.netloc!=urlsplit(base).netloc:
            return route.abort()
        if req.method!="GET" and not (url.path=="/api/action" and req.post_data_json["action"] in ("save","import")):
            errors.append("Unexpected action")
            return route.abort()
        return route.continue_(headers={**req.headers,"Authorization":auth})
    context.route("**/*",handle)
    page.goto(base)
    page.wait_for_selector(".hostname")
    port=31425 if urlsplit(base).port!=31425 else 31426
    page.click("#add")
    page.locator('dialog [name=name]').evaluate("""(input,port)=>{
      const data=new DataTransfer()
      data.setData('text/plain','http://localhost:'+port+'/dash?q=test#top')
      input.dispatchEvent(new ClipboardEvent('paste',{clipboardData:data,bubbles:true,cancelable:true}))
    }""",port)
    expect(page.locator('dialog [name=port]')).to_have_value(str(port))
    expect(page.locator('dialog [name=path]')).to_have_value('/dash?q=test#top')
    page.fill('dialog [name=name]','Test item')
    page.click("dialog [type=submit]")
    row=page.locator(f'.card[data-port="{port}"]')
    expect(row).to_be_visible()
    page.wait_for_selector("body:not(.waiting)")
    page.goto(base+"/#launch")
    page.wait_for_selector("#quick-query")
    expect(page).to_have_title("Orbit 启动器 · "+str(urlsplit(base).port))
    page.fill("#quick-query",str(port))
    page.keyboard.press("Shift+Enter")
    expect(page.locator("dialog .serviceHero")).to_contain_text("Test item")
    page.keyboard.press("Escape")
    page.goto(base+"/#home")
    row.click(button="right")
    page.locator("#menu button").first.click()
    expected=f"http://127.0.0.1:{port}/dash?q=test#top"
    page.wait_for_function("async url=>(await navigator.clipboard.readText())===url",arg=expected)
    row.locator(".more").click()
    page.click("#menu [data-do=pin]")
    expect(row.locator(".pinned")).to_have_count(1)
    page.reload()
    expect(row.locator(".pinned")).to_have_count(1)
    row.locator(".more").click()
    page.click("#menu [data-do=lease]")
    expect(page.locator("dialog [name=minutes]")).to_have_value("30")
    page.check("dialog [name=selfOnly]")
    expect(page.locator("#duration-tip")).to_contain_text("Orbit")
    page.keyboard.press("Escape")
    page.click(".tools [data-do=settings]")
    page.click(".more-prefs summary")
    with page.expect_download() as dl:
        page.click("#backup-out")
    data=json.loads(dl.value.path().read_text(encoding="utf-8"))
    assert data["services"][0]["path"]=="/dash?q=test#top"
    assert not any(k in data["services"][0] for k in ("managed","unit","program","args"))
    other=port+1
    data["services"].append(dict(name="Extra",icon="server",protocol="tcp",port=other,remote=other))
    page.locator("#backup-file").set_input_files(dict(name="test.json",mimeType="application/json",buffer=json.dumps(data).encode()))
    expect(page.locator("dialog[open]")).to_contain_text("Extra")
    page.click("dialog [type=submit]")
    expect(page.locator(".card")).to_have_count(2)
    assert len(json.loads(config.read_text(encoding="utf-8"))["services"])==2
    assert not errors,errors
    context.close()


if __name__=="__main__":
    parser=argparse.ArgumentParser()
    parser.add_argument("--exe",type=Path,default=Path(__file__).resolve().parents[1]/"Orbit.exe")
    args=parser.parse_args()
    with isolated_server(args.exe) as server,sync_playwright() as pw:
        chrome=pw.chromium.launch(channel="chrome",headless=True)
        try:
            exercise(chrome,*server)
        finally:
            chrome.close()
    print("PASS: paste local URL, path, launcher, inspect, copy menu, pin, lease, export and import")
