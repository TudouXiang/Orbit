"""Offline visual contract checks for Orbit's tool adapters.

Run from orbit/ with python tests/tool_skin.py. No panel, tool binaries, network
access or existing profiles are needed. The companion plugin_views.py test
exercises real upstream HTTP responses and Orbit's proxy.
"""
from pathlib import Path
from playwright.sync_api import sync_playwright

WEB = Path(__file__).resolve().parents[1] / "web"
CSS = (WEB / "tool-skin.css").read_text(encoding="utf8")
JS = (WEB / "tool-skin.js").read_text(encoding="utf8")
ORIGIN = "https://plugin.invalid"
PALETTES = {
    "dark": ("10111b", "191b25", "f6f6fc", "999eb4", "a793ff"),
    "light": ("f5fafb", "ffffff", "163548", "546f80", "006a8f"),
}
# Use stable framework slots, never hashed class names. Deliberately add the
# fixture after the scripts have run to exercise asynchronous rendering.
SLOTS = {
    "ntfy": '<header class="MuiAppBar-root"><div class="MuiToolbar-root"></div></header>'
            '<main id="main"><div class="MuiContainer-root"><span id="label">Notifications</span></div></main>'
            '<button class="MuiButton-root MuiButton-containedPrimary">Apply</button>',
    "beszel": '<div style="color:var(--foreground)" id="label">Nodes</div>'
              '<button class="bg-primary">Apply</button>',
    "backrest": '<section class="chakra-dialog__content" id="label">Backups</section>',
    "olivetin": '<div style="color:var(--text-color)" id="label">Actions</div>',
    "filebrowser": '<div id="login"><form><b id="label">Files</b><input class="button" type="submit"></form></div>',
    "syncthing": '<div class="panel-default"><div class="panel-heading" id="label">Sync</div></div>',
    "gatus": '<div id="global" class="bg-background"><div class="bg-card" id="label">Status</div></div>',
    "web-example": '<header id="label">Demo</header><button class="btn-primary">Apply</button>',
}
BASE = """
body { background: white; color: black; margin: 0 }
.MuiContainer-root { color: rgba(0,0,0,.87) }
.MuiToolbar-root { background-image: linear-gradient(red,blue) }
#login { display:flex; justify-content:center; padding:64px 0 }
button, input, img { box-sizing:border-box; width:92px; height:32px }
"""


def rgb(hexcode):
    return 'rgb(%s)' % ', '.join(str(v) for v in bytes.fromhex(hexcode))


def run(browser, mode, values):
    bg, paper, fg, muted, accent = values
    palette = (f":root{{--orbit-bg:#{bg};--orbit-surface:#{paper};--orbit-fg:#{fg};"
               f"--orbit-muted:#{muted};--orbit-accent:#{accent};--orbit-line:#{fg}20;"
               "--orbit-font:sans-serif;--orbit-radius:13px}")
    page = browser.new_page(viewport={"width": 390, "height": 760}, service_workers="block")
    errors = []
    page.on("pageerror", lambda exc: errors.append(str(exc)))

    def reply(route):
        req = route.request
        if req.url == ORIGIN + "/.orbit/skin.css":
            return route.fulfill(body=palette + CSS, content_type="text/css")
        if req.url == ORIGIN + "/.orbit/skin.js":
            return route.fulfill(body=JS, content_type="text/javascript")
        if req.url == ORIGIN + "/" + tool:
            markup = (f'<!doctype html><html data-orbit-tool="{tool}" data-orbit-mode="{mode}" '
                      f'data-orbit-surface="glass"><head><style>{BASE}</style>'
                      '<link rel="stylesheet" href="/.orbit/skin.css">'
                      '<script defer src="/.orbit/skin.js"></script></head><body></body></html>')
            return route.fulfill(body=markup, content_type="text/html")
        errors.append(req.url)
        route.abort()

    page.route("**/*", reply)
    for tool, fixture in SLOTS.items():
        page.goto(ORIGIN + "/" + tool)
        page.evaluate("(html) => document.body.innerHTML=html", fixture)
        check = page.evaluate("""() => {
          const action = document.querySelector('button,input[type=submit]')
          const bar = document.querySelector('.MuiToolbar-root')
          return {
            bg:getComputedStyle(document.body).backgroundColor,
            fg:getComputedStyle(document.getElementById('label')).color,
            chrome:document.querySelector('meta[name=theme-color]')?.content,
            ink:action && getComputedStyle(action).color,
            width:action && action.offsetWidth,
            bar:bar && getComputedStyle(bar).backgroundImage,
            overflow:document.documentElement.scrollWidth > innerWidth,
          }
        }""")
        context = (tool, mode, check)
        assert check["bg"] == rgb(bg) and check["fg"] == rgb(fg), context
        assert check["chrome"] == "#" + bg and not check["overflow"], context
        if check["ink"]:
            assert check["ink"] == rgb("10111b" if mode == "dark" else "ffffff"), context
            assert check["width"] == 92, context
        if tool == "ntfy":
            assert check["bar"] == "none", context
    page.close()
    assert not errors, errors


if __name__ == "__main__":
    with sync_playwright() as playwright:
        with playwright.chromium.launch(channel="chrome", headless=True) as browser:
            for mode, colors in PALETTES.items():
                run(browser, mode, colors)
    print(f"PASS {len(SLOTS) * len(PALETTES)} offline skin fixtures")
