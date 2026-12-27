const work = (() => {
  const readList = (key) => {
    try {
      const ids = JSON.parse(localStorage[key] || '[]')
      return Array.isArray(ids) ? ids.filter(Number.isInteger) : []
    } catch {
      return []
    }
  }
  let pins = new Set(readList('orbitPins')),
    order = readList('orbitOrder')
  function sorted(items) {
    if (!pins.size && !order.length) return items
    const rank = new Map(order.map((n, i) => [n, i]))
    return [...items].sort(
      (a, b) =>
        Number(pins.has(b.port)) - Number(pins.has(a.port)) ||
        (rank.get(a.port) ?? Infinity) - (rank.get(b.port) ?? Infinity),
    )
  }
  function remember() {
    localStorage.orbitPins = JSON.stringify([...pins])
    localStorage.orbitOrder = JSON.stringify(order)
    directory.reset()
  }
  function pin(s) {
    if (pins.has(s.port)) pins.delete(s.port)
    else pins.add(s.port)
    remember()
  }
  function pinMark(s) {
    return pins.has(s.port) ? '<i class="pinned" title="已置顶">' + icon('pin', 14) + '</i>' : ''
  }
  function movePrefs(previous, next) {
    if (pins.delete(previous) && next) pins.add(next)
    order = order.map((n) => (n === previous ? next : n)).filter(Boolean)
    remember()
  }
  function arrange(s) {
    const list = sorted(services()).filter((item) => pins.has(item.port) === pins.has(s.port))
    popup(
      '调整位置',
      '<p>' +
        escapeText(s.name) +
        ' · ' +
        (pins.has(s.port) ? '已置顶' : '普通服务') +
        '</p><label>移至<select name="place">' +
        list
          .map(
            (item, i) =>
              '<option value="' +
              i +
              '" ' +
              (item.port === s.port ? 'selected' : '') +
              '>第 ' +
              (i + 1) +
              ' 位 · ' +
              escapeText(item.name) +
              '</option>',
          )
          .join('') +
        '</select></label><p class="hint">只改变这台浏览器的默认顺序。</p>',
      '保存顺序',
      (f) => {
        list.splice(
          list.findIndex((item) => item.port === s.port),
          1,
        )
        list.splice(+f.get('place'), 0, s)
        order = [
          ...list,
          ...sorted(services()).filter((item) => pins.has(item.port) !== pins.has(s.port)),
        ].map((item) => item.port)
        modal.close()
        remember()
      },
    )
  }
  function options(s) {
    const m = mount(s.port),
      active = owned(m)
    const item = (cmd, img, label) => btn(cmd, img, label, label)
    return (
      item('pin', 'pin', pins.has(s.port) ? '取消置顶' : '置顶') +
      item('move', 'sort', '调整位置') +
      item('portinfo', 'monitor', '端口详情') +
      item('diagnose', 'alert', '诊断服务') +
      (!s.unit ? item('program', 'code', s.managed ? '启动配置' : '托管程序') : '') +
      (s.managed ? item('logs', 'list', '运行日志') : '') +
      (active
        ? item('check', 'link', '检查共享') + item('lease', 'clock', '修改共享时长')
        : !m && !routeIndex.has(s.port)
          ? item('lease', 'clock', '临时共享')
          : '')
    )
  }
  function manage(s) {
    popup(
      '设置启停方式',
      '<p>' +
        escapeText(s.name) +
        ' · 目前只监测端口。要控制已有的系统服务，请关联服务名。要由 Orbit 启动程序，请配置可执行文件。</p><div class="work-links" data-port="' +
        s.port +
        '">' +
        btn('bind', 'server', '关联系统服务', '关联系统服务', 'soft') +
        btn('program', 'code', '托管程序', '托管程序', 'soft') +
        '</div><p class="hint">不会接管已经运行的独立进程。</p>',
    )
  }
  document.addEventListener('contextmenu', (e) => {
    const row = e.target.closest('.card[data-port]')
    if (!row || busy || modal.open || e.target.closest('a') || getSelection()?.toString()) return
    const s = service(+row.dataset.port)
    if (!s) return
    e.preventDefault()
    const remote = address(mappedRoute(s.port))
    menu.innerHTML = [
      ['本机地址', local(s)],
      ['本机端口', String(s.port)],
      ['共享地址', remote],
    ]
      .filter(([, value]) => value)
      .map(
        ([name, value]) =>
          '<button type="button" data-copy="' +
          escapeText(value) +
          '">' +
          icon('copy') +
          '复制' +
          name +
          '</button>',
      )
      .join('')
    menu.dataset.type = 'addresses'
    menu.dataset.port = s.port
    menu.hidden = false
    menu.style.left = Math.max(5, Math.min(innerWidth - menu.offsetWidth - 6, e.clientX)) + 'px'
    menu.style.top = Math.max(5, Math.min(innerHeight - menu.offsetHeight - 6, e.clientY)) + 'px'
    for (const b of menu.querySelectorAll('button'))
      b.onclick = () => copy(b.dataset.copy, row.querySelector('.local'))
    menu.firstElementChild.focus({ preventScroll: true })
  })
  function paste(form) {
    form.addEventListener('paste', (e) => {
      if (!['name', 'port', 'path'].includes(e.target.name)) return
      const raw = e.clipboardData.getData('text').trim()
      if (!/^(?:https?:\/\/)?(?:localhost|127\.0\.0\.1|\[::1\])(?=[:/?#]|$)/i.test(raw)) return
      e.preventDefault()
      try {
        const url = new URL(/^https?:\/\//i.test(raw) ? raw : 'http://' + raw)
        if (
          !['localhost', '127.0.0.1', '[::1]'].includes(url.hostname) ||
          url.username ||
          url.password ||
          url.pathname.startsWith('//')
        )
          throw Error()
        const f = form.elements,
          port = Number(url.port || (url.protocol === 'https:' ? 443 : 80))
        if (!port || port === Number(location.port)) throw Error()
        f.port.value = port
        f.protocol.value = url.protocol.slice(0, -1)
        f.path.value =
          url.pathname === '/' && !url.search && !url.hash ? '' : url.pathname + url.search + url.hash
        const process = listener(port)?.process?.replace(/\.exe$/i, '')
        if (!f.namedItem('name').value.trim()) {
          f.namedItem('name').value = (process || '本机服务 ' + port).slice(0, 32)
          f.namedItem('name').setCustomValidity('')
          const key = Object.keys(marks).find((k) => process?.toLowerCase().includes(k))
          f.icon.value = key || 'globe'
        }
        f.port.oninput()
        f.protocol.onchange()
        $('#hint').textContent =
          '已识别本机地址。' +
          (url.search || url.hash ? '保存前请检查路径中是否有令牌或密码。' : '请核对名称和端口。')
      } catch {
        $('#hint').textContent = '无法识别该地址，请检查本机端口和路径。'
      }
    })
  }
  const checks = new Map()
  const key = (m) =>
    [m.dns, m.local, m.remote, m.guard, m.tcp, service(m.local)?.path].join('/')
  const externalKey = (r) => ['external', r.local, r.remote, r.simple, address(r)].join('/')
  const canCheck = (r) => r?.url && r.local && !r.tcp && !state.preview
  const lifetime = (m) =>
    m.expires
      ? new Date(m.expires * 1000).toLocaleString('zh-CN', {
          month: 'numeric',
          day: 'numeric',
          hour: '2-digit',
          minute: '2-digit',
          hour12: false,
        }) + ' 到期'
      : m.guard
        ? '随 Orbit 运行'
        : '长期'
  function durationInputs(minutes, renew = false) {
    return (
      '<label>共享时长<select name="minutes">' +
      [
        [30, '30 分钟'],
        [120, '2 小时'],
        [1440, '1 天'],
        [0, '长期'],
      ]
        .map(
          ([n, t]) =>
            '<option value="' + n + '" ' + (n === minutes ? 'selected' : '') + '>' + t + '</option>',
        )
        .join('') +
      '</select></label>' +
      (renew
        ? ''
        : '<label class="work-choice" id="own-only"><input type="checkbox" name="selfOnly">仅本机所属的 Tailscale 账号可访问</label>') +
      '<p class="hint" id="duration-tip"></p>'
    )
  }
  function linkDuration(s) {
    const form = modal.querySelector('form'),
      f = form.elements
    const update = () => {
      const svc = s || service(+f.local.value)
      const hide = svc?.protocol !== 'http'
      if (f.selfOnly) {
        $('#own-only').hidden = hide
        f.selfOnly.disabled = hide
        if (f.selfOnly.dataset.port !== String(svc?.port)) {
          f.selfOnly.dataset.port = svc?.port
          const id = state.processes?.[svc?.port]?.toolID
          f.selfOnly.checked = !!id && id !== 'ai' && !hide
        }
      }
      $('#duration-tip').textContent =
        (+f.minutes.value ? '从现在起计时，退出 Orbit 后会在下次启动时补关。' : '') +
        (!hide && f.selfOnly
          ? f.selfOnly.checked
            ? '仅本人模式使用独立转发入口，正常退出 Orbit 时会撤销共享。'
            : '按 Tailnet 权限开放。请先确认应用已设置身份验证。'
          : '')
    }
    for (const el of [f.local, f.minutes, f.selfOnly]) if (el) el.onchange = update
    update()
  }
  function lease(s) {
    const m = mount(s.port)
    popup(
      m ? '修改共享时长' : '临时共享',
      '<p>' +
        escapeText(s.name) +
        ' · ' +
        s.port +
        ' → ' +
        s.remote +
        (m ? ' · ' + lifetime(m) : '') +
        '</p>' +
        durationInputs(30, !!m),
      m ? '更新时间' : '开始共享',
      (f) => {
        const minutes = +f.get('minutes')
        if (m)
          return change('renew', s, '已更新共享时长', s.port, undefined, {
            minutes,
            expectedExpiry: m.expires || 0,
          })
        modal.close()
        toggle(s, minutes, f.has('selfOnly'))
      },
    )
    linkDuration(s)
  }
  const labels = {
    ok: '已响应',
    auth: '需授权',
    host: '域名被拒',
    redirect: '网页跳转',
    tcp: '仅核对规则',
    partial: '部分核验',
    error: '检查失败',
    pending: '检查中',
  }
  const label = (result) => labels[result?.state] || '未核验'
  const failed = (result) => result?.state === 'host' || result?.state === 'error'
  function symbol(result) {
    if (failed(result)) return 'alert'
    if (result?.state === 'ok') return 'check'
    if (result?.state === 'auth') return 'lock'
    if (result?.state === 'redirect' || result?.state === 'tcp') return 'link'
    return 'clock'
  }
  function badge(m) {
    const result = checks.size ? checks.get(key(m)) : undefined
    const ok = result?.state === 'ok'
    const text = ok && m.expires ? remaining(m) : ok && m.guard ? '仅本人' : label(result)
    return btn(
      'check',
      ok && m.guard ? 'lock' : ok && m.expires ? 'clock' : symbol(result),
      (result?.message || '检查共享') + ' · ' + lifetime(m),
      text,
      'share-info' + (ok ? '' : ' warn'),
    )
  }
  function remaining(m) {
    const min = Math.ceil((m.expires - Date.now() / 1000) / 60)
    return min <= 0
      ? '待关闭'
      : min >= 60
        ? Math.floor(min / 60) + '时' + (min % 60 || '') + (min % 60 ? '分' : '')
        : min + '分钟'
  }
  function route(m) {
    const result = checks.size ? checks.get(key(m)) : undefined
    return (
      '<span class="share-actions">' +
      btn('check', symbol(result), result?.message || '检查共享入口', label(result), 'soft') +
      btn(
        'lease',
        'clock',
        '修改共享时长',
        m.expires ? remaining(m) : m.guard ? '随 Orbit' : '长期',
        'soft',
      ) +
      '</span>'
    )
  }
  function externalRoute(r) {
    if (!canCheck(r)) return ''
    const result = checks.size ? checks.get(externalKey(r)) : undefined
    const noListener = !state.warning && !listener(r.local) && !result
    return (
      '<span class="share-actions">' +
      btn(
        'check',
        result ? symbol(result) : noListener ? 'alert' : 'link',
        noListener ? '未发现本机监听，点击核实 HTTPS 入口' : (r.gateway ? '检查仅本人入口 · ' : '只读检查外部共享 · ') + label(result),
        result ? label(result) : noListener ? '未监听' : '检查',
        'soft',
      ) +
      '</span>'
    )
  }
  async function check(s, quiet = false, external) {
    const m = external ? null : mount(s?.port)
    const r = external || owned(m)
    if (!r || (external && !canCheck(r))) {
      if (!quiet) toast('尚未核实共享规则，请刷新后重新检查', true)
      return
    }
    const id = external ? externalKey(r) : key(m)
    // Opening the details during an automatic check should share its request.
    // Only the most recent caller may publish the result to the current UI.
    const inFlight = checks.get(id)?.request
    const request = inFlight || api(
      external ? 'probe?remote=' + r.remote + '&port=' + r.local : 'probe?port=' + r.local,
    )
    const ticket = { state: 'pending', at: Date.now(), request }
    checks.set(id, ticket)
    if (!inFlight) render()
    let result
    try {
      result = await request
      if (result.state === 'ok' && !(result.code >= 200 && result.code < 300))
        result = { ...result, state: 'partial', message: '网页响应未能确认' }
    } catch (e) {
      result = { state: 'error', message: e.message }
    }
    if (checks.get(id) !== ticket) {
      if (!quiet && !checks.has(id)) toast('共享已变化，尚未核验，请刷新后重新检查', true)
      return
    }
    const current = external ? remoteIndex.get(r.remote) : mount(r.local)
    if (
      external
        ? !canCheck(current) || externalKey(current) !== id || owned(mount(r.local)) === current
        : !owned(current) || key(current) !== id
    ) {
      checks.delete(id)
      if (!quiet) toast('共享已变化，尚未核验，请刷新后重新检查', true)
      return
    }
    result.at = Date.now()
    checks.set(id, result)
    render()
    if (!quiet) {
      const bad = failed(result)
      toast(
        (m?.guard ? '仅本人 · ' : '') + '本机自测 · ' + result.message,
        bad,
        bad || result.state === 'ok' ? '' : symbol(result),
      )
      if (bad && !modal.open && !external) probeDialog(s, result)
    }
    return result
  }
  async function probeDialog(s, existing, external) {
    const m = external ? null : mount(s?.port)
    const r = external || owned(m)
    if (!r || (external && !canCheck(r))) return toast('共享状态已变化，请刷新', true)
    const url = address(r)
    popup(
      '检查共享',
      '<div class="inspect" data-port="' +
        r.local +
        '"><div class="pair">' +
        escapeText(s?.name || '本机端口 ' + r.local) +
        '<b>' +
        (r.gateway ? '仅本人' : external ? '外部只读' : lifetime(m)) +
        '</b></div><p class="work-url">' +
        escapeText(url) +
        '</p><p id="probe-status" role="status">正在核对规则和入口…</p><div class="work-links">' +
        btn('remote-address', 'copy', '复制共享地址', '复制地址', 'soft') +
        (r.url ? link(url, '打开共享网页', '打开网页', 'soft') : '') +
        (external ? '' : btn('lease', 'clock', '修改共享时长', '修改时长', 'soft')) +
        '</div><p class="hint">' +
        (m?.guard ? '仅限本机所属账号，正常退出 Orbit 时撤销。' : '') +
        '本机自测无法验证其他设备的 Tailscale 访问权限（ACL）或应用登录状态，请在目标设备打开确认。' +
        '</p>' +
        (external ? '' : '<div id="guard-action"></div>') +
        '<div class="copyNote"></div></div>',
    )
    const output = $('#probe-status')
    $('[data-do=remote-address]').onclick = (e) => copy(url, e.currentTarget)
    const result = existing || (await check(s, true, external))
    if (!output.isConnected) return
    if (!result) {
      output.textContent = '规则已变化，请重新检查。'
      return
    }
    output.textContent =
      '本机自测 · ' +
      label(result) +
      ' · ' +
      (result.code ? 'HTTP ' + result.code + ' · ' : '') +
      result.message
    if (m && !m.tcp && !m.guard) {
      const repair = result.state === 'host'
      $('#guard-action').innerHTML =
        '<button type="button" class="soft">' +
        (repair ? '修复域名并限制为仅本人' : '改为仅本人可访问') +
        '</button><p class="hint">使用独立的本机转发入口，正常退出 Orbit 时撤销。恢复原模式请关闭共享再重新开启。</p>'
      $('#guard-action button').onclick = () =>
        change(repair ? 'repair' : 'restrict', s, '正在核验仅本人入口')
    }
  }
  let prior
  function sample(first) {
    const current = {
      disk: state.metrics.disk >= 90,
      online: state.tail.online,
      active: new Set(
        services()
          .filter((s) => status(s) === 'running')
          .map((s) => s.port),
      ),
    }
    if (!first && prior && localStorage.orbitAlerts === '1') {
      if (current.disk && !prior.disk) toast('磁盘使用率已达 90%', true)
      if (!current.online && prior.online) toast('Tailscale 已断开', true)
      const lost = services().filter((s) => prior.active.has(s.port) && status(s) === 'stopped')
      if (lost.length && !busy)
        toast(
          lost
            .slice(0, 2)
            .map((s) => s.name)
            .join('、') +
            (lost.length > 2 ? ' 等 ' + lost.length + ' 个服务' : '') +
            ' 已停止或失去监听',
          true,
        )
    }
    prior = current
    if (checks.size) {
      const valid = new Set((state.config.mounts || []).filter((m) => owned(m)).map(key))
      for (const r of routes())
        if (canCheck(r) && owned(mount(r.local)) !== r) valid.add(externalKey(r))
      const cutoff = Date.now() - 120000
      for (const [k, v] of checks) if (!valid.has(k) || v.at < cutoff) checks.delete(k)
    }
    if (
      localStorage.orbitAutoSky === '1' &&
      !modal.open &&
      tone() !== document.documentElement.dataset.sky
    )
      setSky(tone())
  }
  function tone() {
    if (localStorage.orbitAutoSky !== '1') return localStorage.orbitSky
    const hour = new Date().getHours()
    return hour < 6 || hour >= 20 ? 'night' : hour < 9 ? 'rose' : hour < 17 ? 'blue' : 'dusk'
  }
  function preferences() {
    return (
      '<details class="more-prefs"><summary>日夜配色、提醒与服务备份</summary>' +
      '<label class="work-choice"><input name="autoSky" type="checkbox" ' +
      (localStorage.orbitAutoSky === '1' ? 'checked' : '') +
      '>自动切换日夜配色</label>' +
      '<label class="work-choice"><input name="alerts" type="checkbox" ' +
      (localStorage.orbitAlerts === '1' ? 'checked' : '') +
      '>页面内提醒服务中断、掉线和磁盘不足</label>' +
      '<p class="hint">随页面刷新检查。' +
      (state.desktop?.hotkey
        ? '全局启动器 · ' + escapeText(state.desktop.hotkey)
        : '快捷指令 · Ctrl K') +
      '</p>' +
      '<div class="work-links"><button type="button" id="backup-out" class="soft">导出服务</button><button type="button" id="backup-in" class="soft">导入服务</button></div><input type="file" id="backup-file" hidden accept=".json"><p class="hint">只备份名称、图标、地址和打开路径。文件可能包含路径中的敏感信息，请妥善保管。</p></details>'
    )
  }
  function savePrefs(f) {
    localStorage.orbitAutoSky = f.has('autoSky') ? '1' : '0'
    localStorage.orbitAlerts = f.has('alerts') ? '1' : '0'
  }
  function preferenceLinks() {
    const file = $('#backup-file')
    $('#backup-out').onclick = () => {
      const data = services().map(({ name, icon, port, protocol, remote, path }) => ({
        name,
        icon,
        port,
        protocol,
        remote,
        path,
      }))
      const link = document.createElement('a')
      link.href = URL.createObjectURL(
        new Blob([JSON.stringify({ orbit: 1, services: data }, null, 2)], { type: 'application/json' }),
      )
      link.download = 'orbit-services.json'
      link.click()
      setTimeout(() => URL.revokeObjectURL(link.href), 3000)
    }
    $('#backup-in').onclick = () => file.click()
    file.onchange = async () => {
      const f = file.files[0]
      file.value = ''
      if (!f) return
      try {
        if (f.size > 1e6) throw Error('文件过大')
        const data = JSON.parse(await f.text())
        if (data.orbit !== 1 || !Array.isArray(data.services) || data.services.length > 500)
          throw Error('请选择 Orbit 导出的服务文件')
        const list = data.services
          .filter((s) => !service(s.port))
          .map(({ name, icon, port, protocol, remote, path }) => ({
            name,
            icon,
            port,
            protocol,
            remote,
            path,
          }))
        if (!list.length) throw Error('没有新端口可导入')
        if (!file.isConnected) return
        modal.close()
        popup(
          '导入服务',
          '<p>将新增 ' +
            list.length +
            ' 个服务，跳过 ' +
            (data.services.length - list.length) +
            ' 个已添加端口。不会启动程序或共享端口。</p><p class="work-url">' +
            list
              .slice(0, 8)
              .map((s) => escapeText(s.name) + ' · ' + escapeText(s.port))
              .join('<br>') +
            '</p>',
          '确认导入',
          () => change('import', {}, '已导入服务', 0, undefined, { import: list }),
        )
      } catch (e) {
        toast(e instanceof SyntaxError ? '文件格式不正确' : e.message, true)
      }
    }
  }
  return {
    preferences,
    preferenceLinks,
    savePrefs,
    tone,
    sample,
    sorted,
    pin,
    pinMark,
    movePrefs,
    arrange,
    options,
    manage,
    paste,
    durationInputs,
    linkDuration,
    lease,
    check,
    probeDialog,
    badge,
    route,
    externalRoute,
  }
})()
