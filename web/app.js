const $ = (s) => document.querySelector(s)
const escapeText = (s) =>
  String(s ?? '').replace(
    /[&<>"']/g,
    (c) => ({ '&': '&amp;', '<': '&lt;', '>': '&gt;', '"': '&quot;', "'": '&#39;' })[c],
  )
const palette = { dusk: '暮色', blue: '极光', rose: '晚霞', night: '月夜' }
function setSky(tone) {
  document.documentElement.dataset.sky = Object.hasOwn(palette, tone) ? tone : 'dusk'
  scene.draw()
  syncAvatar()
}
function syncAvatar() {
  const avatar = $('.avatar canvas')
  if (avatar && typeof wardrobe !== 'undefined' && wardrobe.avatar(avatar)) return
  if (avatar) avatar.getContext('2d').drawImage($('#dusk'), 555, 26, 145, 145, 0, 0, 68, 68)
}
setSky(work.tone())
let units = null,
  unitsRead = 0,
  unitsError = '',
  unitFilter = 'all',
  unitsPromise
function loadUnits(force = false) {
  if (unitsPromise) return unitsPromise
  if (!force && units && Date.now() - unitsRead < 5000) return Promise.resolve(units)
  unitsPromise = api(force ? 'units?fresh=1' : 'units')
    .then((data) => {
      unitsRead = Date.now()
      unitsError = ''
      units = (data || []).sort(
        (a, b) => (b.state === 'running') - (a.state === 'running') || a.name.localeCompare(b.name),
      )
      return units
    })
    .catch((e) => {
      unitsError = e.message
      units = null
    })
    .finally(() => {
      unitsPromise = null
    })
  return unitsPromise
}
const pages = {
  home: '服务总览',
  discover: '发现服务',
  tailscale: 'Tailscale',
  integrations: '工作台',
  history: '操作记录',
}
const labels = {
  ...bench.labels,
  home: '我的服务',
  discover: '发现服务',
  units: '系统服务',
  tailscale: '端口共享',
  history: '操作记录',
}
const modal = $('dialog'),
  menu = $('#menu'),
  query = $('#query')
let state,
  page,
  view = localStorage.orbitView === 'atlas' ? 'atlas' : 'list',
  sampleTime,
  serviceIndex,
  serviceCache,
  listenerIndex,
  routeIndex,
  remoteIndex,
  mountIndex,
  busy = false,
  loading,
  refreshTimer
const services = () => state.config.services || []
function indexState() {
  serviceIndex = new Map(services().map((s) => [s.port, s]))
  // Process names, permissions and routes can change independently of services.
  serviceCache = new Map()
  listenerIndex = new Map((state.ports || []).map((l) => [l.port, l]))
  mountIndex = new Map((state.config.mounts || []).map((m) => [m.local, m]))
  remoteIndex = new Map(routes().map((r) => [r.remote, r]))
  routeIndex = new Map()
  const groups = new Map()
  for (const r of routes()) {
    if (!r.local) continue
    if (!groups.has(r.local)) groups.set(r.local, [])
    groups.get(r.local).push(r)
  }
  for (const [port, entries] of groups) {
    const s = service(port)
    const tcp = s && s.protocol !== 'http'
    const direct = entries.filter((r) => r.simple && (tcp ? r.tcp : !r.tcp && r.url))
    // Ambiguous rules stay visible in the sharing list. Never pick one by
    // array order. A complex HTTPS entry on 443 is for root navigation only.
    const primary = entries.find((r) => !tcp && !r.simple && r.url && r.remote === 443)
    routeIndex.set(
      port,
      entries.find((r) => r.gateway) ||
        owned(mount(port)) ||
        direct.find((r) => r.remote === s?.remote) ||
        (direct.length === 1 ? direct[0] : primary),
    )
  }
}
const service = (p) => serviceIndex.get(p)
const listener = (p) => listenerIndex.get(p)
const mappedRoute = (p) => routeIndex.get(p)
const routes = () => state.tail.routes || []
const mount = (p) => mountIndex.get(p)
const local = (s) =>
  (s.protocol === 'tcp' ? '' : s.protocol + '://') +
  '127.0.0.1:' +
  s.port +
  (s.protocol === 'tcp' ? '' : s.path || '')
function serviceEntry(s) {
  let entry = serviceCache.get(s.port)
  if (!entry) {
    entry = {}
    serviceCache.set(s.port, entry)
  }
  return entry
}
function searchableService(s) {
  return (serviceEntry(s).search ??= (
    Object.values(s).join(' ') + ' ' + local(s) + ' ' + (listener(s.port)?.process || '')
  ).toLowerCase())
}
function address(r, path) {
  if (!r) return ''
  if (r.url) {
    if (!r.simple) return r.url
    const s = service(r.local)
    const suffix = path ?? (s?.protocol === 'http' ? s.path : '')
    return suffix ? r.url.replace(/\/$/, '') + suffix : r.url
  }
  const ip = state.tail.ip
  return r.tcp && ip ? (ip.includes(':') ? '[' + ip + ']' : ip) + ':' + r.remote : ''
}
function owned(m) {
  if (!m || m.dns !== state.tail.dns) return
  const r = remoteIndex.get(m.remote)
  if (r?.simple && r.local === m.local && r.tcp === m.tcp) return r
}
const status = (s) =>
  s.managed
    ? state.processes?.[s.port]?.state || 'unknown'
    : s.unit
      ? state.states[s.unit] || 'unknown'
      : listener(s.port)
        ? 'running'
        : state.warning
          ? 'unknown'
          : 'stopped'
const showStatus = (s, current = status(s)) =>
  '<span class="state ' +
  current +
  '"><i></i>' +
  {
    running: '运行中',
    starting: '正在启动',
    stopping: '正在停止',
    stopped: s.unit || s.managed ? '已停止' : '未监听',
    unknown: '未知',
  }[current] +
  '</span>'
const btn = (cmd, img, title, txt = '', cls = '') =>
  `<button type="button" class="${cls}" data-do="${cmd}" title="${escapeText(title)}" aria-label="${escapeText(title)}">${icon(img)}${txt}</button>`
function browserAddress(url) {
  if (
    !(state?.preview || state?.remoteOwner) ||
    !/^https?:\/\/(?:127\.0\.0\.1|localhost|\[::1\])(?=[:/?#]|$)/i.test(url)
  )
    return url
  const parsed = new URL(url)
  const port = Number(parsed.port || (parsed.protocol === 'https:' ? 443 : 80))
  const target = mappedRoute(port)
  if (!target?.url?.startsWith('https://')) return ''
  return address(target, parsed.pathname + parsed.search + parsed.hash)
}
function copyAddress(s) {
  const url = local(s)
  if (!state.remoteOwner) return url
  if (s.protocol === 'tcp') return address(mappedRoute(s.port)) || url
  return browserAddress(url) || url
}
const link = (url, title, txt = '', cls = '', kind = '') => {
  const dest = preferences.destination(url, kind)
  if (!dest) return '<span class="extra" title="该服务没有可用的 Tailscale 网页入口">仅本机</span>'
  const tool = (kind || (state && /^http:\/\/(127\.0\.0\.1|localhost):/.test(url) && state.processes?.[+new URL(url).port]?.toolID))
  const attrs = tool ? ` data-tool-url="${escapeText(url)}" data-tool-kind="${escapeText(tool)}"` : ''
  return `<a class="${cls}"${attrs} href="${escapeText(dest)}" title="${escapeText(title)}" aria-label="${escapeText(title)}" target="_blank" rel="noopener noreferrer">${txt}${icon('open', 17)}</a>`
}

$('nav').innerHTML = Object.entries(pages)
  .map(([k, label]) => `<a href="#${k}">${label}</a>`)
  .join('')
$('.tools').innerHTML =
  btn('quick', 'command', '快捷指令 · Ctrl K') +
  btn('refresh', 'refresh', '刷新状态') +
  btn('wardrobe', 'style', '切换界面风格') +
  btn('settings', 'settings', '设置', '<span>设置</span>', 'settings-entry') +
  '<span class="split"></span><button data-do="host" title="主机详情" class="avatar" aria-label="主机详情"><canvas width="68" height="68"></canvas></button>'
syncAvatar()
$('#glass').innerHTML = icon('search', 17)
$('#views').innerHTML = btn('list', 'list', '列表视图') + btn('atlas', 'orbit', '服务星图')
$('#launch-work').innerHTML = icon('play', 16) + '<span>工作场景</span>'
$('#add').innerHTML = icon('plus', 19) + '添加服务'
$('#add').dataset.do = 'add'
function navigate() {
  page = location.hash.slice(1)
  if (!Object.hasOwn(labels, page)) page = 'home'
  document.title =
    location.hash === '#launch'
      ? 'Orbit 启动器 · ' + location.port
      : (pages[page] || labels[page]) + ' · Orbit'
  const oldNav = $('nav .selected')
  for (let a of document.querySelectorAll('nav a'))
    a.classList.toggle(
      'selected',
      a.hash === '#' + (bench.has(page) ? 'integrations' : page === 'units' ? 'discover' : page),
    )
  effects.nav(oldNav, $('nav .selected'))
  query.value = ''
  $('#scope').hidden = page !== 'home'
  $('#scope-select').value = 'all'
  query.placeholder = {
    home: '搜索服务或端口',
    units: '搜索系统服务',
    discover: '搜索进程或端口',
    tailscale: '搜索服务或端口',
    history: '搜索记录',
  }[page]
  $('#launch-work').hidden = $('#views').hidden = page !== 'home'
  $('#add').hidden = page === 'history' || page === 'units'
  $('#add').innerHTML = icon('plus', 19) + (page === 'tailscale' ? '共享端口' : '添加服务')
  $('#add').dataset.do = page === 'tailscale' ? 'newmount' : 'add'
  menu.hidden = true
  modal.close()
  bench.switchTo(page)
  if (page === 'history' && state && !state.preview) journal.load(true)
  if (page === 'units') loadUnits().then(render)
  if (!state) $('h1').textContent = labels[page]
  if (location.hash === '#launch' && state) queueMicrotask(quick.show)
  render()
  window.scrollTo(0, 0)
}
window.onhashchange = navigate
window.addEventListener('focus', () => {
  if (location.hash !== '#launch' || !state || busy) return
  const input = $('#quick-query')
  if (modal.open && input) {
    input.focus()
    input.select()
  } else if (!modal.open)
    refresh().then(() => {
      if (location.hash === '#launch') quick.show()
    })
})
function toast(message, bad = false, mark = '') {
  const el = document.createElement('div')
  el.className = bad ? 'bad' : ''
  el.innerHTML = icon(mark || (bad ? 'alert' : 'check')) + escapeText(message)
  if (mark && !bad) {
    el.style.setProperty('--progress', 'var(--sub)')
    el.querySelector('svg').style.color = 'var(--sub)'
  }
  $('#toasts').append(el)
  effects.notify(el, bad)
}
function preferredInterval() {
  const seconds = Number(localStorage.orbitInterval ?? 15)
  return [0, 5, 15, 30, 60].includes(seconds) ? seconds : 15
}
const lowBandwidth = () => localStorage.orbitLowBandwidth === '1'
function interval() {
  const seconds = preferredInterval()
  return seconds && lowBandwidth() ? Math.max(30, seconds) : seconds
}
const isSelecting = () =>
  CSS.supports('selector(select:open)') ? !!document.querySelector('select:open') : false
let streamController, streamConnected = false, retryStreamAt = 0
const canRefresh = () =>
  !document.hidden &&
  !document.documentElement.classList.contains('viewing') &&
  !busy &&
  (!modal.open || modal.querySelector('#trend-panel')) &&
  menu.hidden &&
  !isSelecting()

function stopRefresh() {
  clearTimeout(refreshTimer)
  streamController?.abort()
  streamController = null
  streamConnected = false
}

function schedule() {
  stopRefresh()
  const seconds = interval()
  if (!seconds || document.hidden) return
  if (
    state?.canStream &&
    !state.preview &&
    Date.now() >= retryStreamAt &&
    typeof ReadableStream !== 'undefined' &&
    typeof TextDecoder !== 'undefined' &&
    typeof AbortController !== 'undefined'
  ) {
    const controller = new AbortController()
    streamController = controller
    streamState(state, seconds, controller, (next) => {
      if (controller !== streamController || !canRefresh() || loading) return
      displayState(next, false)
      if (page === 'units') loadUnits(true).then(render)
    }, () => {
      if (controller !== streamController) return
      streamConnected = true
      showTime()
    }).catch(() => {}).finally(() => {
      // Intentional aborts (manual refresh, navigation away, tab hidden)
      // must never restart an old stream or override a newer HTTP read.
      if (controller !== streamController) return
      retryStreamAt = Date.now() + 60000
      schedule()
      if (state) showTime()
    })
    return
  }
  refreshTimer = setTimeout(() => {
    if (canRefresh()) refresh()
    else schedule()
  }, seconds * 1000)
}

function displayState(data, manual) {
  const first = !state
  // Shallow SSE patches preserve untouched values. Reuse the service index
  // and ordinary rows when only counters or the sample time have changed.
  const reindex = first || Object.keys(data).some(
    (key) => key !== 'collectedAt' && key !== 'metrics' && state[key] !== data[key],
  )
  state = data
  state.lowBandwidth = lowBandwidth()
  if (reindex) indexState()
  if (page === 'plugins' && typeof pluginDesk !== 'undefined') pluginDesk.sync()
  work.sample(first)
  if (page === 'history') journal.load(manual)
  if (first && location.hash === '#launch') queueMicrotask(quick.show)
  const time = new Date(data.collectedAt || Date.now())
  if (time.getTime() !== sampleTime?.getTime()) trends.record(data.metrics, time.getTime())
  sampleTime = time
  machine()
  showTime()
  $('#error').textContent = data.warning || ''
  render()
  if (manual) {
    bench.refresh()
    scene.signal()
    effects.scan()
    toast('状态已刷新')
  }
}
function refresh(manual = false, force = manual) {
  if (loading) {
    if (!manual || $('[data-do="refresh"]').classList.contains('spin')) return loading
    $('[data-do="refresh"]').classList.add('spin')
    return loading.then(() => refresh(true))
  }
  if (manual) $('[data-do="refresh"]').classList.add('spin')
  stopRefresh()
  const request = firstRead || api(force ? 'state?fresh=1' : 'state')
  firstRead = null
  loading = Promise.all([request, page === 'units' ? loadUnits(true) : null])
    .then(([data]) => {
      displayState(data, manual)
      return true
    })
    .catch((e) => {
      retryStreamAt = Date.now() + 60000
      if (manual) toast('刷新失败', true)
      $('#error').textContent = '无法更新，请检查 Orbit 是否正在运行。' + e.message
      if (!state) $('#machine').textContent = '暂时无法连接本机'
      const badge = $('.hostname .state')
      if (badge) {
        badge.innerHTML = '<i></i>已断开'
        badge.classList.remove('running')
      }
    })
    .finally(() => {
      loading = null
      $('[data-do="refresh"]').classList.remove('spin')
      schedule()
    })
  return loading
}
async function change(action, s, message, p = s.port, previous, extra = {}, granted = false) {
  if (busy) return
  if (
    (s.managed || localAdapter(s)) &&
    !granted &&
    ['mount', 'unmount', 'renew', 'repair', 'restrict'].includes(action)
  )
    return programs.access(() => change(action, s, message, p, previous, extra, true))
  busy = true
  const dns = state.tail.dns
  document.body.classList.add('waiting')
  const pending = $('.card[data-port="' + s.port + '"] .ts')
  if (action === 'mount' || action === 'unmount') pending?.classList.add('pending')
  const error = $('dialog .form-error')
  if (error) error.textContent = ''
  if (loading) await loading
  try {
    await api('action', { action, port: p, service: s, dns, previous, ...extra })
    if (page !== 'units') units = null
    if (action === 'save' && page === 'home' && !p) {
      query.value = ''
      $('#scope-select').value = 'all'
    }
    modal.close()
    const verify = ['mount', 'repair', 'restrict'].includes(action)
    toast(message, false, verify ? 'clock' : '')
    const refreshed = await refresh(false, verify)
    if (page === 'plugins' && ['remove', 'save'].includes(action)) await pluginDesk.refresh()
    if (verify) {
      if (refreshed) work.check(s)
      else toast('已提交共享规则，刷新失败，尚未核验', true)
    }
    if (action === 'remove' || (action === 'save' && p && p !== s.port))
      work.movePrefs(p, action === 'save' ? s.port : 0)
    effects.action(action, s.port)
    if (action === 'save' && page === 'tailscale' && !p && service(s.port)) newMount(s.port)
    return true
  } catch (e) {
    if (modal.open && error) {
      error.textContent = e.message
      effects.reject(error)
    } else toast(e.message, true)
    await refresh(false, true)
  } finally {
    busy = false
    pending?.classList.remove('pending')
    document.body.classList.remove('waiting')
  }
}
function duration() {
  const m = Math.floor(state.metrics.uptime / 60)
  return m < 60
    ? m + ' 分钟'
    : (m >= 1440 ? Math.floor(m / 1440) + ' 天 ' : '') +
        Math.floor((m % 1440) / 60) +
        ' 小时 ' +
        (m % 60) +
        ' 分钟'
}
let lastMachine
function machine() {
  if (lastMachine === state) return
  lastMachine = state
  const { metrics: m, tail: t } = state
  $('#machine').innerHTML = `
 <div class="hostname"><button type="button" data-do="host" title="查看主机详情">${escapeText(state.host)}</button><span class="state running"><i></i>${state.preview ? '在线 · 只读预览' : state.remoteOwner ? '在线 · 远程管理' : '在线'}</span></div>
 <div class="meta">${icon(state.platform === 'windows' ? 'windows' : 'monitor', 15)}<span>${escapeText(m.os)}</span><em></em>${icon('clock', 16)}<span>已运行 ${duration()}</span></div>
 <div class="meters">${[
   ['cpu', 'CPU', '#ac94ff'],
   ['memory', '内存', '#6fbbff'],
   ['disk', '磁盘', '#57d9cb'],
 ]
   .map(([key, label, color]) => {
     const n = Math.round(m[key])
     return `<button type="button" data-do="trend" title="查看${label}趋势" data-metric="${key}" style="--accent:${color}"><div class="measure">${icon(key, 17)}${label}<b>${n}%</b></div><div class="bar"><div style="width:${n}%"></div></div></button>`
   })
   .join('')}</div>
 <button class="ip" data-do="${t.online && t.ip ? 'ip' : 'network'}" title="${t.online ? '复制 Tailscale IP' : '查看网络状态'}">${icon('tailscale', 18)} ${t.online && t.ip ? escapeText(t.ip) + icon('copy', 14) : 'Tailscale 未连接'}</button>`
  effects.meters()
}
function serviceRow(s) {
  const m = mount(s.port)
  const current = status(s)
  const pin = work.pinMark(s)
  // A probe result, expiring lease or plug-in theme can change between
  // polls. Reuse ordinary rows only while service inputs remain unchanged.
  if (m || state.processes?.[s.port]?.toolID) return serviceMarkup(s, m, current, pin)
  const entry = serviceEntry(s)
  if (!entry.html || entry.pin !== pin || entry.current !== current) {
    entry.html = serviceMarkup(s, m, current, pin)
    entry.pin = pin
    entry.current = current
  }
  return entry.html
}
function serviceMarkup(s, m, current, pin) {
  const active = owned(m),
    mapped = mappedRoute(s.port)
  const desc = escapeText(s.name),
    // The local Magpie Web port returns a raw 401 without its secret.
    // Keep that secret out of browser URLs and use the owner-only entrance.
    addr = s.port === 3430 && mapped?.gateway ? address(mapped) : local(s)
  const jump =
    s.protocol !== 'tcp'
      ? link(addr, '打开 ' + s.name, '打开', 'mini visit')
      : btn('copy', 'copy', '复制 TCP 地址', '复制', 'mini visit')
  const power =
    s.unit || s.managed
      ? current === 'unknown'
        ? btn('bind', 'alert', '无法读取服务状态，检查关联', '检查', 'mini manage')
        : current === 'stopping'
          ? '<span class="monitor-only">停止中</span>'
          : current === 'running' || current === 'starting'
            ? btn(
                'stop',
                state.unitLocks?.[s.unit] ? 'lock' : 'power',
                '停止 ' + s.name + (state.unitLocks?.[s.unit] ? ' · 需要 Windows 授权' : ''),
                '停止',
                'mini manage stop',
              )
            : btn(
                'start',
                state.unitLocks?.[s.unit] ? 'lock' : 'play',
                '启动 ' + s.name + (state.unitLocks?.[s.unit] ? ' · 需要 Windows 授权' : ''),
                '启动',
                'mini manage start',
              )
      : '<button type="button" class="monitor-only" data-do="power" title="当前只监测端口，点击了解如何启停">仅监测</button>'
  let network
  if (state.tail.error) network = btn('network', 'alert', state.tail.error, '不可用', 'unavailable')
  else if (m && !active) network = btn('toggle', 'alert', '检查已失效的共享记录', '需核对', 'unavailable')
  else if (
    (state.magpieWeb && s.port === 3430) ||
    (state.config.gateway && ([3430, 9098].includes(s.port) || (s.port === 6767 && mapped?.gateway)))
  )
    network = btn('gateway', 'lock', '管理仅本人可用的入口', mapped?.gateway ? '仅本人' : '管理入口', 'external-route')
  else if (routeIndex.has(s.port) && !active)
    network =
      '<button class="external-route" type="button" data-do="inspect" title="查看外部创建的共享，此处只读">外部共享</button>'
  else {
    const title = active
      ? '关闭 Tailscale 共享 · ' + active.remote
      : '将本机 ' +
        s.port +
        ' 共享到 Tailscale ' +
        s.remote +
        (s.protocol === 'http' ? ' (HTTPS)' : ' (TCP)')
    network = `<button class="ts ${active ? 'on' : ''}" role="switch" aria-checked="${!!active}" aria-label="${desc} Tailscale" data-do="toggle" title="${title}"><span class="switch"></span></button>`
  }
  if (mapped)
    network += mapped.url
      ? link(address(mapped), '打开远程地址', '', 'route-link')
      : address(mapped)
        ? btn('remote', 'copy', '复制远程地址', '', 'route-link')
        : ''
  return `<article class="card" data-port="${s.port}" ${mapped ? 'data-remote="' + mapped.remote + '"' : ''}>
   <button type="button" data-do="inspect" class="inspect-button" title="查看 ${desc} 详情" aria-label="查看 ${desc} 详情">${tile(s.icon)}<span class="identity"><b>${desc}${pin}</b></span></button>
   <button class="local" type="button" data-do="copy" title="复制 ${escapeText(copyAddress(s))}"><span>${s.port}</span><small>${s.protocol.toUpperCase()}</small>${icon('copy', 14)}</button>
   ${showStatus(s, current)}
   <div class="sharing">${network}${active && !mapped?.gateway ? work.badge(m) : ''}</div>
   <div class="operations">${jump}${power}${btn('more', 'more', '更多操作', '', 'more')}</div>
  </article>`
}
// The units API publishes immutable rows. Reuse escaped HTML and indexed
// search text only while the exact snapshot objects are still reachable.
const unitCache = new WeakMap()
function unitEntry(u) {
  let entry = unitCache.get(u)
  if (!entry) {
    entry = { search: Object.values(u).join(' ').toLowerCase() }
    unitCache.set(u, entry)
  }
  return entry
}
function unitRow(u) {
  const entry = unitEntry(u)
  return (entry.html ??= unitMarkup(u))
}
function unitMarkup(u) {
  const running = u.state === 'running'
  const power = running ? '停止服务' : '启动服务'
  return `<div class="row unit" data-unit="${escapeText(u.name)}">${tile('server')}<div class="identity"><b title="${escapeText(u.title)}">${escapeText(u.title || u.name)}</b><small title="${escapeText(u.name)}">${escapeText(u.name)}</small></div>
 <span class="state ${u.state}"><i></i>${running ? '运行中' : u.state === 'stopped' ? '已停止' : '未知'}</span>
 ${running ? btn('restart', 'refresh', '重启服务', '重启') : '<span class="ghost"></span>'}
 ${u.state === 'unknown' ? '<span class="ghost"></span>' : btn(running ? 'stop' : 'start', running ? 'power' : 'play', power, running ? '停止' : '启动', running ? '' : 'soft unitStart')}</div>`
}
function discoverRow(l) {
  const added = service(l.port)
  return `<div class="row" data-port="${l.port}">${tile(added?.icon || 'code')}<button type="button" data-do="portinfo" class="identity listener-link" title="端口详情"><b>${escapeText(l.process || '未知进程')}</b><small>127.0.0.1:${l.port}</small></button><span class="extra">${escapeText(l.unit || '独立进程')}</span>${added ? btn('edit', 'check', '编辑已添加的服务', '已添加') : btn('pick', 'plus', '添加到我的服务', '添加', 'soft')}</div>`
}
function routeRow(r) {
  const s = service(r.local),
    m = mount(r.local),
    managed = !!s && owned(m) === r
  const addr = address(r)
  return `<div class="row" data-port="${r.local}" data-remote="${r.remote}">${tile(s?.icon || 'globe')}<div class="identity"><b>${escapeText(s?.name || (r.local ? '本机服务' : '外部规则'))} · ${r.local ? ':' + r.local + ' → ' : ''}:${r.remote}</b><small>${escapeText(addr || '自定义转发')}</small></div>
 ${managed ? work.route(m) : work.externalRoute(r)}${addr ? btn('remote', 'copy', '复制远程地址') : ''}${r.url ? link(addr, '打开远程地址') : ''}
 ${r.gateway ? btn('gateway', 'lock', state.magpieWeb ? '管理 Magpie 入口' : '管理原 Harbor 入口', '管理', 'soft') : managed ? btn('toggle', 'close', '关闭共享', '关闭', 'soft') : '<span class="external">外部只读</span>'}</div>`
}
const journal = (() => {
  let extra = [],
    source = '',
    warning = '',
    request
  const labels = { home: '服务与共享', ...bench.labels }
  let date
  const timeText = (time) =>
    (date ??= new Intl.DateTimeFormat('zh-CN', {
      year: 'numeric',
      month: 'numeric',
      day: 'numeric',
      hour: '2-digit',
      minute: '2-digit',
      second: '2-digit',
      hour12: false,
    })).format(new Date(time))
  const unlocked = () => state.remoteOwner || state.pairedByLogin || sessionStorage.orbitOperator
  function load(force = false) {
    if (!unlocked()) {
      extra = []
      source = ''
      return
    }
    if (request) return request
    request = api('activity' + (force ? '?fresh=1' : ''))
      .then((data) => {
        extra = data.events
        warning = data.warning
      })
      .catch((e) => {
        extra = []
        warning = e.message
      })
      .finally(() => {
        request = null
        if (page === 'history') render()
      })
    return request
  }
  let previous
  function get() {
    const rows = state.config.events || []
    if (!unlocked() || source === 'home' || (!extra.length && !source)) return rows
    if (previous?.rows === rows && previous.extra === extra && previous.source === source)
      return previous.results
    const results = source
      ? extra.filter((e) => e.source === source)
      : [...rows, ...extra].sort((a, b) => Date.parse(b.time) - Date.parse(a.time))
    previous = { rows, extra, source, results }
    return results
  }
  function filters() {
    return (
      '<div class="journal-tools">' +
      (unlocked()
        ? '<select id="journal-source" aria-label="记录来源"><option value="">全部来源</option>' +
          Object.entries(labels)
            .map(
              ([k, v]) =>
                '<option value="' + k + '" ' + (k === source ? 'selected' : '') + '>' + v + '</option>',
            )
            .join('') +
          '</select>'
        : '<button type="button" class="soft" id="journal-access">' +
          icon('lock', 15) +
          '解锁工作台记录</button>') +
      '<span>' +
      escapeText(
        warning || (unlocked() ? '最近 200 条服务操作与 500 条工作台事件' : '仅显示服务与共享记录'),
      ) +
      '</span></div>'
    )
  }
  function bind() {
    const picker = $('#journal-source'),
      button = $('#journal-access')
    if (button) button.onclick = () => programs.access(() => load(true))
    if (picker)
      picker.onchange = () => {
        source = picker.value
        render()
        $('#journal-source')?.focus({ preventScroll: true })
      }
  }
  function row(e) {
    const link = Object.hasOwn(labels, e.source)
      ? '<a class="journal-link" href="#' + e.source + '">' + labels[e.source] + '</a>'
      : ''
    return `<div class="row event ${e.error ? 'bad' : ''}">${icon(e.error ? 'alert' : 'check')}<div class="identity"><b>${link}${escapeText(e.text)}</b>${e.error ? '<small>' + escapeText(e.error) + '</small>' : ''}</div><time>${timeText(e.time)}</time></div>`
  }
  return { load, get, filters, bind, row }
})()
function render() {
  if (!state) return
  if (bench.has(page)) {
    bench.render(page)
    return
  }
  const focus = document.activeElement
  const focused = focus.closest('[data-port],[data-unit]')
  const q = query.value.trim().toLowerCase()
  const t = state.tail
  let rows,
    fn,
    notice = '',
    tabs = ''
  if (page === 'home') {
    rows = directory.filter(services())
    fn = serviceRow
    for (const b of $('#views').children) {
      b.classList.toggle('active', b.dataset.do === view)
      b.setAttribute('aria-pressed', b.dataset.do === view)
    }
    glass.handles()
  } else if (page === 'units') {
    rows = (units || []).filter((u) => unitFilter === 'all' || u.state === unitFilter)
    fn = unitRow
    notice = unitsError || '停止系统服务可能影响其他应用，请先核对名称。'
  } else if (page === 'discover') {
    rows = state.ports?.filter((l) => l.port !== Number(location.port)) || []
    fn = discoverRow
    notice = state.preview
      ? '只读预览仅显示已登记的服务端口。'
      : '选择本机正在使用的端口，添加到「我的服务」。'
  } else if (page === 'tailscale') {
    rows = routes()
    fn = routeRow
    if (!state.preview)
      tabs = '<div class="unitsNav"><a class="chosen" aria-current="page" href="#tailscale">' +
        icon('link', 16) + '端口共享</a><a href="#tailnet">' + icon('tailscale', 16) + '管理网络</a></div>'
    notice = t.error || t.dns + ' · 检查由本机发起，其他设备的访问权限请在对应设备验证。'
  } else {
    rows = journal.get()
    fn = journal.row
    tabs = state.preview ? '<p class="notice">操作记录仅在主机显示。</p>' : journal.filters()
  }
  if (['units', 'discover'].includes(page)) {
    tabs = `<div class="unitsNav"><a href="#discover" class="${page === 'discover' ? 'chosen' : ''}">${icon('discover', 16)}本机端口</a><a href="#units" class="${page === 'units' ? 'chosen' : ''}">${icon('server', 16)}系统服务</a>${page === 'units' ? '<select aria-label="状态筛选" id="filter"><option value="all">全部状态</option><option value="running">运行中</option><option value="stopped">已停止</option><option value="unknown">未知</option></select>' : ''}</div>`
  }
  const context = $('#context')
  const info = tabs + (notice ? '<p class="notice">' + escapeText(notice) + '</p>' : '')
  if (context.previous !== info) {
    context.innerHTML = info
    context.previous = info
    if (page === 'history') journal.bind()
    const select = $('#filter')
    if (select) {
      select.value = unitFilter
      select.onchange = () => {
        unitFilter = select.value
        render()
      }
    }
  }
  const words = q.split(/\s+/)
  let results = !q
    ? rows
    : rows.filter((r) => {
        let field
        if (page === 'home') field = searchableService(r)
        else if (page === 'units') field = unitEntry(r).search
        else {
          let terms = Object.values(r).join(' ')
          if (page === 'tailscale') terms += ' ' + (service(r.local)?.name || '') + ' ' + address(r)
          field = terms.toLowerCase()
        }
        return words.every((word) => field.includes(word))
      })
  if (page === 'home') results = directory.sorted(results)
  const title = labels[page] + '<span>' + results.length + '</span>'
  if ($('h1').innerHTML !== title) $('h1').innerHTML = title
  const filtered =
    q ||
    (page === 'home' && $('#scope-select').value !== 'all') ||
    (page === 'units' && unitFilter !== 'all')
  const empty = filtered
    ? '没有匹配的结果'
    : {
        units: unitsPromise ? '正在读取服务…' : '暂无系统服务',
        home: '还没有添加服务',
        history: '暂无操作记录',
        discover: '暂未发现监听端口',
        tailscale: '还没有共享的端口',
      }[page]
  const blank =
    '<div class="empty">' +
    icon(filtered ? 'search' : page === 'units' ? 'server' : page, 32) +
    empty +
    (filtered
      ? btn('clear', 'close', '清空搜索和筛选', '清空筛选', 'soft')
      : page === 'home'
        ? '<a href="#discover">从本机端口添加 →</a>'
        : '') +
    '</div>'
  const oldLayout = page === 'home' ? effects.snapshot() : null
  const mode = page === 'home' ? view : page
  directory.paint(mode, results, fn, blank, q)
  effects.content(mode, oldLayout)
  if (focused && !focus.isConnected && focus.dataset.do) {
    const group = focused.dataset.unit
      ? '[data-unit="' + CSS.escape(focused.dataset.unit) + '"]'
      : '[data-port="' +
        focused.dataset.port +
        '"]' +
        (focused.dataset.remote ? '[data-remote="' + focused.dataset.remote + '"]' : '')
    $('#content ' + group + ' [data-do="' + focus.dataset.do + '"]')?.focus({ preventScroll: true })
  }
}
function showTime() {
  $('footer').innerHTML =
    '<span><i></i> ' +
    (streamConnected ? '实时同步 · ' + interval() + ' 秒' : interval() ? interval() + ' 秒自动刷新' : '手动刷新') +
    '</span><span>更新于 ' +
    sampleTime.toLocaleTimeString('zh-CN', { hour12: false }) +
    '</span>'
}
function popup(title, html, accept, onSubmit, danger = false) {
  menu.hidden = true
  modal.innerHTML = `<form><div class="dialogTitle">${escapeText(title)}${btn('close', 'close', '关闭')}</div>${html}<div class="form-error" role="alert"></div>${accept ? `<div class="dialogActions"><button type="button" data-do="close">取消</button><button type="submit" class="primary ${danger ? 'danger' : ''}">${accept}</button></div>` : ''}</form>`
  modal.querySelector('form').onsubmit = (e) => {
    e.preventDefault()
    onSubmit?.(new FormData(e.target))
  }
  modal.showModal()
  effects.open(modal)
}
const localAdapter = (s) => !!s?.unit?.startsWith('orbit-local:')
const unitLabelFor = (s) => (localAdapter(s) ? '本机程序 · 独立控制' : s.unit || '未关联')
function edit(s, l, granted = false) {
  if ((s?.managed || localAdapter(s)) && !granted) return programs.access(() => edit(s, l, true))
  const p = s?.port || l?.port || ''
  const name = s?.name ?? l?.process.replace(/\.exe$/i, '') ?? ''
  const u = s?.unit || l?.unit || ''
  const protocol = s?.protocol || (p === 443 ? 'https' : l && ![80, 8080].includes(p) ? 'tcp' : 'http')
  const unitLabel = state.platform === 'windows' ? 'Windows 服务名' : 'systemd 服务名'
  popup(
    s ? '编辑服务' : '添加服务',
    `
 ${!s && !l && page !== 'discover' ? '<a class="pick" href="#discover">' + icon('discover') + '从本机监听端口选择' + icon('arrow') + '</a>' : ''}
 <label>服务名称<input name="name" required maxlength="32" value="${escapeText(name)}" placeholder="名称，或粘贴 localhost 地址"></label>
 <div class="fields"><label>本机端口<input type="number" name="port" min="1" max="65535" required value="${p}" placeholder="3000"></label>
 <label>本机协议<select name="protocol">${['http', 'https', 'tcp'].map((x) => `<option value="${x}" ${protocol === x ? 'selected' : ''}>${x.toUpperCase()}</option>`).join('')}</select></label></div>
 <label id="path-label" ${s?.path ? '' : 'hidden'}>打开路径<input name="path" maxlength="1024" placeholder="/dashboard" value="${escapeText(s?.path || '')}"></label><p id="hint"></p><p class="hint unit-link" hidden></p>
 <details class="advanced"><summary>更多选项 · 路径、远程端口、启停和图标</summary>
 <div class="fields"><label>远程端口<input type="number" name="remote" min="1" max="65535" value="${s?.remote ?? ''}" placeholder="默认同本机"></label>
 <label>${unitLabel}<input list="unitlist" name="unit" ${s?.managed ? 'readonly' : ''} value="${escapeText(u)}" placeholder="可选，用于启停"></label></div>
 <datalist id="unitlist"></datalist>
 <label>服务图标</label><div class="icons">${Object.keys(marks)
   .map(
     (k) =>
       `<label><input type="radio" name="icon" value="${k}" ${(s?.icon || 'server') === k ? 'checked' : ''} aria-label="${k}">${tile(k)}</label>`,
   )
   .join('')}</div></details>`,
    s ? '保存修改' : '添加服务',
    (f) => {
      const v = Object.fromEntries(f)
      v.name = v.name.trim()
      if (!v.name) {
        nameInput.setCustomValidity('请输入服务名称')
        nameInput.reportValidity()
        return
      }
      if (s?.managed) v.managed = s.managed
      if (v.protocol === 'tcp' || !v.path) delete v.path
      v.port = +v.port
      v.remote = +v.remote || v.port
      change('save', v, s ? '已保存修改' : '已添加到我的服务', s?.port || 0, s)
    },
  )
  const nameInput = $('[name=name]')
  nameInput.oninput = () => nameInput.setCustomValidity('')
  const datalist = $('#unitlist')
  const advanced = $('details.advanced')
  advanced.ontoggle = () => {
    $('#path-label').hidden = protocolInput.value === 'tcp' || (!advanced.open && !$('[name=path]').value)
    if (advanced.open)
      loadUnits().then((data) => {
        if (data && datalist.isConnected)
          datalist.innerHTML = data
            .map((u) => '<option value="' + escapeText(u.name) + '">' + escapeText(u.title) + '</option>')
            .join('')
      })
  }
  const remoteInput = $('[name=remote]')
  const portInput = $('[name=port]')
  const protocolInput = $('[name=protocol]')
  const attached = !!s && !!mount(s.port)
  const template = s?.managed && state.processes?.[s.port]?.template
  if (attached || template) {
    portInput.readOnly = true
    remoteInput.readOnly = attached
    for (const op of protocolInput.options) op.disabled = !op.selected
  }
  if (s && s.remote === s.port && !attached) remoteInput.value = ''

  protocolInput.onchange = () => {
    $('#path-label').hidden = protocolInput.value === 'tcp' || (!advanced.open && !$('[name=path]').value)
    $('#hint').textContent = template
      ? '插件实例使用固定端口和协议。换端口请从插件管理添加新实例。'
      : attached
      ? '正在共享。修改端口或协议前，请先关闭共享。'
      : {
          http: '普通网页选 HTTP。',
          https: '本机地址以 https:// 开头时选 HTTPS。',
          tcp: '数据库、代理等非网页服务选 TCP。',
        }[protocolInput.value] + '保存后仍需手动开启共享。'
  }
  protocolInput.onchange()
  const unit = $('[name=unit]')
  function showUnit() {
    const note = $('.unit-link')
    note.hidden = !unit.value
    note.textContent = unit.value.startsWith('orbit-local:')
      ? '已关联原有启动配置。保留此项可单独控制本机程序。'
      : '启停将控制系统服务 ' + unit.value + '。'
  }
  showUnit()
  unit.oninput = showUnit
  if (!attached && !template) work.paste(modal.querySelector('form'))
  let currentUnit = u
  portInput.oninput = () => {
    if (!s?.managed && unit.value === currentUnit) {
      currentUnit = +portInput.value === p ? u : listener(+portInput.value)?.unit || ''
      unit.value = currentUnit
      showUnit()
    }
  }
}
function confirmAction(action, s, granted = false) {
  const power = ['start', 'stop', 'restart'].includes(action)
  const impact =
    ['orbit-local:paseo', 'clash_verge_service'].includes(s.unit?.toLowerCase()) && ['stop', 'restart'].includes(action)
  const restriction = power && state.unitLocks?.[s.unit]
  const windowsPrompt = !!(
    restriction &&
    s.port &&
    state.canPrompt?.includes(s.unit) &&
    action !== 'restart'
  )
  if ((s.managed || localAdapter(s) || impact || windowsPrompt) && !granted)
    return programs.access(() => confirmAction(action, s, true))
  if (restriction && !windowsPrompt)
    return popup(
      '需要 Windows 权限',
      '<p>' +
        escapeText(restriction) +
        (action === 'restart' ? ' 需要重启时，请分别停止和启动。' : '') +
        '</p>',
    )
  const label = {
    stop: '停止服务',
    start: '启动服务',
    restart: '重启服务',
    remove: '移除服务',
    forget: '清除失效关联',
  }[action]
  const note =
    action === 'remove'
      ? '只从 Orbit 移除，不会停止或卸载应用。'
      : action === 'forget'
        ? '此操作只清除 Orbit 中的记录，不会修改当前 Serve 规则。'
        : s.managed
          ? '只会操作由 Orbit 启动的进程和子进程。停止前请保存工作。'
          : localAdapter(s)
            ? action === 'start'
              ? '使用已核对的原启动配置打开程序。'
              : s.unit === 'orbit-local:paseo'
                ? '会断开当前 Paseo 会话，未完成的工作可能中断。'
                : '将结束经过核验的程序进程，请先保存工作。' +
                  (s.unit === 'orbit-local:magpie' ? ' 关联的 Web 端口 3430 会一同停止。' : '')
            : s.unit?.toLowerCase() === 'clash_verge_service'
              ? '此操作针对 Clash Verge 的 Windows 服务，可能中断整台电脑的代理。启动后需由 Clash Verge 加载代理核心。'
              : '将操作系统服务 ' + s.unit + '，可能影响该服务的所有端口。现有共享保持不变。'
  popup(
    label,
    `<div class="preview">${tile(s.icon)}${escapeText(s.name)}${s.port ? ' · :' + s.port : ''}</div><p>${escapeText(note)}</p>
    ${windowsPrompt ? '<p class="hint">本机需要 Windows 管理员权限。提交后请在 Windows 主机上确认本次系统授权。</p>' : ''}
    ${impact ? '<label class="work-choice"><input required type="checkbox" name="impact">我已保存工作，确认可能中断当前连接</label>' : ''}`,
    windowsPrompt ? '在主机请求授权' : label,
    (f) =>
      change(action, s, label + '成功', s.port, undefined, {
        ...(impact ? { confirmImpact: f.has('impact') } : {}),
        ...(windowsPrompt ? { windowsPrompt: true } : {}),
      }),
    action === 'stop' || action === 'remove',
  )
}
function toggle(s, minutes = 0, selfOnly = false) {
  const m = mount(s.port),
    t = state.tail
  if (t.error) {
    toast(t.error, true)
    return
  }
  if (m) {
    if (owned(m))
      return change('unmount', s, '已关闭共享', s.port, undefined, { expectedExpiry: m.expires || 0 })
    if (m.dns !== t.dns) return toast('请切换回原 Tailscale 节点', true)
    return confirmAction('forget', s)
  }
  if ((state.magpieWeb && s.port === 3430) || (state.config.gateway && [3430, 9098].includes(s.port)))
    return settings('plugins', 'orbit-gateway')
  if (routeIndex.has(s.port)) {
    location.hash = 'tailscale'
    toast('外部共享仅供查看', false, 'lock')
    return
  }
  if (remoteIndex.has(s.remote))
    return toast('远程端口已占用，请在「更多选项」中更换端口', true)
  if (!listener(s.port)) return toast('端口尚未监听，请先启动服务', true)
  change('mount', s, '已创建规则，正在核验…', s.port, undefined, { minutes, selfOnly })
}
function details() {
  const items = {
    主机名: state.host,
    操作系统: state.metrics.os,
    运行时间: duration(),
    Tailscale: state.tail.online ? '已连接' : '未连接',
    'Tailscale IP': state.tail.ip,
    MagicDNS: state.tail.dns,
  }
  popup(
    '主机详情',
    Object.entries(items)
      .map(([k, v]) => `<div class="pair">${k}<b>${escapeText(v || '—')}</b></div>`)
      .join('') +
      '<p>' +
      escapeText(state.tail.error) +
      '</p>',
  )
}

function settings(tab = 'appearance', pluginID = '') {
  let tone = document.documentElement.dataset.sky
  let motion = scene.choice
  let weather = scene.weather
  const originalClicks = stardust.style
  let clicks = originalClicks
  let surface = document.documentElement.dataset.surface
  const choices = (key, items) =>
    Object.entries(items)
      .map(([k, label]) => `<button type="button" data-${key}-choice="${k}">${label}</button>`)
      .join('')
  popup(
    '设置',
    `
    ${preferences.layout()}
    <section class="pref-body" data-pref-view="appearance">
    <button type="button" class="pick" data-do="wardrobe">${icon('style')}界面风格 · ${typeof wardrobe !== 'undefined' ? escapeText(wardrobe.current()) : '原版'}${icon('arrow')}</button>
    <label>山景配色</label>
    <div class="palette">${Object.entries(palette)
      .map(
        ([k, v]) =>
          `<button type="button" data-tone="${k}"><canvas width="240" height="120"></canvas>${v}</button>`,
      )
      .join('')}</div>
    <label>界面材质</label>
    <div class="choices" role="group" aria-label="界面材质">${choices('surface', { glass: '液态玻璃', classic: '经典深色' })}</div>
    <label>动态效果</label>
    <div class="choices" role="group" aria-label="动态效果">${choices('motion', { full: '灵动', lite: '轻量', off: '静止' })}</div>
    <label>点击特效</label>
    <div class="choices" role="group" aria-label="点击特效">${choices('click', stardust.styles)}</div>
    <label>山间氛围</label>
    <div class="choices" role="group" aria-label="山间氛围">${choices('weather', { glow: '萤火', petals: '落樱', snow: '飘雪', clear: '晴空' })}</div>
    <p class="hint" id="scene-hint"></p>
    <label>远程省流<select name="lowBandwidth"><option value="0" ${lowBandwidth() ? '' : 'selected'}>关闭 · 流畅刷新</option><option value="1" ${lowBandwidth() ? 'selected' : ''}>开启 · 减少后台流量</option></select></label>
    <p class="hint">仅影响此浏览器。开启后，主界面自动刷新最快每 30 秒一次，工作台降低轮询频率。后台测速请在智能分流设置中单独调整。</p>
    ${work.preferences()}<label>自动刷新<select name="seconds">${[0, 5, 15, 30, 60].map((n) => `<option value="${n}" ${n === preferredInterval() ? 'selected' : ''}>${n ? n + ' 秒' : '关闭'}</option>`).join('')}</select></label>
    <details><summary>服务与网络说明</summary>
    <p>关联了系统服务或配置了托管程序才能启停。Tailscale 开关会立即在 Tailnet 内共享端口，访问范围遵循网络策略。请先为应用开启身份验证。</p>
    <p>HTTP 通过 HTTPS 反向代理，HTTPS 和 TCP 使用原始 TCP 转发。停止服务不会关闭共享。</p></details></section><section class="pref-body" data-pref-view="more" hidden></section></div>`,
    '保存设置',
    (f) => {
      if (preferences.submit()) return
      localStorage.orbitSky = tone
      localStorage.orbitMotion = motion
      localStorage.orbitWeather = weather
      localStorage.orbitClicks = clicks
      localStorage.orbitSurface = surface
      localStorage.orbitInterval = f.get('seconds')
      const wasSaving = lowBandwidth()
      localStorage.orbitLowBandwidth = f.get('lowBandwidth') === '1' ? '1' : '0'
      if (state) state.lowBandwidth = lowBandwidth()
      work.savePrefs(f)
      if (wasSaving !== lowBandwidth()) bench.bandwidthChanged()
      schedule()
      showTime()
      modal.close()
      render()
      toast('设置已保存')
    },
  )
  work.preferenceLinks()
  preferences.init(tab, pluginID)
  function preview() {
    setSky(tone)
    scene.apply(motion, weather)
    for (const b of modal.querySelectorAll('[data-tone]')) {
      b.classList.toggle('active', b.dataset.tone === tone)
      b.setAttribute('aria-pressed', b.dataset.tone === tone)
    }
    for (const b of modal.querySelectorAll('[data-motion-choice]'))
      b.setAttribute('aria-pressed', b.dataset.motionChoice === motion)
    glass.choose(surface)
    for (const b of modal.querySelectorAll('[data-surface-choice]'))
      b.setAttribute('aria-pressed', b.dataset.surfaceChoice === surface)
    stardust.choose(clicks)
    for (const b of modal.querySelectorAll('[data-click-choice]')) {
      b.setAttribute('aria-pressed', b.dataset.clickChoice === clicks)
      b.disabled = scene.reduced.matches || motion !== 'full'
    }
    for (const b of modal.querySelectorAll('[data-weather-choice]')) {
      b.setAttribute('aria-pressed', b.dataset.weatherChoice === weather)
      b.disabled = scene.reduced.matches || motion === 'off'
    }
    glass.handles()
    $('#scene-hint').textContent = scene.reduced.matches
      ? '系统已开启减少动态效果，当前保持静止。'
      : {
          full: '点天空召唤流星。连点三次 Orbit 标志触发流星雨。',
          lite: '降低动画帧率，关闭视差和交互粒子。',
          off: '山景和界面保持静止，数据仍会更新。',
        }[motion]
  }
  for (const b of modal.querySelectorAll('[data-tone]')) {
    scene.preview(b.querySelector('canvas'), b.dataset.tone === 'night')
    b.onclick = () => {
      tone = b.dataset.tone
      $('[name=autoSky]').checked = false
      wash(b, () => {
        if (modal.open && b.isConnected) preview()
      })
    }
  }
  for (const b of modal.querySelectorAll('[data-motion-choice]'))
    b.onclick = () => {
      motion = b.dataset.motionChoice
      preview()
    }
  for (const b of modal.querySelectorAll('[data-weather-choice]'))
    b.onclick = () => {
      weather = b.dataset.weatherChoice
      preview()
    }
  for (const b of modal.querySelectorAll('[data-click-choice]')) {
    b.onclick = () => {
      clicks = b.dataset.clickChoice
      preview()
      effects.sample(b, clicks)
    }
  }
  for (const b of modal.querySelectorAll('[data-surface-choice]')) {
    b.onclick = () => {
      surface = b.dataset.surfaceChoice
      preview()
    }
  }
  scene.reduced.addEventListener('change', preview)
  modal.addEventListener(
    'close',
    () => {
      scene.reduced.removeEventListener('change', preview)
      setSky(work.tone())
      scene.apply(localStorage.orbitMotion, localStorage.orbitWeather)
      stardust.choose(localStorage.orbitClicks || originalClicks)
      glass.choose(localStorage.orbitSurface)
      glass.handles()
    },
    { once: true },
  )
  preview()
}
function bind(s) {
  edit(s)
  $('details.advanced').open = true
  $('[name=unit]').focus()
}
function menuFor(s, el, power) {
  if (power && !s.unit && !s.managed) return work.manage(s)
  const running = ['running', 'starting'].includes(status(s))
  let ops =
    (s.unit || s.managed) && status(s) !== 'unknown'
      ? btn(
          running ? 'stop' : 'start',
          'power',
          running ? '停止服务' : '启动服务',
          running ? '停止服务' : '启动服务',
        ) + (running ? btn('restart', 'refresh', '重启服务', '重启服务') : '')
      : ''
  if (!power)
    ops =
      btn('edit', 'edit', '编辑服务', '编辑服务') +
      btn('copy', 'copy', '复制地址', '复制地址') +
      work.options(s) +
      ops +
      btn('remove', 'trash', '移除服务', '移除服务', 'red')
  menu.innerHTML = ops
  menu.dataset.port = s.port
  menu.hidden = false
  const pos = el.getBoundingClientRect()
  menu.style.left = Math.max(8, pos.right - menu.offsetWidth) + 'px'
  menu.style.top =
    Math.max(
      6,
      pos.bottom + menu.offsetHeight + 8 < innerHeight ? pos.bottom + 6 : pos.top - menu.offsetHeight - 6,
    ) + 'px'
  menu.querySelector('button')?.focus({ preventScroll: true })
}
async function copy(value, target) {
  let ok = false
  try {
    await navigator.clipboard.writeText(value)
    ok = true
  } catch {}
  const note = modal.open && modal.querySelector('.copyNote')
  if (note) {
    note.classList.toggle('bad', !ok)
    note.textContent = ok ? '已复制地址' : '复制失败，请检查浏览器权限'
  } else toast(ok ? '已复制 ' + value : '复制失败，请检查浏览器权限', !ok)
  if (ok && target) effects.copied(target)
  else effects.reject(target)
}
function newMount(preferred) {
  if (state.tail.error) return toast(state.tail.error, true)
  const opts = services().filter((s) => !mount(s.port) && !routeIndex.has(s.port))
  if (!opts.length) return edit()
  const selected = opts.find((s) => s.port === preferred)
  if (selected) opts.unshift(...opts.splice(opts.indexOf(selected), 1))
  popup(
    '共享端口',
    '<label>选择服务<select name="local">' +
      opts
        .map(
          (s) =>
            '<option value="' +
            s.port +
            '">' +
            escapeText(s.name) +
            ' · ' +
            s.port +
            ' → ' +
            s.remote +
            '</option>',
        )
        .join('') +
      '</select></label>' +
      work.durationInputs(0) +
      '<p>仅有权限的 Tailscale 成员可访问。请先为应用设置登录验证。</p>' +
      btn('add', 'plus', '添加其他服务', '添加其他服务', 'soft'),
    '确认共享',
    (f) => {
      modal.close()
      toggle(service(+f.get('local')), +f.get('minutes'), f.has('selfOnly'))
    },
  )
  work.linkDuration()
}
document.addEventListener('click', (e) => {
  const target = e.target.closest('[data-do]')
  const cmd = target?.dataset.do
  const p = Number(target?.closest('[data-port]')?.dataset.port),
    s = state && service(p)
  const closeExisting = !menu.hidden && +menu.dataset.port === p && menu.dataset.type === cmd
  menu.hidden = true
  if (
    e.target === modal &&
    (e.clientX < modal.getBoundingClientRect().left ||
      e.clientX > modal.getBoundingClientRect().right ||
      e.clientY < modal.getBoundingClientRect().top ||
      e.clientY > modal.getBoundingClientRect().bottom)
  )
    modal.close()
  if (!cmd || busy) return
  if (cmd === 'refresh') return refresh(true)
  if (!state) return toast('正在连接本机，请稍后再试')
  switch (cmd) {
    case 'close':
      return modal.close()
    case 'sort': {
      directory.sort(target.dataset.sort)
      $('.columns [data-sort="' + target.dataset.sort + '"]')?.focus({ preventScroll: true })
      return
    }
    case 'more-results':
      return directory.extend()
    case 'clear':
      query.value = ''
      $('#scope-select').value = 'all'
      unitFilter = 'all'
      if ($('#filter')) $('#filter').value = 'all'
      return render()
    case 'scenes':
      return scenes.show()
    case 'program':
      return programs.edit(s)
    case 'logs':
      return programs.logs(s)
    case 'diagnose':
      bench.takePort = p
      location.hash = 'diagnosis'
      return
    case 'portinfo':
      return programs.inspect(p)
    case 'pin':
      return work.pin(s)
    case 'move':
      return work.arrange(s)
    case 'lease':
      return work.lease(s)
    case 'check': {
      const row = target.closest('.row[data-remote]')
      if (!row) return work.probeDialog(s)
      const r = remoteIndex.get(+row.dataset.remote)
      if (!r || r.local !== p) return toast('共享已变化，请刷新', true)
      return work.probeDialog(s, undefined, owned(mount(p)) === r && s ? null : r)
    }
    case 'wardrobe':
      if (typeof wardrobe === 'undefined') return toast('界面样式未加载，请刷新', true)
      if (modal.open) {
        modal.addEventListener('close', () => wardrobe.show(), { once: true })
        modal.close()
        return
      }
      return wardrobe.show()
    case 'settings':
      return target.dataset.preference ? settings('plugins',target.dataset.preference) : settings()
    case 'cinema':
      return cinema.toggle()
    case 'quick':
      return quick.show()
    case 'trend':
      return trends.show(target.dataset.metric)
    case 'host':
      return details()
    case 'ip':
      return copy(state.tail.ip, target)
    case 'network':
      location.hash = 'tailscale'
      return
    case 'gateway':
      return settings('plugins', 'orbit-gateway')
    case 'inspect':
      return atlas.inspect(s)
    case 'prev':
      return atlas.paginate(-1)
    case 'next':
      return atlas.paginate(1)
    case 'atlas':
    case 'list':
      view = localStorage.orbitView = cmd
      return render()
    case 'newmount':
      return newMount()
    case 'add':
      return edit()
    case 'pick':
      return edit(null, listener(p))
    case 'bind':
      return bind(s)
    case 'edit':
      return edit(s)
    case 'toggle':
      if (s) return toggle(s)
      return
    case 'copy':
      return copy(copyAddress(s), target)
    case 'remote':
      return copy(
        address(remoteIndex.get(Number(target.closest('[data-remote]').dataset.remote))),
        target,
      )
    case 'more':
    case 'power':
      menu.dataset.type = cmd
      if (!closeExisting && s) menuFor(s, target, cmd === 'power')
      return
    case 'start':
    case 'stop':
    case 'restart':
    case 'remove': {
      const u = target.closest('[data-unit]')?.dataset.unit
      if (u) {
        const registered = services().find(v=>v.unit===u)
        return confirmAction(cmd,registered || { name: u, port: 0, unit: u, icon: 'server' })
      }
      if (s) confirmAction(cmd, s)
    }
  }
})
query.oninput = () => {
  render()
  effects.search()
}
document.addEventListener('keydown', (e) => {
  if (e.key === 'Escape' && !menu.hidden) {
    menu.hidden = true
    $('.card[data-port="' + menu.dataset.port + '"] .more')?.focus({ preventScroll: true })
  }
  if (!menu.hidden && ['ArrowDown', 'ArrowUp'].includes(e.key)) {
    e.preventDefault()
    const buttons = [...menu.querySelectorAll('button')]
    const step = e.key === 'ArrowDown' ? 1 : -1
    buttons[(buttons.indexOf(document.activeElement) + buttons.length + step) % buttons.length]?.focus()
    return
  }
  if (
    e.key === '/' &&
    bench.has(page) &&
    !modal.open &&
    !e.target.closest('input,textarea,select,[contenteditable]')
  ) {
    const f = $('#desk-root input[type=search]')
    if (f) {
      e.preventDefault()
      f.focus()
    }
    return
  }
  if (e.key === '/' && !bench.has(page) && !modal.open && document.activeElement !== query) {
    e.preventDefault()
    query.focus()
  }
})
window.addEventListener('scroll', () => (menu.hidden = true))
window.addEventListener('resize', () => (menu.hidden = true))
function resumeRefresh() {
  if (document.hidden || !interval()) return stopRefresh()
  if (!busy && !modal.open) refresh()
  else schedule()
}
document.addEventListener('visibilitychange', resumeRefresh)
window.addEventListener('pagehide', stopRefresh)
window.addEventListener('pageshow', (event) => {
  if (event.persisted) resumeRefresh()
})
window.addEventListener('storage', (event) => {
  if (event.key !== 'orbitInterval' && event.key !== 'orbitLowBandwidth') return
  if (event.key === 'orbitLowBandwidth' && state) {
    state.lowBandwidth = lowBandwidth()
    bench.bandwidthChanged()
  }
  schedule()
  if (state) showTime()
})
if (typeof wardrobe !== 'undefined') wardrobe.init()
navigate()
refresh()
