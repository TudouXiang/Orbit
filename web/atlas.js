// Services are placed on an ellipse with a fixed centre. Paths and hit areas
// use the same percentages so they stay connected at every viewport size.
const atlas = (() => {
  const mobile = matchMedia('(max-width:650px)')
  const medium = matchMedia('(max-width:970px)')
  let index = 0,
    lastQuery = ''
  const point = (n) => Number(n.toFixed(3))
  function paginate(delta) {
    index += delta
    render()
  }
  function resize() {
    if (document.querySelector('.atlas')) paginate(-index)
  }
  mobile.addEventListener('change', resize)
  medium.addEventListener('change', resize)
  function markup(items, filter) {
    if (filter !== lastQuery) index = 0
    lastQuery = filter
    const limit = mobile.matches ? 6 : medium.matches ? 8 : 10
    const pages = Math.ceil(items.length / limit)
    index = Math.max(0, Math.min(index, pages - 1))
    const batch = items.slice(index * limit, (index + 1) * limit)
    const nodes = [],
      paths = []
    const rx = mobile.matches ? 36 : 38,
      ry = mobile.matches ? 31 : 34
    batch.forEach((s, i) => {
      const a = (i / batch.length - 0.25) * Math.PI * 2
      const x = point(50 + rx * Math.cos(a)),
        y = point(49 + ry * Math.sin(a))
      const active = status(s) === 'running'
      const mapped = routes().some((r) => r.local === s.port)
      const cls = (active ? ' lit' : '') + (mapped ? ' mapped' : '')
      const cx = point(50 + rx * 0.53 * Math.cos(a + 0.36)),
        cy = point(49 + ry * 0.53 * Math.sin(a + 0.36))
      const d = 'M50 49 Q' + cx + ' ' + cy + ' ' + x + ' ' + y
      paths.push(`<g class="ray${cls}" data-ray="${s.port}" style="--lag:-${(i * 0.71).toFixed(2)}s">
       <path class="wire" d="${d}"/>${active ? `<path class="packet" pathLength="100" d="${d}"/>` : ''}
     </g>`)
      nodes.push(`<button type="button" class="satellite${cls}" style="left:${x}%;top:${y}%;--order:${i}" data-port="${s.port}" data-do="inspect" title="${escapeText(s.name)} · :${s.port} · ${active ? '运行中' : status(s) === 'unknown' ? '状态未知' : '已停止'}${mapped ? ' · 已共享' : ''}">
       <span class="satIcon">${tile(s.icon)}<i></i>${mapped ? '<span class="mapBadge">' + icon('tailscale', 12) + '</span>' : ''}</span>
       <b>${escapeText(s.name)}</b><small>:${s.port}</small>
     </button>`)
    })
    const paging =
      pages > 1
        ? `<div class="pages"><button data-do="prev" aria-label="上一组" ${index === 0 ? 'disabled' : ''}>${icon('arrow', 16)}</button>${index + 1} / ${pages}<button data-do="next" aria-label="下一组" ${index === pages - 1 ? 'disabled' : ''}>${icon('arrow', 16)}</button></div>`
        : ''
    return `<section class="atlas" aria-label="服务星图">
    <div class="starfield"></div>
    <svg class="paths" viewBox="0 0 100 100" preserveAspectRatio="none" aria-hidden="true">
     ${[0.52, 0.76, 1, 1.23].map((n, i) => `<ellipse cx="50" cy="49" rx="${rx * n}" ry="${ry * n}" stroke-dasharray="${i % 2 ? '2 5' : 'none'}"/>`).join('')}
     ${paths.join('')}
    </svg>
    <button class="core" data-do="host" title="主机详情">
     <span class="planet"><span class="planetRing"></span></span><b>${escapeText(state.host)}</b>
    </button>
    ${nodes.join('')}
    <div class="atlasKey"><span><i></i>运行中</span><span>${icon('tailscale', 14)} 已共享</span></div>
    ${paging}
   </section>`
  }
  function inspect(s) {
    if (!s) return
    const rows = routes().filter((r) => r.local === s.port)
    const l = listener(s.port)
    const blocks = rows
      .map((r) => {
        const url = address(r)
        return `<div class="pair endpoint" data-remote="${r.remote}"><small>${escapeText(url || '端口 ' + r.remote)}</small>
       ${url ? btn('remote', 'copy', '复制远程地址') : ''}${r.url ? link(url, '打开远程地址') : ''}</div>`
      })
      .join('')
    popup(
      '服务详情',
      `
    <section class="inspect" data-port="${s.port}">
     <div class="serviceHero">${tile(s.icon)}<div class="identity"><b>${escapeText(s.name)}</b><small>${escapeText(s.protocol.toUpperCase())} · 127.0.0.1:${s.port}</small></div>${showStatus(s)}</div>
     <div class="pair">监听进程<b>${escapeText(l?.process || (l ? '未知进程' : '未监听'))}</b></div>
     <div class="pair">启停方式<b>${escapeText(s.managed ? '由 Orbit 托管' : unitLabelFor(s))}</b></div>
     ${state.unitLocks?.[s.unit] ? '<p class="hint">需要在 Windows 主机上授权启停。</p>' : ''}
     <div class="pair">Tailscale<b>${state.tail.error ? '状态不可用' : rows.length ? rows.length + ' 条共享' : '未共享'}</b></div>
     ${blocks}${owned(mount(s.port)) ? work.route(mount(s.port)) : ''}
     <div class="inspectorActions">
      ${btn('edit', 'edit', '编辑服务', '编辑', 'soft')}
      ${btn('copy', 'copy', '复制地址', '复制', 'soft')}
      ${s.protocol === 'tcp' ? '' : link(local(s), '打开服务', '打开', 'primary')}
     </div>
     <div role="status" class="copyNote"></div>
    </section>`,
    )
  }
  function focusRay(el, on) {
    if (!el) return
    const ray = document.querySelector('[data-ray="' + el.dataset.port + '"]')
    ray?.classList.toggle('focused', on)
  }
  for (const type of ['pointerover', 'pointerout', 'focusin', 'focusout']) {
    document.addEventListener(type, (e) => {
      const node = e.target.closest('.satellite')
      if (node && !node.contains(e.relatedTarget))
        focusRay(node, type === 'pointerover' || type === 'focusin')
    })
  }
  return { markup, inspect, paginate }
})()
