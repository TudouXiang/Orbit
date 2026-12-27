"""Measure read-only HTTP and browser work against a running Orbit instance."""
from argparse import ArgumentParser
from http.client import HTTPConnection
import json
from pathlib import Path
from statistics import median
from time import perf_counter_ns

def sample(fn, count):
    fn()
    times = []
    for _ in range(count):
        start = perf_counter_ns()
        fn()
        times.append((perf_counter_ns()-start) / 1_000_000)
    return times

def main():
    parser = ArgumentParser()
    parser.add_argument('report', type=Path)
    parser.add_argument('--port', type=int, default=9780)
    parser.add_argument('--compare', type=Path)
    args = parser.parse_args()
    conn = HTTPConnection('127.0.0.1', args.port, timeout=25)

    def get(path):
        conn.request('GET', path, headers={'X-Orbit': '1', 'Accept-Encoding': 'gzip'})
        r = conn.getresponse()
        size = len(r.read())
        assert r.status == 200 and size, r.status
        return size

    samples = {}
    for name, path, n in [('重复读取状态', '/api/state', 31), ('强制刷新状态', '/api/state?fresh=1', 11)]:
        samples[name] = sample(lambda: get(path), n)
    conn.close()

    from playwright.sync_api import sync_playwright
    with sync_playwright() as pw:
        browser = pw.chromium.launch(channel='chrome', headless=True)
        page = browser.new_page(viewport={"width": 1440, "height": 960})
        page.goto('http://127.0.0.1:%d/#units' % args.port)
        page.wait_for_selector('.unit')
        page.wait_for_timeout(500)
        count = int(page.locator('h1 span').inner_text())
        stats = page.evaluate("""() => performance.getEntriesByType('resource').filter(
           e=>e.name.startsWith(location.origin+'/') && /\\.(js|css)(\\?|$)/.test(e.name)
        ).reduce((s,e)=>s+e.encodedBodySize,0)""")
        samples['系统服务搜索与清空'] = page.evaluate("""() => {
            const q=document.querySelector('#query'), result=[];
            for(let i=0;i<16;i++) {
                let start=performance.now()
                for(const str of ['windows','']) {
                    q.value=str
                    q.dispatchEvent(new Event('input',{bubbles:true}))
                    void document.body.offsetHeight
                }
                if(i>0) result.push(performance.now()-start)
            }
            return result
        }""")
        browser.close()
    metrics = {k: round(median(v),4) for k,v in samples.items()}
    metrics['脚本和样式传输'] = round(stats/1024,2)
    data = {'median':metrics, 'units': count, 'samples_ms':samples}
    args.report.write_text(json.dumps(data, ensure_ascii=False,indent=2),encoding='utf8')
    if args.compare:
        before = json.loads(args.compare.read_text(encoding='utf8'))
        report = [dict(name=k,before=before['median'][k],after=v,unit='KiB' if k=='脚本和样式传输' else 'ms')
                  for k,v in metrics.items()]
        args.report.with_name('benchmark.json').write_text(json.dumps(report,ensure_ascii=False,indent=2),encoding='utf8')

if __name__ == '__main__':
    main()
