// Shared by the Orbit workbench and the restricted phone page. The latter has
// its own API credentials and cannot reach configuration routes on the server.
const fleet = (() => {
  const mobile = document.body.classList.contains('fleet-mobile')
  const labels = {
    wake: '唤醒',
    lock: '锁屏',
    shutdown: '关机',
    restart: '重启',
    sleep: '睡眠',
    schedule: '定时关机',
    cancel: '取消定时关机',
    run: '启动场景',
  }
  const week = ['日', '一', '二', '三', '四', '五', '六']
  const esc = (s) => escapeText(s)
  const attr = (on) => (on ? 'checked' : '')
  const clock = (seconds) =>
    new Date(seconds * 1000).toLocaleString('zh-CN', {
      month: 'numeric',
      day: 'numeric',
      hour: '2-digit',
      minute: '2-digit',
      hour12: false,
    })
  let host, controller, timer, data, pending, nodes
  const request = (path, body) => api('fleet' + path, body, controller.signal)
  const button = (action, text, glyph, cls = '', name = text) =>
    `<button type="button" data-fleet="${action}" class="${cls}" title="${esc(name)}" aria-label="${esc(name)}">${glyph ? icon(glyph, 16) : ''}${esc(text)}</button>`

  function show(root) {
    hide()
    host = root
    host.classList.add('fleet')
    controller = new AbortController()
    host.addEventListener('click', click, { signal: controller.signal })
    document.addEventListener('visibilitychange', poll, { signal: controller.signal })
    schedulePoll()
    return refresh()
  }
  function schedulePoll() {
    clearTimeout(timer)
    if (!document.hidden) timer = setTimeout(poll, !mobile && state?.lowBandwidth ? 60000 : 15000)
  }
  function poll() {
    schedulePoll()
    if (document.hidden || modal.open || data?.locked) return
    refresh()
    if (nodes && !nodes.busy) loadNodes()
  }
  function clearNodes() {
    nodes?.loading?.abort()
    nodes = null
  }
  function hide() {
    clearNodes()
    controller?.abort()
    clearTimeout(timer)
    host = data = pending = null
  }
  async function refresh(force = false) {
    if (!host) return
    if (pending) {
      if (!force) return pending
      const current = host
      await pending
      if (host !== current) return
    }
    const localHost = host
    const signal = controller.signal
    pending = request('')
      .then((next) => {
        if (signal.aborted) return
        if (
          !force &&
          JSON.stringify(next) === JSON.stringify(data) &&
          !localHost.querySelector('.fleet-retry')
        )
          return
        data = next
        paint()
      })
      .catch((e) => {
        if (signal.aborted) return
        if (mobile && e.message.includes('密钥')) return fleetSignIn(e.message)
        const existing = localHost.querySelector('.fleet-retry')
        if (!existing)
          localHost.insertAdjacentHTML(
            'afterbegin',
            `<div class="fleet-retry" role="alert">${esc(e.message)} ${button('refresh', '重试', 'refresh', 'soft')}</div>`,
          )
      })
      .finally(() => {
        if (!signal.aborted) pending = null
      })
    return pending
  }
  function access(fn) {
    if (mobile || !data?.locked) return fn()
    const activeHost = host
    return programs.access(async () => {
      if (activeHost !== host) return
      await refresh(true)
      if (activeHost === host && !data?.locked) return fn()
    })
  }

  function row(d) {
    const status =
      d.state === 'online'
        ? '可达'
        : d.state === 'unreachable'
          ? '未响应'
          : d.rdp || d.dev || d.paired
            ? '待检测'
            : '仅唤醒'
    const ready = (title, port, on) =>
      port
        ? `<span class="fleet-port ${on ? 'is-up' : ''}" title="${title} · TCP ${port}"><i></i>${title} <small>${port} · ${on ? '就绪' : d.checked ? '未响应' : '待检测'}</small></span>`
        : ''
    const time = d.at
      ? `<span class="fleet-schedule">${icon('clock', 14)}${esc(repeat(d.days))} ${esc(d.at)}</span>`
      : ''
    const metrics = d.info?.metrics
    const info = metrics
      ? `<span class="fleet-meters">CPU ${Math.round(metrics.cpu)}%　内存 ${Math.round(metrics.memory)}%　磁盘 ${Math.round(metrics.disk)}%</span>`
      : d.paired
        ? '<span>受控端未连接</span>'
        : ''
    return `<article class="fleet-row" data-id="${esc(d.id)}">
      <div class="fleet-device">
        <span class="fleet-pc ${d.state === 'online' ? 'is-up' : ''}">${icon('monitor', 23)}</span>
        <span><strong>${esc(d.name)}</strong><small>${esc(d.ip)}</small></span>
      </div>
      <div class="fleet-health">
        <div><span class="fleet-status ${d.state === 'online' ? 'is-up' : ''}">${status}</span>
        ${ready('远程桌面', d.rdp, d.rdpOpen)}${ready('开发', d.dev, d.devOpen)}${time}</div>
        <div>${info}${d.checked ? `<span>${clock(d.checked)} 检测</span>` : ''}</div>
        ${d.info?.pending ? `<small class="fleet-warning">${clock(d.info.pending)} 关机</small>` : ''}
      </div>
      <div class="fleet-buttons">
        ${d.canWake ? button('wake', '唤醒', 'power', 'soft') : ''}
        ${d.info ? button('control', '操作', 'chevron', 'soft') : ''}
        ${d.rdp || d.dev || d.paired ? button('check', '', 'refresh', 'fleet-icon', '检测 ' + d.name) : ''}
        ${mobile ? '' : button('edit', '', 'edit', 'fleet-icon', '编辑 ' + d.name)}
      </div>
    </article>`
  }
  function repeat(days = []) {
    const sorted = [...days].sort((a, b) => (a || 7) - (b || 7))
    return sorted.length === 7
      ? '每天'
      : sorted.join('') === '12345'
        ? '工作日'
        : '周' + sorted.map((n) => week[n]).join('、')
  }
  function paint() {
    if (data.locked) clearNodes()
    const list = data.devices || []
    const active = document.activeElement?.closest('[data-fleet]')
    const uid = active?.closest('[data-id]')?.dataset.id
    const focus = active && host.contains(active) ? active.dataset.fleet : null
    const count = list.filter((d) => d.state === 'online').length
    const empty = (
      title,
      note,
      action,
    ) => `<div class="fleet-empty"><span class="fleet-orbit">${icon('monitor', 37)}</span>
       <div><strong>${title}</strong><p>${note}</p></div>${action}</div>`
    const body = data.locked
      ? empty(
          '查看我的设备',
          '验证本机权限后，即可添加电脑、安排唤醒和检查连接。',
          button('unlock', '验证权限', 'lock', 'primary'),
        )
      : list.length
        ? list.map(row).join('')
        : empty(
            '还没有设备',
            mobile
              ? '在电脑端添加后即可在这里操作。'
              : '填入你知道的设备地址，检查服务是否就绪。添加网卡地址后还能远程唤醒。',
            mobile ? '' : button('add', '添加设备', 'plus', 'primary'),
          )
    const actions = mobile
      ? button('logout', '退出', 'lock', 'fleet-quiet')
      : data.locked
        ? ''
        : [
            button('nodes', nodes ? '收起跨设备服务' : '跨设备服务', 'monitor', 'soft'),
            button('mobile', data.mobile ? '手机入口已启用' : '手机入口', 'link', 'fleet-quiet'),
            state.platform === 'windows'
              ? button(
                  'receiver',
                  data.receiver ? '受控端已启用' : '允许远程控制',
                  'monitor',
                  'fleet-quiet',
                )
              : '',
            list.length ? button('add', '添加设备', 'plus', 'primary') : '',
          ].join('')
    host.innerHTML = `<div class="fleet-heading"><h2>我的设备 ${list.length ? `<small>${count} / ${list.length} 可达</small>` : ''}</h2><div>${actions}</div></div>
      ${data.warning ? `<p class="fleet-warning" role="alert">${esc(data.warning)}</p>` : ''}
      ${data.pending ? `<p class="fleet-warning">本机将在 ${clock(data.pending)} 关机 ${button('cancel', '取消关机', 'close', 'soft')}</p>` : ''}
      ${nodes ? '<section class="fleet-nodes" aria-label="跨设备服务"></section>' : ''}
      <div class="fleet-list">${body}</div>
      ${list.length ? `<p class="fleet-note">只检测已设置的端口。未响应时，设备可能仍在运行。${list.some((d) => d.at) ? '定时唤醒按控制端时间 ' + esc(data.zone) + ' 执行。' : ''}</p>` : ''}
      ${
        data.events?.length
          ? `<div class="fleet-history"><h3>最近动态</h3>${data.events
              .slice(0, 12)
              .map(
                (v) =>
                  `<div><time>${clock(Date.parse(v.time) / 1000)}</time><span>${esc(v.text)}</span></div>`,
              )
              .join('')}</div>`
          : ''
      }`
    if (nodes) paintNodes()
    if (focus) {
      const parent = uid ? host.querySelector(`[data-id="${CSS.escape(uid)}"]`) : host
      parent?.querySelector(`[data-fleet="${focus}"]`)?.focus({ preventScroll: true })
    }
  }
  async function click(e) {
    const b = e.target.closest('[data-fleet]')
    if (!b || b.disabled) return
    const id = b.closest('[data-id]')?.dataset.id
    const d = data?.devices?.find((item) => item.id === id)
    const action = b.dataset.fleet
    b.disabled = true
    try {
      if (!mobile && !data.locked && action.startsWith('node')) await nodeClick(action, b)
      else if (action === 'refresh') await refresh(true)
      else if (action === 'unlock') await access(() => {})
      else if (action === 'logout') fleetSignIn()
      else if (action === 'add' || action === 'edit') edit(d)
      else if (action === 'check') {
        await request('/check', { id })
        await refresh(true)
      } else if (action === 'wake') {
        const cmd = { id, action }
        const { ticket } = await request('/action', cmd)
        const result = await request('/action', { ...cmd, ticket })
        toast(result.message)
        await refresh(true)
      } else if (action === 'control') control(d)
      else if (action === 'mobile' || action === 'receiver') setup(action)
      else if (action === 'cancel') {
        await request('/cancel', {})
        toast('本机已取消关机')
        await refresh(true)
      }
    } catch (err) {
      if (err.name !== 'AbortError') {
        toast(err.message, true)
        refresh(true)
      }
    } finally {
      b.disabled = false
    }
  }

  // Discover on demand. Fetch only the selected machine, even in a large tailnet.
  const serviceOps = { start: '启动', restart: '重启', stop: '停止' }
  const serviceStates = {
    running: '运行中',
    stopped: '已停止',
    starting: '启动中',
    stopping: '停止中',
  }
  const nodeName = (peer) => peer.dns.split('.')[0]
  const matchedDevice = (peer) => data.devices?.find((d) => d.ip === peer.ip)

  function nodeRows(report) {
    const rows = report.services || []
    const row = (s) => {
      const ops = Object.keys(serviceOps)
        .filter((op) => s.actions?.includes(op))
        .map((op) =>
          button('node-' + op, serviceOps[op], '', 'fleet-quiet', serviceOps[op] + ' ' + s.name),
        )
      return `<div class="fleet-svc" data-service="${esc(s.port)}">
        <strong>${esc(s.name)}</strong><small>${esc(s.port)}</small>
        <span class="fleet-status ${s.state === 'running' ? 'is-up' : ''}">${Object.hasOwn(serviceStates, s.state) ? serviceStates[s.state] : '未知'}</span>
        <div class="fleet-buttons">${ops.join('') || '<small>仅查看</small>'}</div>
      </div>`
    }
    return rows.length
      ? rows.map(row).join('')
      : '<p class="fleet-note">这台设备还没有保存服务。</p>'
  }
  function nodeUsage(report) {
    const meters = report.metrics || {}
    const usage = (key) => (Number.isFinite(meters[key]) ? Math.round(meters[key]) + '%' : '—')
    const at = new Date(report.collectedAt).toLocaleTimeString('zh-CN', { hour12: false })
    return `<div class="fleet-node-usage"><strong>${esc(report.host)}</strong>
      <span>${esc(meters.os)}</span><span>CPU ${usage('cpu')}</span><span>内存 ${usage('memory')}</span>
      <span>磁盘 ${usage('disk')}</span><time>${esc(at)} 更新</time></div>`
  }
  function paintNodes() {
    const panel = host?.querySelector('.fleet-nodes')
    if (!panel || !nodes) return
    const { id, peers, report, error, notice, loading } = nodes
    const current = peers.find((p) => p.id === id)
    const saved = current && matchedDevice(current)
    // A normal poll changes only the counters and timestamp. Keep existing
    // tabs, focus and all unchanged service controls in the document.
    panel.setAttribute('aria-busy', String(!!loading))
    const layout = JSON.stringify([
      id,
      peers,
      saved?.id,
      saved?.canWake,
      error,
      notice,
      report?.services,
    ])
    if (panel.nodeLayout === layout) {
      if (report) panel.querySelector('.fleet-node-usage').outerHTML = nodeUsage(report)
      return
    }
    panel.nodeLayout = layout
    const selector = (p) =>
      `<button type="button" data-fleet="node-select" data-node="${esc(p.id)}"
        aria-pressed="${p.id === id}" title="${esc(p.dns)} · ${esc(p.ip)}">
        <i class="${p.online ? 'is-up' : ''}"></i>${esc(nodeName(p))}${p.online ? '' : ' · 离线'}</button>`
    let head = `<div class="fleet-node-picker"><div class="fleet-node-options" role="group" aria-label="选择设备">
      ${selector({ id: 'local', online: true, dns: '本机', ip: state.host || '' })}
      ${peers.map(selector).join('')}</div>
      <div class="fleet-buttons">${button('node-refresh', '', 'refresh', 'fleet-icon', '刷新设备和服务')}</div></div>`
    if (notice) head += `<p class="fleet-warning" role="alert">${esc(notice)}</p>`
    if (current)
      head += `<div class="fleet-node-address">
        <span>${esc(current.dns)} · ${esc(current.ip)}</span>
        <div class="fleet-buttons" data-id="${esc(saved?.id)}">${
          saved?.canWake
            ? button('wake', '唤醒', 'power', 'soft')
            : button('node-setup', '设置唤醒', 'power', 'fleet-quiet')
        }</div></div>`
    const note = current && !current.online ? '设备离线，恢复连接后会自动更新。' : '正在读取服务…'
    const body = error
      ? `<p class="fleet-warning" role="alert">${esc(error)}</p>`
      : report
        ? nodeUsage(report) + nodeRows(report)
        : `<p class="fleet-note">${note}</p>`
    const active = document.activeElement
    const focus = panel.contains(active) ? active.dataset : null
    const port = active?.closest('[data-service]')?.dataset.service
    const left = panel.querySelector('.fleet-node-options')?.scrollLeft || 0
    panel.innerHTML =
      head +
      body +
      '<p class="fleet-note">仅连接所选设备的 Orbit。对方需启用本人账号的 Tailscale HTTPS 入口（9780）。</p>'
    panel.querySelector('.fleet-node-options').scrollLeft = left
    if (focus?.fleet) {
      const scope = port ? panel.querySelector(`[data-service="${CSS.escape(port)}"]`) : panel
      const match = focus.node
        ? `[data-node="${CSS.escape(focus.node)}"]`
        : `[data-fleet="${focus.fleet}"]`
      scope?.querySelector(match)?.focus({ preventScroll: true })
    }
  }
  async function loadNodes(fresh = false) {
    const view = nodes
    if (!view || view.loading || view.busy) return
    const load = (view.loading = new AbortController())
    const local = view.id === 'local'
    const selected = () => view.peers.find((p) => p.id === view.id)
    const read = () =>
      api('fleet/nodes', { id: view.id, action: 'status' }, load.signal).then(
        (reply) => ({ report: reply.report, error: '' }),
        (err) => ({ report: null, error: err.message }),
      )
    // Avoid a second round trip on node switches. In the steady state, only
    // re-check the full list every minute, and poll offline peers more often.
    const status = !fresh && (local || selected()?.online) ? read() : null
    try {
      const maxAge = !mobile && state?.lowBandwidth ? 115000 : local || selected()?.online ? 55000 : 12000
      if (fresh || !view.listedAt || Date.now() - view.listedAt >= maxAge) {
        try {
          const list = await api('fleet/nodes' + (fresh ? '?fresh=1' : ''), undefined, load.signal)
          if (nodes !== view) return
          view.peers = list.peers || []
          view.listedAt = Date.now()
          view.notice = view.peers.length ? '' : '当前没有其他本人设备。'
          paintNodes()
        } catch (e) {
          if (nodes !== view) return
          view.notice = e.message
          if (!local) {
            load.abort()
            view.report = null
            view.error = '无法确认所选设备，请刷新。'
            return
          }
        }
      }
      if (!local && !selected()?.online) {
        load.abort()
        view.report = null
        view.error = selected() ? '' : '所选设备已变化，请重新选择。'
        return
      }
      Object.assign(view, await (status || read()))
      if (view.error) view.listedAt = 0
    } finally {
      view.loading = null
      if (nodes === view) paintNodes()
    }
  }
  function selectNode(view, id, fresh = false) {
    view.loading?.abort()
    nodes = { id, peers: view.peers, listedAt: view.listedAt, notice: view.notice }
    paintNodes()
    return loadNodes(fresh)
  }
  async function nodeClick(action, b) {
    if (action === 'nodes') {
      if (nodes) clearNodes()
      else nodes = { id: 'local', peers: [] }
      paint()
      if (nodes) await loadNodes()
      return
    }
    const view = nodes
    if (!view || view.busy) return
    if (action === 'node-select') return selectNode(view, b.dataset.node)
    if (action === 'node-refresh') return selectNode(view, view.id, true)
    const peer = view.peers.find((p) => p.id === view.id)
    if (action === 'node-setup' && peer) {
      return edit(matchedDevice(peer) || { ip: peer.ip, name: nodeName(peer) })
    }
    const op = action.slice(5)
    const port = Number(b.closest('[data-service]')?.dataset.service)
    const svc = view.report?.services.find((s) => s.port === port)
    if (!Object.hasOwn(serviceOps, op) || !svc?.actions?.includes(op)) return
    const cmd = { id: view.id, action: op, port, revision: svc.revision }
    const label = serviceOps[op]
    view.busy = true
    try {
      const { ticket } = await request('/nodes', cmd)
      if (nodes !== view || modal.open) return
      form(
        label + '服务',
        `<p>确认在「${esc(peer?.dns || '本机')}」${label}「${esc(svc.name)}」？</p>
        <p>端口 ${esc(port)} · 请在 60 秒内确认。${op === 'start' ? '' : '现有连接可能中断。'}</p>`,
        '确认' + label,
        async () => {
          if (nodes !== view) throw Error('设备已切换，请重新操作。')
          await request('/nodes', { ...cmd, ticket })
          if (nodes === view) selectNode(view, view.id)
          return svc.name + ' 已' + label
        },
        op !== 'start',
      )
    } finally {
      view.busy = false
    }
  }

  function form(title, html, accept, submit, danger = false) {
    popup(
      title,
      `<div class="fleet-form">${html}</div>`,
      accept,
      async (f) => {
        const panel = modal.querySelector('.fleet-form')
        const button = modal.querySelector('[type=submit]')
        const err = modal.querySelector('.form-error')
        if (button.disabled) return
        button.disabled = true
        err.textContent = ''
        try {
          const done = await submit(f)
          if (!modal.open || !panel.isConnected) return
          if (typeof done === 'function') return done()
          modal.close()
          if (done) toast(done)
        } catch (e) {
          if (panel.isConnected) {
            err.textContent = e.message
            err.focus()
          }
        } finally {
          button.disabled = false
        }
      },
      danger,
    )
    return modal.querySelector('.fleet-form')
  }
  function edit(d = {}) {
    const field = (key, label, placeholder, type = 'text') =>
      `<label>${label}<input name="${key}" type="${type}" placeholder="${placeholder}" value="${esc(d[key] || '')}" ${['ip', 'name'].includes(key) ? 'required' : ''} ${type === 'number' ? 'min="1" max="65535"' : ''}></label>`
    const panel = form(
      d.id ? '编辑设备' : '添加设备',
      `
      <div class="fields">${field('name', '设备名称', '书房电脑')}${field('ip', '内网或 Tailscale IP', '192.168.1.20')}</div>
      <div class="fields">${field('mac', '网卡 MAC · 唤醒用', '00:11:22:33:44:55')}${field('broadcast', '广播地址', '255.255.255.255')}</div>
      <div class="fields">${field('rdp', '远程桌面端口', '例如 3389', 'number')}${field('dev', '开发服务端口', '例如 3000', 'number')}</div>
      <p>端口可留空。唤醒需要控制端与电脑处在同一局域网，且网卡已开启网络唤醒。</p>
      <details ${d.at ? 'open' : ''}><summary>定时唤醒${d.at ? ' · ' + esc(d.at) : ''}</summary>
        ${field('at', '控制端时间 · ' + esc(data.zone), '', 'time')}
        <div class="fleet-days">${[1, 2, 3, 4, 5, 6, 0].map((n) => `<label><input type="checkbox" name="day" value="${n}" ${attr((d.days || [1, 2, 3, 4, 5]).includes(n))}><span>${week[n]}</span></label>`).join('')}</div>
        <p>清空时间即可停用。不补发错过的唤醒。</p>
      </details>
      <details><summary>配对 Windows 电脑${d.paired ? ' · 已配对' : ''}</summary>
        <p>在对方 Orbit 的「设备控制 → 允许远程控制」中生成配对码。设备地址需填对方 Tailscale IP。</p>
        <label>配对码<input name="pairing" type="password" autocomplete="new-password" placeholder="${d.paired ? '留空保留现有配对' : '粘贴电脑端生成的配对码'}"></label>
        ${d.paired ? '<label class="fleet-choice"><input type="checkbox" name="unpair">移除此处的配对凭据</label>' : ''}
      </details>
      ${d.id ? '<button type="button" class="fleet-delete">移除设备</button>' : ''}`,
      '保存设备',
      async (f) => {
        const device = {
          id: d.id || '',
          name: f.get('name').trim(),
          ip: f.get('ip').trim(),
          mac: f.get('mac').trim(),
          broadcast: f.get('broadcast').trim(),
          rdp: +f.get('rdp'),
          dev: +f.get('dev'),
          at: f.get('at'),
          days: f.getAll('day').map(Number),
        }
        await request('/save', {
          device,
          pairing: f.get('pairing').trim(),
          unpair: f.has('unpair'),
        })
        await refresh(true)
        return '设备已保存'
      },
    )
    if (d.id)
      panel.querySelector('.fleet-delete').onclick = () =>
        form(
          '移除设备',
          `<p>移除「${esc(d.name)}」及其唤醒计划和本地配对凭据？如需撤销授权，请同时停用对方的受控端。</p>`,
          '移除',
          async () => {
            await request('/remove', { device: { id: d.id } })
            await refresh(true)
            return '设备已移除'
          },
          true,
        )
  }

  function control(d) {
    const info = d.info
    const actions = info.power
      ? info.pending
        ? ['cancel', 'lock']
        : ['lock', 'sleep', 'schedule', 'restart', 'shutdown']
      : []
    const options = [
      ...(info.pending ? [] : info.scenes || []).map((v) => ({
        action: 'run',
        scene: v.id,
        text: '启动场景 · ' + v.name,
      })),
      ...actions.map((a) => ({ action: a, text: labels[a] })),
    ]
    const m = info.metrics
    const summary = `<p>${esc(m.os)} · 已运行 ${Math.floor(m.uptime / 3600)} 小时<br>CPU ${Math.round(m.cpu)}%　内存 ${Math.round(m.memory)}%　磁盘 ${Math.round(m.disk)}%</p>`
    if (!options.length)
      return popup(d.name, summary + '<p>对方只允许查看资源。需要操作时，请在电脑端重新授权。</p>')
    const panel = form(
      d.name,
      `${summary}
      <label>操作<select name="op">${options.map((v, i) => `<option value="${i}">${esc(v.text)}</option>`).join('')}</select></label>
      <label hidden>关机倒计时<select name="minutes">${[10, 30, 60, 120].map((v) => `<option value="${v}">${v} 分钟</option>`).join('')}</select></label>`,
      '下一步',
      async (f) => {
        const op = options[+f.get('op')]
        const minutes = op.action === 'schedule' ? +f.get('minutes') : 0
        const cmd = { id: d.id, action: op.action, scene: op.scene, minutes }
        const { ticket } = await request('/action', cmd)
        return () => confirm(d, cmd, ticket, minutes ? minutes + ' 分钟后关机' : op.text)
      },
    )
    const select = panel.querySelector('[name=op]')
    select.onchange = () =>
      (panel.querySelector('[name=minutes]').closest('label').hidden =
        options[+select.value].action !== 'schedule')
    select.onchange()
  }
  function confirm(d, cmd, ticket, title) {
    const risky = ['shutdown', 'restart', 'sleep', 'schedule'].includes(cmd.action)
    const note =
      cmd.action === 'run'
        ? '只会依次启动场景中的服务，网页由你在电脑上打开。'
        : cmd.action === 'schedule'
          ? '保持电脑端 Orbit 运行，退出会取消倒计时。请先保存工作。'
          : risky
            ? '可能中断工作或远程连接，请先保存。'
            : ''
    form(
      '确认' + title,
      `<p>目标设备　<strong>${esc(d.name)}</strong> · ${esc(d.ip)}</p><p>${note}</p>
      ${risky ? '<label>输入设备名称确认<input required name="confirm" autocomplete="off"></label>' : ''}
      <p>本次确认在 60 秒内有效。</p>`,
      '确认执行',
      async (f) => {
        if (risky && f.get('confirm') !== d.name) throw Error('设备名称不匹配')
        const result = await request('/action', { ...cmd, ticket, confirm: d.name })
        await refresh(true)
        return result.message || '已提交操作'
      },
      risky,
    )
  }

  function portalControls(m, id, revoked = false) {
    const node = modal.querySelector('.fleet-serve')
    const disable = modal.querySelector('[type=submit]')
    const port = Number(m.host.split(':').at(-1))
    const link = 'https://' + esc(m.host) + '/'
    const btn = (op, text, style = 'soft') =>
      `<button type="button" data-portal="${op}" class="${style}">${text}</button>`
    let current,
      busy = false
    function paint(message = '') {
      if (!node.isConnected) return
      const available = current?.state === 'free' && !revoked
      const owned = current?.state === 'owned'
      const manual = current?.state === 'manual'
      if (disable) disable.disabled = !current?.canDisable || busy
      node.innerHTML = `
        <div class="fleet-serve-line"><strong>Tailscale Serve</strong><span>${revoked ? '令牌已撤销' : { owned: '已共享', manual: '手动共享', free: '未共享', blocked: '暂不可用' }[current?.state] || '待核对'}</span></div>
        <p role="status">${esc(message || current?.message || '正在核对当前规则…')}</p>
        ${!revoked ? `<span class="fleet-url">${link}</span>` : ''}
        <div class="fleet-serve-buttons">
          ${available ? btn('open', '开启共享并核验', 'primary') : ''}
          ${owned ? btn('close', '关闭共享') : ''}
          ${btn('verify', '重新核验')}
          ${disable && !revoked ? btn('revoke', '撤销令牌', 'fleet-revoke') : ''}
        </div>
        <details><summary>手动核对与配置</summary>
          <p>先在控制端检查现有规则。勿覆盖其他服务，勿重置全部共享。</p>
          <code>tailscale serve status</code>
          ${available ? `<p>确认 HTTPS ${port} 空闲后，可自行配置。手动规则需自行关闭。</p><code>tailscale serve --bg --https=${port} --set-path=/ http://127.0.0.1:9798</code>` : ''}
          ${owned || manual ? `<p>仅在核实该端口唯一映射为本入口的 127.0.0.1:9798 时，才可手动关闭。</p><code>tailscale serve --bg --https=${port} --set-path=/ off</code>` : ''}
        </details>`
      for (const el of node.querySelectorAll('button')) el.disabled = busy
    }
    async function run(op) {
      if (busy) return
      busy = true
      paint(
        { open: '正在发布并检查 HTTPS…', close: '正在关闭并核对规则…', revoke: '正在撤销令牌…' }[
          op
        ] || '正在核对当前规则…',
      )
      let message = ''
      try {
        current = await request('/serve', {
          id,
          op,
          confirm: ['open', 'close', 'revoke'].includes(op),
        })
        if (op === 'revoke') {
          revoked = true
          refresh(true)
          current = await request('/serve', { id, op: 'status' })
        } else if (op === 'open' || op === 'close') refresh(true)
      } catch (e) {
        current = null
        message = e.message
      } finally {
        busy = false
        paint(message)
      }
    }
    node.onclick = (e) => {
      const op = e.target.closest('button')?.dataset.portal
      if (!op || busy) return
      if (op === 'cancel') return paint()
      if (op.startsWith('confirm-')) return run(op.slice(8))
      if (op === 'verify') return run(op)
      const prompts = {
        open: `在 HTTPS ${port} 共享设备页，允许 ${m.login} 凭专用令牌操作设备。关闭浏览器后共享仍会保留。`,
        close: '只移除本入口创建的规则。保留本机监听和令牌，以后可再次共享。',
        revoke:
          '立即拒绝手机访问，保留监听以避免规则悬空。撤销后需停用并重新配置入口才能获取新令牌。',
      }
      if (disable) disable.disabled = true
      const group = node.querySelector('.fleet-serve-buttons')
      group.innerHTML = `<p>${esc(prompts[op])}</p>${btn('cancel', '取消')}${btn('confirm-' + op, { open: '确认开启', close: '确认关闭', revoke: '确认撤销' }[op], 'primary')}`
      group.querySelector('button').focus()
    }
    run('status')
  }
  function setup(type) {
    const portal = type === 'mobile'
    const title = portal ? '手机入口' : '受控端'
    const enabled = data[type]
    if (enabled) {
      const allowed = (state.config.workspaces || []).filter((w) => enabled.scenes?.includes(w.id))
      const panel = form(
        title + '已启用',
        portal
          ? `<p>授权账号　${esc(enabled.login)}</p><div class="fleet-serve"></div>
        <p>请先移除指向本机 9798 的共享，再停用入口。令牌泄露时可先单独撤销。</p>`
          : `<p>只接受来自 ${esc(enabled.hub)} 的请求。配对地址为 ${esc(enabled.bind)}:9797。</p>
        <p>允许查看资源${enabled.power ? '，并允许电源操作' : ''}。</p>
        <p>可用场景　${allowed.map((w) => esc(w.name)).join('、') || '无'}</p><p>修改授权或更新配对码时，请先停用再重新启用。停用会取消定时关机。</p>`,
        '停用并撤销授权',
        async () => {
          await request('/' + type, { disable: true, portalID: portal ? id : undefined })
          await refresh(true)
          return title + '已停用'
        },
        true,
      )
      const id = data.portalID
      if (portal) portalControls(enabled, id, data.revoked)
      return panel
    }
    const scenes = state.config.workspaces || []
    const port = [8443, 9443, 10443, 11443, 12443, 13443, 14443, 15443, 16443, 17443].find(
      (n) => !state.tail.routes?.some((r) => r.remote === n),
    )
    const body = portal
      ? `<p>先启用本机设备页并生成令牌，下一步可单独开启 Tailscale Serve 共享。</p>
      <label>本机 Tailscale 域名<input name="host" required value="${esc(state.tail.dns)}" placeholder="设备名.网络名.ts.net"></label>
      <label>空闲的 HTTPS 端口<input name="https" type="number" required min="1024" max="65535" value="${port || ''}" placeholder="先核对现有共享"></label>
      <label>允许的 Tailscale 登录名<input name="login" required autocomplete="off" placeholder="name@example.com"></label>
      <p>该账号与令牌可操作这里的所有设备。请核对身份，并仅在自己的手机上使用。</p>`
      : `<p>仅允许一台已配对设备查看本机资源。限制 Tailscale 访问规则，只向指定控制端开放 TCP 9797。</p>
       <label>本机 Tailscale IP<input name="bind" required value="${esc(state.tail.ip)}"></label>
       <label>允许的控制端 Tailscale IP<input name="hub" required placeholder="100.x.x.x"></label>
       <label class="fleet-choice"><input type="checkbox" name="power">允许锁屏、睡眠、重启和关机</label>
       ${scenes.length ? `<details><summary>允许启动的场景</summary>${scenes.map((w) => `<label class="fleet-choice"><input name="scenes" type="checkbox" value="${esc(w.id)}">${esc(w.name)}</label>`).join('')}<p>修改场景后需重新授权。</p></details>` : ''}`
    form(
      '启用' + title,
      body +
        `<label class="fleet-choice"><input type="checkbox" required>我已核对设备和授权范围</label>`,
      '确认启用',
      async (f) => {
        const payload = portal
          ? {
              mobile: {
                host:
                  f.get('host').trim().toLowerCase().replace(/\.$/, '') +
                  ':' +
                  Number(f.get('https')),
                login: f.get('login').trim(),
              },
            }
          : {
              receiver: {
                bind: f.get('bind').trim(),
                hub: f.get('hub').trim(),
                power: f.has('power'),
                scenes: f.getAll('scenes'),
              },
            }
        const { code, portalID } = await request('/' + type, payload)
        refresh(true)
        return () => reveal(payload.mobile, code, portalID)
      },
    )
  }

  function reveal(portal, code, portalID) {
    const title = portal ? '手机访问令牌' : 'Windows 配对码'
    popup(
      title,
      `<div class="fleet-form"><p>仅显示一次，请安全保存。丢失后请停用并重新启用。</p>
     <label>${title}<input readonly autocomplete="off" value="${esc(code)}"></label>
     <button type="button" class="soft fleet-copy">${icon('copy', 15)}复制</button>
     ${portal ? '<div class="fleet-serve"></div>' : '<p>在控制端 Orbit 中添加这台电脑，填写本机 Tailscale IP，并在「配对 Windows 电脑」中粘贴配对码。</p>'}</div>`,
    )
    if (portal) portalControls(portal, portalID)
    const input = modal.querySelector('.fleet-form input')
    const b = modal.querySelector('.fleet-copy')
    b.onclick = async () => {
      try {
        await navigator.clipboard.writeText(input.value)
        b.textContent = '已复制'
      } catch {
        input.select()
        b.textContent = '已选中，请手动复制'
      }
    }
    modal.addEventListener(
      'close',
      () => {
        input.value = ''
      },
      { once: true },
    )
  }
  return { show, hide, refresh, bandwidthChanged: schedulePoll }
})()
