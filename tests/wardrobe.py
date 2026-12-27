"""Test Orbit's appearance chooser with a completely intercepted Chrome session.

Run python tests/wardrobe.py --name before --shots, then --name after --shots.
The optional output directory also receives paired preview/lifecycle timings.
No live Orbit process, saved preferences or Tailscale configuration are used.
"""

import argparse
import hashlib
import json
import os
from pathlib import Path
from statistics import median

from playwright.sync_api import sync_playwright

WEB = Path(__file__).resolve().parents[1] / "web"
BASE = "http://orbit.test/"
STYLES = ("original", "ink", "coast", "pine", "metro", "space", "drift", "tide")
WIDTHS = (320, 360, 390, 480, 600, 700, 768, 781, 900, 930, 1024, 1180, 1240, 1366, 1440, 1920)
SERVICES = (
    ("Paseo", 6767, "paseo"),
    ("Jellyfin", 8096, "cube"),
    ("Grafana", 3000, "globe"),
    ("PostgreSQL", 5432, "database"),
    ("Syncthing", 8384, "server"),
    ("Wiki", 8181, "code"),
    ("Redis", 6379, "server"),
    ("仪表盘", 8888, "monitor"),
)


def snapshot():
    return {
        "host": "Studio-01",
        "platform": "windows",
        "metrics": {"uptime": 76201, "cpu": 13, "disk": 58, "memory": 32, "os": "Windows 11 Pro"},
        "config": {
            "services": [dict(name=name, icon=icon, port=port, protocol="tcp" if port == 5432 else "http",
                              unit=name if i in (1, 3, 4, 6) else "", remote=port)
                         for i, (name, port, icon) in enumerate(SERVICES)],
            "mounts": [dict(local=6767, remote=6767, dns="studio.example", tcp=False)], "events": [],
        },
        "ports": [dict(port=port, process=name, unit=name)
                  for i, (name, port, icon) in enumerate(SERVICES) if i != 3],
        "warning": "", "states": {name: "stopped" if i == 3 else "running"
                                    for i, (name, _, _) in enumerate(SERVICES)},
        "collectedAt": "2026-12-26T11:37:01Z",
        "tail": {"online": True, "dns": "studio.example", "ip": "100.89.16.27", "error": "",
                 "routes": [dict(local=6767, remote=6767, simple=True, tcp=False, url="https://studio.example:6767")]},
    }


def session(browser, motion):
    errors = []
    page = browser.new_page(viewport=dict(width=1440, height=900), reduced_motion=motion,
                            locale="zh-CN", service_workers="block")
    page.set_default_timeout(5500)
    page.on("pageerror", lambda exc: errors.append(str(exc)))
    page.on("console", lambda msg: errors.append(msg.text) if msg.type == "error" else None)
    # Simulate the same immutable resource URLs as Go's static handler.
    index = (WEB / "index.html").read_text(encoding="utf8")
    versions = {}
    for path in WEB.glob("wardrobe*"):
        versions[path.name] = hashlib.sha256(path.read_bytes()).hexdigest()[:32]
        index = index.replace('"/' + path.name + '"', '"/' + path.name + '?v=' + versions[path.name] + '"')
    page.add_init_script("""(()=>{
      function firstFrame() {
        if(!document.body || getComputedStyle(document.body).visibility==='hidden')
          return requestAnimationFrame(firstFrame)
        window.firstStyle=document.documentElement.dataset.wardrobe || "original"
      }
      requestAnimationFrame(firstFrame)
    })()""")

    def intercept(route):
        req = route.request
        if req.method != "GET" or not req.url.startswith(BASE):
            errors.append("External or mutating request blocked")
            return route.abort()
        name = req.url[len(BASE):].split("?")[0]
        if not name:
            return route.fulfill(content_type="text/html; charset=utf-8", body=index)
        if name in versions and not req.url.endswith("?v=" + versions[name]):
            errors.append("Unversioned stylesheet/script " + name)
        if name == "api/state":
            return route.fulfill(json=snapshot())
        if name == "api/apps":
            return route.fulfill(json={"catalog":[], "items":[]})
        if name == "api/units":
            return route.fulfill(json=[])
        path = WEB / (name or "index.html")
        if path.parent != WEB or not path.is_file():
            errors.append("Unexpected asset " + name)
            return route.abort()
        return route.fulfill(path=path)

    page.route("**/*", intercept)
    page.goto(BASE)
    try:
        page.wait_for_selector(".service-list .card")
    except Exception:
        print(errors)
        raise
    return page, errors


