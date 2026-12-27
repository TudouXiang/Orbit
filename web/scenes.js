// Workspaces remember a sequence of saved ports. Each step is checked against
// its original service before a process is started or a page is opened.
const scenes = (() => {
  const workspaces = () => state.config.workspaces || []
  const button = (action, glyph, title, text = '', cls = '') =>
    `<button type="button" class="${cls}" data-scene="${action}" title="${escapeText(title)}" aria-label="${escapeText(title)}">${icon(glyph, 16)}${text}</button>`
  const identity = (s) =>
    `${tile(s.icon)}<span class="scene-name"><b title="${escapeText(s.name)}">${escapeText(s.name)}</b><small>:${s.port} · ${s.managed ? '托管程序' : localAdapter(s) ? '本机程序' : s.unit ? '系统服务' : '仅监测'}</small></span>`

  function show() {
    if (!state || busy) return
    if (!services().length)
      return popup('一键开工', '<p>先添加本机服务，再把常用的服务组合成一个场景。</p>', '添加服务', () =>
        edit(),
      )
    const list = workspaces()
    const rows = list
      .map((w, i) => {
        const items = w.steps.map((st) => service(st.port))
        const names = escapeText(items.map((s, j) => s?.name || ':' + w.steps[j].port).join(' → '))
        return `<div class="scene-row" data-index="${i}">
        <span class="scene-stack">${items
          .slice(0, 2)
          .map((s) => tile(s?.icon))
          .join('')}</span>
        <span class="scene-name"><b title="${escapeText(w.name)}">${escapeText(w.name)}</b><small title="${names}">${names}</small></span>
        ${button('run', 'play', '开工 · ' + w.name, '开工', 'soft')}
        ${button('edit', 'edit', '编辑场景 · ' + w.name)}
        ${button('delete', 'trash', '删除场景 · ' + w.name)}
      </div>`
      })
      .join('')
    popup(
      '一键开工',
      `<section class="scene-box">
      <p>${list.length ? '按顺序启动服务，已运行的直接使用。' : '把常用服务排好顺序，一键启动并打开网页。'}</p>
      <div class="scene-scroll">${rows}</div>
      <div class="dialogActions">${button('add', 'plus', '新建场景', '新建场景', 'primary')}</div>
    </section>`,
    )
    modal.querySelector('.scene-box').onclick = (e) => {
      const action = e.target.closest('[data-scene]')?.dataset.scene
      const w = list[e.target.closest('[data-index]')?.dataset.index]
      if (action === 'add') editor()
      if (action === 'edit') editor(w)
      if (action === 'run') run(w)
      if (action === 'delete') {
        popup(
          '删除场景',
          `<p>确定删除「${escapeText(w.name)}」？已有服务和运行状态都会保留。</p>`,
          '删除场景',
          () => save('removeWorkspace', w),
          true,
        )
        back()
      }
    }
  }

  function back() {
    const cancel = modal.querySelector('.dialogActions [data-do="close"]')
    cancel.removeAttribute('data-do')
    cancel.onclick = show
  }

  async function save(action, workspace) {
    if (busy) return
    const form = modal.querySelector('form')
    const error = form.querySelector('.form-error')
    const submit = form.querySelector('[type=submit]')
    busy = true
    submit.disabled = true
    error.textContent = ''
    try {
      if (loading) await loading
      await api('action', { action, workspace })
      await refresh(false, true)
      busy = false
      if (modal.open && form.isConnected) show()
      toast(action === 'saveWorkspace' ? '场景已保存' : '场景已删除')
    } catch (e) {
      error.textContent = e.message
      effects.reject(error)
      refresh(false, true)
    } finally {
      submit.disabled = false
      busy = false
    }
  }

  function editor(w) {
    const steps = w?.steps.map((st) => ({ ...st })) || []
    const catalog = new Map(services().map((s) => [s.port, s]))
    if (w && (!workspaces().some((ws) => ws.id === w.id) || steps.some((st) => !catalog.has(st.port)))) {
      toast('场景已变更，请重新选择', true)
      return show()
    }
    popup(
      w ? '编辑场景' : '新建场景',
      `<section class="scene-box">
      <label>场景名称<input name="name" required maxlength="32" autofocus placeholder="例如，开发环境" value="${escapeText(w?.name)}"></label>
      <label>启动顺序<select aria-label="添加服务到场景"><option value="">选择要添加的服务…</option>
        ${[...catalog.values()].map((s) => `<option value="${s.port}">${escapeText(s.name)} · :${s.port}${!s.unit && !s.managed ? '（仅监测）' : ''}</option>`).join('')}
      </select></label>
      <div class="scene-scroll"></div>
      <p>按顺序等待端口就绪。仅监测的服务需提前手动启动。</p>
    </section>`,
      '保存场景',
      (f) => {
        const name = f.get('name').trim()
        if (!name || !steps.length) {
          const error = modal.querySelector('.form-error')
          error.textContent = !name ? '请填写场景名称' : '请至少选择一个服务'
          effects.reject(error)
          return
        }
        save('saveWorkspace', { id: w?.id || '', name, steps })
      },
    )
    back()
    const select = modal.querySelector('select')
    const rows = modal.querySelector('.scene-scroll')
    function draw() {
      const selected = new Set(steps.map((st) => st.port))
      select.disabled = steps.length >= 32 || steps.length === catalog.size
      select.options[0].textContent = select.disabled
        ? '已选择 ' + steps.length + ' 个服务'
        : '选择要添加的服务…'
      for (const option of select.options) option.disabled = selected.has(+option.value)
      select.value = ''
      rows.innerHTML = steps
        .map(({ port, open }, i) => {
          const s = catalog.get(port)
          return `<div class="scene-row" data-index="${i}">
          <span class="scene-seq">${i + 1}</span>${identity(s)}
          ${s.protocol === 'tcp' ? '<small>TCP</small>' : `<label><input type="checkbox" aria-label="打开 ${escapeText(s.name)} 网页" ${open ? 'checked' : ''}>开网页</label>`}
          ${button('up', 'chevron', '上移 ' + s.name)}
          ${button('down', 'chevron', '下移 ' + s.name)}
          ${button('remove', 'close', '移除 ' + s.name)}
        </div>`
        })
        .join('')
      if (steps.length) {
        rows.firstElementChild.querySelector('[data-scene=up]').disabled = true
        rows.lastElementChild.querySelector('[data-scene=down]').disabled = true
      }
    }
    select.onchange = () => {
      const s = catalog.get(+select.value)
      if (!s || select.disabled) return
      steps.push({ port: s.port, open: s.protocol !== 'tcp' })
      draw()
      rows.scrollTop = rows.scrollHeight
      modal.querySelector('.form-error').textContent = ''
    }
    rows.onchange = (e) => {
      steps[+e.target.closest('[data-index]').dataset.index].open = e.target.checked
    }
    rows.onclick = (e) => {
      const action = e.target.closest('[data-scene]')?.dataset.scene
      if (!action) return
      const i = +e.target.closest('[data-index]').dataset.index
      const j = action === 'up' ? i - 1 : action === 'down' ? i + 1 : i
      if (action === 'remove') steps.splice(i, 1)
      else [steps[i], steps[j]] = [steps[j], steps[i]]
      draw()
      const row = rows.children[Math.min(j, steps.length - 1)]
      const next =
        row?.querySelector(`[data-scene=${action}]:enabled`) ||
        row?.querySelector('button:enabled') ||
        select
      next.focus()
    }
    draw()
  }

  function run(w) {
    if (!state || busy) return
    const saved = workspaces().find((ws) => ws.id && ws.id === w?.id)
    const steps = (saved?.steps || []).map((st) => ({ ...st, item: service(st.port) }))
    if (
      !steps.length ||
      steps.some((st) => !st.item || (st.open && !['http', 'https'].includes(st.item.protocol)))
    ) {
      toast('场景已变更，请刷新后再试', true)
      refresh(false, true)
      return
    }
    const start = () => execute(saved, steps)
    if (steps.some((st) => st.item.managed || localAdapter(st.item))) return programs.access(start)
    return start()
  }

  async function execute(w, steps) {
    popup(
      w.name,
      `<section class="scene-box scene-run">
      <p role="status"></p>
      <div class="scene-scroll">${steps
        .map(
          ({ item }, i) => `<div class="scene-row">
        <span class="scene-seq">${i + 1}</span>${identity(item)}<span class="scene-status">等待中</span>
      </div>`,
        )
        .join('')}</div>
      <p class="scene-note">取消后不再执行后续步骤，已发出的启动请求会继续。</p>
      <div class="dialogActions"><button type="button" data-do="close">取消开工</button></div>
    </section>`,
    )
    const panel = modal.querySelector('.scene-run')
    const rows = panel.querySelector('.scene-scroll').children
    const progress = panel.querySelector('[role=status]')
    const note = panel.querySelector('.scene-note')
    const cancel = panel.querySelector('.dialogActions button')
    const ctrl = new AbortController()
    const { signal } = ctrl
    const active = () => panel.isConnected && modal.open
    // A previous dialog (e.g. quick search) may still have a queued close event.
    modal.addEventListener(
      'close',
      () => {
        if (!active()) ctrl.abort()
      },
      { signal },
    )
    let blocked = 0
    let i = 0
    let timer
    try {
      for (const st of steps) {
        const s = st.item
        const row = rows[i]
        const label = row.querySelector('.scene-status')
        const badge = row.querySelector('.scene-seq')
        row.dataset.state = 'working'
        row.scrollIntoView({ block: 'nearest' })
        progress.textContent = `正在准备 ${s.name} · ${i + 1} / ${steps.length}`
        label.textContent = '检查中'
        timer = setTimeout(() => ctrl.abort(), 30000)
        const started = await prepare(w.id, s, label, signal, active)
        clearTimeout(timer)
        if (!active() || signal.aborted) return
        row.dataset.state = 'ready'
        badge.innerHTML = icon('check', 16)
        label.textContent = started ? '已启动' : '已就绪'
        if (st.open) {
          const url = local(s)
          const destination = preferences.destination(url)
          const opened = destination && openPage(destination)
          if (destination && !opened) blocked++
          label.innerHTML = link(url, '打开 ' + s.name, opened ? '已打开' : '打开网页')
        }
        i++
      }
      progress.textContent = `${steps.length} 个服务已全部就绪`
      note.textContent = ''
    } catch (e) {
      if (!active()) return
      rows[i].dataset.state = 'error'
      rows[i].querySelector('.scene-seq').innerHTML = icon('alert', 16)
      rows[i].querySelector('.scene-status').textContent = '未就绪'
      progress.textContent = '已暂停 · ' + steps[i].item.name
      note.textContent = signal.aborted ? '等待超过 30 秒，请检查服务及端口后重试。' : e.message
      note.classList.add('scene-error')
      cancel.before(
        Object.assign(document.createElement('button'), {
          type: 'button',
          textContent: '返回场景',
          onclick: show,
        }),
      )
    } finally {
      clearTimeout(timer)
      ctrl.abort()
      units = null
      refresh(false, true)
    }
    if (blocked) {
      const hint = document.createElement('p')
      hint.textContent = '浏览器拦截了新窗口，点击「打开网页」即可访问。'
      note.after(hint)
    }
    cancel.textContent = '完成'
    cancel.className = 'primary'
  }

  async function prepare(id, s, label, signal, active) {
    let started = false
    const path = 'ready?port=' + s.port + '&workspace=' + encodeURIComponent(id)
    for (;;) {
      if (!active() || signal.aborted) throw Error('已取消')
      const result = await api(path, undefined, signal)
      if (!active() || signal.aborted) throw Error('已取消')
      const fields = ['port', 'name', 'protocol', 'path', 'unit', 'managed', 'icon', 'remote']
      if (!result.service || fields.some((k) => result.service[k] !== s[k]))
        throw Error('服务配置已变更，请重新选择场景。')
      if (result.ready) return started
      if (!s.unit && !s.managed)
        throw Error('此服务仅监测端口。请先手动启动，或在「编辑服务」中设置启停方式。')
      if (result.state === 'stopped' && !started) {
        label.textContent = '正在启动'
        await api('action', { action: 'start', service: s, port: s.port, workspace: { id } }, signal)
        started = true
        continue
      }
      if (!['running', 'starting', 'stopped'].includes(result.state))
        throw Error('无法确认运行状态，请检查服务的启停配置。')
      if (started && s.managed && result.state === 'stopped')
        throw Error('托管程序已退出，请查看运行日志。')
      label.textContent = '等待端口'
      await new Promise((resolve) => setTimeout(resolve, 800))
    }
  }

  function openPage(url) {
    // Browsers often block a second tab or an async launch. Keep a normal link
    // in every ready row so users can always reach the page with a single click.
    try {
      const tab = window.open(url, '_blank')
      if (!tab) return false
      tab.opener = null
      return true
    } catch {
      return false
    }
  }
  return { show, run }
})()
