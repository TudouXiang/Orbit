const jobs = (() => {
  const kinds = {
    snapshot: '保存配置快照',
    workspace: '启动工作场景',
    backrest: '执行 Backrest 备份',
    ntfy: '发送 ntfy 通知',
    check: '检查工具连接',
    certificate: '检查证书有效期',
    heartbeat: '发送 Healthchecks 心跳',
  }
  const weekday = ['日', '一', '二', '三', '四', '五', '六']
  const result = { ok: '成功', error: '异常', unknown: '待确认', running: '执行中' }
  const esc = escapeText
  const button = (id, label, mark = '', cls = '') =>
    `<button type="button" data-job="${id}" class="${cls}">${mark ? icon(mark, 16) : ''}${label}</button>`
  const option = (value, label, selected = false) =>
    `<option value="${esc(value)}" ${selected ? 'selected' : ''}>${esc(label)}</option>`
  const stamp = (ts) =>
    ts
      ? new Date(ts * 1000).toLocaleString('zh-CN', {
          month: '2-digit',
          day: '2-digit',
          hour: '2-digit',
          minute: '2-digit',
          hour12: false,
        })
      : '—'
  const schedule = (j) =>
    j.repeat === 'interval'
      ? '每 ' + j.minutes + ' 分钟'
      : (j.repeat === 'weekly' ? '每周' + weekday[j.weekday] : '每天') + ' ' + j.at
  let root, session, timer, serial, model, busyTask, moreHistory, moreSnaps

  function show(el) {
    hide()
    root = el
    session = new AbortController()
    serial = 0
    busyTask = moreHistory = moreSnaps = false
    el.onclick = choose
    el.innerHTML = '<p class="notice">正在读取本机任务…</p>'
    document.addEventListener(
      'visibilitychange',
      () => {
        clearTimeout(timer)
        if (!document.hidden) refresh()
      },
      { signal: session.signal },
    )
    return refresh()
  }
  function hide() {
    clearTimeout(timer)
    session?.abort()
    if (root) {
      root.onclick = null
      root.replaceChildren()
    }
    session = root = model = null
  }
  function poll() {
    clearTimeout(timer)
    if (!root || document.hidden) return
    const running = Object.keys(model?.active || {}).length
    if (!running && !model?.tasks?.some((j) => j.enabled)) return
    timer = setTimeout(
      () => {
        if (!modal.open && !busyTask) refresh()
        else poll()
      },
      running ? 1800 : 30000,
    )
  }
  async function refresh() {
    if (!root) return
    const gen = session
    const ticket = ++serial
    try {
      const response = await api('jobs', null, gen.signal)
      if (gen !== session || ticket !== serial) return
      model = response
      draw()
    } catch (e) {
      if (gen === session)
        root.innerHTML =
          '<p class="notice">' +
          esc(e.message) +
          '</p>' +
          button('refresh', '重新读取', 'refresh', 'soft')
    } finally {
      if (gen === session) poll()
    }
  }

  function draw() {
    const tasks = (model.tasks || []).slice().sort((a, b) => (a.next || Infinity) - (b.next || Infinity))
    const history = model.history || [],
      snaps = model.snapshots || []
    const active = tasks.filter((t) => t.enabled).length
    root.innerHTML = `
      ${model.warning ? '<p role="alert" class="red">' + esc(model.warning) + '</p>' : ''}
      <section class="jb-section">
        <div class="jb-heading"><h2>计划任务</h2><small>${active} 个已启用 · ${tasks.length} 个任务</small>
          ${button('new', '新建任务', 'plus', 'primary')}</div>
        ${
          tasks.length
            ? `
          <div class="jb-row jb-task jb-label"><span>任务 / 操作</span><span>执行周期</span><span>下次运行</span><span>启用</span><span>操作</span></div>
          ${tasks
            .map((t) => {
              const running = model.active?.[t.id]
              return `<div class="jb-row jb-task" data-job-id="${esc(t.id)}">
              <span class="jb-name"><b>${esc(t.name)}</b><small>${esc(kinds[t.kind])}</small></span>
              <span>${esc(schedule(t))}</span>
              <span class="jb-next">${running ? '<b class="jb-running">执行中</b>' : t.enabled ? stamp(t.next) : '已暂停'}</span>
              <button type="button" class="jb-toggle" data-job="toggle" role="switch" aria-checked="${t.enabled}" aria-label="${esc(t.name)} 自动运行" ${running ? 'disabled' : ''}><i></i></button>
              <span class="jb-actions">
               <button type="button" data-job="run" ${running ? 'disabled' : ''}>${icon('play', 14)}立即运行</button>
               <button type="button" data-job="edit" ${running ? 'disabled' : ''}>${icon('edit', 14)}编辑</button>
              </span></div>`
            })
            .join('')}
          <p>按本机时区执行。退出 Orbit 后任务暂停，重新打开时跳过已错过的计划。</p>`
            : '<p class="jb-intro">按时备份配置、启动已保存的场景，或让已连接的工具定时工作。新任务默认暂停。</p>'
        }
      </section>
      <section class="jb-section">
        <div class="jb-heading"><h2>配置快照</h2><small>${snaps.length} / 20</small>${button('capture', '保存快照', 'history', 'soft')}</div>
        <p>仅保存普通服务地址及相关场景。托管程序、系统服务、共享端口和包含这些服务的场景会受到保护。恢复前可预览变更。</p>
        ${snaps
          .slice(0, moreSnaps ? 20 : 4)
          .map(
            (s) => `<div class="jb-row jb-snap" data-job-id="${esc(s.id)}">
          <span class="jb-name"><b>${esc(s.source)}</b><small>${stamp(s.created)}</small></span>
          <span>${s.count} 个服务 · ${s.scenes} 个场景</span><span>${s.protected} 个受保护</span>
          ${button('preview', '预览差异', 'list')}</div>`,
          )
          .join('')}
        ${snaps.length > 4 ? button('snapshots', moreSnaps ? '收起快照' : '显示全部快照', 'chevron', 'jb-more') : ''}
      </section>
      <section class="jb-section">
        <div class="jb-heading"><h2>执行记录</h2><small>最多保留 120 条</small>${button('refresh', '刷新', 'refresh')}</div>
        ${
          history.length
            ? history
                .slice(0, moreHistory ? 120 : 8)
                .map(
                  (h) => `<div class="jb-row jb-log">
          <span>${stamp(h.at)}</span>
          <span class="jb-name"><b>${esc(h.name)}</b><small>${h.manual ? '手动' : '定时'}</small></span>
          <span class="jb-${Object.hasOwn(result, h.state) ? h.state : 'unknown'}">${esc(result[h.state] || '未知')}</span>
          <span>${esc(h.note)}</span></div>`,
                )
                .join('')
            : '<p>还没有执行记录。</p>'
        }
        ${history.length > 8 ? button('history', moreHistory ? '收起记录' : '显示全部记录', 'chevron', 'jb-more') : ''}
      </section>`
  }

  function post(action, data, note, after) {
    if (busyTask || !root) return
    busyTask = true
    const gen = session,
      form = modal.open && modal.querySelector('form')
    const submit = form && form.querySelector('[type=submit]')
    if (submit) submit.disabled = true
    root.setAttribute('aria-busy', 'true')
    return programs
      .access(async () => {
        if (gen !== session) return
        const response = await api('jobs/' + action, data, gen.signal)
        if (gen !== session) return
        if (form && form.isConnected && modal.open) modal.close()
        if (note) toast(note)
        if (after) after(response)
        else await refresh()
      })
      .finally(() => {
        if (gen !== session) return
        busyTask = false
        if (submit) submit.disabled = false
        root.removeAttribute('aria-busy')
      })
  }

  function preview(id, report) {
    const changes = report.changes || []
    const description =
      '将变更 ' +
      changes.length +
      ' 项，保留 ' +
      report.protected +
      ' 个受保护服务。' +
      (report.skipped ? '另有 ' + report.skipped + ' 项与当前受保护配置冲突，已跳过。' : '')
    popup(
      '恢复配置预览',
      `<section class="jb-preview">
      <p>${description}</p>
      ${
        changes.length
          ? `<div class="jb-diff">${changes
              .map(
                (c) => `<div>
        <b>${esc(c.action)}</b><span>${c.before ? '<del>' + esc(c.before) + '</del>' : ''}${c.after ? '<ins>' + esc(c.after) + '</ins>' : ''}</span>
      </div>`,
              )
              .join('')}</div>
      <label class="jb-check"><input type="checkbox" required>我已核对添加、更新和移除项。恢复前会自动保存当前配置。</label>`
          : '<p>当前可恢复的配置与快照相同。</p>'
      }
    </section>`,
      changes.length ? '确认恢复' : '',
      () =>
        post(
          'restore',
          { id, revision: report.revision, confirm: true },
          '已恢复配置并保留恢复前快照',
          () => {
            refresh()
            // Refresh the main service index as well as the workspace page.
            window.refresh?.(false, true)
          },
        ),
      true,
    )
  }

  function editor(t = {}) {
    const gen = session
    return programs.access(async () => {
      const [apps, snapshot] = await Promise.all([
        api('apps', null, gen.signal),
        api('state', null, gen.signal),
      ])
      if (gen !== session) return
      const items = apps.items || [],
        scenes = snapshot.config.workspaces || []
      const repeat = t.repeat || 'daily'
      popup(
        t.id ? '编辑任务' : '新建任务',
        `<section class="jb-form">
        <label>任务名称<input name="name" required maxlength="40" value="${esc(t.name)}" placeholder="例如 每周保存配置"></label>
        <label>执行操作<select name="kind">${Object.entries(kinds)
          .map(([id, name]) => option(id, name, id === t.kind))
          .join('')}</select></label>
        <div class="jb-fields"></div>
        <div class="jb-period">
          <label>执行周期<select name="repeat">${[
            ['daily', '每天'],
            ['weekly', '每周'],
            ['interval', '间隔'],
          ]
            .map(([v, name]) => option(v, name, repeat === v))
            .join('')}</select></label>
          <label>星期<select name="weekday">${[1, 2, 3, 4, 5, 6, 0].map((n) => option(n, '周' + weekday[n], n === (t.weekday ?? 1))).join('')}</select></label>
          <label>本机时间<input name="at" type="time" required value="${esc(t.at || '09:00')}"></label>
          <label>间隔分钟<input name="minutes" type="number" required min="1" max="43200" value="${t.minutes || 30}"></label>
        </div>
        <label class="jb-check"><input name="enabled" type="checkbox" ${t.enabled ? 'checked' : ''}>允许 Orbit 按上述计划在后台执行此操作</label>
        ${t.id ? button('delete', '删除任务', 'trash', 'red jb-delete') : ''}
      </section>`,
        t.id ? '保存修改' : '保存任务',
        (f) => {
          const job = {
            name: f.get('name'),
            kind: f.get('kind'),
            target: f.get('target') || '',
            notify: f.get('notify') || '',
            days: Number(f.get('days')),
            repeat: f.get('repeat'),
            at: f.get('at') || '',
            weekday: Number(f.get('weekday')),
            minutes: Number(f.get('minutes')),
            enabled: f.has('enabled'),
            message: f.get('message') || '',
            pingUrl: (f.get('pingUrl') || '').trim(),
          }
          post(
            'save',
            { id: t.id || '', job, confirm: job.enabled },
            job.enabled ? '计划已启用' : '已保存为暂停任务',
          )
        },
      )
      const form = modal.querySelector('form')
      const fields = form.querySelector('.jb-fields')
      const elements = form.elements
      const list = (values, id, empty) =>
        values.length
          ? option('', '请选择') +
            values.map((v) => option(v.id, v.label || v.name, v.id === id)).join('')
          : option('', empty)
      function scheduleControls() {
        const mode = elements.repeat.value
        for (const [key, show] of [
          ['weekday', mode === 'weekly'],
          ['minutes', mode === 'interval'],
          ['at', mode !== 'interval'],
        ]) {
          const field = elements[key]
          field.disabled = !show
          field.closest('label').hidden = !show
        }
      }
      function taskControls() {
        const kind = elements.kind.value
        const existing = t.id && t.kind === kind
        if (kind === 'snapshot')
          fields.innerHTML =
            '<p>保存普通服务和场景，最多保留最近 20 份快照。不会保存程序启动参数和密钥。</p>'
        else if (kind === 'heartbeat')
          fields.innerHTML = `<label>心跳地址<input type="password" name="pingUrl" autocomplete="off" maxlength="1500" ${existing ? '' : 'required'} placeholder="${existing ? '留空保留原地址' : 'https://hc-ping.com/UUID'}"></label><p>每次以 POST 发送空心跳，不携带设备信息。自托管地址应以 /ping/UUID 结尾。</p>`
        else if (kind === 'workspace')
          fields.innerHTML = `<label>工作场景<select required name="target">${list(scenes, t.target, '请先在服务总览保存工作场景')}</select></label><p>依次启动场景中可启停的服务，并等待端口就绪。不会自动打开网页。场景修改后请重新选择。</p>`
        else {
          const options = items.filter(
            (c) =>
              kind === 'check' ||
              (kind === 'certificate'
                ? c.base.startsWith('https://')
                : c.kind === kind && (kind !== 'backrest' || c.param)),
          )
          const msg =
            kind === 'certificate'
              ? '请选择已配置的 HTTPS 连接'
              : kind === 'backrest'
                ? '请先添加含计划 ID 的 Backrest 连接'
                : '请先在工具集成添加对应连接'
          fields.innerHTML = `<label>已保存的工具连接<select required name="target">${list(options, t.target, msg)}</select></label>`
          if (kind === 'ntfy') {
            fields.insertAdjacentHTML(
              'beforeend',
              '<label>推送内容<input name="message" type="text" maxlength="1000" autocomplete="off"></label>',
            )
            elements.target.onchange = () => {
              const keep = existing && elements.target.value === t.target
              elements.message.required = !keep
              elements.message.placeholder = keep ? '留空保留原内容' : '输入要推送的消息'
            }
            elements.target.onchange()
          }
          if (kind === 'backrest')
            fields.insertAdjacentHTML(
              'beforeend',
              '<p>仅提交此连接中指定的备份计划，请在 Backrest 核实备份结果。</p>',
            )
          if (kind === 'certificate')
            fields.insertAdjacentHTML(
              'beforeend',
              `<label>提前提醒天数<input name="days" required type="number" min="1" max="90" value="${t.days || 14}"></label>`,
            )
          if (kind === 'certificate' || kind === 'check') {
            fields.insertAdjacentHTML(
              'beforeend',
              `<label>发现异常时通知<select name="notify">${option('', '仅写入执行记录')}${items
                .filter((c) => c.kind === 'ntfy')
                .map((c) => option(c.id, c.label, c.id === t.notify))
                .join('')}</select></label>`,
            )
          }
        }
      }
      elements.kind.onchange = taskControls
      elements.repeat.onchange = scheduleControls
      taskControls()
      scheduleControls()
      const del = form.querySelector('.jb-delete')
      if (del)
        del.onclick = () =>
          popup(
            '删除任务',
            `<p>删除「${esc(t.name)}」后，已保存的快照和执行记录会保留。</p>`,
            '确认删除',
            () => post('remove', { id: t.id, confirm: true }, '任务已删除'),
            true,
          )
    })
  }

  function choose(e) {
    const el = e.target.closest('[data-job]')
    if (!el || busyTask) return
    const id = el.closest('[data-job-id]')?.dataset.jobId
    const task = model?.tasks?.find((t) => t.id === id)
    switch (el.dataset.job) {
      case 'refresh':
        return refresh()
      case 'new':
        return editor()
      case 'edit':
        if (task) return editor(task)
        break
      case 'toggle':
        if (!task) return
        if (task.enabled) return post('toggle', { id, enable: false }, '任务已暂停')
        return popup(
          '启用定时任务',
          `<p>${esc(task.name)} · ${esc(kinds[task.kind])}</p><p>允许 Orbit 在后台按计划执行。执行时间为${esc(schedule(task))}。</p>`,
          '确认启用',
          () => post('toggle', { id, enable: true, confirm: true }, '任务已启用'),
        )
      case 'run':
        if (!task) return
        return popup(
          '立即运行',
          `<p>${esc(task.name)} · ${esc(kinds[task.kind])}</p><p>提交后会在后台执行一次。关闭页面不会取消任务。</p>`,
          '确认运行',
          () => post('run', { id, confirm: true }, '任务已提交'),
        )
      case 'capture':
        return post('capture', {}, '已保存配置快照')
      case 'preview':
        return post('preview', { id }, '', (report) => preview(id, report))
      case 'snapshots':
        moreSnaps = !moreSnaps
        return draw()
      case 'history':
        moreHistory = !moreHistory
        return draw()
    }
  }
  return { show, hide, refresh }
})()
