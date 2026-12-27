// Actions run only after a deliberate selection.
const quick = (() => {
  function go(key) {
    if (page === key) navigate()
    else location.hash = key
  }

  function commands() {
    const items = []
    const add = (label, hint, mark, run, tags = '') =>
      items.push({ label, hint, mark, run, search: [label, hint, tags].join(' ').toLowerCase() })

    for (const s of work.sorted(services())) {
      add(
        s.name,
        ':' + s.port + ' · ' + (s.protocol === 'tcp' ? '复制' : '打开'),
        tile(s.icon),
        () => {
          if (s.protocol === 'tcp') return copy(copyAddress(s), $('.tools'))
          const dest = preferences.destination(local(s))
          if (!dest) return toast('该服务仅可在主机上打开', true)
          window.open(dest, '_blank', 'noopener,noreferrer')
        },
        `服务 ${s.unit} ${local(s)} ${s.remote} ${s.protocol}`,
      )
      items.at(-1).service = s
    }
    for (const w of state.config.workspaces || [])
      add(w.name, '启动场景', icon('play'), () => scenes.run(w), '场景 工作 一键开工')
    add('工作场景', '管理', icon('play'), scenes.show, '一键开工')
    add('沉浸时钟', '山景', icon('clock'), () => $('[data-do=cinema]')?.click(), '全屏 clock cinema')
    for (const [key, name] of Object.entries({
      atlas: '服务星图',
      list: '列表视图',
    })) {
      add(
        name,
        '视图',
        icon(key === 'atlas' ? 'orbit' : key),
        () => {
          localStorage.orbitView = view = key
          go('home')
        },
        key,
      )
    }
    for (const [key, name] of Object.entries({ ...pages, units: labels.units })) {
      add(name, '前往', icon(key === 'units' ? 'server' : key), () => go(key), key + ' ' + labels[key])
    }
    for (const [key, name] of Object.entries(bench.labels))
      add(name, '工作台', icon(bench.marks[key]), () => go(key), bench.tags[key])
    if (typeof wardrobe !== 'undefined')
      add('界面风格', '外观', icon('style'), () => wardrobe.show(), '换肤 主题 配色 皮肤')
    add('控制台设置', '偏好', icon('settings'), settings, '设置 settings 玻璃 动效')
    for (const [key, name] of Object.entries(palette)) {
      add(
        name,
        '山景配色',
        `<span class="quick-tone tone-${key}"></span>`,
        () => {
          localStorage.orbitAutoSky = '0'
          localStorage.orbitSky = key
          setSky(key)
          toast('已切换至' + name)
        },
        key + ' 主题 theme',
      )
    }
    return items
  }
  function openTool(target) {
    if (page === 'integrations' && typeof integrations !== 'undefined') return integrations.open(target)
    bench.takeTool = target
    go('integrations')
  }
  function diagnose(s) {
    if (page === 'diagnosis' && typeof health !== 'undefined') return health.inspect(s)
    bench.takePort = s.port
    go('diagnosis')
  }

  function show() {
    if (!state || busy || modal.open) return
    const all = commands()
    popup(
      '快捷指令',
      `
      <div class="quick">
        <div class="quick-find">${icon('search', 20)}
          <input id="quick-query" role="combobox" aria-autocomplete="list" aria-expanded="true"
            aria-controls="quick-results" autocomplete="off" autofocus
            aria-label="搜索服务、端口或指令" placeholder="搜索服务、端口或指令…">
          <span class="quick-count" aria-live="polite"></span>
        </div>
        <div id="quick-results" role="listbox" aria-label="搜索结果"></div>
        <div class="quick-hints"><kbd>↑</kbd><kbd>↓</kbd>选择 <kbd>Enter</kbd>打开 <kbd>Shift ↵</kbd>详情 <kbd>Ctrl C</kbd>复制</div>
      </div>`,
    )
    const input = $('#quick-query'),
      results = $('#quick-results')
    let matches, cursor
    function select(index, scroll) {
      results.children[cursor]?.setAttribute('aria-selected', 'false')
      cursor = index
      const el = results.children[cursor]
      if (!el) return
      el.setAttribute('aria-selected', 'true')
      input.setAttribute('aria-activedescendant', el.id)
      if (scroll) el.scrollIntoView({ block: 'nearest' })
    }
    const tools = []
    let requested = false
    function update(preserve = false) {
      const last = preserve === true ? matches?.[cursor] : null
      const query = input.value.trim().toLowerCase()
      const words = query.split(/\s+/)
      const intent = /诊断|打不开|连不上|无法访问|怎么了|检查一下|排查/
      if (intent.test(query) && query !== '故障诊断') {
        const terms = query
          .replace(intent, ' ')
          .replace(/[?？:：]/g, ' ')
          .trim()
          .split(/\s+/)
        matches = all
          .filter((item) => item.service && terms.every((word) => item.search.includes(word)))
          .map((item) => ({
            mark: icon('search'),
            label: '诊断 ' + item.label,
            hint: ':' + item.service.port + ' · 检查连接',
            run: () => diagnose(item.service),
          }))
      } else
        matches = (query ? [...all, ...tools] : all).filter((item) =>
          words.every((word) => item.search.includes(word)),
        )
      if (
        query &&
        !requested &&
        !intent.test(query) &&
        (!matches.length || /工具|接入|详情/.test(query) || matches.every((x) => x.hint === '工作台'))
      )
        loadTools()
      if (query) {
        const rank = (item) => (item.label.toLowerCase().startsWith(query) ? 0 : 1)
        matches.sort((a, b) => rank(a) - rank(b))
      }
      $('.quick-count').textContent = matches.length
      input.removeAttribute('aria-activedescendant')
      results.innerHTML =
        matches
          .map(
            ({ label, hint, mark }, index) => `
        <button type="button" role="option" tabindex="-1" aria-selected="false"
          id="quick-item-${index}" data-index="${index}">
          ${mark}<span class="quick-label">${escapeText(label)}</span>
          <small>${escapeText(hint)}</small>${icon('arrow', 15)}
        </button>`,
          )
          .join('') || '<p role="status">没有匹配项，试试服务名或端口号</p>'
      cursor = -1
      results.scrollTop = 0
      if (matches.length) select(last ? Math.max(0, matches.indexOf(last)) : 0, !!last)
    }
    function run(index, details = false) {
      if (!matches[index]) return
      modal.close()
      if (details && matches[index].service) atlas.inspect(matches[index].service)
      else matches[index].run()
    }
    input.oninput = update
    input.onkeydown = (e) => {
      if (
        (e.ctrlKey || e.metaKey) &&
        e.key.toLowerCase() === 'c' &&
        input.selectionStart === input.selectionEnd &&
        matches[cursor]?.service
      ) {
        e.preventDefault()
        return copy(copyAddress(matches[cursor].service), results.children[cursor])
      }
      if (e.isComposing || !['ArrowDown', 'ArrowUp', 'Enter'].includes(e.key)) return
      e.preventDefault()
      if (!matches.length) return
      if (e.key === 'Enter') return run(cursor, e.shiftKey)
      select((cursor + (e.key === 'ArrowDown' ? 1 : -1) + matches.length) % matches.length, true)
    }
    results.onpointermove = (e) => {
      if (e.pointerType !== 'mouse') return
      const button = e.target.closest('[data-index]')
      if (button && +button.dataset.index !== cursor) select(+button.dataset.index, false)
    }
    results.onmousedown = (e) => e.preventDefault()
    results.onclick = (e) => {
      const button = e.target.closest('[data-index]')
      if (button) run(+button.dataset.index, e.shiftKey)
    }
    update()
    input.focus()
    function loadTools() {
      requested = true
      api('apps')
        .then(({ catalog, items }) => {
          if (!input.isConnected || !modal.open) return
          for (const c of items) {
            tools.push({
              label: c.label,
              hint: '工具详情',
              mark: icon('integrations'),
              search: [c.label, c.kind, '工具 详情'].join(' ').toLowerCase(),
              run: () => openTool({ id: c.id }),
            })
          }
          for (const t of catalog)
            tools.push({
              label: t.name,
              hint: '接入工具',
              mark: icon(t.mark),
              search: [t.name, t.id, t.group, '接入 添加 工具'].join(' ').toLowerCase(),
              run: () => openTool({ kind: t.id }),
            })
          if (input.value.trim()) update(true)
        })
        .catch(() => {
          requested = false
        })
    }
  }
  document.addEventListener('keydown', (e) => {
    if (!(e.ctrlKey || e.metaKey) || e.altKey || e.shiftKey || e.key.toLowerCase() !== 'k') return
    if (!state || busy || modal.open || document.querySelector('dialog[open]')) return
    e.preventDefault()
    if (!e.repeat) show()
  })
  return { show }
})()
