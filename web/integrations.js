const integrations = (() => {
  const esc = escapeText
  const palette = {
    监测: '#71c4ef',
    通知: '#dfac78',
    自动化: '#c0a0f8',
    数据: '#56c6ad',
    设备: '#92a5ff',
    网络: '#74b8db',
    开发: '#ed9488',
    其他: '#abb5ca',
  }
  const tag = (t) =>
    '<span class="app-mark" style="--app-accent:' + palette[t.group] + '">' + icon(t.mark, 20) + '</span>'
  const action = (name, label, svg, cls = '') =>
    '<button type="button" class="lab-button ' +
    cls +
    '" data-app="' +
    name +
    '" title="' +
    esc(label) +
    '" aria-label="' +
    esc(label) +
    '">' +
    (svg ? icon(svg, 16) : '') +
    '<span>' +
    esc(label) +
    '</span></button>'
  const badge = (r) =>
    ({ ok: '正常', warn: '需关注', auth: '需授权', redirect: '跳转', web: '有响应', error: '异常' })[
      r?.state
    ] || '未检查'
  let root,
    data,
    types,
    group = '全部',
    filter = '',
    epoch = 0,
    loading,
    controller
  const pending = new Map()
  let frame = 0
  function redraw() {
    if (!frame)
      frame = requestAnimationFrame(() => {
        frame = 0
        paint()
      })
  }
  function hide() {
    epoch++
    root = null
    controller?.abort()
    controller = null
    pending.clear()
    loading = null
  }
  async function show(el) {
    hide()
    root = el
    controller = new AbortController()
    root.innerHTML =
      '<div class="lab-tools"><label class="lab-search">' +
      icon('search', 17) +
      '<input id="app-search" type="search" placeholder="搜索工具、用途或地址" aria-label="搜索工具"></label><select aria-label="工具分类" id="app-group"></select><span class="lab-space"></span>' +
      action('all', '检查已接入', 'refresh') +
      action('new', '接入工具', 'plus', 'primary') +
      '</div><div class="app-list" aria-live="polite"><p class="notice">正在读取工具…</p></div>'
    root.querySelector('#app-search').value = filter
    root.querySelector('#app-group').innerHTML = ['全部', '已接入', ...Object.keys(palette)]
      .map((x) => '<option ' + (group === x ? 'selected' : '') + '>' + x + '</option>')
      .join('')
    root.querySelector('#app-search').oninput = (e) => {
      filter = e.target.value
      paint()
    }
    root.querySelector('#app-group').onchange = (e) => {
      group = e.target.value
      paint()
    }
    root.onclick = handle
    data = null
    await refresh()
    if (root === el && bench.takeTool) {
      const target = bench.takeTool
      bench.takeTool = null
      open(target)
    }
  }
  function open(target) {
    if (!data || !root) return
    if (target.kind && types.has(target.kind)) return editor(types.get(target.kind), null, target.port)
    const item = data.items.find((c) => c.id === target.id)
    if (item) return target.edit ? editor(types.get(item.kind), item) : details(item)
    toast('连接已变化，请刷新', true)
  }
  async function refresh() {
    if (!root || loading) return loading
    const id = epoch
    loading = api('apps', undefined, controller.signal)
      .then((d) => {
        if (id !== epoch) return
        data = d
        types = new Map(d.catalog.map((t) => [t.id, t]))
        paint()
      })
      .catch((e) => {
        if (id === epoch) root.querySelector('.app-list').textContent = e.message
      })
      .finally(() => {
        if (id === epoch) loading = null
      })
    return loading
  }
  function paint() {
    if (!data || !root) return
    const q = filter.toLowerCase().trim().split(/\s+/)
    const matches = (t, c) =>
      (group === '全部' || (group === '已接入' ? c : group === t.group)) &&
      q.every((part) =>
        [t.name, t.help, t.group, c?.label, c?.base].join(' ').toLowerCase().includes(part),
      )
    const linked = new Set(data.items.map((c) => c.kind))
    const active = data.items.filter((c) => matches(types.get(c.kind), c))
    const newItems = data.catalog.filter((t) => !linked.has(t.id) && matches(t))
    const heading = (label, n) =>
      '<div class="lab-heading"><b>' + label + '</b><small>' + n + '</small></div>'
    const list = root.querySelector('.app-list')
    root.querySelector('[data-app=all]').disabled = !data.items.length || pending.size > 0
    root.querySelector('[data-app=new]').disabled = !data.catalog.length || data.readOnly
    if (!data.catalog.length) {
      list.innerHTML =
        '<p class="lab-empty">' +
        (data.pluginsReadOnly ? '插件配置无法读取，请检查 .plugins 文件。' : '暂无启用的工具。') +
        ' <a href="#plugins">管理插件</a></p>'
      return
    }
    list.innerHTML =
      (data.readOnly ? '<p class="notice">工具配置无法读取，请检查配置目录中的 .apps 文件。</p>' : '') +
      (data.locked
        ? '<div class="lab-foot"><span>已有 ' +
          data.locked +
          ' 个连接，验证本机密钥后可查看。</span>' +
          action('unlock', '解锁连接', 'lock') +
          '</div>'
        : '') +
      (active.length ? heading('已接入', active.length) + active.map(connected).join('') : '') +
      (newItems.length ? heading('可接入', newItems.length) + newItems.map(available).join('') : '') +
      (!active.length && !newItems.length
        ? '<p class="lab-empty">' +
          (group === '已接入' && !data.items.length && !data.locked
            ? '暂未接入工具，点击「接入工具」开始。'
            : data.locked && group === '已接入'
              ? '请先解锁连接'
              : '没有匹配的结果') +
          '</p>'
        : '')
  }
  function available(t) {
    const kind = t.action ? '可操作' : t.read ? '读状态' : '网页入口'
    return (
      '<div class="app-line" data-type="' +
      t.id +
      '"><button type="button" data-app="add" class="app-info">' +
      tag(t) +
      '<span><b>' +
      esc(t.name) +
      '</b><small>' +
      esc(t.help) +
      '</small></span></button><span class="app-group">' +
      esc(t.group) +
      '</span><span class="app-ability">' +
      kind +
      '</span><div class="app-end">' +
      (t.docs ? link(t.docs, '查看 ' + t.name + ' 文档', '文档', 'lab-doc') : '') +
      action('add', '接入', 'plus') +
      '</div></div>'
    )
  }
  function connected(c) {
    const t = types.get(c.kind),
      p = c.last
    return (
      '<div class="app-line linked" data-ref="' +
      c.id +
      '"><button type="button" class="app-info" data-app="info">' +
      tag(t) +
      '<span><b>' +
      esc(c.label) +
      '</b><small>' +
      esc(c.base) +
      '</small></span></button><button type="button" class="app-status" data-app="info" data-state="' +
      (p?.state || '') +
      '"><i></i>' +
      esc(pending.has(c.id) ? '检查中' : badge(p)) +
      '</button><span class="app-ability">' +
      esc(p?.detail || t.name) +
      '</span><div class="app-end">' +
      link(c.base, '打开 ' + c.label, '打开', 'lab-doc', c.kind) +
      action('test', '检查', 'refresh', 'app-mini') +
      action('info', '连接详情', 'more', 'app-mini') +
      '</div></div>'
    )
  }
  function handle(e) {
    const b = e.target.closest('[data-app]')
    if (!b || !data) return
    const c = data.items.find((x) => x.id === b.closest('[data-ref]')?.dataset.ref)
    switch (b.dataset.app) {
      case 'unlock':
        return programs.access(() => refresh())
      case 'all':
        return all()
      case 'new':
        if (data.catalog.length) return editor(data.catalog[0])
        return
      case 'add':
        return editor(types.get(b.closest('[data-type]').dataset.type))
      case 'info':
        if (c) details(c)
        break
      case 'test':
        if (c) check(c)
        break
    }
  }
  async function all() {
    const list = [...data.items],
      session = epoch
    async function worker() {
      while (session === epoch && list.length) {
        const c = list.shift()
        await check(c, true)
      }
    }
    await Promise.all(Array.from({ length: Math.min(list.length, 4) }, worker))
    if (session === epoch) toast('检查结束')
  }
  async function check(c, quiet = false) {
    if (pending.has(c.id)) return pending.get(c.id)
    const session = epoch
    async function run() {
      try {
        const report = await api('apps/check', { id: c.id }, controller.signal)
        if (epoch !== session) return
        const item = data.items.find((x) => x.id === c.id)
        if (item) item.last = report
        c.last = report
        if (!quiet) toast(c.label + ' · ' + report.detail, ['auth', 'error'].includes(report.state))
        return report
      } catch (e) {
        if (epoch === session && !quiet) toast(e.message, true)
      } finally {
        if (epoch === session) {
          pending.delete(c.id)
          redraw()
        }
      }
    }

    const task = run()
    pending.set(c.id, task)
    redraw()
    return task
  }
  function details(c) {
    const t = types.get(c.kind),
      r = c.last
    const url = new URL(c.base)
    const localPort = Number(url.port || (url.protocol === 'https:' ? 443 : 80))
    const bound = ['localhost', '127.0.0.1', '[::1]'].includes(url.hostname) && service(localPort)
    popup(
      c.label,
      '<section class="app-detail"><p class="lab-summary">' +
        esc(t.help) +
        '</p><p class="app-address">' +
        esc(c.base) +
        '</p>' +
        '<div class="pair">最近检查<b>' +
        esc(r ? new Date(r.at * 1000).toLocaleString('zh-CN') : '尚未检查') +
        '</b></div>' +
        (r
          ? '<div class="pair">响应<b>' +
            esc(r.detail) +
            '</b></div><div class="pair">耗时<b>' +
            r.elapsed +
            ' ms' +
            (r.code ? ' · HTTP ' + r.code : '') +
            '</b></div>' +
            (r.info || [])
              .map(([k, v]) => '<div class="pair">' + esc(k) + '<b>' + esc(v) + '</b></div>')
              .join('') +
            (r.expires
              ? '<div class="pair">证书到期<b>' +
                new Date(r.expires * 1000).toLocaleDateString('zh-CN') +
                '</b></div>'
              : '')
          : '') +
        '<div class="work-links">' +
        action('test', '重新检查', 'refresh') +
        link(c.base, '打开 ' + c.label, '打开', 'soft', c.kind) +
        (t.action ? action('run', t.action, 'play', 'primary') : '') +
        '</div>' +
        (bound
          ? '<div class="lab-foot" data-port="' +
            bound.port +
            '">' +
            showStatus(bound) +
            ' ' +
            esc(bound.name) +
            (bound.managed || bound.unit
              ? btn(
                  status(bound) === 'running' ? 'stop' : 'start',
                  'power',
                  '服务启停',
                  status(bound) === 'running' ? '停止' : '启动',
                  'soft',
                )
              : btn('bind', 'settings', '设置启停', '设置启停', 'soft')) +
            '</div>'
          : '') +
        '<div class="lab-foot">' +
        action('edit', '编辑', 'edit') +
        action('remove', '移除连接', 'trash') +
        (t.docs ? link(t.docs, '文档', '文档', 'lab-doc') : '') +
        '</div></section>',
    )
    const block = modal.querySelector('.app-detail')
    block.onclick = async (e) => {
      const b = e.target.closest('[data-app]')
      if (!b) return
      switch (b.dataset.app) {
        case 'test':
          b.disabled = true
          await check(c)
          if (block.isConnected && modal.open) details(c)
          break
        case 'edit':
          editor(t, c)
          break
        case 'remove':
          popup(
            '移除连接',
            '<p>从工作台移除 ' + esc(c.label) + ' 的入口和已存凭据。已有应用、服务和文件都会保留。</p>',
            '移除连接',
            () => save('remove', { id: c.id }),
            true,
          )
          break
        case 'run':
          runAction(t, c)
          break
      }
    }
  }
  function submit(callback) {
    const form = modal.querySelector('form'),
      ok = form.querySelector('[type=submit]')
    if (ok.disabled) return
    ok.disabled = true
    programs
      .access(async () => {
        try {
          await callback(form)
        } catch (e) {
          if (form.isConnected) form.querySelector('.form-error').textContent = e.message
        }
      })
      .finally(() => (ok.disabled = false))
  }
  function save(operation, body) {
    submit(async (form) => {
      const { id } = await api('apps/' + operation, body)
      if (form.isConnected) modal.close()
      if (!root) return
      group = '全部'
      filter = ''
      root.querySelector('#app-search').value = ''
      root.querySelector('#app-group').value = group
      if (loading) await loading
      if (!root) return
      await refresh()
      const c = id && data?.items.find((x) => x.id === id)
      if (c) await check(c)
      else if (!id) toast('已移除连接')
      else toast('已保存，请刷新后检查', true)
    })
  }
  function editor(t, c, preferredPort) {
    const candidates = services().filter((s) => s.protocol !== 'tcp')
    const match =
      candidates.find((s) => s.port === preferredPort) ||
      (t.id !== 'web' &&
        candidates.find(
          (s) =>
            s.name.toLowerCase().replace(/[^a-z0-9]/g, '') ===
            t.name.toLowerCase().replace(/[^a-z0-9]/g, ''),
        ))
    const base = (s) => s.protocol + '://127.0.0.1:' + s.port + (data.inputs?.[t.id]?.path || '')
    const example =
      (data.inputs?.[t.id]?.https ? 'https' : 'http') + '://127.0.0.1:' + t.port + (data.inputs?.[t.id]?.path || '')
    popup(
      c ? '编辑连接' : '接入工具',
      '<label>工具<select name="kind" ' +
        (c ? 'disabled' : '') +
        '>' +
        data.catalog
          .map(
            (x) =>
              '<option value="' +
              x.id +
              '" ' +
              (x.id === t.id ? 'selected' : '') +
              '>' +
              esc(x.name) +
              '</option>',
          )
          .join('') +
        '</select></label><p class="hint">' +
        esc(t.help) +
        '</p>' +
        '<label>连接名称<input required name="label" maxlength="40" value="' +
        esc(c?.label || t.name) +
        '"></label>' +
        (candidates.length
          ? '<label>从我的服务填入<select name="source"><option value="">直接填写地址</option>' +
            candidates
              .map(
                (s) =>
                  '<option value="' +
                  s.port +
                  '" ' +
                  (!c && s === match ? 'selected' : '') +
                  '>' +
                  esc(s.name) +
                  ' · ' +
                  s.port +
                  '</option>',
              )
              .join('') +
            '</select></label>'
          : '') +
        '<label>服务基础地址<input type="url" required name="base" value="' +
        esc(c?.base || (match ? base(match) : '')) +
        '" placeholder="' +
        esc(example) +
        '"></label>' +
        (t.param
          ? '<label>' +
            esc(t.param) +
            '<input name="param" ' +
            (data.inputs?.[t.id]?.required ? 'required' : '') +
            ' value="' +
            esc(c?.param) +
            '" placeholder="' +
            (esc(data.inputs?.[t.id]?.example || '')) +
            '"></label>'
          : '') +
        (t.auth
          ? '<label>' +
            (data.inputs?.[t.id]?.allowBasic ? '访问令牌或用户名:密码' : { basic: '用户名:密码', raw: '授权令牌', key: 'API 密钥', bearer: 'Bearer 令牌' }[t.auth]) +
            '<input name="secret" type="password" autocomplete="new-password" placeholder="' +
            (c?.secured ? '已保存，留空沿用' : '按需填写') +
            '"></label>' +
            (c?.secured
              ? '<label class="work-choice"><input type="checkbox" name="clear">清除原有凭据</label>'
              : '')
          : '') +
        '<p class="hint">连接已有工具，保存后检查一次。' +
        (t.auth ? '凭据保存在本机 .apps 文件中，请使用 HTTPS 或本机回环地址。' : '') +
        '</p>' +
        (t.docs ? link(t.docs, '查看官方文档', '官方文档', 'lab-doc') : ''),
      '保存并检查',
      (f) =>
        save('save', {
          id: c?.id || '',
          item: {
            kind: t.id,
            label: f.get('label'),
            base: f.get('base'),
            param: f.get('param') || '',
            secret: f.get('secret') || '',
          },
          clear: f.has('clear'),
        }),
    )
    const f = modal.querySelector('form').elements
    f.kind.onchange = () => editor(types.get(f.kind.value))
    if (f.source)
      f.source.onchange = () => {
        const s = service(+f.source.value)
        if (s) f.base.value = base(s)
      }
  }
  function runAction(t, c) {
    const body = data.inputs?.[c.kind]?.body
    const message = body === 'text'
    popup(
      t.action,
      '<p>' +
        esc(c.label) +
        ' · ' +
        esc(c.base) +
        '</p><p>' +
        esc(c.param) +
        '</p>' +
        (body
          ? '<label>' +
            (message ? '消息内容' : '收藏网址') +
            '<input name="text" required maxlength="1500" type="' +
            (message ? 'text' : 'url') +
            '"></label>'
          : '') +
        '<p class="hint">确认后会立即向此工具发送请求。请核对目标，执行中的操作无法撤回。</p>',
      '确认' + t.action,
      (f) =>
        submit(async (form) => {
          const result = await api('apps/run', { id: c.id, confirm: true, text: f.get('text') || '' })
          if (result.state !== 'ok') throw Error(result.detail)
          if (form.isConnected) modal.close()
          toast(result.detail)
        }),
    )
  }
  return { show, hide, refresh, open }
})()
