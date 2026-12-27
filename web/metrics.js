// Browser-session history only. Record actual refresh times, including pauses.
const trends = (() => {
  const metrics = {
    cpu: ['CPU', '#b09bff'],
    memory: ['内存', '#73c6ff'],
    disk: ['磁盘', '#5ce7d5'],
  }
  const samples = []
  const percent = (n) => n.toFixed(1) + '%'
  const stamp = (sample) => new Date(sample.time).toLocaleTimeString('zh-CN', { hour12: false })

  function record(m, time) {
    if (!Object.keys(metrics).every((key) => Number.isFinite(m[key]))) return
    samples.push({ time, cpu: m.cpu, memory: m.memory, disk: m.disk })
    if (samples.length > 60) samples.shift()
    const panel = document.querySelector('dialog[open] #trend-panel')
    if (panel) plot(panel, panel.dataset.key)
  }

  function show(key) {
    if (!Object.hasOwn(metrics, key)) return
    const tabs = Object.entries(metrics)
      .map(
        ([k, [name, color]]) =>
          `<button type="button" data-trend="${k}" style="--color:${color}">${icon(k, 16)}${name}</button>`,
      )
      .join('')
    popup(
      '资源趋势',
      `<section id="trend-panel">
      <div class="trend-tabs">${tabs}</div>
      <div class="trend-body"></div>
      <div class="trend-foot"><small>仅保留本页最近 60 次采样</small>
        <button type="button" class="trend-refresh">${icon('refresh', 14)} 刷新</button>
      </div>
      <div class="trend-error" role="alert"></div>
    </section>`,
    )
    const panel = document.querySelector('#trend-panel')
    for (const b of panel.querySelectorAll('[data-trend]'))
      b.onclick = () => plot(panel, b.dataset.trend)
    const button = panel.querySelector('.trend-refresh')
    button.onclick = async () => {
      button.disabled = true
      button.classList.add('spin')
      try {
        await refresh()
        panel.querySelector('.trend-error').textContent = document.querySelector('#error').textContent
      } finally {
        button.disabled = false
        button.classList.remove('spin')
      }
    }
    plot(panel, key)
  }

  function plot(panel, key) {
    const [name, color] = metrics[key]
    const body = panel.querySelector('.trend-body')
    const switched = panel.dataset.key !== key
    const focused = body.contains(document.activeElement)
    panel.dataset.key = key
    panel.style.setProperty('--line-color', color)
    for (const b of panel.querySelectorAll('[data-trend]'))
      b.setAttribute('aria-pressed', b.dataset.trend === key)
    if (!samples.length) {
      body.textContent = '等待首次采样'
      return
    }
    const values = samples.map((sample) => sample[key])
    const end = samples.length - 1
    const elapsed = samples[end].time - samples[0].time
    const xs = samples.map((sample, i) =>
      end === 0 ? 50 : 100 * (elapsed ? (sample.time - samples[0].time) / elapsed : i / end),
    )
    const path = xs.map((x, i) => (i ? 'L' : 'M') + x + ' ' + (100 - values[i])).join(' ')
    const average = values.reduce((a, b) => a + b, 0) / values.length
    body.innerHTML = `
      <div class="trend-head"><strong></strong><time></time></div>
      <div class="trend-grid">
        <div class="trend-axis"><span>100%</span><span>50%</span><span>0%</span></div>
        <div class="trend-plot" role="slider" aria-label="${name} 使用率采样" tabindex="0"
          aria-valuemin="1" aria-valuemax="${samples.length}">
          <svg viewBox="0 0 100 100" preserveAspectRatio="none" aria-hidden="true">
            <defs><linearGradient id="trend-fill" x2="0" y2="1">
              <stop stop-color="${color}" stop-opacity=".44"/>
              <stop offset="1" stop-color="${color}" stop-opacity=".02"/>
            </linearGradient></defs>
            ${
              end
                ? `<path d="${path} L100 100 L0 100Z" fill="url(#trend-fill)"/>
              <path d="${path}" fill="none" stroke="${color}" stroke-width="2.3"
                stroke-linejoin="round" vector-effect="non-scaling-stroke"/>`
                : ''
            }
          </svg>
          <i></i>
        </div>
        <div class="trend-time">${end ? `<span>${stamp(samples[0])}</span><span>${stamp(samples[end])}</span>` : '下次采样后显示曲线'}</div>
      </div>
      <div class="trend-stats">
        <span>平均<b>${percent(average)}</b></span>
        <span>峰值<b>${percent(Math.max(...values))}</b></span>
        <span>采样<b>${values.length} 次</b></span>
      </div>`
    const plot = body.querySelector('.trend-plot')
    const graph = plot.querySelector('svg')
    let index
    function select(i) {
      if (index === i) return
      index = i
      const text = percent(values[i])
      const time = stamp(samples[i])
      body.querySelector('strong').textContent = text
      body.querySelector('time').textContent = (i === end ? '最新 · ' : '采样 · ') + time
      plot.setAttribute('aria-valuenow', i + 1)
      plot.setAttribute('aria-valuetext', time + ' ' + text)
      plot.style.setProperty('--x-position', xs[i] + '%')
      plot.style.setProperty('--y-position', 100 - values[i] + '%')
    }
    select(end)
    if (focused) plot.focus({ preventScroll: true })
    if (switched && end && document.documentElement.dataset.motion === 'full')
      graph.animate([{ clipPath: 'inset(0 100% 0 0)' }, { clipPath: 'inset(0)' }], {
        duration: 540,
        easing: 'ease-out',
      })
    plot.onpointermove = plot.onpointerdown = (e) => {
      const box = plot.getBoundingClientRect()
      const target = ((e.clientX - box.left) / box.width) * 100
      select(
        xs.reduce((best, x, i) => (Math.abs(x - target) < Math.abs(xs[best] - target) ? i : best), end),
      )
    }
    plot.onpointerleave = (e) => {
      if (e.pointerType === 'mouse') select(end)
    }
    plot.onkeydown = (e) => {
      const step = { ArrowLeft: index - 1, ArrowRight: index + 1, Home: 0, End: end }[e.key]
      if (Number.isFinite(step)) {
        e.preventDefault()
        select(Math.min(end, Math.max(0, step)))
      }
    }
  }
  return { record, show }
})()
