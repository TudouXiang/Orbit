const programs = (() => {
  const states = { running: '运行中', stopped: '已停止', starting: '启动中', stopping: '停止中' }
  const active = (el) => modal.open && el.isConnected
  let verifying = false

  function report(error, dialog = modal) {
    const note = dialog.open && dialog.querySelector('.form-error')
    if (!note) return toast(error.message, true)
    note.textContent = error.message
    effects.reject(note)
  }

  // Keep the original editor/confirmation intact until the operator is verified.
  function unlock(path) {
    const panel = document.createElement('dialog')
    panel.className = 'program-unlock'
    panel.setAttribute('aria-labelledby', 'operator-title')
    panel.innerHTML = `<form autocomplete="off">
      <div class="dialogTitle" id="operator-title">验证本机托管权限
        <button type="button" aria-label="关闭">${icon('close')}</button>
      </div>
      <p>托管程序会以 Orbit 的权限运行。请选择本机的密钥文件，或粘贴文件内容。</p>
      <code class="program-path">${escapeText(path)}</code>
      <button type="button" class="pick">${icon('folder')}选择 operator.key${icon('arrow')}</button>
      <input type="file" hidden accept=".key">
      <label>托管密钥<input type="password" autocomplete="off" maxlength="1024" required placeholder="粘贴密钥，仅在当前标签页保存"></label>
      <div class="form-error" role="alert"></div>
      <div class="dialogActions"><button type="button">取消</button><button type="submit" class="primary">验证并继续</button></div>
    </form>`
    document.body.append(panel)
    const form = panel.querySelector('form')
    const file = form.querySelector('[type=file]')
    const input = form.querySelector('[type=password]')
    const submit = form.querySelector('[type=submit]')
    form.querySelector('.pick').onclick = () => file.click()
    form
      .querySelectorAll('button:not(.pick)[type=button]')
      .forEach((el) => (el.onclick = () => panel.close()))
    file.onchange = async () => {
      const key = file.files[0]
      if (!key) return
      file.value = ''
      input.value = ''
      try {
        if (key.size > 1024) throw Error('请选择 Orbit 生成的 operator.key 文件')
        input.value = (await key.text()).trim()
        form.requestSubmit()
      } catch (e) {
        report(e, panel)
      }
    }
    form.onsubmit = async (event) => {
      event.preventDefault()
      if (!panel.open || submit.disabled) return
      submit.disabled = true
      try {
        const key = input.value.trim()
        if (!/^[!-~]{24,1024}$/.test(key)) throw Error('请检查密钥是否完整')
        sessionStorage.orbitOperator = key
        const { allowed } = await api('operator')
        if (!allowed || !panel.open) throw Error('密钥不匹配，请使用当前主机的 operator.key')
        panel.close('verified')
      } catch (e) {
        sessionStorage.removeItem('orbitOperator')
        if (panel.open) {
          report(e, panel)
          input.select()
        }
      } finally {
        submit.disabled = false
      }
    }
    panel.showModal()
    effects.open(panel)
    return new Promise((resolve) => {
      panel.onclose = () => {
        panel.remove()
        resolve(panel.returnValue === 'verified')
      }
    })
  }

  async function access(callback) {
    if (verifying) return false
    const previous = modal.open && modal.querySelector('form')
    const locationAtStart = location.href
    verifying = true
    try {
      const { allowed, available, keyFile } = await api('operator')
      if (!available) throw Error('托管密钥不可用，请检查 Orbit 配置目录的文件权限后重启')
      if (!allowed) {
        sessionStorage.removeItem('orbitOperator')
        if (!(await unlock(keyFile))) return false
      }
    } catch (e) {
      report(e)
      return false
    } finally {
      verifying = false
    }
    if (location.href !== locationAtStart || (previous ? !active(previous) : modal.open)) return false
    try {
      return callback ? await callback() : true
    } catch (e) {
      report(e)
      return false
    }
  }

  function editProgram(s) {
    if (!s || !service(s.port)) return toast('请先添加服务', true)
    if (s.unit) return toast('请先在编辑服务中解除系统服务关联', true)
    return access(async () => {
      const preset = s.managed ? await api('program?port=' + s.port) : {}
      const managed = state.processes?.[s.port]
      const running = managed && managed.state !== 'stopped'
      const windows = state.platform === 'windows'
      const sample = windows ? 'C:\\Program Files\\nodejs\\node.exe' : '/usr/bin/node'
      const args = preset.args || []
      const multiline = args.some((a) => !a || /[\r\n]/.test(a))
      const template = managed?.template
      const statusNote = template
        ? '启动命令由插件维护，可在插件管理中设置随 Orbit 启动或添加新实例。'
        : running
        ? '修改配置或解除托管前，请先停止程序。'
        : listener(s.port)
          ? '端口已被占用。Orbit 不会接管现有进程，请在启动前释放端口。'
          : '保存后可在服务列表中启动。退出 Orbit 时，托管程序也会停止。'
      popup(
        '程序托管',
        `<section class="program-editor">
          <div class="program-heading">${tile(s.icon)}<b>${escapeText(s.name)}</b><span>:${s.port}</span></div>
          <p>${statusNote}</p>
          <label>可执行文件<input required name="executable" autocomplete="off" spellcheck="false" placeholder="${sample}" value="${escapeText(preset.executable)}"></label>
          <label>工作目录<input name="dir" autocomplete="off" spellcheck="false" placeholder="留空使用可执行文件所在目录" value="${escapeText(preset.dir)}"></label>
          <div class="program-arg-title"><label for="program-args">启动参数</label>
            <button type="button" class="program-format"></button>
          </div>
          <textarea id="program-args" name="args" rows="3" spellcheck="false"></textarea>
          <p class="program-arg-help"></p>
          <label class="program-restart"><input type="checkbox" name="restart" ${preset.restart ? 'checked' : ''}>异常退出时自动重启 <small>连续失败最多重试 3 次</small></label>
        </section>`,
        template ? '插件管理' : '保存配置',
        async (form) => {
          if (template) {
            modal.close()
            location.hash = 'plugins'
            return
          }
          try {
            const path = (name) =>
              form
                .get(name)
                .trim()
                .replace(/^"(.+)"$/, '$1')
            const program = {
              executable: path('executable'),
              dir: path('dir'),
              args: readArgs(),
              restart: form.has('restart'),
            }
            await change('save', s, '已保存启动配置', s.port, s, { program })
          } catch (e) {
            report(e)
          }
        },
      )
      const field = $('#program-args')
      const format = $('.program-format')
      let json = multiline
      function readArgs() {
        if (!json) return field.value.split('\n').filter((a) => a.length)
        try {
          const list = JSON.parse(field.value || '[]')
          if (Array.isArray(list) && list.every((a) => typeof a === 'string')) return list
        } catch {}
        throw Error('启动参数应为 JSON 字符串数组，例如 ["server.js", "--port", "' + s.port + '"]')
      }
      function renderArgs(list) {
        field.value = json ? JSON.stringify(list) : list.join('\n')
        field.placeholder = json ? '[]' : 'server.js\n--port\n' + s.port
        format.textContent = json ? '按行填写' : '用 JSON 填写'
        $('.program-arg-help').textContent = json
          ? '每个字符串是一个参数，可包含空格、换行或空字符串。'
          : '每行一个参数，含空格的路径无需加引号。请勿在参数中保存密码。'
      }
      renderArgs(args)
      format.onclick = () => {
        try {
          const list = readArgs()
          if (json && list.some((a) => !a || /[\r\n]/.test(a)))
            throw Error('空参数和换行仅支持 JSON 方式')
          json = !json
          renderArgs(list)
          modal.querySelector('.form-error').textContent = ''
          field.focus()
        } catch (e) {
          report(e)
        }
      }
      if (template) {
        for (const el of modal.querySelectorAll('.program-editor input, .program-editor textarea'))
          el.readOnly = true
        modal.querySelector('.program-restart').hidden = true
        modal.querySelector('[name=restart]').disabled = true
      }
      if (s.managed) {
        const detach = document.createElement('button')
        detach.type = 'button'
        detach.className = 'program-detach'
        detach.textContent = '解除托管'
        modal.querySelector('.dialogActions').prepend(detach)
        detach.onclick = () =>
          popup(
            '解除托管',
            `<p>将删除「${escapeText(s.name)}」的启动配置和日志。服务地址与本机文件会保留。</p>`,
            '确认解除',
            () => change('save', { ...s, managed: '' }, '已解除托管', s.port, s).catch(report),
            true,
          )
      }
    })
  }

  async function copyText(value, button, note) {
    try {
      await navigator.clipboard.writeText(value)
      note.textContent = '已复制'
      effects.copied(button)
    } catch {
      note.textContent = '复制失败，请手动选择文字'
      effects.reject(button)
    }
  }

  function logs(s) {
    if (!s?.managed) return toast('请先配置程序托管', true)
    return access(() => {
      popup(
        '程序日志',
        `<section class="program-logs">
          <div class="program-heading"><b>${escapeText(s.name)}</b><span>:${s.port}</span><span class="program-state"></span></div>
          <div class="program-tools">
            <input type="search" aria-label="过滤日志" placeholder="过滤日志" autocomplete="off">
            <button type="button" class="soft program-pause" aria-pressed="false">暂停</button>
            <button type="button" class="soft program-copy">${icon('copy', 15)}复制</button>
          </div>
          <pre tabindex="0" aria-label="程序输出"></pre>
          <div class="program-caption"><span>正在获取日志…</span><span role="status"></span></div>
        </section>`,
      )
      const panel = $('.program-logs')
      const output = panel.querySelector('pre')
      const search = panel.querySelector('input')
      const pause = panel.querySelector('.program-pause')
      const copy = panel.querySelector('.program-copy')
      const caption = panel.querySelector('.program-caption span')
      const note = panel.querySelector('[role=status]')
      const badge = panel.querySelector('.program-state')
      let lines = [],
        text = '',
        paused = false,
        timer,
        reading = false
      function display() {
        const term = search.value.toLowerCase()
        const matches = term ? lines.filter((line) => line.toLowerCase().includes(term)) : lines
        text = matches.join('\n')
        const next = text || (term ? '没有匹配的日志' : '暂无输出，程序启动后的日志会显示在这里。')
        if (output.textContent !== next) {
          output.textContent = next
          output.scrollTop = output.scrollHeight
          note.textContent = ''
        }
        copy.disabled = !text
        caption.textContent =
          (paused ? '已暂停' : '跟随最新') + ' · ' + matches.length + ' 行 · 最多保留 300 行'
      }
      async function read() {
        clearTimeout(timer)
        if (!active(panel) || paused || document.hidden || reading) return
        reading = true
        try {
          const data = await api('logs?port=' + s.port)
          if (!active(panel) || paused) return
          const status = data.status
          badge.textContent = states[status.state] + (status.pid ? ' · PID ' + status.pid : '')
          badge.classList.toggle('running', status.state === 'running')
          modal.querySelector('.form-error').textContent = status.error || ''
          lines = data.lines || []
          display()
        } catch (e) {
          if (active(panel)) {
            report(e)
            setPaused(true)
          }
        } finally {
          reading = false
          if (active(panel) && !paused && !document.hidden) timer = setTimeout(read, 2000)
        }
      }
      function setPaused(value) {
        paused = value
        pause.textContent = paused ? '继续' : '暂停'
        pause.setAttribute('aria-pressed', String(paused))
        clearTimeout(timer)
        display()
        if (!paused) {
          output.scrollTop = output.scrollHeight
          read()
        }
      }
      pause.onclick = () => setPaused(!paused)
      output.onscroll = () => {
        if (!paused && output.scrollHeight - output.clientHeight - output.scrollTop > 20) setPaused(true)
      }
      copy.disabled = true
      copy.onclick = () => copyText(text, copy, note)
      search.oninput = display
      document.addEventListener('visibilitychange', read)
      modal.addEventListener('close', function cleanup() {
        if (active(panel)) return
        clearTimeout(timer)
        document.removeEventListener('visibilitychange', read)
        modal.removeEventListener('close', cleanup)
        panel.remove()
      })
      read()
    })
  }

  function inspect(s) {
    const port = Number(s?.port || s)
    if (!Number.isInteger(port) || port < 1 || port > 65535) return toast('请选择本机端口', true)
    popup(
      '端口详情',
      `<section class="program-port" data-port="${port}">
        <div class="program-heading">${icon('discover', 20)}<b>TCP · ${port}</b>
          <button type="button" class="program-check">${icon('refresh', 15)}重新检查</button>
        </div>
        <div class="program-result" role="status"></div>
      </section>`,
    )
    const panel = $('.program-port')
    const result = panel.querySelector('.program-result')
    const check = panel.querySelector('.program-check')
    const pair = (label, value) =>
      `<div class="pair">${label}<b>${escapeText(value || '未知')}</b></div>`
    async function examine() {
      check.disabled = true
      result.textContent = '正在检查本机监听进程…'
      modal.querySelector('.form-error').textContent = ''
      try {
        const { listener: current, path, status, locked } = await api('listener?port=' + port)
        if (!active(panel)) return
        const saved = service(port)
        const managed = saved?.managed && (status || state.processes?.[port])
        const name = current?.process || '未知进程'
        let warning = ''
        if (current && saved?.managed && managed?.state === 'stopped')
          warning = '托管程序已停止，但端口仍被占用。请先释放端口，或为程序更换端口。'
        else if (current?.pid && managed?.pid && current.pid !== managed.pid)
          warning = '监听进程与托管主进程不同。请核对路径，确认是否为该程序的子进程。'
        else if (current?.unit && saved?.unit && current.unit !== saved.unit)
          warning = '当前监听的系统服务与原关联不同，请检查是否存在端口冲突。'
        result.innerHTML = `<p class="${warning ? 'program-warning' : ''}">${warning || (current ? '端口正在使用。' : '当前未发现监听此端口的进程。')}</p>
          ${saved ? pair('我的服务', saved.name) : ''}
          ${managed ? pair('托管程序', states[managed.state] + (managed.pid ? ' · PID ' + managed.pid : '')) : ''}
          ${current ? pair('监听进程', name) + pair('进程 ID', current.pid) : ''}
          ${current?.unit ? pair('系统服务', current.unit) : ''}
          ${
            !current
              ? ''
              : locked
                ? `<div class="program-path-title">可执行文件<button type="button" class="program-reveal">${icon('lock', 15)}解锁路径</button></div>`
                : `<div class="program-path-title">可执行文件<span role="status"></span>
            ${path ? `<button type="button">${icon('copy', 15)}复制路径</button>` : ''}</div>
            <code class="program-path">${escapeText(path || '无法读取进程路径')}</code>`
          }
          ${!saved && current ? `<button type="button" class="pick">${icon('plus')}添加到我的服务</button>` : ''}`
        const pathButton = result.querySelector('.program-path-title button')
        if (pathButton)
          pathButton.onclick = locked
            ? () => access(examine)
            : () => copyText(path, pathButton, result.querySelector('[role=status]'))
        const add = result.querySelector('.pick')
        if (add) add.onclick = () => edit(null, { ...current, port })
      } catch (e) {
        if (active(panel)) {
          result.textContent = ''
          report(e)
        }
      } finally {
        check.disabled = false
      }
    }
    check.onclick = examine
    examine()
  }

  return { access, edit: editProgram, logs, inspect }
})()
