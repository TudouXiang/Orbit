// Keep optional features out of the home screen's dependency graph.
const bench = (() => {
  const labels = {
    integrations: '工具集成',
    plugins: '插件管理',
    network: '网络质量',
    devices: '设备控制',
    diagnosis: '故障诊断',
    automation: '自动化',
  }
  const marks = {
    integrations: 'integrations',
    plugins: 'settings',
    network: 'globe',
    devices: 'monitor',
    diagnosis: 'alert',
    automation: 'bolt',
  }
  const tags = {
    integrations: 'ntfy Gatus Syncthing Backrest 服务 工具 连接',
    plugins: '扩展 插件 启停 本机安装 模块',
    network: 'Mihomo 网速 延迟 节点 代理',
    devices: '远程 唤醒 WOL 定时 电脑',
    diagnosis: '日志 事件 故障 自愈 知识库 AI',
    automation: '任务 调度 备份 快照',
  }
  const has = (k) => Object.hasOwn(labels, k)
  const controller = {
    integrations: () => integrations,
    plugins: () => pluginDesk,
    network: () => netcenter,
    devices: () => fleet,
    diagnosis: () => health,
    automation: () => jobs,
  }
  const el = document.getElementById('desk'),
    bar = el.querySelector('#desk-bar'),
    target = el.querySelector('#desk-root')
  let selected = '',
    host = null,
    epoch = 0
  const loaded = new Map()
  function load(k) {
    if (loaded.has(k)) return loaded.get(k)
    const urls = el.querySelector('template').content.querySelector('[data-key="' + k + '"]').dataset
    const css = document.createElement('link'),
      script = document.createElement('script')
    css.rel = 'stylesheet'
    css.href = urls.css
    script.src = urls.src
    const pending = Promise.all(
      [css, script].map(
        (item) =>
          new Promise((ok, fail) => {
            item.onload = ok
            item.onerror = () => {
              item.remove()
              fail(Error('没有载入页面资源，请检查是否已更新 Orbit'))
            }
            document.head.append(item)
          }),
      ),
    ).then(() => controller[k]())
    loaded.set(k, pending)
    return pending
  }
  function switchTo(k) {
    if (selected !== k) {
      epoch++
      if (k !== 'diagnosis') bench.takePort = 0
      if (k !== 'integrations') bench.takeTool = null
      host?.hide?.()
      host = null
      target.replaceChildren()
      selected = k
    }
    const on = has(k)
    el.hidden = !on
    document.body.classList.toggle('workspace-active', on)
    if (!on) return
    $('h1').textContent = labels[k]
    bar.innerHTML = Object.entries(labels)
      .map(
        ([id, name]) =>
          '<a href="#' +
          id +
          '" ' +
          (id === k ? 'aria-current="page"' : '') +
          '>' +
          icon(marks[id], 16) +
          name +
          '</a>',
      )
      .join('')
  }
  function render(k) {
    if (!has(k) || k !== selected || target.hasChildNodes()) return
    const generation = ++epoch
    const root = document.createElement('div')
    root.id = 'desk-' + k
    root.innerHTML = '<p class="notice" role="status">正在打开' + labels[k] + '…</p>'
    target.append(root)
    load(k)
      .then((mod) => {
        if (epoch !== generation) return
        host = mod
        root.replaceChildren()
        return mod.show(root)
      })
      .catch((e) => {
        if (epoch !== generation) return
        root.innerHTML =
          '<p class="notice">' +
          escapeText(e.message) +
          '</p><button type="button" class="soft">重新载入</button>'
        root.querySelector('button').onclick = () => location.reload()
      })
  }
  function refresh() {
    if (host?.refresh) selected === 'plugins' ? host.refresh(true) : host.refresh()
  }
  return { labels, marks, tags, has, switchTo, render, refresh }
})()