def benchmark(browser):
    page, errors = session(browser, "reduce")
    # Time synchronous JS plus forced style and layout. Only the first
    # opening also includes the optional gallery's initial asset load.
    raw = page.evaluate("""async () => {
      const sample = (fn) => {
        const t = performance.now()
        fn()
        document.querySelector('footer').getBoundingClientRect()
        return performance.now()-t
      }
      const switches=[], light=[], opening=[]
      for(let i=0;i<6;i++){
        const start=performance.now()
        await wardrobe.show()
        document.querySelector('footer').getBoundingClientRect()
        opening.push(performance.now()-start)
        const buttons=[...document.querySelectorAll('[data-outfit]')]
        const select=(key)=>document.querySelector('[data-lighting='+key+']').click()
        for(let j=0;j<2;j++) for(const b of buttons.slice(1)) switches.push(sample(()=>b.click()))
        for(const key of ['night','day','night','auto']) light.push(sample(()=>select(key)))
        const modal=document.querySelector('dialog')
        const closed=new Promise(r=>modal.addEventListener('close',r,{once:true}))
        modal.close()
        await closed
        await new Promise(requestAnimationFrame)
      }
      return {switches,light,opening}
    }""")
    assert not errors, errors
    page.close()
    return {"raw": raw, "median": {k: round(median(v), 3) for k, v in raw.items()}}


def preview_canvases(browser):
    """Count newly allocated drawing surfaces on a cold mobile preview."""
    page, errors = session(browser, "reduce")
    page.set_viewport_size(dict(width=390, height=844))
    result = page.evaluate("""async () => {
      const original = HTMLCanvasElement.prototype.getContext
      const samples = new Set()
      HTMLCanvasElement.prototype.getContext = function (...args) {
        if(!this.isConnected || this.closest('#wardrobe')) samples.add(this)
        return original.apply(this, args)
      }
      try {
        await wardrobe.show()
        return {
          screens: [...samples].filter(c => c.width === 1600 && c.height === 400).length,
          pixels: [...samples].reduce((sum,c) => sum + c.width*c.height, 0),
        }
      } finally {
        HTMLCanvasElement.prototype.getContext = original
      }
    }""")
    assert not errors, errors
    page.close()
    return result


def appearance(browser, out, shots):
    page, errors = session(browser, "reduce")
    style = lambda: page.evaluate("document.documentElement.dataset.wardrobe || 'original'")
    def opened():
        page.click(".tools [data-do=wardrobe]")
        page.wait_for_selector("#wardrobe")
    def requested():
        return page.evaluate("""()=>performance.getEntriesByType('resource')
            .map(r=>new URL(r.name,location.href).pathname).filter(s=>s.startsWith('/wardrobe')).sort()""")
    def idle():
        page.wait_for_function("!document.documentElement.classList.contains('wardrobe-open')")
    def shot(name):
        if shots:
            page.screenshot(path=out / (name + ".png"))
    def size(width, height=850):
        page.set_viewport_size(dict(width=width, height=height))

    failures = []
    assert style() == "original"
    initial = requested()
    assert initial == ["/wardrobe.js"], initial
    opened()
    gallery = requested()
    assert gallery == ["/wardrobe-art.js", "/wardrobe.css", "/wardrobe.js"], gallery
    (out / "requests.json").write_text(json.dumps({"initial":initial,"chooser":gallery},indent=2),encoding="utf8")
    assert page.locator("[data-outfit]").count() == len(STYLES)
    assert page.locator("[data-outfit] canvas").evaluate_all("""list=>list.every(c=>{
        const g = c.getContext('2d')
        const [r,g0,b] = g.getImageData(120,55,1,1).data
        return r+g0+b > 0
    })"""), "empty scene thumbnail"
    page.keyboard.press("ArrowRight")
    assert style() == "ink"
    shot("chooser")
    page.keyboard.press("Escape")
    idle()
    assert style() == "original"
    assert page.evaluate("localStorage.getItem('orbitWardrobe')") is None
    for name in STYLES:
        size(1440, 900)
        opened()
        page.click(f"[data-outfit={name}]")
        if name != "original":
            page.click("[data-lighting=night]")
            page.click("#wardrobe button[type=submit]")
            idle()
            shot(name + "-night")
            opened()
            page.click("[data-lighting=auto]")
        page.click("#wardrobe button[type=submit]")
        idle()
        page.reload()
        page.wait_for_selector(".card")
        page.wait_for_function("!!window.firstStyle")
        assert page.evaluate("window.firstStyle") == name
        assert style() == name
        assert page.locator(".avatar canvas").evaluate("""canvas=>{
          const pixels=canvas.getContext('2d').getImageData(0,0,canvas.width,canvas.height).data
          return pixels.some((value,index)=>index%4!==3 && value>50)
        }"""), "empty saved landscape avatar: "+name
        assert page.locator(".wardrobe-art").count() == int(name != "original")
        shot(name)
        for w in WIDTHS:
            size(w)
            if w == 390:
                shot(name + "-mobile")
            bad = page.evaluate("""()=>{
              const box=s=>document.querySelector(s).getBoundingClientRect()
              const failures=[]
              if(document.documentElement.scrollWidth>innerWidth) failures.push('scroll')
              for(const id of ['.hostname','.meta','.meters','.ip','.heading','#add','nav','.tools','.card .operations']) {
                const r=box(id)
                if(r.left < -1 || r.right>innerWidth+1) failures.push(id)
              }
              if(box('.heading').right>box('#add').left+1) failures.push('heading')
              if(box('.hostname').bottom>box('.meters').top) failures.push('meters')
              if(box('.card .identity').right>box('.card .sharing').left+1) failures.push('name')
              const tools=box('.tools'),nav=box('nav')
              if(tools.left<nav.right-1 && tools.bottom>nav.top+1 && nav.bottom>tools.top+1)
                failures.push('navigation')
              return failures
            }""")
            if bad:
                failures.append((name, w, bad))
    size(320, 610)
    opened()
    assert page.evaluate("document.querySelector('dialog').scrollWidth<=document.querySelector('dialog').clientWidth")
    def selected_visible():
        return page.evaluate("""()=>{
          const clip=document.querySelector('.wardrobe-strip').getBoundingClientRect()
          const btn=document.querySelector('[data-outfit][aria-checked=true]').getBoundingClientRect()
          return btn.left>=clip.left && btn.right<=clip.right
        }""")
    shot("chooser-mobile")
    assert selected_visible()
    page.keyboard.press("Home")
    assert selected_visible()
    page.keyboard.press("ArrowLeft")
    assert style() == STYLES[-1] and selected_visible()
    page.keyboard.press("Home")
    page.keyboard.press("Enter")
    idle()
    assert style() == "original"
    size(1440)
    page.click("[data-do=settings]")
    page.click("dialog [data-do=wardrobe]")
    page.click("[data-outfit=coast]")
    page.click("#wardrobe button[type=submit]")
    idle()
    page.keyboard.press("Control+k")
    page.fill("#quick-query", "界面风格")
    page.keyboard.press("Enter")
    page.wait_for_selector("#wardrobe")
    page.keyboard.press("ArrowRight")
    assert style() == "pine"
    page.keyboard.press("Escape")
    idle()
    assert style() == "coast"
    page.evaluate("setSky('night')")
    page.wait_for_selector('html[data-wardrobe-light=night]')
    # A manual day/night preview must win even under automatic moonlight.
    opened()
    page.click("[data-lighting=day]")
    page.wait_for_selector('html[data-wardrobe-surface=light]')
    page.click("[data-lighting=night]")
    page.wait_for_selector('html[data-wardrobe-surface=dark]')
    page.keyboard.press("Escape")
    idle()
    page.evaluate("setSky('blue')")
    page.wait_for_selector('html[data-wardrobe-light=day]')
    # The clock must redraw once even when continuous drawing is disabled.
    page.click("[data-do=cinema]")
    page.wait_for_selector(".hero.immersive")
    pixel = "Math.max(...document.querySelector('#dusk').getContext('2d').getImageData(480,30,1,1).data.slice(0,3))"
    page.wait_for_function(pixel + ">0")
    page.keyboard.press("Escape")
    page.wait_for_selector(".hero:not(.immersive)")
    page.wait_for_function(pixel + "===0")
    page.emulate_media(reduced_motion="no-preference")
    page.wait_for_selector("html[data-motion=full]")
    page.click("[data-do=cinema]")
    page.wait_for_selector(".hero.immersive")
    assert page.locator(".wardrobe-art").is_hidden()
    page.keyboard.press("Escape")
    page.wait_for_selector(".hero:not(.immersive)")
    page.emulate_media(reduced_motion="reduce")
    page.wait_for_selector("html[data-motion=off]")
    assert not errors, errors
    assert not failures, failures
    page.close()


