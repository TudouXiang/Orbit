// Loaded only when version management opens. Status polls skip digest scans.
const updates = (() => {
  const esc = escapeText
  const text = (s) => '<p>' + esc(s) + '</p>'
  const action = (key, label, iconName) =>
    '<button class="pick" type="button" data-update="' + key + '">' +
    icon(iconName) + esc(label) + icon('arrow') + '</button>'
  const on = (key, fn) => {
    const b = modal.querySelector('[data-update="' + key + '"]')
    if (b) b.onclick = fn
  }
  function show() {
    return programs.access(async () => {
      const previous = modal.querySelector('form')
      const data = await api('update')
      if (!previous?.isConnected || !modal.open) return
      popup(
        'Orbit 版本',
        '<div class="pair">当前版本<b>' + esc(data.version) + '</b></div>' +
          '<div class="pair">运行平台<b>' + esc(data.platform) + '</b></div>' +
          (data.last?.message ? text('上次操作 · ' + data.last.message) : '') +
          (data.problem ? text(data.problem) : '') +
          (data.install ? action('install', '安装预置版本', 'refresh') : '') +
          (data.check ? text('预置版本 · ' + data.check) : '') +
          (data.rollback ? action('rollback', '回退到上一版', 'history') : '') +
          (data.previous ? text('上一版 · ' + data.previous) : '') +
          (!data.problem && !data.install && !data.check ? text('尚未发现预置版本。') : '') +
          text('仅使用本机预置文件。将受信任的 ' + data.artifact + ' 和 SHA256SUMS 放到以下目录，然后重新检查。') +
          '<code class="program-path">' + esc(data.folder) + '</code>' +
          action('check', '重新检查', 'search'),
      )
      modal.scrollTop = 0
      on('check', show)
      for (const key of ['install', 'rollback']) on(key, () => confirmRelease(data, key))
    })
  }
  function confirmRelease(data, op) {
    const title = op === 'install' ? '安装预置版本' : '回退到上一版'
    popup(
      title,
      text('Orbit 会短暂离线。正在运行且已设为随 Orbit 启动的插件会重启。请保存工作，确认文件来源及 SHA-256。') +
        '<code class="program-path">' + esc(data[op]) + '</code>' +
        text('仅切换程序文件，配置与插件数据保持原样。新版本启动检查失败时会自动尝试恢复。'),
      '确认并重启',
      () => programs.access(async () => {
        const b = modal.querySelector('[type=submit]')
        if (b.disabled) return
        b.disabled = true
        try {
          const { id } = await api('update', { op, sha256: data[op], confirm: true })
          if (b.isConnected && modal.open) await follow(id)
        } finally {
          b.disabled = false
        }
      }),
      op === 'rollback',
    )
  }
  async function follow(id) {
    popup('正在切换版本', '<p role="status">正在等待 Orbit 重新上线，关闭此窗口不会中止切换。</p>')
    const status = modal.querySelector('[role=status]')
    const end = Date.now() + 125000
    while (status.isConnected && modal.open && Date.now() < end) {
      await new Promise((resolve) => setTimeout(resolve, 1500))
      if (!status.isConnected || !modal.open) return
      try {
        const result = await api('update?status=1', undefined, AbortSignal.timeout(4000))
        if (result.id !== id || !status.isConnected || !modal.open) continue
        status.textContent = result.message
        if (result.status === 'pending') continue
        popup(
          result.status === 'done' ? '切换完成' : '切换结果',
          text(result.message) + action('reload', '重新载入 Orbit', 'refresh'),
        )
        on('reload', () => location.reload())
        return
      } catch {
        status.textContent = 'Orbit 正在重启，稍后将自动重连…'
      }
    }
    if (status.isConnected) status.textContent = '尚未收到切换结果。请重新打开版本管理或检查本机更新助手日志。'
  }
  return { show }
})()
