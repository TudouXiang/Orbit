"""Offline Chrome regression and timing for Orbit's service directory.

Run with --report sample.json to record a result, --compare previous.json to
also write benchmark.json. The browser only sees static assets and fixtures.
"""
import argparse
import json
from pathlib import Path
from statistics import median
from urllib.parse import urlsplit

from playwright.sync_api import sync_playwright


WEB = Path(__file__).resolve().parents[1] / 'web'
BASE = 'http://orbit.test/'
DATA = {
    'host': 'fixture',
    'platform': 'windows',
    'metrics': dict(uptime=300, disk=31, cpu=8, memory=42, os='Test'),
    'tail': dict(online=True, routes=[], dns='orbit.test', ip='100.64.0.1', error=''),
    'states': {'first': 'running'},
    'config': {
        'mounts': [], 'events': [],
        'services': [dict(port=p, name=f'媒体 Service {p}', unit='first' if p == 12000 else '',
                          protocol='http', icon='server', remote=p, path='/console')
                     for p in range(12000, 12500)],
    },
    'ports': [dict(port=p, process=f'tool-{p}.exe') for p in range(12000, 12500)],
}

EXERCISE = """() => {
  const list = document.querySelector('.service-list')
  const original = Array.from(list.children)
  const observer = new MutationObserver(() => {})
  const focused = original[1].querySelector('.more')
  focused.focus({preventScroll:true})
  observer.observe(list, {childList:true})
  function flip() {
    state.states.first = state.states.first === 'running' ? 'stopped' : 'running'
    render()
    void list.offsetHeight
  }
  flip()
  const touched = observer.takeRecords().reduce((n, e) =>
    n + e.removedNodes.length + e.addedNodes.length, 0)
  observer.disconnect()
  const stable = original.slice(1).every((el, i) => list.children[i + 1] === el)
  const updated = !!list.firstElementChild.querySelector('.state.stopped')
  const keptFocus = focused === document.activeElement
  focused.blur()
  const search = value => {
    query.value = value
    query.dispatchEvent(new Event('input'))
    void list.offsetHeight
  }
  function measure(fn) {
    const times = []
    for (let i=0; i<28; ++i) {
      const start = performance.now()
      fn()
      if (i >= 5) times.push(performance.now() - start)
    }
    return times
  }
  const status = measure(flip)
  const typing = measure(() => {
    for (const value of ['tool', 'tool-1', 'tool-12', 'tool-120', 'tool-12', '']) search(value)
  })
  const byProcess = 'tool-12499'
  search('SERVICE /console ' + byProcess)
  const found = () => Number(document.querySelector('h1 span').textContent)
  const process = found() === 1 && !!document.querySelector('[data-port="12499"]')
  state.ports = [{port:12499,process:'changed.exe'}]
  indexState()
  search(byProcess)
  const previous = found()
  search('changed.EXE 127.0.0.1:12499')
  const fresh = previous === 0 && found() === 1
  search('')
  const item = service(12003)
  const first = () => document.querySelector('.service-list .card')
  work.pin(item)
  const pinned = first().dataset.port === '12003' && !!first().querySelector('.pinned')
  work.pin(item)
  const unpinned = first().dataset.port === '12000' && !document.querySelector('.card .pinned')
  state.remoteOwner = true
  state.tail.routes = [{remote:8443, local:12000, simple:true, url:'https://orbit.test:8443'}]
  indexState()
  render()
  const remote = first().querySelector('a.visit')?.href === 'https://orbit.test:8443/console'
  return {touched, stable, updated, keptFocus, process, fresh, pinned, unpinned, remote, status, typing}
}"""


def exercise():
    with sync_playwright() as pw:
        browser = pw.chromium.launch(channel='chrome', headless=True)
        page = browser.new_page(viewport={'width': 1280, 'height': 800},
                                reduced_motion='reduce', service_workers='block')
        errors = []
        page.on('pageerror', lambda e: errors.append(str(e)))

        def respond(route):
            request = route.request
            path = urlsplit(request.url).path
            if not request.url.startswith(BASE) or request.method != 'GET':
                errors.append('Unexpected request')
                return route.abort()
            if path == '/api/state':
                return route.fulfill(json=DATA)
            return route.fulfill(path=WEB / (path.lstrip('/') or 'index.html'))

        page.route('**/*', respond)
        page.add_init_script('localStorage.orbitInterval = "0"')
        page.goto(BASE)
        page.wait_for_selector('.service-list .card')
        result = page.evaluate(EXERCISE)
        browser.close()
        assert not errors, errors
        return result


def main():
    parser = argparse.ArgumentParser()
    parser.add_argument('--report', type=Path)
    parser.add_argument('--compare', type=Path)
    args = parser.parse_args()
    data = exercise()
    if args.report:
        args.report.write_text(json.dumps(data, indent=2), encoding='utf8')
    if args.compare:
        prior = json.loads(args.compare.read_text(encoding='utf8'))
        entries = [
            dict(name=name, before=round(median(prior[key]), 3),
                 after=round(median(data[key]), 3), unit='ms')
            for key, name in [('status', '首页首行状态切换'), ('typing', '500 项服务搜索与清空')]
        ]
        args.compare.with_name('benchmark.json').write_text(
            json.dumps(entries, ensure_ascii=False, indent=2), encoding='utf8')
    assert data['stable'] and data['updated'] and data['process'] and data['fresh']
    assert data['pinned'] and data['unpinned'] and data['remote']
    assert data['touched'] == 2, data['touched']
    assert data['keptFocus']
    print('PASS: only the changed row replaced, focus retained, search index refreshed')


if __name__ == '__main__':
    main()
