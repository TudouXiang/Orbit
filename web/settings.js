// Preferences share the existing dialog and scene preview. Native plug-in
// accounts and outbound connection credentials are intentionally separate.
const preferences = (() => {
  const updateURL = document.currentScript?.dataset.updates
  let updateLoader
  function loadUpdates() {
    if (!updateLoader) updateLoader = new Promise((resolve, reject) => {
      const script = document.createElement('script')
      script.src = updateURL
      script.onload = resolve
      script.onerror = () => {
        script.remove()
        updateLoader = null
        reject(Error('未能加载更新工具，请刷新重试'))
      }
      document.head.append(script)
    })
    return updateLoader
  }
  const tabs = {
    appearance: ['style', '外观与常规'],
    account: ['lock', '账号与登录'],
    plugins: ['integrations', '插件设置'],
    design: ['orbit', '设计规范'],
  }
  const files = {
    download: '下载',
    create: '新建与上传',
    modify: '编辑',
    rename: '重命名',
    share: '分享',
    delete: '删除',
  }
  const topics = {
    'read-write': '可读写',
    'read-only': '只读',
    'write-only': '只写',
    deny: '拒绝',
    reset: '移除规则',
  }
  const esc = (v) => escapeText(v)
  const button = (action, label, cls = 'soft', data = '') =>
    `<button type="button" class="${cls}" data-pref="${action}" ${data}>${label}</button>`
  const check = (key, name, on, attr = '') =>
    `<label class="pf-check"><input type="checkbox" name="${key}" ${on ? 'checked' : ''} ${attr}><span>${name}</span></label>`
  const intro = (name, sub) => `<h2>${esc(name)}</h2><p class="pf-desc">${esc(sub)}</p>`
  const line = (title, detail, act) =>
    `<div class="pf-line"><div><b>${esc(title)}</b><small>${esc(detail)}</small></div>${act}</div>`
  const back = (cmd, title) => button(cmd, icon('chevron', 14) + esc(title), 'pf-back')
  const save = (label, action) => `<div class="pf-save">${button(action, label, 'primary')}</div>`
  const toggle = (name, label, on, disabled = false) =>
    `<label class="pf-toggle"><input role="switch" type="checkbox" name="${name}" aria-label="${esc(label)}" ${on ? 'checked' : ''} ${disabled ? 'disabled' : ''}><span></span></label>`
  const themeOn = (id) => localStorage.getItem('orbitSkin:' + id) !== 'off'
  let lastPalette, paletteKey
  function theme() {
    const d = document.documentElement.dataset
    const key = [d.wardrobe, d.wardrobeLight, d.surface, d.sky].join('/')
    if (lastPalette && key === paletteKey) return lastPalette
    const style = getComputedStyle(document.documentElement)
    const canvas = document.createElement('canvas')
    const ctx = canvas.getContext('2d', { willReadFrequently: true })
    const values = ['bg', 'panel', 'fg', 'dim', 'violet'].map((name) => {
      ctx.fillStyle = style.getPropertyValue('--' + name).trim()
      ctx.fillRect(0, 0, 1, 1)
      return Array.from(ctx.getImageData(0, 0, 1, 1).data.slice(0, 3), (x) =>
        x.toString(16).padStart(2, '0'),
      ).join('')
    })
    const radius = parseInt(style.getPropertyValue('--edge')) || 12
    const mode = d.wardrobeSurface === 'light' ? 'light' : 'dark'
    const code = [
      values.join(''),
      mode,
      d.surface === 'classic' ? 'classic' : 'glass',
      radius,
      d.wardrobe === 'ink' ? 'serif' : 'sans',
    ].join('-')
    paletteKey = key
    return (lastPalette = { code, values, radius, mode })
  }
  // The raw service address remains available to copy; only navigation uses
  // the styled origin. Never proxy a third-party site or a public share.
  function destination(url, kind = '') {
    const dest = browserAddress(url)
    if (!dest || !/^http:\/\/(127\.0\.0\.1|localhost)(?=[:/]|$)/i.test(url) || state?.preview)
      return dest
    const src = new URL(url)
    const port = +(src.port || 80)
    const id = state?.processes?.[port]?.toolID || kind
    if (!id || id === 'ai') return dest
    const remote = state.remoteOwner
    if (remote && !mount(port)?.guard) return dest
    if (!remote && !themeOn(id)) return dest
    const params = new URLSearchParams({
      id,
      port,
      theme: themeOn(id) ? theme().code : 'off',
      next: src.pathname + src.search + src.hash,
    })
    return (
      (remote ? new URL(dest).origin + '/.orbit/open' : location.origin + '/open-tool') + '?' + params
    )
  }
  // Existing links may survive a palette change while a workbench is open.
  // Recompute at navigation time rather than observing the whole document.
  function syncToolLink(event) {
    const a = event.target.closest?.('a[data-tool-url]')
    if (!a) return
    const url = destination(a.dataset.toolUrl, a.dataset.toolKind)
    if (url) a.href = url
    else event.preventDefault()
  }
  document.addEventListener('click', syncToolLink, true)
  document.addEventListener('auxclick', syncToolLink, true)
  function layout() {
    return `<div class="prefs"><div class="pref-tabs" role="group" aria-label="设置分类">${Object.entries(
      tabs,
    )
      .map(
        ([k, [mark, label]]) =>
          `<button type="button" data-pref-tab="${k}">${icon(mark, 18)}<span>${label}</span></button>`,
      )
      .join('')}</div>`
  }
  function design() {
    const { values, radius, mode } = theme()
    const labels = ['背景', '面板', '正文', '次要', '强调']
    return (
      intro(
        '界面设计规范',
        wardrobe.current() + ' · ' + (mode === 'light' ? '浅色' : '深色') + '，色板与当前预览同步。',
      ) +
      `<div class="pf-swatches">${values.map((x, i) => `<div><i></i>${labels[i]}<small>#${x.toUpperCase()}</small></div>`).join('')}</div>
      <div class="pf-spec"><h3>文字层级</h3><b>页面标题</b><span>正文与操作</span><small>状态、日期和辅助说明</small></div>
      ${line('字号', '标题 20 px，正文 14 px，辅助信息 12 px。', '')}
      ${line('间距与圆角', `按 4 px 的倍数留白。相邻控件间隔 8–12 px，当前圆角 ${radius} px。`, '')}
      ${line('颜色与层次', '强调色只用于当前选项与主操作。列表用细分隔线，状态同时显示文字和颜色。', '')}
      ${line('材质与动效', '浮层沿用当前材质。交互反馈控制在 150–220 ms，尊重系统的减少动态效果设置。', '')}
      ${line('插件界面', '保留原工具的布局与操作，统一文字、输入框、工具栏和列表。图标、图表与文件预览保留原色。', '')}`
    )
  }
  function init(initial, focusID) {
    const shell = modal.querySelector('.prefs')
    const pane = shell.querySelector('[data-pref-view=more]')
    const appearance = shell.querySelector('[data-pref-view=appearance]')
    const actions = modal.querySelector('.dialogActions')
    const $p = (q) => pane.querySelector(q)
    const input = (name) => $p('[name="' + name + '"]')
    let serial = 0,
      tab,
      writing = false,
      account,
      gateway,
      inventory,
      local,
      items,
      selected,
      instance,
      book,
      editing
    const active = () => modal.open && shell.isConnected
    const put = (html) => {
      pane.innerHTML = html + '<div class="pf-error" role="alert"></div>'
      pane.scrollTop = 0
    }
    const error = (e) => {
      const box = $p('.pf-error')
      if (box && active()) {
        box.textContent = e.message || String(e)
        box.scrollIntoView({ block: 'nearest' })
      }
    }
    const allowed = () => !!(state.remoteOwner || state.pairedByLogin || sessionStorage.orbitOperator)
    const detailChoice = () => local.links[selected.id] || []
    const load = async (k, focus = '') => {
      if (writing) return
      const current = ++serial
      tab = k
      focusID = focus
      shell.dataset.tab = k
      for (const b of shell.querySelectorAll('[data-pref-tab]'))
        b.setAttribute('aria-pressed', b.dataset.prefTab === k)
      pane.hidden = k === 'appearance'
      appearance.hidden = !pane.hidden
      actions.hidden = !pane.hidden
      pane.replaceChildren()
      if (pane.hidden) {
        glass.handles()
        return
      }
      if (tab === 'design') return put(design())
      if (state.preview) return put(intro('仅供预览', '请从本机或已授权的 Tailscale 设备管理设置。'))
      if (!allowed()) {
        put(
          intro(tabs[k][1], '本机管理需要验证一次操作密钥。验证后可设置面板登录和插件权限。') +
            button('unlock', '验证本机权限', 'primary'),
        )
        return
      }
      put('<p role="status">正在读取设置…</p>')
      try {
        if (k === 'account') {
          const record = await api('settings/account')
          if (!active() || serial !== current) return
          account = record
          return panel()
        }
        const extra = hostSettings().find((t) => t.id === focus)
        if (extra) {
          const data = await api(extra.path)
          if (!active() || serial !== current) return
          return extra.show(data)
        }
        const result = await Promise.all([api('plugins'), api('tool-services'), api('apps')])
        if (!active() || serial !== current) return
        inventory = result[0].plugins.filter((t) => t.enabled)
        local = result[1]
        items = result[2].items || []
        selected = inventory.find((t) => t.id === focus)
        if (selected) return details()
        list()
      } catch (e) {
        if (!active() || serial !== current) return
        if (e.message.includes('密钥')) {
          sessionStorage.removeItem('orbitOperator')
          put(intro('请重新验证', e.message) + button('unlock', '验证本机权限', 'primary'))
        } else put(intro('未能读取设置', e.message) + button('retry', '重新读取'))
      }
    }
    function panel() {
      put(
        intro('账号与登录', '只影响这台主机的 Orbit 控制台，插件使用各自的账号。') +
          line(
            '开启密码登录',
            account.enabled
              ? '已开启，保存后使用新凭据登录。'
              : '默认关闭，已绑定的 Tailscale 设备可直接进入。',
            toggle('enabled', '开启密码登录', account.enabled, !account.editable),
          ) +
          (account.editable
            ? `<section class="pf-login" ${account.enabled ? '' : 'hidden'}>
        <label>用户名<input name="username" value="${esc(account.username || 'orbit')}" autocomplete="username" maxlength="64"></label>
        ${passwordFields(account.enabled ? '新密码，留空保持原密码' : '设置密码', '至少 8 个字符')}
        </section><p class="pf-note">${account.enabled ? '关闭后将移除这组面板凭据。' : '启用后，浏览器会在下次访问时要求输入账号和密码。'}</p>${save('保存登录设置', 'save-panel')}`
            : `<p>${esc(account.reason)}</p>`) +
          line('Orbit 版本', '查看本机可用的升级与回退版本。', button('updates', '管理版本')),
      )
    }
    function passwordFields(label, hint) {
      return `<label>${label}<input type="password" name="password" placeholder="${hint}" autocomplete="new-password" maxlength="256"></label><label>确认密码<input name="confirmPassword" type="password" autocomplete="new-password" maxlength="256" placeholder="再次输入密码"></label>`
    }
    function password(must) {
      const p = input('password').value
      if (must && !p) throw Error('请输入密码')
      if (p !== input('confirmPassword').value) throw Error('两次输入的密码不一致')
      return p
    }
    function hostSettings() {
      const rows = []
      if (state.magpie)
        rows.push({
          id: 'orbit-magpie',
          name: 'Magpie',
          mark: 'lock',
          note: 'WebKey',
          path: 'settings/magpie',
          show: magpieSettings,
        })
      if (state.config?.gateway || state.magpieWeb)
        rows.push({
          id: 'orbit-gateway',
          name: state.magpieWeb ? 'Magpie 入口' : '原 Harbor 入口',
          mark: 'link',
          note: 'Tailscale 共享',
          path: 'settings/gateway',
          show: gatewaySettings,
        })
      return rows
    }
    function magpieSettings({ configured, running }) {
      const route = state.magpieWeb && mappedRoute(3430)
      const entrance = route?.gateway && route.url?.startsWith('https://') ? route.url : ''
      const field = (name, title) =>
        `<label>${title}<input type="password" name="${name}" autocomplete="new-password" autocapitalize="none" spellcheck="false" minlength="16" maxlength="4096"></label>`
      put(
        back('host-settings', '全部插件') +
          intro(
            'Magpie WebKey',
            '用于访问 Magpie 网页。更改后，旧的登录链接将失效，API 网关密钥保持不变。',
          ) +
          line(
            configured ? '已设置 WebKey' : '尚未设置 WebKey',
            running ? 'Magpie 正在运行' : 'Magpie 已停止',
            button('retry', icon('refresh', 15) + ' 刷新'),
          ) +
          (entrance && configured && running
            ? line('自动登录', 'Orbit 会为本人入口自动填写 WebKey，下面的输入框仅用于更换密钥。', link(entrance, '打开 Magpie', '打开', 'soft'))
            : '') +
          '<p class="pf-note">请输入 16–4096 个字符，可用英文字母、数字和 - . _ ~ 四种符号。</p>' +
          field('webKey', '新 WebKey') +
          field('confirmWebKey', '再次输入 WebKey') +
          '<p class="pf-note">保存会更新这台设备的 Magpie 配置。运行中的 Magpie 会重启，API（3425）和网页（3430）会短暂中断。已停止的服务不会启动。</p>' +
          '<label class="work-choice"><input type="checkbox" name="magpieRestart">我已保存工作，允许重启正在运行的 Magpie</label>' +
          save(running ? '保存并重启 Magpie' : '保存 WebKey', 'save-magpie'),
      )
    }
    async function saveMagpie(b) {
      const key = input('webKey').value
      if (!/^[A-Za-z0-9._~-]{16,4096}$/.test(key))
        throw Error('WebKey 需要 16–4096 个字符，仅可使用英文字母、数字和 - . _ ~')
      if (key !== input('confirmWebKey').value) throw Error('两次输入的 WebKey 不一致')
      if (!input('magpieRestart').checked) throw Error('请先确认允许重启正在运行的 Magpie')
      const label = b.textContent
      b.textContent = '正在保存…'
      for (const el of pane.querySelectorAll('input[type=password]')) el.value = ''
      input('magpieRestart').checked = false
      pane.inert = true
      try {
        const data = await api('settings/magpie', { key })
        if (active()) magpieSettings(data)
        toast('已保存 Magpie WebKey')
        refresh(false, true)
      } catch (e) {
        if (e.message?.includes(key)) throw Error('保存失败，请检查 Magpie 配置')
        throw e
      } finally {
        pane.inert = false
        b.textContent = label
      }
    }
    function gatewaySettings(data) {
      gateway = data
      const items = data.items || []
      put(
        back('host-settings', '全部插件') +
          intro(
            state.magpieWeb ? 'Magpie 入口' : '原 Harbor 入口',
            state.magpieWeb
              ? '仅限同一 Tailscale 账号访问。Orbit 会自动填写 WebKey，关闭入口不会停止 Magpie。'
              : 'Orbit 沿用原来的 Tailscale 地址，仅限与本机使用同一账号的设备访问。关闭入口不会停止本机服务。',
          ) +
          line(
            data.dns || '未连接到 Tailscale',
            data.dns ? 'Tailscale 端口 → 本机端口' : '连接后请刷新入口状态。',
            button('retry', icon('refresh', 15) + ' 刷新'),
          ) +
          items
            .map(({ name, remote, local, enabled, conflict, url }) => {
              const status = conflict ? '端口已被占用' : enabled ? '已开启' : '已关闭'
              const open =
                enabled && !conflict && url?.startsWith('https://')
                  ? link(url, '打开 ' + name, '打开', 'soft')
                  : ''
              const control = toggle('gateway-' + remote, name + ' 入口', enabled, conflict || !data.dns)
              return line(
                name,
                `${remote} → ${local} · ${status}`,
                `<div class="pf-group">${open}${control}</div>`,
              )
            })
            .join('') +
          (items.length ? '' : '<p class="pf-note">暂时没有可管理的入口。</p>'),
      )
    }
    async function switchGateway(b) {
      if (writing) {
        b.checked = !b.checked
        return
      }
      const remote = Number(b.name.slice('gateway-'.length))
      const enabled = b.checked
      const scroll = pane.scrollTop
      writing = true
      pane.inert = true
      $p('.pf-error').textContent = ''
      try {
        const data = await api('settings/gateway', { remote, enabled, dns: gateway.dns })
        if (active()) {
          gatewaySettings(data)
          pane.scrollTop = scroll
        }
        toast(enabled ? '已开启入口' : '已关闭入口')
        refresh(false, true)
      } catch (e) {
        b.checked = !enabled
        error(e)
      } finally {
        writing = false
        pane.inert = false
        input(b.name)?.focus({ preventScroll: true })
      }
    }
    function pluginRow(t, note, action = 'plugin') {
      return button(
        action,
        icon(Object.hasOwn(paths, t.mark) ? t.mark : 'cube', 18) +
          `<b>${esc(t.name)}</b><small>${esc(note)}</small>` +
          icon('chevron', 15),
        'pf-plugin',
        `data-id="${esc(t.id)}"`,
      )
    }
    function list() {
      const rank = (t) => +!!local.links[t.id]?.length * 2 + +(!!t.connections || t.native)
      const rows = [...inventory].sort((a, b) => rank(b) - rank(a))
      put(
        intro('插件设置', `已启用 ${rows.length} 个插件。已接入的工具显示在前面。`) +
          '<input class="pf-search" type="search" placeholder="搜索插件" aria-label="搜索插件">' +
          hostSettings()
            .map((t) => pluginRow(t, t.note, 'host-settings'))
            .join('') +
          rows
            .map((t) => {
              const qty = local.links[t.id]?.length
              const note =
                [
                  qty && qty + ' 个实例',
                  t.connections && t.connections + ' 个连接',
                  t.native && '内置模块',
                ]
                  .filter(Boolean)
                  .join(' · ') || '未接入'
              return pluginRow(t, note)
            })
            .join('') +
          '<p class="pf-empty" hidden>没有匹配的插件</p>',
      )
      $p('.pf-search').oninput = (e) => {
        let count = 0
        for (const b of pane.querySelectorAll('.pf-plugin')) {
          b.hidden = !(b.dataset.id + ' ' + b.innerText)
            .toLowerCase()
            .includes(e.target.value.trim().toLowerCase())
          if (!b.hidden) count++
        }
        $p('.pf-empty').hidden = !!count
      }
    }
    function details() {
      const t = selected
      const ports = detailChoice()
      const conns = items.filter((c) => c.kind === t.id)
      const native = t.capabilities?.includes('accounts')
      put(
        back('list', '全部插件') +
          intro(t.name, t.help) +
          (t.id === 'ai' || t.native
            ? ''
            : line(
                '跟随 Orbit 外观',
                '在此浏览器下次从 Orbit 打开本机 HTTP 工具或仅本人共享时生效。',
                toggle('skin', '跟随 Orbit 外观', themeOn(t.id)),
              )) +
          (ports.length ? '<h3>本机实例</h3>' : '') +
          ports
            .map((port) => {
              const svc = service(port)
              if (!svc) return '<p>端口 ' + port + ' 的服务有变化，请刷新面板。</p>'
              const run = status(svc) === 'running'
              return (
                `<div class="pf-line"><b>${esc(svc.name)} · ${port}</b>${showStatus(svc)}<div class="pf-group" data-port="${port}">${run ? link(localURL(svc), '打开 ' + svc.name, '打开', 'soft', t.id) : ''}${btn(run ? 'stop' : 'start', run ? 'power' : 'play', run ? '停止服务' : '启动服务', run ? '停止' : '启动', 'soft')}</div></div>` +
                (owned(mount(port)) && !mount(port).guard && svc.protocol === 'http' && t.id !== 'ai'
                  ? line(
                      '私网共享',
                      '当前为直连，使用插件原版界面。切换为仅本人后可同步外观，退出 Orbit 时会撤销共享。',
                      button('restrict', '切换为仅本人', 'soft', 'data-port="' + port + '"'),
                    )
                  : '') +
                line(
                  '随 Orbit 启动',
                  '下次运行 Orbit 时生效。',
                  toggle('auto' + port, '随 Orbit 启动 ' + port, !!local.auto[port]),
                ) +
                (native
                  ? line(
                      t.capabilities?.includes('topics') ? '账号与主题权限' : '账号与文件权限',
                      '管理工具自己的用户。修改前请先停止该实例。',
                      button('users', '管理账号', 'soft', 'data-port="' + port + '"'),
                    )
                  : '')
              )
            })
            .join('') +
          (conns.length
            ? '<h3>连接凭据</h3><p class="pf-note">用于 Orbit 调用工具接口，与工具用户分开保存。</p>'
            : '') +
          conns
            .map((c) =>
              line(
                c.label,
                c.secured ? '已保存凭据' : '未设置凭据',
                button('edit', '编辑连接', 'soft', 'data-id="' + esc(c.id) + '"'),
              ),
            )
            .join('') +
          `<div class="pf-save">${t.native ? button('network', '打开 ' + t.name + ' 控制台') : button('connect', '接入已有服务')}${!t.native ? button('manage', ports.length ? '管理实例' : '插件管理') : ''}</div>`,
      )
    }
    function localURL(svc) {
      return 'http://127.0.0.1:' + svc.port + (svc.path || '')
    }
    function users() {
      const data = book.users || []
      put(
        back('details', selected.name) +
          intro(
            '账号与权限 · ' + book.port,
            book.notice || '此处修改工具自身的用户，保存后下次启动生效。',
          ) +
          (book.running || (selected.capabilities?.includes('files') && !data.length)
            ? button('reread', '重新读取')
            : data
                .map((u, i) =>
                  line(
                    u.username,
                    u.admin
                      ? '管理员'
                      : selected.capabilities?.includes('topics') && u.username === 'everyone'
                        ? '未登录访客'
                        : '普通用户',
                    button(
                      'user',
                      selected.capabilities?.includes('topics') && u.username === 'everyone' ? '主题权限' : '编辑',
                      'soft',
                      'data-index="' + i + '"',
                    ),
                  ),
                )
                .join('') + save('添加用户', 'add-user')),
      )
    }
    function editUser(u) {
      editing = u
      const file = selected.capabilities?.includes('files')
      const guest = !file && u?.username === 'everyone'
      const first = !file && !book.users?.some((v) => v.admin)
      const admin = !!(u?.admin || (first && !guest))
      const fields = `<label>用户名<input name="username" autocomplete="off" value="${esc(u?.username || '')}" ${u ? 'readonly' : ''} maxlength="64" placeholder="英文字母、数字、短横线或下划线"></label>
        ${passwordFields(u ? '新密码，留空保持原密码' : '设置密码', '12–72 字节')}
        ${line('管理员', first ? '首个账号需要管理员权限。' : '管理员可以管理整个工具。', toggle('admin', '管理员', admin, first))}
        ${
          file
            ? `<section class="pf-rights" ${admin ? 'hidden' : ''}><h3>文件权限</h3><div class="pf-checks">${Object.entries(
                files,
              )
                .map(([k, v]) => check(k, v, u?.permissions?.[k] ?? k === 'download'))
                .join('')}</div></section>`
            : ''
        }
        <div class="pf-save">${u ? button('delete-user', '删除账号', 'pf-warn') : ''}${button('save-user', '保存账号', 'primary')}</div>`
      const acl =
        !file && u && !u.admin
          ? `<section class="pf-acl"><h3>主题访问规则</h3>
        ${(u.rules || []).map((rule, i) => line(rule.topic, topics[rule.access] || rule.access, button('rule', '修改', 'soft', 'data-index="' + i + '"'))).join('')}
        <label>主题<input name="topic" placeholder="例如 orbit-alerts 或 dev-*"></label>
        <label>访问权限<select name="access">${Object.entries(topics)
          .map(([k, v]) => `<option value="${k}">${v}</option>`)
          .join('')}</select></label>
        ${save('保存主题规则', 'save-rule')}</section>`
          : ''
      put(
        back('users-back', '账号列表') +
          intro(
            guest ? '未登录访客' : u ? '编辑账号' : '添加用户',
            selected.name + ' · ' + instance.port,
          ) +
          (guest ? '' : fields) +
          acl,
      )
    }
    async function accounts(action, extra = {}) {
      const { port, managed } = instance
      const response = action
        ? await api('plugin-accounts', { port, managed, action, ...extra })
        : await api('plugin-accounts?' + new URLSearchParams({ port, managed }))
      if (!active()) return
      book = response
      if (action) toast('插件设置已保存')
      if (action === 'access') {
        const u = book.users?.find((x) => x.username === editing.username)
        if (u) return editUser(u)
      }
      users()
    }
    function go(target) {
      modal.close()
      if (page === 'integrations' && typeof integrations !== 'undefined')
        return integrations.open(target)
      bench.takeTool = target
      location.hash = 'integrations'
    }
    async function handle(b) {
      switch (b.dataset.pref) {
        case 'unlock':
          if (await programs.access()) return load(tab, focusID)
          return
        case 'retry':
          return load(tab, focusID)
        case 'host-settings':
          if (!b.dataset.id && inventory) return list()
          return load('plugins', b.dataset.id)
        case 'updates':
          await loadUpdates()
          if (active() && b.isConnected) return updates.show()
          return
        case 'save-magpie':
          return saveMagpie(b)
        case 'save-panel': {
          const data = { enabled: input('enabled').checked }
          if (data.enabled) {
            data.username = input('username').value.trim()
            data.password = password(!account.enabled)
            if (!data.username) throw Error('请输入用户名')
            if (data.password && [...data.password].length < 8) throw Error('密码至少需要 8 个字符')
          }
          await api('settings/account', data)
          location.reload()
          return
        }
        case 'plugin':
          selected = inventory.find((t) => t.id === b.dataset.id)
          return details()
        case 'details':
          return details()
        case 'list':
          return list()
        case 'manage':
          modal.close()
          location.hash = 'plugins'
          return
        case 'connect':
          return go({ kind: selected.id, port: detailChoice()[0] })
        case 'edit':
          return go({ id: b.dataset.id, edit: true })
        case 'network':
          modal.close()
          location.hash = selected.id
          return
        case 'restrict':
          if (b.dataset.sure !== '1') {
            b.dataset.sure = '1'
            b.textContent = '确认切换'
            return
          }
          return change('restrict', service(+b.dataset.port), '正在核验仅本人入口')
        case 'users':
          instance = service(+b.dataset.port)
          return accounts()
        case 'reread':
          return accounts()
        case 'users-back':
          return users()
        case 'user':
          return editUser(book.users[+b.dataset.index])
        case 'add-user':
          return editUser(null)
        case 'save-user': {
          const data = {
            username: input('username').value.trim(),
            password: password(!editing),
            admin: input('admin').checked,
          }
          const n = new TextEncoder().encode(data.password).length
          if (n && (n < 12 || n > 72)) throw Error('密码需要 12–72 字节')
          if (selected.capabilities?.includes('files'))
            data.permissions = Object.fromEntries(Object.keys(files).map((k) => [k, input(k).checked]))
          return accounts('save', data)
        }
        case 'delete-user':
          if (b.dataset.sure !== '1') {
            b.dataset.sure = '1'
            b.textContent = '确认删除 ' + editing.username
            return
          }
          return accounts('remove', { username: editing.username, confirm: true })
        case 'rule': {
          const rule = editing.rules[+b.dataset.index]
          input('topic').value = rule.topic
          input('access').value = rule.access
          input('topic').focus()
          return
        }
        case 'save-rule':
          return accounts('access', {
            username: editing.username,
            topic: input('topic').value.trim(),
            access: input('access').value,
          })
      }
    }
    shell.onclick = async (e) => {
      const t = e.target.closest('[data-pref-tab]')
      if (t) return load(t.dataset.prefTab)
      const b = e.target.closest('[data-pref]')
      if (!b || writing) return
      const action = b.dataset.pref
      if (['retry', 'unlock', 'host-settings'].includes(action)) return handle(b).catch(error)
      writing = true
      b.disabled = true
      if ($p('.pf-error')) $p('.pf-error').textContent = ''
      try {
        await handle(b)
      } catch (e) {
        error(e)
      } finally {
        b.disabled = false
        writing = false
      }
    }
    pane.onchange = async (e) => {
      const b = e.target
      const key = b.name
      if (key.startsWith('gateway-')) return switchGateway(b)
      if (key === 'enabled') {
        $p('.pf-login').hidden = !b.checked
        $p('.pf-note').textContent = b.checked
          ? '保存后，请在浏览器登录框输入新用户名和密码。'
          : '保存后将不再要求面板密码。'
      }
      if (key === 'admin' && $p('.pf-rights')) $p('.pf-rights').hidden = b.checked
      if (key === 'skin') {
        localStorage.setItem('orbitSkin:' + selected.id, b.checked ? 'on' : 'off')
        render()
        details()
        toast('已保存此浏览器的插件外观')
      }
      if (key.startsWith('auto')) {
        const port = Number(key.slice(4))
        b.disabled = true
        try {
          await api('tool-services/startup', {
            port,
            managed: service(port).managed,
            enabled: b.checked,
          })
          local.auto[port] = b.checked
          toast('已保存启动设置')
        } catch (e) {
          b.checked = !b.checked
          error(e)
        } finally {
          b.disabled = false
        }
      }
    }
    load(initial, focusID)
    modal.addEventListener(
      'close',
      () => {
        serial++
        pane.replaceChildren()
      },
      { once: true },
    )
  }
  function submit() {
    const prefs = modal.querySelector('.prefs')
    if (!prefs || prefs.dataset.tab === 'appearance') return false
    if (prefs.dataset.tab === 'account') prefs.querySelector('[data-pref="save-panel"]')?.click()
    return true
  }
  return { init, layout, submit, destination }
})()
