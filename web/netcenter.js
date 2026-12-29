const netcenter = (() => {
  const esc = escapeText
  const clock = (ms) =>
    new Date(ms).toLocaleTimeString('zh-CN', { hour: '2-digit', minute: '2-digit', hour12: false })
  const day = (ms) => new Date(ms).toLocaleDateString('sv-SE')
  const percentage = (rows) =>
    rows.length ? Math.round((100 * rows.filter((r) => !r.ok).length) / rows.length) + '%' : '—'
  function median(rows) {
    const a = rows
      .filter((r) => r.ok)
      .map((r) => r.ms)
      .sort((a, b) => a - b)
    return a.length ? Math.round((a[(a.length - 1) >> 1] + a[a.length >> 1]) / 2) : 0
  }
  const delay = (ms) => (ms ? ms + ' ms' : '—')
  const format = (bytes, rate = false) => {
    if (!Number.isFinite(bytes)) return '—'
    const i = Math.max(0, Math.min(4, Math.floor(Math.log2(bytes || 1) / 10)))
    const n = bytes / 1024 ** i
    return (
      n.toFixed(i && n < 100 ? 1 : 0) + ' ' + ['B', 'KiB', 'MiB', 'GiB', 'TiB'][i] + (rate ? '/s' : '')
    )
  }
  const button = (id, label, mark = '', cls = '') =>
    `<button type="button" class="${cls}" data-net="${id}">${mark ? icon(mark, 15) : ''}${label}</button>`
  const option = (value, label, selected) =>
    `<option value="${esc(value)}"${selected ? ' selected' : ''}>${esc(label)}</option>`
  const empty = (text) => `<p class="nc-empty">${esc(text)}</p>`
  let root, session, timer, model, pending, sequence, sampling
  let previous, series, activeName, portsKey, adapters, rates, chartSeconds, lastSummary
  let groups, chosen, target, picks, nodes, peers, pageSize
  const find = (selector) => root.querySelector(selector)
  const sampleSeconds = () => (state?.lowBandwidth ? 10 : 2)
  const activeGroup = () => groups?.find((g) => g.name === chosen)
  const targetTitle = (id) => model.targets.find((t) => t.id === id)?.name || ''

  function show(el) {
    hide()
    root = el
    session = new AbortController()
    sequence = 0
    pending = sampling = false
    adapters = []
    series = new Map()
    rates = new Map()
    previous = null
    activeName = portsKey = chosen = ''
    groups = model = null
    picks = new Set()
    nodes = peers = []
    target = 'openai'
    pageSize = 30
    root.innerHTML = `
      <div class="nc-warning" role="alert" hidden></div>
      <section class="nc-live">
        <div class="nc-live-top"><h2>实时流量</h2><span id="nc-live-state">读取本机网卡…</span>
          <button type="button" data-net="interfaces" aria-expanded="false">全部网卡 ${icon('chevron', 14)}</button>
        </div>
        <div class="nc-live-body">
          <div class="nc-chart">
            <div class="nc-values"><span id="nc-name"></span><span class="nc-rx">↓ <b id="nc-rx">—</b></span><span class="nc-tx">↑ <b id="nc-tx">—</b></span></div>
            <div class="nc-plot">
              <svg viewBox="0 0 600 138" preserveAspectRatio="none" aria-hidden="true">
                <defs>${['rx', 'tx'].map((k) => `<linearGradient id="nc-${k}-fill" x2="0" y2="1"><stop stop-color="var(--nc-${k})" stop-opacity=".24"/><stop offset="1" stop-color="var(--nc-${k})" stop-opacity="0"/></linearGradient>`).join('')}</defs>
                <path d="M0 4H600M0 48H600M0 92H600M0 136H600" stroke="var(--line)" stroke-dasharray="4 4" />
                <g id="nc-chart-lines"></g>
              </svg>
              <span id="nc-limit"></span><output id="nc-hover" hidden></output>
            </div>
            <div class="nc-times"><span>60 秒前</span><span>30 秒前</span><span>现在</span></div>
          </div>
          <div class="nc-interfaces">
            <div class="nc-labels nc-adapter"><span>接口</span><span>接收 / 秒</span><span>发送 / 秒</span></div>
            <div id="nc-adapters"></div>
            <div id="nc-total"></div>
          </div>
        </div>
      </section>
      <section class="nc-section" id="nc-sites"></section>
      <section class="nc-section" id="nc-routing"></section>
      <section class="nc-section" id="nc-tail"></section>`
    root.onclick = onAction
    root.onchange = onChange
    find('.nc-plot').onpointermove = hoverPoint
    find('.nc-plot').onpointerleave = () => (find('#nc-hover').hidden = true)
    document.addEventListener('visibilitychange', visibility, { signal: session.signal })
    window.addEventListener('pageshow', visibility, { signal: session.signal })
    refresh()
  }

  function hide() {
    clearTimeout(timer)
    session?.abort()
    if (root) {
      root.onclick = root.onchange = null
      root.replaceChildren()
    }
    session = root = model = groups = peers = nodes = series = previous = null
  }

  async function refresh() {
    if (!root) return
    sample()
    const gen = session
    const id = ++sequence
    try {
      const value = await api('network', null, gen.signal)
      if (gen !== session || id !== sequence) return
      if (model?.port !== value.port || !value.authorized) groups = null
      if (groups && model.rule && value.rule && model.rule.current !== value.rule.current) {
        const g = groups.find((g) => g.name === value.rule.group)
        if (g) g.current = value.rule.current
      }
      lastSummary = Date.now()
      model = value
      const note = find('.nc-warning')
      note.hidden = !value.warning
      note.textContent = value.warning || ''
      renderSites()
      renderRouting()
      if (!find('#nc-tail h2')) renderTail()
      if (value.readOnly) {
        for (const control of root.querySelectorAll('.nc-section button:not([data-net=report])'))
          control.disabled = true
      }
    } catch (e) {
      if (gen === session) {
        find('.nc-warning').hidden = false
        find('.nc-warning').textContent = '读取网络数据失败 · ' + e.message
      }
    }
  }

  function visibility() {
    clearTimeout(timer)
    if (document.hidden) return
    if (previous && Date.now() - previous.at > 65000) {
      series.clear()
      previous = null
    }
    refresh()
  }

  function displayCadence() {
    find('#nc-live-state').textContent = adapters.filter((p) => p.up).length + ' 个已连接 · 每 ' + sampleSeconds() + ' 秒更新'
  }
  async function sample() {
    clearTimeout(timer)
    if (sampling || document.hidden) return
    sampling = true
    const gen = session
    try {
      const snap = await api('network/traffic', null, gen.signal)
      if (gen !== session || snap.at === previous?.at) return
      const elapsed = (snap.at - (previous?.at || snap.at)) / 1000
      const current = snap.ports || []
      const old = new Map((previous?.ports || []).map((p) => [p.name, p]))
      rates.clear()
      for (const item of current) {
        const last = old.get(item.name)
        if (
          !item.up ||
          !last?.up ||
          elapsed <= 0 ||
          elapsed > sampleSeconds() + 7 ||
          item.rx < last.rx ||
          item.tx < last.tx
        ) {
          series.delete(item.name)
          continue
        }
        const point = {
          at: snap.at,
          rx: (item.rx - last.rx) / elapsed,
          tx: (item.tx - last.tx) / elapsed,
        }
        const points = series.get(item.name) || []
        points.push(point)
        while (points.length && (points[0].at < snap.at - 60000 || points.length > 65)) points.shift()
        series.set(item.name, points)
        rates.set(item.name, point)
      }
      const priority = (p) => (p.up ? (['Wi-Fi', '有线', 'Tailscale'].includes(p.kind) ? 0 : 1) : 2)
      adapters = current.sort((a, b) => priority(a) - priority(b))
      if (!adapters.some((p) => p.name === activeName)) {
        activeName =
          adapters.find((p) => p.up && (p.kind === 'Wi-Fi' || p.kind === '有线'))?.name ||
          adapters[0]?.name ||
          ''
      }
      for (const name of series.keys()) if (!rates.has(name)) series.delete(name)
      previous = snap
      displayCadence()
      drawAdapters()
      if (
        (model?.watch || model?.automatic) &&
        !pending &&
        !modal.open &&
        Date.now() - lastSummary >= (state?.lowBandwidth ? 180000 : 60000)
      ) {
        lastSummary = Date.now()
        refresh()
      }
    } catch (e) {
      if (gen === session) find('#nc-live-state').textContent = '采样中断，正在重试'
    } finally {
      if (gen === session) {
        sampling = false
        if (!document.hidden) timer = setTimeout(sample, sampleSeconds() * 1000)
      }
    }
  }

  function drawAdapters() {
    const all = find('[data-net=interfaces]')
    const expanded = all.getAttribute('aria-expanded') === 'true'
    const live = adapters.filter((a) => a.up)
    const main = live.filter((a) => ['Wi-Fi', '有线', 'Tailscale'].includes(a.kind))
    const list = expanded ? adapters : main.length ? main : live.length ? live : adapters
    all.hidden = list.length === adapters.length && !expanded
    const key = JSON.stringify(list.map((p) => [p.kind, p.name, p.up]))
    const table = find('#nc-adapters')
    if (key !== portsKey) {
      portsKey = key
      table.innerHTML =
        list
          .map(
            (p) => `
        <button type="button" class="nc-adapter" data-net="adapter" data-name="${esc(p.name)}">
          <span><i class="${p.up ? 'nc-up' : ''}"></i><span>${esc(p.name)}<small>${p.name === p.kind ? (p.up ? '已连接' : '未连接') : esc(p.kind) + (p.up ? '' : ' · 未连接')}</small></span></span>
          <span></span><span></span>
        </button>`,
          )
          .join('') || empty('未读取到可用的网络接口')
    }
    if (!list.some((a) => a.name === activeName)) activeName = list[0]?.name || ''
    for (const row of table.querySelectorAll('button')) {
      const name = row.dataset.name
      const point = rates.get(name)
      row.setAttribute('aria-pressed', String(activeName === name))
      row.children[1].textContent = format(point?.rx)
      row.children[2].textContent = format(point?.tx)
    }
    const port = adapters.find((a) => a.name === activeName)
    find('#nc-total').textContent = port
      ? '接口累计 · 接收 ' + format(port.rx) + '　发送 ' + format(port.tx)
      : ''
    find('#nc-name').textContent = activeName
    const points = series.get(activeName) || []
    const last = points.at(-1)
    chartSeconds = last ? Math.min(60, Math.max(6, Math.ceil((last.at - points[0].at) / 1000))) : 60
    find('.nc-times span').textContent = chartSeconds + ' 秒前'
    find('.nc-times span:nth-child(2)').textContent = chartSeconds / 2 + ' 秒前'
    find('#nc-rx').textContent = format(last?.rx, true)
    find('#nc-tx').textContent = format(last?.tx, true)
    const max = Math.max(1024, ...points.map((p) => Math.max(p.rx, p.tx)))
    find('#nc-limit').textContent = last ? format(max, true) : port?.up ? '等待下一次采样' : ''
    find('#nc-chart-lines').innerHTML = last
      ? ['rx', 'tx']
          .map((k) => {
            const xy = points.map((p) => [
              (600 - ((last.at - p.at) * 0.6) / chartSeconds).toFixed(1),
              (136 - (130 * p[k]) / max).toFixed(1),
            ])
            const d = 'M' + xy.map((p) => p.join(' ')).join('L')
            return `<path d="${d}V137H${xy[0][0]}Z" fill="url(#nc-${k}-fill)"/><path d="${d}" fill="none" stroke="var(--nc-${k})" stroke-width="2" vector-effect="non-scaling-stroke" stroke-linejoin="round"/><circle cx="600" cy="${xy.at(-1)[1]}" r="2.7" fill="var(--nc-${k})"/>`
          })
          .join('')
      : ''
  }

  function hoverPoint(e) {
    const points = series.get(activeName) || []
    const tip = find('#nc-hover')
    const rect = e.currentTarget.getBoundingClientRect()
    const fraction = (e.clientX - rect.left) / rect.width
    const at = previous?.at - chartSeconds * 1000 * (1 - fraction)
    let best
    for (const p of points) if (Math.abs(p.at - at) < Math.abs((best?.at ?? Infinity) - at)) best = p
    tip.hidden = !best || Math.abs(best.at - at) > Math.max(2500, sampleSeconds() * 600)
    if (tip.hidden) return
    tip.style.left = Math.max(0, Math.min(rect.width - 162, e.clientX - rect.left)) + 'px'
    tip.textContent = clock(best.at) + ' · ↓ ' + format(best.rx, true) + '\n↑ ' + format(best.tx, true)
  }

  function trend(rows) {
    const list = rows.slice(0, 28).reverse()
    const ymax = Math.max(1, ...list.map((r) => r.ms))
    return list.length
      ? `<svg class="nc-spark" viewBox="0 0 112 25" role="img" aria-label="最近 ${list.length} 次探测">
      ${list
        .map((r, i) => {
          const height = r.ok ? Math.max(3, Math.round((21 * r.ms) / ymax)) : 4
          return `<rect x="${i * 4}" y="${24 - height}" width="2.5" height="${height}" rx="1.2" fill="${r.ok ? 'var(--nc-rx)' : '#ff92a8'}"><title>${clock(r.at)} · ${r.ok ? delay(r.ms) : '失败'}</title></rect>`
        })
        .join('')}</svg>`
      : '—'
  }

  function renderSites() {
    const rows = model.sites || []
    const today = day(Date.now())
    const recent = rows.filter((r) => day(r.at) === today)
    const last = rows[0]
    const labels = { 401: '需认证', 403: '访问受限', 429: '限流' }
    find('#nc-sites').innerHTML = `
      <div class="nc-top"><h2>业务访问</h2>
        ${button('report', '每日简报', 'history')}
        ${button('watch', model.watch ? '定时检测已开' : '定时检测', 'clock', model.watch ? 'nc-enabled' : '')}
        ${button('check', '检测一次', 'refresh', 'soft')}
      </div>
      <p>${recent.length ? `今天共 ${recent.length} 次请求 · 失败率 ${percentage(recent)} · 延迟中位数 ${delay(median(recent))}。 ` : ''}${last ? '上次检测 ' + day(last.at).slice(5) + ' ' + clock(last.at) + '。' : '手动检测将访问下列四个公开接口。'}仅检查 HTTPS 响应，不验证账号或模型权限。</p>
      <div class="nc-sites-row nc-labels"><span>业务 / 地址</span><span>最近一次</span><span>响应耗时</span><span>今日失败率</span><span>近期趋势</span></div>
      ${model.targets
        .map((t) => {
          const own = rows.filter((r) => r.target === t.id),
            r = own[0]
          const label = !r
            ? '未检测'
            : r.detail || (labels[r.code] || (r.ok ? '可访问' : '异常')) + ' · ' + r.code
          return `<div class="nc-sites-row"><span><b>${esc(t.name)}</b><small>${esc(new URL(t.url).hostname)}</small></span>
          <span class="${!r ? '' : r.ok ? 'nc-ok' : 'nc-fail'}">${esc(label)}</span><span>${delay(r?.ms)}</span>
          <span>${percentage(recent.filter((r) => r.target === t.id))}</span><span>${trend(own)}</span></div>`
        })
        .join('')}`
  }

  function dailyReport() {
    const days = new Map()
    for (const row of model.sites || []) {
      const key = day(row.at)
      if (!days.has(key)) days.set(key, [])
      days.get(key).push(row)
    }
    popup(
      '每日网络简报',
      `<section class="nc-report"><p>按本地日期汇总最近七天。失败率包括连接错误和非预期 HTTP 响应，不代表网络丢包。</p>${
        [...days]
          .map(
            (
              [date, rows],
              i,
            ) => `<details ${i === 0 ? 'open' : ''}><summary>${date} · ${rows.length} 次 · 失败率 ${percentage(rows)}</summary>
        ${model.targets
          .map((t) => {
            const own = rows.filter((r) => r.target === t.id)
            return `<div class="pair">${esc(t.name)}<b>${delay(median(own))} · 失败 ${own.filter((r) => !r.ok).length} / ${own.length}</b></div>`
          })
          .join('')}</details>`,
          )
          .join('') || empty('完成一次检测后，这里会显示每日记录。')
      }</section>`,
    )
  }

  function renderRouting() {
    if (model.mihomoDisabled) {
      groups = null
      find('#nc-routing').innerHTML =
        '<div class="nc-top"><h2>Mihomo 线路</h2><a href="#plugins">插件已停用 · 前往管理</a></div>'
      return
    }
    const group = activeGroup()
    const rule = model.rule
    const header = `<div class="nc-top"><h2>Mihomo 线路</h2><a href="#mihomo" class="lab-button soft">打开控制台 →</a>
      ${model.connected ? button('groups', groups ? '刷新节点' : '读取节点', 'refresh') : ''}
      ${button('connect', model.connected ? '控制器设置' : '连接控制器', model.connected ? 'settings' : 'link', 'soft')}
    </div>`
    const ruleLine = model.automatic
      ? `<div class="nc-rule"><span><b>自动切换已开启</b> ${rule ? esc(rule.group + ' · ' + targetTitle(rule.target) + ' · ' + rule.note) : '验证后可查看配置'}</span>${button('disable', '关闭自动切换')}</div>`
      : ''
    let body = empty(
      model.connected
        ? groups
          ? '此控制器没有可用的手动选择组，请检查是否有直接包含节点的 Selector。'
          : '读取策略组后可测速、比较历史和手动切换。'
        : '连接本机 Mihomo 后，可按业务比较节点延迟。仅测试你选择的节点，自动切换默认关闭。',
    )
    if (group) {
      body = `<div class="nc-options">
        <label>策略组<select id="nc-group">${groups.map((g) => option(g.name, g.name, g.name === chosen)).join('')}</select></label>
        <label>目标业务<select id="nc-target">${model.targets.map((t) => option(t.id, t.name, t.id === target)).join('')}</select></label>
        ${!model.automatic ? button('auto', '自动切换', 'bolt') : ''}
        ${button('measure', '测速', 'play', 'soft')}
      </div>
      <p>当前使用 <b>${esc(group.current)}</b>。可勾选 1 至 8 个节点逐个探测。按近七天失败率、延迟中位数依次排名。</p>
      <div class="nc-node nc-labels"><span>候选节点</span><span>最近一次</span><span>中位数</span><span>失败率</span><span>样本</span><span>操作</span></div>
      <div id="nc-nodes"></div>`
    }
    find('#nc-routing').innerHTML =
      header +
      (model.port === -1 ? '<p>已通过 Clash Verge 本机管道连接</p>' : '') +
      ruleLine +
      (model.note ? '<p>' + esc(model.note) + '</p>' : '') +
      body
    if (!group) return
    const history = new Map()
    for (const row of model.ranks || []) {
      if (row.group !== chosen || row.target !== target) continue
      if (!history.has(row.node)) history.set(row.node, [])
      history.get(row.node).push(row)
    }
    nodes = group.nodes
      .map((name) => {
        const rows = history.get(name) || []
        const ratio = rows.length ? rows.filter((r) => !r.ok).length / rows.length : 2
        return { name, rows, ratio, ms: median(rows) }
      })
      .sort((a, b) => a.ratio - b.ratio || a.ms - b.ms)
    renderNodes()
  }

  function renderNodes() {
    const current = activeGroup().current
    find('#nc-nodes').innerHTML =
      nodes
        .slice(0, pageSize)
        .map(({ name, rows, ms }, index) => {
          const latest = rows[0]
          const selected = current === name
          const hint = latest ? day(latest.at) + ' ' + clock(latest.at) + ' ' + (latest.detail || '') : ''
          return `<div class="nc-node" data-index="${index}">
        <label><input type="checkbox" data-pick="${index}" ${picks.has(name) ? 'checked' : ''}><span>${esc(name)}${selected ? '<small>使用中</small>' : ''}</span></label>
        <span class="${latest && !latest.ok ? 'nc-fail' : ''}" title="${esc(hint)}">${latest && !latest.ok ? '失败' : delay(latest?.ms)}</span>
        <span>${delay(ms)}</span><span>${percentage(rows)}</span><span>${rows.length}</span>
        <span>${button('single', '测速')}${selected ? '' : button('select', '切换')}</span></div>`
        })
        .join('') +
      (nodes.length > pageSize
        ? button('more', '继续显示 · 还有 ' + (nodes.length - pageSize) + ' 个', 'chevron')
        : '')
    setCount()
  }
  function setCount() {
    find('[data-net=measure]').innerHTML =
      icon('play', 15) + '测速' + (picks.size ? ' · ' + picks.size : '')
  }
  function assignGroup(next) {
    chosen = next
    const g = activeGroup()
    picks = new Set(g?.nodes.includes(g.current) ? [g.current] : [])
    pageSize = 30
  }

  function renderTail() {
    find('#nc-tail').innerHTML =
      `<div class="nc-top"><h2>Tailscale 路径</h2>${button('peers', peers.length ? '刷新设备' : '读取设备', 'discover', 'soft')}</div>
      <p>从在线设备中选择一台，检查两次 Tailscale ping 的平均延迟与最后一次响应路径。</p>
      ${
        peers.length
          ? `<div class="nc-peers"><select id="nc-peer" aria-label="选择设备">${peers.map((p) => `<option value="${esc(p.ip)}" ${p.online ? '' : 'disabled'}>${esc(p.name || '未知设备')} · ${esc(p.ip)}${p.online ? '' : ' · 离线'}</option>`).join('')}</select>
      ${button('ping', '诊断连接', 'bolt', 'soft')}</div>`
          : ''
      }<div class="nc-ping-result" role="status"></div>`
    if (peers.length) find('[data-net=ping]').disabled = !peers.some((p) => p.online)
  }

  function notice(error) {
    const msg = error.message?.trim() || '操作失败，请重试'
    if (modal.open) {
      const label = modal.querySelector('.form-error')
      if (label) {
        label.textContent = msg
        effects.reject(label)
        return
      }
    }
    toast(msg, true)
  }
  function post(path, data, success, after) {
    if (pending || !root) return
    const gen = session
    const form = modal.open && modal.querySelector('form')
    const submit = form && form.querySelector('[type=submit]')
    pending = true
    root.setAttribute('aria-busy', 'true')
    if (submit) submit.disabled = true
    return programs
      .access(async () => {
        if (gen !== session) return
        try {
          const result = await api('network/' + path, data, gen.signal)
          if (gen !== session) return
          if (form && form.isConnected && modal.open) modal.close()
          if (success) toast(success)
          if (path !== 'peers' && path !== 'ping') await refresh()
          if (gen === session) after?.(result)
        } catch (e) {
          if (gen === session) notice(e)
        }
      })
      .finally(() => {
        if (gen !== session) return
        if (submit) submit.disabled = false
        pending = false
        root.removeAttribute('aria-busy')
      })
  }

  function controller() {
    const gen = session
    return programs.access(async () => {
      if (gen !== session) return
      if (!model.authorized) await refresh()
      if (gen !== session) return
      popup(
        'Mihomo 控制器',
        `
        <section class="nc-setup">
          ${model.verge ? '<label class="nc-check"><input name="pipe" type="checkbox" ' + (!model.connected || model.port === -1 ? 'checked' : '') + '>使用 Clash Verge 本机管道</label>' : ''}
          <p>管道模式使用现有的 Clash Verge，无需开放端口。手动连接请填控制端口，勿填代理端口。</p>
          <label>控制端口<input name="port" type="number" required min="1" max="65535" value="${model.port > 0 ? model.port : 9090}"></label>
          <label>控制密钥<input name="secret" type="password" autocomplete="off" maxlength="2048" placeholder="${model.hasSecret ? '留空沿用上次密钥' : '未设置密钥时可留空'}"></label>
          ${model.hasSecret ? '<label class="nc-check"><input type="checkbox" name="clear">清除之前的密钥</label>' : ''}
          <p>密钥保存在本机配置文件，不会显示在页面中。更换连接会清除节点历史并关闭自动切换。</p>
          ${model.connected ? button('disconnect', '断开连接并删除配置', '', 'red') : ''}
        </section>`,
        '验证并连接',
        (f) => {
          if (f.has('pipe')) return post('connect', { port: -1 }, '已连接 Clash Verge', acceptGroups)
          const secret = f.get('secret')
          const reuse = !secret && model.hasSecret && !f.has('clear')
          post(
            'connect',
            { port: Number(f.get('port')), secret, reuse },
            '已连接本机控制器',
            acceptGroups,
          )
        },
      )
      const pipe = modal.querySelector('[name=pipe]')
      if (pipe) {
        const sync = () => {
          for (const el of modal.querySelectorAll('input:not([name=pipe])')) el.disabled = pipe.checked
        }
        pipe.onchange = sync
        sync()
      }
      const disconnect = modal.querySelector('[data-net=disconnect]')
      if (disconnect)
        disconnect.onclick = () =>
          popup(
            '断开 Mihomo',
            '<p>将删除 Orbit 保存的控制密钥、节点历史和自动切换设置。Mihomo 保持当前选择。</p>',
            '确认断开',
            () => post('disconnect', {}, '已删除控制器配置'),
            true,
          )
    })
  }
  function acceptGroups(value) {
    groups = value
    if (!activeGroup())
      assignGroup(groups.find((g) => g.name === model.rule?.group)?.name || groups[0]?.name || '')
    else picks = new Set([...picks].filter((name) => activeGroup().nodes.includes(name)))
    renderRouting()
  }
  function routeData(list) {
    return { port: model.port, group: chosen, current: activeGroup().current, nodes: list, target }
  }

  function onChange(e) {
    const field = e.target
    if (field.id === 'nc-group') {
      assignGroup(field.value)
      renderRouting()
    } else if (field.id === 'nc-target') {
      target = field.value
      renderRouting()
    } else if (field.id === 'nc-peer') find('.nc-ping-result').textContent = ''
    else if (field.dataset.pick != null) {
      const name = nodes[+field.dataset.pick].name
      if (field.checked && picks.size >= 8) {
        field.checked = false
        return toast('每次最多选择 8 个节点', true)
      }
      if (field.checked) picks.add(name)
      else picks.delete(name)
      setCount()
    }
  }
  function onAction(e) {
    const el = e.target.closest('button[data-net]')
    if (!el || pending) return
    const key = el.dataset.net
    const node = nodes[Number(el.closest('[data-index]')?.dataset.index)]?.name
    switch (key) {
      case 'interfaces': {
        const open = el.getAttribute('aria-expanded') !== 'true'
        el.setAttribute('aria-expanded', String(open))
        el.innerHTML = (open ? '收起网卡' : '全部网卡') + icon('chevron', 14)
        return drawAdapters()
      }
      case 'adapter':
        activeName = el.dataset.name
        return drawAdapters()
      case 'report':
        return dailyReport()
      case 'watch':
        if (model.watch) return post('watch', { enable: false }, '定时检测已关闭')
        return popup(
          '开启定时检测',
          '<p>Orbit 运行期间每 30 分钟请求四个业务接口，关闭网页后也会继续。记录仅保存在本机，最长七天。</p>',
          '开启定时检测',
          () => post('watch', { enable: true }, '已开启定时检测'),
        )
      case 'check':
        return popup(
          '检测业务访问',
          `<p>将通过本机网络发起四次匿名 HTTPS 请求。不会携带账号或业务密钥。</p><p>${model.targets.map((t) => esc(t.url)).join('<br>')}</p>`,
          '开始检测',
          () => post('check', {}, '检测完成'),
        )
      case 'connect':
        return controller()
      case 'groups':
        return post('groups', {}, '', acceptGroups)
      case 'more':
        pageSize += 30
        return renderNodes()
      case 'single':
      case 'measure': {
        const names = key === 'single' ? [node] : [...picks]
        if (!names.length) return toast('请先勾选候选节点', true)
        const params = routeData(names)
        return popup(
          '检测节点延迟',
          `<p>通过 ${names.length} 个候选节点分别请求 ${esc(targetTitle(target))}。测速不会更改策略组选择。</p>`,
          '开始测速',
          () => post('measure', params, '测速完成'),
        )
      }
      case 'select': {
        const params = routeData([node])
        return popup(
          '切换节点',
          `<p>将「${esc(chosen)}」从 ${esc(params.current)} 切换到 ${esc(node)}。使用该组的其他应用也会受影响。${model.automatic ? '自动切换将关闭。' : ''}</p>`,
          '确认切换',
          () =>
            post('switch', { ...params, confirm: true }, '已提交切换', () => {
              activeGroup().current = node
              renderRouting()
            }),
        )
      }
      case 'auto': {
        const params = routeData([...picks])
        if (picks.size < 2 || !picks.has(params.current))
          return toast('请勾选当前节点和至少一个备选节点', true)
        return popup(
          '允许自动切换',
          `<p>Orbit 运行时，每 10 分钟通过下列节点访问 ${esc(targetTitle(target))}。连续两轮同一候选胜出，且当前节点失败或至少快 20% 和 50 ms 才会切换。切换后冷却 30 分钟。</p>
          <p>${esc(chosen)} · ${params.nodes.map(esc).join('、')}</p>
          <label class="nc-check"><input type="checkbox" required name="confirm">允许 Orbit 在后台更改这个策略组，影响所有使用该组的应用</label>`,
          '开启自动切换',
          () => post('auto', { ...params, enable: true, confirm: true }, '已开启自动切换'),
        )
      }
      case 'disable':
        return programs.access(async () => {
          if (!model.authorized) await refresh()
          if (root) return post('auto', { port: model.port, enable: false }, '已关闭自动切换')
        })
      case 'peers':
        return post('peers', {}, '', (value) => {
          peers = value
          renderTail()
          if (!peers.length) find('.nc-ping-result').textContent = '当前网络中没有其他设备。'
        })
      case 'ping': {
        const ip = find('#nc-peer').value
        find('.nc-ping-result').textContent = ''
        return post('ping', { ip }, '', (p) => {
          if (find('#nc-peer').value === ip)
            find('.nc-ping-result').textContent =
              `${p.mode} · 平均 ${p.ms} ms · 收到 ${p.received} / ${p.sent} 次响应`
        })
      }
    }
  }
  function bandwidthChanged() {
    if (previous) displayCadence()
    sample()
  }
  return { show, hide, refresh, bandwidthChanged }
})()
