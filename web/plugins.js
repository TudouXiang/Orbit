// This file, its stylesheet and executable discovery are loaded on demand.
const pluginDesk = (() => {
  const esc = escapeText
  const colors = {
    监测: '#5cadd0',
    通知: '#dfaa61',
    自动化: '#bc94f2',
    数据: '#46bd9f',
    设备: '#829aff',
    网络: '#74b8db',
    开发: '#ed9488',
    其他: '#abb5ca',
  }
  const glyphs = [
    'globe',
    'monitor',
    'bolt',
    'play',
    'history',
    'power',
    'check',
    'list',
    'refresh',
    'cpu',
    'folder',
    'code',
    'cube',
    'database',
    'lock',
    'link',
    'discover',
    'orbit',
  ]
  let root,
    ctrl,
    panel,
    linked,
    runtimes,
    connections,
    startup,
    scope = 'recommended',
    query = '',
    version = 0
  const button = (task, label, mark, cls = '') =>
    `<button type="button" class="lab-button ${cls}" data-pl="${task}">${mark ? icon(mark, 15) : ''}${esc(label)}</button>`
  const logo = (t) =>
    `<span class="pl-logo" style="--accent:${colors[t.group] || colors.其他}">${icon(t.mark, 20)}</span>`
  const count = (t) => linked[t.id]?.length || 0
  const option = (x, v) => `<option value="${esc(x)}" ${x === v ? 'selected' : ''}>${esc(x)}</option>`
  function hide() {
    version++
    ctrl?.abort()
    if (root) root.onclick = null
    root = panel = runtimes = linked = connections = null
  }
  function show(el) {
    hide()
    root = el
    ctrl = new AbortController()
    root.onclick = handle
    if (state.preview) {
      root.innerHTML = '<p class="notice">只读预览中无法管理插件。</p>'
      return
    }
    if (!state.remoteOwner && !state.pairedByLogin && !sessionStorage.orbitOperator) {
      root.innerHTML =
        '<div class="lab-foot">管理插件需要本机操作权限。' +
        button('unlock', '解锁插件管理', 'lock', 'primary') +
        '</div>'
      return
    }
    return refresh()
  }
  async function refresh(fresh = false) {
    if (!root || state.preview) return
    const id = ++version
    if (!panel) root.innerHTML = '<p class="notice">正在读取插件与启动方式…</p>'
    try {
      const load = (path) =>
        api(path + (fresh && path === 'tool-services' ? '?fresh=1' : ''), null, ctrl.signal)
      const [inventory, local, apps] = await Promise.all([
        load('plugins'),
        load('tool-services'),
        load('apps'),
      ])
      if (id !== version) return
      panel = inventory
      runtimes = new Map(local.runtimes.map((v) => [v.id, v]))
      linked = local.links
      startup = local.auto || {}
      connections = apps.items
      root.innerHTML = `<div class="pl-head">
        <div><h2>我的插件</h2><p>${panel.plugins.filter((t) => t.enabled).length} 项已启用 · ${panel.plugins.reduce((n, t) => n + count(t), 0)} 个本机实例</p></div>
        <div>${button('history', '记录', 'history') + button('reload', '检测', 'refresh') + button('import', '导入', 'folder') + button('add', '新建插件', 'plus', 'primary')}</div>
      </div>
      <div class="pl-filter">
        <div role="group" aria-label="插件筛选">${[
          ['recommended', '推荐'],
          ['all', '全部'],
          ['local', '本机'],
          ['custom', '自定义'],
          ['off', '已停用'],
        ]
          .map(([k, name]) => `<button type="button" data-scope="${k}">${name}</button>`)
          .join('')}</div>
        <label class="lab-search">${icon('search', 16)}<input type="search" placeholder="搜索插件" aria-label="搜索插件"></label>
      </div>
      ${inventory.readOnly ? '<p class="notice">插件配置无法读取，请检查 .plugins 文件。</p>' : ''}
      <div class="pl-list" aria-live="polite"></div>`
      const search = root.querySelector('input')
      search.value = query
      search.oninput = () => {
        query = search.value
        paint()
      }
      paint()
    } catch (e) {
      if (id === version)
        root.innerHTML =
          '<p class="notice">' + esc(e.message) + '</p>' + button('unlock', '重新验证', 'lock')
    }
  }
  let previousStatus = ''
  function statusKey() {
    return Object.values(linked)
      .flat()
      .map((p) => [p, service(p) ? status(service(p)) : 'missing'].join(':'))
      .join(';')
  }
  function sync() {
    if (root && panel && previousStatus !== statusKey()) paint()
  }
  function paint() {
    if (!root || !panel) return
    previousStatus = statusKey()
    root
      .querySelectorAll('[data-scope]')
      .forEach((el) => el.setAttribute('aria-pressed', String(el.dataset.scope === scope)))
    const text = query.trim().toLowerCase()
    const rows = panel.plugins.filter((t) =>
      text
        ? [t.name, t.group, t.help, ...(linked[t.id] || [])].join(' ').toLowerCase().includes(text)
        : {
            recommended: t.recommended,
            all: true,
            local: count(t) > 0,
            custom: t.custom,
            off: !t.enabled,
          }[scope],
    )
    const html = rows
      .map((t) => {
        const item = runtimes.get(t.id)
        const ports = linked[t.id] || []
        const local = ports.length ? service(ports[0]) : null
        const note = !t.enabled
          ? '已停用'
          : t.connections
            ? t.connections + ' 个连接'
            : item?.mode === 'ready'
              ? '可本机托管'
              : t.native
                ? '内置模块'
                : item?.mode === 'missing'
                  ? '可外接'
                  : t.custom
                    ? '自定义'
                    : '未连接'
        const next = t.native
          ? button('network', '打开控制台', t.id === 'smartclash' ? 'bolt' : 'clashCore')
          : local && ports.length === 1
            ? power(local, t.enabled)
            : ports.length
              ? button('details', '管理实例', 'settings')
              : item?.mode === 'ready'
                ? button('register', '添加到本机', 'plus')
                : button('link', t.connections ? '查看连接' : '接入', 'link')
        return `<div class="pl-row" data-plugin="${esc(t.id)}" data-on="${t.enabled}">
        <button class="pl-name" type="button" data-pl="details">${logo(t)}<span><strong>${esc(t.name)}${t.package ? `<span class="pl-version">v${esc(t.package.version)}</span>` : ''}</strong><small>${esc(local ? ':' + local.port + ' · ' + (item?.hint || t.help) : t.help || t.group)}</small></span></button>
        <div class="pl-state">${local ? showStatus(local) : esc(note)}</div>
        <div class="pl-actions">${t.enabled || (local && ports.length === 1) ? next : ''}${button('details', '详情', 'chevron', 'pl-more')}</div>
        <button type="button" role="switch" aria-label="${esc(t.name)} 插件" aria-checked="${t.enabled}" data-pl="toggle" ${panel.readOnly ? 'disabled' : ''}><span></span></button>
      </div>`
      })
      .join('')
    const list = root.querySelector('.pl-list')
    const content =
      html ||
      '<p class="lab-empty">' +
        (scope === 'custom' && !text
          ? '还没有自定义插件。用「新建插件」添加常用网页。'
          : '没有符合条件的插件') +
        '</p>'
    if (list.previous !== content) {
      list.innerHTML = content
      list.previous = content
    }
  }
  function power(s, on) {
    const st = status(s)
    if (st === 'stopped')
      return on
        ? `<span data-port="${s.port}">${btn('start', 'play', '启动 ' + s.name, '启动', 'lab-button')}</span>`
        : ''
    if (st !== 'running' && st !== 'starting') return ''
    return `<span data-port="${s.port}">${btn('stop', 'power', '停止 ' + s.name, '停止', 'lab-button')}</span>`
  }
  function handle(e) {
    const b = e.target.closest('[data-scope],[data-pl]')
    if (!b) return
    const kind = b.dataset.pl
    if (kind === 'unlock') return programs.access(() => refresh())
    if (kind === 'reload') return refresh(true)
    if (kind === 'import') return importPackage()
    if (kind === 'history') return history()
    if (kind === 'add') return editManifest()
    if (b.dataset.scope) {
      scope = b.dataset.scope
      query = root.querySelector('input').value = ''
      return paint()
    }
    const t = panel.plugins.find((t) => t.id === b.closest('[data-plugin]')?.dataset.plugin)
    if (!t) return
    if (kind === 'network') location.hash = t.id
    if (kind === 'link') return goConnect(t)
    if (kind === 'register') return register(t)
    if (kind === 'details') return details(t)
    if (kind === 'toggle') {
      const title = (t.enabled ? '停用' : '启用') + ' ' + t.name
      popup(
        title,
        '<p>' +
          (t.enabled
            ? '暂停关联检查、动作及自动化，保留连接设置。已启动的程序会继续运行，可单独停止。'
            : '恢复连接和关联任务。不会自动启动本机程序。') +
          '</p>',
        t.enabled ? '停用插件' : '启用插件',
        () =>
          write(
            'plugins/toggle',
            { id: t.id, enabled: !t.enabled },
            t.enabled ? '插件已停用' : '插件已启用',
          ),
        t.enabled,
      )
    }
  }
  function goConnect(t, port) {
    if (!t.enabled) return
    modal.close()
    if (t.native) {
      location.hash = t.id
      return
    }
    const c = connections.find((c) => c.kind === t.id)
    bench.takeTool = c && !port ? { id: c.id } : { kind: t.id, port }
    location.hash = 'integrations'
  }
  const caps = {
    web: '打开网页',
    native: '内置面板',
    probe: '读取状态',
    credential: '连接凭据',
    action: '执行动作',
    process: '本机启停',
    logs: '日志',
    startup: '自启动',
    accounts: '管理账号',
    files: '文件权限',
    topics: '主题权限',
  }
  function rule(pkg) {
    const p = pkg.probe
    const result =
      p.adapter === 'http'
        ? 'HTTP 2xx'
        : p.adapter === 'json-count'
          ? '统计 ' + p.field + ' 的条数'
          : p.field + ' 等于 ' + p.equals
    return `<div class="pl-rule"><code>GET &nbsp;${esc(p.path)}</code><small>${esc(result)}</small></div>`
  }
  function history() {
    const events = panel.events || []
    popup(
      '插件记录',
      `<section class="pl-detail pl-history">${
        events
          .map(
            (e) =>
              `<div><span>${esc(e.action)} · <b>${esc(e.name)}</b> ${esc(e.version || '')}</span><small>${esc(new Date(e.at * 1000).toLocaleString())}</small></div>`,
          )
          .join('') || '<p>还没有插件变更。</p>'
      }</section>`,
    )
  }
  function savePackage(pkg) {
    const a = document.createElement('a')
    a.href = URL.createObjectURL(
      new Blob([JSON.stringify(pkg, null, 2) + '\n'], { type: 'application/json' }),
    )
    a.download = pkg.id + '-' + pkg.version + '.json'
    a.click()
    setTimeout(() => URL.revokeObjectURL(a.href), 1000)
  }
  function importPackage(current) {
    popup(
      current ? '升级插件' : '导入插件',
      `<section class="pl-detail"><p>选择 JSON 清单，或粘贴清单内容。预览后再确认安装。</p>
      ${current ? '' : button('sample', '填入 Ollama 示例', 'code')}
      <label>本地文件<input type="file" accept=".json,application/json" name="file"></label>
      <label>清单内容<textarea name="json" class="pl-editor" spellcheck="false" rows="7" maxlength="32768" placeholder='{"schema": 1, …}'></textarea></label>
      <small>仅支持网页入口和只读检查，不运行脚本。${current ? '升级后保留连接和启停设置。' : ''}</small></section>`,
      '预览清单',
      async (f) => {
        const form = modal.querySelector('form')
        const submit = form.querySelector('[type=submit]')
        if (submit.disabled) return
        submit.disabled = true
        try {
          const input = f.get('json').trim()
          const file = f.get('file')
          if (input && file.size) throw Error('请选择文件或粘贴内容，保留一种即可')
          if (file.size > 32768) throw Error('请选择 32 KB 以内的插件清单')
          const raw = input || (await file.text())
          if (!raw) throw Error('请先选择文件或粘贴清单')
          const pkg = await api('plugins/preview', JSON.parse(raw), ctrl.signal)
          if (!form.isConnected || !modal.open) return
          const before = panel.plugins.find((t) => t.package?.id === pkg.id)?.package
          if (current && current.id !== pkg.id) throw Error('插件标识与当前插件不同')
          const verb = before ? '升级' : '安装'
          popup(
            verb + ' · ' + pkg.name,
            `<section class="pl-detail">
            <div class="pair">${esc(pkg.id)}<b>${before ? esc(before.version) + ' → ' : ''}${esc(pkg.version)}</b></div>
            <p>${esc(pkg.help)}</p>
            ${before ? '<small>原检查</small>' + rule(before) : ''}
            <small>${before ? '新检查' : '只读检查'} · 默认端口 ${pkg.port}</small>${rule(pkg)}
            <p>${before ? '已有连接将使用新规则，可回退到当前版本。' : '安装后请接入服务地址，检查不会携带登录凭据。'}</p></section>`,
            '确认' + verb,
            () =>
              write(
                'plugins/install',
                { package: pkg, expected: before?.version || '', confirm: true },
                '插件已' + verb,
                'custom',
              ),
          )
        } catch (e) {
          if (form.isConnected)
            form.querySelector('.form-error').textContent =
              e instanceof SyntaxError ? '无法解析 JSON，请检查文件格式' : e.message
        } finally {
          submit.disabled = false
        }
      },
    )
    const sample = modal.querySelector('[data-pl=sample]')
    if (sample)
      sample.onclick = async () => {
        const input = modal.querySelector('[name=json]')
        const file = modal.querySelector('[name=file]')
        if (input.value.trim() || file.files.length) {
          modal.querySelector('.form-error').textContent = '请先清空已填写的清单或文件'
          return
        }
        try {
          const data = await api('plugins/example', null, ctrl.signal)
          if (sample.isConnected && !input.value && !file.files.length) {
            input.value = JSON.stringify(data, null, 2)
            input.focus()
          }
        } catch (e) {
          if (sample.isConnected) modal.querySelector('.form-error').textContent = e.message
        }
      }
  }
  function details(t) {
    const rt = runtimes.get(t.id)
    const services = (linked[t.id] || []).map(service).filter(Boolean)
    const source = connections.filter((c) => c.kind === t.id)
    popup(
      t.name,
      `<section class="pl-detail">
      <p>${esc(t.help)}</p>
      <div class="pair">插件状态<b>${t.enabled ? '已启用' : '已停用'} · ${esc(t.group)}</b></div>
      <small>${(t.capabilities || []).map((k) => esc(caps[k] || k)).join(' · ')}</small>
      ${t.package ? `<p>${esc(t.package.id)} · v${esc(t.package.version)}</p>${rule(t.package)}` : ''}
      ${rt ? `<p>${esc(rt.hint)}</p>` : ''}
      ${services
        .map(
          (
            s,
          ) => `<div class="pl-item" data-port="${s.port}"><b>:${s.port}</b>${showStatus(s)}${power(s, t.enabled)}
        ${btn('logs', 'list', '查看运行日志', '日志', 'soft')}
        ${t.enabled && status(s) === 'running' ? btn('restart', 'refresh', '重启服务', '重启', 'soft') : ''}
        ${status(s) === 'running' ? link(local(s), '打开 ' + s.name, '打开', 'soft') : ''}
        ${t.enabled ? `<button type="button" class="soft" data-connect="${s.port}">接入</button>` : ''}
        ${t.enabled || startup[s.port] ? `<button type="button" data-startup="${s.port}" class="soft">${startup[s.port] ? '取消随 Orbit 启动' : '随 Orbit 启动'}</button>` : ''}
        ${status(s) === 'stopped' ? btn('remove', 'trash', '移除此实例', '移除', 'soft') : ''}
        </div>`,
        )
        .join('')}
      ${source.map((c) => `<button type="button" class="pick" data-connection="${esc(c.id)}">${icon('link', 16)}${esc(c.label)}${icon('arrow', 14)}</button>`).join('')}
      <div class="lab-foot">
        ${t.enabled ? `<button type="button" data-do="settings" data-preference="${esc(t.id)}" class="soft">${icon('settings', 16)} 插件设置</button>` : ''}
        ${t.enabled && rt?.mode === 'ready' ? button('register', '添加本机实例', 'plus') : ''}
        ${t.enabled ? button('link', t.native ? '打开控制台' : '接入已有服务', 'link', 'primary') : ''}
        ${
          t.package
            ? button('upgrade', '升级', 'refresh') +
              button('export', '导出', 'code') +
              (t.previous ? button('rollback', '回退到 ' + t.previous.version, 'history') : '')
            : t.custom
              ? button('edit', '编辑', 'edit')
              : ''
        }
        ${t.custom ? button('delete', '删除', 'trash') : ''}
        ${t.docs ? link(t.docs, '查看文档', '文档', 'lab-doc') : ''}
      </div></section>`,
    )
    modal.querySelector('.pl-detail').onclick = (e) => {
      const b = e.target.closest('button')
      if (!b) return
      if (b.dataset.connection) {
        modal.close()
        bench.takeTool = { id: b.dataset.connection }
        location.hash = 'integrations'
      }
      if (b.dataset.startup) {
        const s = service(+b.dataset.startup)
        if (!s?.managed) return toast('实例已变化，请刷新', true)
        const enabled = !startup[s.port]
        return popup(
          enabled ? '随 Orbit 启动' : '取消随 Orbit 启动',
          '<p>' +
            esc(s.name) +
            ' · :' +
            s.port +
            (enabled ? ' 将在下次 Orbit 启动后自动运行，插件停用期间跳过。' : ' 下次不再自动运行。') +
            '现在的运行状态保持不变。</p>',
          '确认',
          () =>
            write(
              'tool-services/startup',
              { port: s.port, managed: s.managed, enabled },
              '启动设置已保存',
            ),
        )
      }
      if (b.dataset.connect) return goConnect(t, +b.dataset.connect)
      switch (b.dataset.pl) {
        case 'link':
          return goConnect(t, -1)
        case 'register':
          return register(t)
        case 'export':
          return savePackage(t.package)
        case 'upgrade':
          return importPackage(t.package)
        case 'rollback':
          return popup(
            '回退到 ' + t.previous.version,
            '<section class="pl-detail"><p>恢复 ' +
              esc(t.previous.name) +
              ' 的上一版清单，保留已有连接。</p>' +
              rule(t.previous) +
              '</section>',
            '确认回退',
            () =>
              write(
                'plugins/rollback',
                { id: t.id, expected: t.package.version, confirm: true },
                '插件已回退',
              ),
          )
        case 'edit':
          return editManifest(t)
        case 'delete':
          return popup(
            '删除插件',
            '<p>删除 ' + esc(t.name) + ' 的插件定义。请先移除关联连接。</p>',
            '确认删除',
            () => write('plugins/delete', { id: t.id, confirm: true }, '插件已删除'),
            true,
          )
      }
    }
  }
  function register(t) {
    const rt = runtimes.get(t.id)
    popup(
      '添加 ' + t.name + ' 到本机',
      `<section class="pl-detail"><p>${esc(rt.hint)}</p><code>${esc(rt.executable)}</code>
      <label>本机端口<input type="number" name="port" min="1024" max="65535" required value="${rt.port}"></label>
      <p>将创建独立的数据目录并关联启动配置。添加完成后可手动启动，不会自动共享。</p></section>`,
      '添加到我的服务',
      (f) =>
        write(
          'tool-services',
          { id: t.id, port: Number(f.get('port')), executable: rt.executable, confirm: true },
          '已关联启停，可在本机列表启动',
          'local',
        ),
    )
  }
  function editManifest(t) {
    popup(
      t ? '编辑网页插件' : '新建网页插件',
      `<label>插件名称<input name="name" required maxlength="48" value="${esc(t?.name)}" placeholder="如 项目文档"></label>
      <div class="fields"><label>分类<select name="group">${Object.keys(colors)
        .map((k) => option(k, t?.group || '其他'))
        .join('')}</select></label>
      <label>默认端口<input name="port" required type="number" min="1" max="65535" value="${t?.port || 8080}"></label></div>
      <label>说明<input name="help" maxlength="256" value="${esc(t?.help)}"></label>
      <div class="pl-icons">${glyphs.map((k) => `<label><input type="radio" name="mark" value="${k}" aria-label="${k}" ${k === (t?.mark || 'globe') ? 'checked' : ''}>${icon(k, 18)}</label>`).join('')}</div>
      <p class="hint">网页插件支持访问和 HTTP 检查。保存后可接入一个或多个地址。</p>`,
      '保存插件',
      (f) =>
        write(
          'plugins/manifest',
          { ...Object.fromEntries(f), id: t?.id, port: Number(f.get('port')) },
          '已保存网页插件',
          'custom',
        ),
    )
  }
  async function write(path, body, note, view) {
    const form = modal.querySelector('form')
    const ok = form.querySelector('[type=submit]')
    if (ok.disabled) return
    ok.disabled = true
    const gen = ctrl
    try {
      await api(path, body)
      if (gen !== ctrl || !root) return
      if (form.isConnected) modal.close()
      if (view) {
        scope = view
        query = ''
      }
      if (path === 'tool-services') await window.refresh(false, true)
      if (gen !== ctrl || !root) return
      await refresh()
      toast(note)
    } catch (e) {
      if (form.isConnected) form.querySelector('.form-error').textContent = e.message
    } finally {
      ok.disabled = false
    }
  }
  return { show, hide, refresh, sync }
})()