if __name__ == "__main__":
    parser = argparse.ArgumentParser()
    parser.add_argument("--name", default="check")
    parser.add_argument("--dir", type=Path, default=Path(os.environ.get("BB_THREAD_STORAGE", ".")) / "wardrobe")
    parser.add_argument("--shots", action="store_true")
    args = parser.parse_args()
    args.dir.mkdir(parents=True, exist_ok=True)
    out = args.dir / args.name
    out.mkdir(exist_ok=True)
    with sync_playwright() as pw:
        browser = pw.chromium.launch(channel="chrome", headless=True)
        data = benchmark(browser)
        data["browser"] = browser.version
        data["canvases"] = preview_canvases(browser)
        assert data["canvases"]["screens"] == 0, "picker rendered unselected full-size panoramas"
        (out / "timings.json").write_text(json.dumps(data, indent=2), encoding="utf8")
        print(data["median"], flush=True)
        appearance(browser, out, args.shots)
        browser.close()
    print("PASS: lazy versioned assets, saved style on first visible frame, "
          "keyboard, preview, cancellation, persistence, 8 styles, day/night, "
          "16 widths, settings, Ctrl+K, reduced motion, immersive clock, no writes")
    if args.name == "after" and (args.dir / "before/timings.json").exists():
        before = json.loads((args.dir / "before/timings.json").read_text(encoding="utf8"))
        labels = {"switches": "切换风格", "light": "切换明暗", "opening": "打开预览"}
        report = [dict(name=title, before=before["median"][key], after=data["median"][key], unit="ms", better="lower")
                  for key, title in labels.items()]
        if "canvases" in before:
            report.append(dict(name="首次打开手机预览的画布总像素", before=before["canvases"]["pixels"],
                               after=data["canvases"]["pixels"], unit="px", better="lower"))
        (args.dir / "benchmark.json").write_text(json.dumps(report, ensure_ascii=False, indent=2), encoding="utf8")
