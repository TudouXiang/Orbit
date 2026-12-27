const health = (() => {
  let root,
    model,
    timer,
    epoch = 0,
    ctrl,
    loading = false,
    filter = '',
    queryText = ''
  const esc = escapeText
  const formatter = new Intl.DateTimeFormat('zh-CN', {
    hour12: false,
    month: 'numeric',
    day: 'numeric',
    hour: '2-digit',
    minute: '2-digit',
    second: '2-digit',
  })
  const time = (v) => (v ? formatter.format(v * 1000) : '—')
  function chart(samples, mark = 0) {
    if (!samples || samples.length < 2) return ''
    const first = samples[0].at,
      last = samples.at(-1).at,
      span = Math.max(last - first, 1)
    const x = (at) => Math.max(0, Math.min(600, ((at - first) / span) * 600)).toFixed(1)
    const metrics = [
      ['cpu', 'CPU', 'var(--violet)'],
      ['memory', '内存', 'var(--diag-memory)'],
      ['disk', '磁盘', 'var(--green)'],
    ]
    const lines = metrics
      .map(([k, , tone]) => {
        const points = samples
          .map((s) => x(s.at) + ',' + (63 - Math.min(100, Math.max(0, s[k])) * 0.6).toFixed(1))
          .join(' ')
        return (
          '<polyline points="' +
          points +
          '" fill="none" stroke="' +
          tone +
          '" stroke-width="1.6" vector-effect="non-scaling-stroke"/>'
        )
      })
      .join('')
    return (
      '<div class="diag-history"><div class="diag-keys">' +
      metrics
        .map(
          ([k, n, tone]) =>
            '<span style="--key:' + tone + '">' + n + ' ' + Math.round(samples.at(-1)[k]) + '%</span>',
        )
        .join('') +
      '</div><svg viewBox="0 0 600 66" preserveAspectRatio="none" aria-label="资源使用率，纵轴 0 到 100%" role="img"><path d="M0 3 H600 M0 33 H600 M0 63 H600" fill="none" stroke="var(--line)" stroke-dasharray="3 3"/>' +
      lines +
      (mark ? '<path d="M' + x(mark) + ' 0 v66" stroke="currentColor" stroke-dasharray="2 3"/>' : '') +
      '</svg><div class="diag-time"><span>' +
      time(first) +
      '</span><span>' +
      time(last) +
      '</span></div></div>'
    )
  }
  const button = (act, txt, mark = 'arrow', primary = '') =>
    '<button type="button" class="lab-button ' +
    primary +
    '" data-health="' +
    act +
    '">' +
    icon(mark, 16) +
    '<span>' +
    esc(txt) +
    '</span></button>'
  const heading = (title, n) =>
    '<div class="lab-heading"><b>' + esc(title) + '</b><small>' + n + '</small></div>'
  const notice = (txt) => '<p class="lab-summary">' + esc(txt) + '</p>'
  const notes = (name, lines) =>
    lines?.length
      ? '<details class="diag-trace"><summary>' +
        esc(name) +
        ' · ' +
        lines.length +
        '</summary><pre>' +
        esc(lines.join('\n')) +
        '</pre></details>'
      : ''
  const pair = (k, v) => '<div class="pair">' + esc(k) + '<b>' + esc(v) + '</b></div>'
  function hide() {
    clearTimeout(timer)
    root = null
    epoch++
    ctrl?.abort()
    loading = false
  }
  async function show(el) {
    hide()
    root = el
    ctrl = new AbortController()
    root.innerHTML =
      '<div class="lab-tools diag-tools">' +
      button('inspect', '诊断服务', 'search') +
      button('host', '硬件与内核', 'cpu') +
      button('library', '故障知识库', 'database') +
      '<span class="lab-space"></span>' +
      button('new', '添加监测', 'plus', 'primary') +
      '</div><div class="diag-watch"></div><div class="lab-tools diag-find"><label class="lab-search">' +
      icon('search', 17) +
      '<input type="search" aria-label="搜索故障" placeholder="搜索故障、端口或服务"></label><select aria-label="故障筛选"><option value="">全部记录</option><option value="active">尚未恢复</option><option value="noted">有笔记或分析</option></select></div><div class="diag-cases"></div>'
    root.querySelector('input').value = queryText
    root.querySelector('select').value = filter
    root.querySelector('input').oninput = (e) => {
      queryText = e.target.value
      paintCases()
    }
    root.querySelector('select').onchange = (e) => {
      filter = e.target.value
      paintCases()
    }
    root.onclick = handle
    await refresh()
    if (root !== el) return
    if (bench.takePort) {
      const p = bench.takePort
      bench.takePort = 0
      if (service(p)) inspect(service(p))
    }
  }
  async function refresh() {
    if (!root || loading) return
    const id = epoch
    clearTimeout(timer)
    loading = true
    try {
      if (!document.hidden) {
        const data = await api('health', undefined, ctrl.signal)
        if (id !== epoch) return
        model = data
        paint()
      }
    } catch (e) {
      if (id === epoch) root.querySelector('.diag-watch').textContent = e.message
    } finally {
      if (id === epoch) {
        loading = false
        timer = setTimeout(refresh, 15000)
      }
    }
  }
  const legends = { suspect: '首次未通过', down: '不可达', cooldown: '暂停自愈', ok: '正常' }
  function paint() {
    const list = model.rules || []
    root.querySelector('.diag-watch').innerHTML =
      (model.warning ? notice(model.warning) : '') +
      chart(model.samples) +
      heading('后台监测', list.length) +
      (list.length
        ? list
            .map((w) => {
              const p = model.checks?.[w.id],
                status = w.paused ? '已暂停' : legends[p?.state] || '等待采样'
              const text = [
                w.resource ? '告警线 ' + w.limit + '%' : '',
                w.heal ? '允许自愈' : '只记录',
                w.parent.port ? '依赖 ' + w.parent.name : '',
                w.notify ? '消息提醒' : '',
                p?.trouble || '',
              ]
                .filter(Boolean)
                .join(' · ')
              return (
                '<div class="diag-row" data-rule="' +
                w.id +
                '"><button class="diag-title" type="button" data-health="edit">' +
                tile(w.service.icon) +
                '<span><b>' +
                esc(w.service.name) +
                (w.service.port ? ' · ' + w.service.port : '') +
                '</b><small>' +
                esc(text) +
                '</small></span></button><span class="diag-state ' +
                (w.paused ? 'paused' : p?.state || '') +
                '">' +
                (w.resource && status === '不可达' ? '超出阈值' : status) +
                '</span><time>' +
                time(p?.at) +
                '</time><div class="diag-buttons">' +
                button('edit', '编辑', 'edit') +
                button(
                  w.paused ? 'resume' : 'pause',
                  w.paused ? '恢复' : '暂停',
                  w.paused ? 'play' : 'power',
                ) +
                '</div></div>'
              )
            })
            .join('')
        : notice(
            '可监测本机端口、CPU、内存或系统盘。每 15 秒检查一次，连续两次异常后记录故障。默认只记录。',
          ))
    paintCases()
  }
  function paintCases() {
    if (!model || !root) return
    const words = queryText.trim().toLowerCase().split(/\s+/)
    const list = (model.cases || []).filter(
      (c) =>
        (!filter ||
          (filter === 'noted' && (c.hasNote || c.hasAnalysis)) ||
          (filter === 'active' && !c.end)) &&
        words.every((t) => [c.label, c.port, c.cause, c.closed].join(' ').toLowerCase().includes(t)),
    )
    root.querySelector('.diag-cases').innerHTML =
      heading(filter === 'noted' ? '笔记与分析' : '故障时间线', list.length) +
      (list.length
        ? list
            .map(
              (c) =>
                '<button type="button" data-health="case" data-case="' +
                c.id +
                '" class="diag-row diag-case"><span class="diag-title">' +
                icon(c.end ? 'check' : 'alert', 20) +
                '<span><b>' +
                esc(c.label) +
                (c.port ? ' · ' + c.port : '') +
                '</b><small>' +
                esc(c.cause) +
                (c.hasNote ? ' · 有处理记录' : '') +
                (c.hasAnalysis ? ' · 已分析' : '') +
                '</small></span></span><span class="diag-state ' +
                (c.end ? 'ok' : 'down') +
                '">' +
                esc(c.closed || '处理中') +
                '</span><time>' +
                time(c.at) +
                '</time>' +
                icon('arrow') +
                '</button>',
            )
            .join('')
        : notice(
            filter === 'noted'
              ? '在故障详情里保存处理结果，下一次同一服务异常时会显示历史经验。'
              : '没有匹配的故障记录。',
          ))
  }
  function handle(e) {
    const b = e.target.closest('[data-health]')
    if (!b || !model) return
    const w = model.rules?.find((x) => x.id === b.closest('[data-rule]')?.dataset.rule)
    const act = b.dataset.health
    if (act === 'host') return hardware()
    if (act === 'library') return library()
    if (act === 'inspect') return choose()
    if (act === 'new') return edit()
    if (act === 'case') return details(b.dataset.case)
    if (act === 'edit' && w) return edit(w)
    if (w && ['resume', 'pause'].includes(act)) return programs.access(() => changeRule(act, w))
  }
  async function changeRule(op, rule) {
    await api('health', { op, rule })
    if (modal.open) modal.close()
    toast({ remove: '已移除监测', save: '监测已保存', pause: '监测已暂停', resume: '已恢复监测' }[op])
    await refresh()
  }
  function choose() {
    if (!services().length) return toast('请先添加一个本机服务', true)
    popup(
      '诊断服务',
      '<label>选择本机服务<select name="port">' +
        services()
          .map((s) => '<option value="' + s.port + '">' + esc(s.name) + ' · ' + s.port + '</option>')
          .join('') +
        '</select></label>' +
        notice('检查端口、服务状态、已设置的依赖以及现有的 Orbit 共享，不会重启服务。'),
      '开始诊断',
      (f) => inspect(service(+f.get('port'))),
    )
  }
  function inspect(s) {
    return programs.access(async () => {
      popup('诊断 · ' + s.name, '<div id="diag-result">正在检查本机端口与入口…</div>')
      const box = $('#diag-result')
      const report = await api('health/inspect?port=' + s.port)
      if (!box.isConnected || !modal.open) return
      box.innerHTML =
        pair('端口与依赖', report.reachable ? '可连接' : '未通过') +
        pair(
          '进程管理',
          { running: '运行中', starting: '启动中', stopped: '已停止', monitor: '仅监测' }[report.state] ||
            '未确认',
        ) +
        (report.shared ? notice(report.shared.message) : '') +
        (report.issues?.length
          ? report.issues.map(notice).join('')
          : notice('本次检查通过。业务功能仍需在应用内验证。')) +
        '<div class="lab-foot" data-port="' +
        s.port +
        '">' +
        btn('portinfo', 'monitor', '端口详情', '端口详情', 'soft') +
        button('rule', report.watching ? '编辑监测' : '添加监测', 'plus') +
        '</div>'
      box.querySelector('[data-health=rule]').onclick = () =>
        edit(
          model.rules?.find((w) => w.service.port === s.port),
          s,
        )
    })
  }
  function hardware() {
    return programs.access(async () => {
      popup('硬件与内核', '<div id="hardware-check">正在读取本机硬件和最近一小时的系统错误…</div>')
      const box = $('#hardware-check')
      const { facts, logs } = await api('health/host')
      if (!box.isConnected) return
      box.innerHTML =
        (facts || []).map(([k, v]) => pair(k, v)).join('') +
        (logs?.length ? notes('系统日志', logs) : notice('最近一小时没有读到系统错误。'))
    })
  }
  function edit(w, svc) {
    return programs.access(async () => {
      const items = (await api('apps')).items.filter((c) => c.kind === 'ntfy')
      const chosen =
        w?.resource ||
        svc?.port ||
        w?.service.port ||
        services().find((s) => !model.rules?.some((x) => x.service.port === s.port))?.port
      const options = (n) =>
        services()
          .map(
            (s) =>
              '<option value="' +
              s.port +
              '" ' +
              (s.port === n ? 'selected' : '') +
              '>' +
              esc(s.name) +
              ' · ' +
              s.port +
              '</option>',
          )
          .join('')
      popup(
        w ? '编辑监测' : '添加监测',
        '<label>监测对象<select name="port">' +
          options(chosen) +
          Object.entries({ cpu: 'CPU 使用率', memory: '内存使用率', disk: '系统盘使用率' })
            .map(
              ([id, label]) =>
                '<option value="' +
                id +
                '" ' +
                (chosen === id ? 'selected' : '') +
                '>' +
                label +
                '</option>',
            )
            .join('') +
          '</select></label><label>告警线（%）<input name="limit" type="number" min="1" max="100" required value="' +
          (w?.limit || 90) +
          '"></label><label>启动依赖<select name="dep"><option value="0">无</option>' +
          options(w?.parent.port) +
          '</select></label><label>故障与恢复提醒<select name="notify"><option value="">不发送</option>' +
          items
            .map(
              (c) =>
                '<option value="' +
                c.id +
                '" ' +
                (w?.notify === c.id ? 'selected' : '') +
                '>' +
                esc(c.label) +
                '</option>',
            )
            .join('') +
          '</select></label>' +
          (!items.length ? '<p class="hint">可在工具集成中接入 ntfy。</p>' : '') +
          '<label class="work-choice"><input type="checkbox" name="heal" ' +
          (w?.heal ? 'checked' : '') +
          '>允许异常时启动或重启</label><p class="hint" id="heal-detail"></p><p class="hint">连续两次失败会保存诊断数据和部分本机日志，保留最近 80 条故障。更改监测会结束旧记录。</p>' +
          (w ? button('remove', '移除监测', 'trash') : ''),
        '保存并启用',
        (f) => {
          const rule = {
            id: w?.id || '',
            resource: f.has('limit') ? f.get('port') : '',
            limit: +f.get('limit'),
            service: service(+f.get('port')) || {},
            parent: service(+f.get('dep')) || {},
            heal: f.has('heal'),
            notify: f.get('notify'),
          }
          if (rule.heal) {
            popup(
              '确认自动恢复',
              notice(
                '授权 Orbit 在 ' +
                  rule.service.name +
                  ' 连续三次未通过时启动或重启它。若控制系统服务，其他端口也可能受影响。半小时内最多尝试两次。',
              ),
              '同意并启用',
              () => submit('save', rule),
              true,
            )
          } else submit('save', rule)
        },
      )
      const f = modal.querySelector('form').elements
      const sync = () => {
        const s = service(+f.port.value)
        const resource = !!['cpu', 'memory', 'disk'].includes(f.port.value)
        f.limit.closest('label').hidden = f.limit.disabled = !resource
        f.dep.closest('label').hidden = f.dep.disabled = resource
        f.heal.closest('label').hidden = resource
        const protectedUnit = ['orbit-local:paseo', 'clash_verge_service'].includes(s?.unit?.toLowerCase())
        f.heal.disabled = !(s?.unit || s?.managed) || protectedUnit || !!state.unitLocks?.[s?.unit]
        if (f.heal.disabled) f.heal.checked = false
        $('#heal-detail').textContent = resource
          ? '连续两次达到告警线后记录异常，回落时记录恢复。仅提醒，不操作程序。'
          : f.heal.disabled
            ? protectedUnit
              ? '此程序可能影响远程连接，仅允许手动启停。'
              : state.unitLocks?.[s?.unit] || '仅监测的进程不能自动重启。'
            : '连续三次失败才执行，依赖异常时跳过。手动停止服务会暂停监测。'
        if (f.dep.value === f.port.value) f.dep.value = '0'
        for (const o of f.dep.options) o.disabled = o.value === f.port.value
      }
      sync()
      f.port.onchange = sync
      if (w)
        modal.querySelector('[data-health=remove]').onclick = () =>
          popup(
            '移除监测',
            notice('保留原有服务和故障记录，停止这项监测及其恢复动作。'),
            '移除',
            () => submit('remove', w),
            true,
          )
    })
  }
  async function submit(op, w) {
    try {
      await changeRule(op, w)
    } catch (e) {
      if (modal.open) modal.querySelector('.form-error').textContent = e.message
    }
  }

  function snapshots(points) {
    if (!points?.length) return ''
    const rows = points.map((p) => {
      const cells = ['cpu', 'memory', 'disk']
        .map((key) => '<td>' + Math.round(p[key]) + '%</td>')
        .join('')
      return (
        '<tr><th scope="row">' + esc(p.stage) + '<time>' + time(p.at) + '</time></th>' +
        cells + '</tr>'
      )
    })
    return (
      '<table class="diag-shots"><thead><tr><th>故障快照</th><th>CPU</th><th>内存</th><th>磁盘</th></tr></thead><tbody>' +
      rows.join('') + '</tbody></table>'
    )
  }
  function pastGuides(items) {
    if (!items?.length) return ''
    return (
      heading('同一故障的已验证方案', items.length) +
      items.map((g, i) =>
        '<details class="diag-trace diag-match"' + (i === 0 ? ' open' : '') + '><summary>' +
        time(g.updated) + ' 更新</summary><pre>' + esc(g.text) + '</pre>' +
        button('reuse', '引用到笔记', 'copy') + '</details>',
      ).join('')
    )
  }
  const subject = (c) => c.label + (c.port ? ' · ' + c.port : '')
  function library(query = '') {
    return programs.access(async () => {
      const data = await api('health/library')
      const items = data.items || []
      popup(
        '故障知识库',
        notice('只收录手动确认的修复步骤。删除故障记录后，方案仍会保留。') +
          (items.length
            ? '<label class="lab-search">' + icon('search', 16) +
              '<input type="search" aria-label="搜索方案" placeholder="搜索服务、端口、原因或修复步骤"></label>'
            : '') +
          '<div class="diag-library"></div>',
      )
      const list = modal.querySelector('.diag-library')
      const input = modal.querySelector('input')
      const index = items.map((g) => [subject(g), g.cause, g.text].join(' ').toLowerCase())
      const paint = () => {
        const words = query.trim().toLowerCase().split(/\s+/)
        const rows = []
        items.forEach((g, i) => {
          if (!words.every((word) => index[i].includes(word))) return
          rows.push(
            '<button type="button" class="diag-title" data-index="' + i + '"><span><b>' +
              esc(subject(g)) + '</b><small>' + esc(g.cause) + '</small><small>' +
              time(g.updated) + ' 更新</small></span>' + icon('edit', 16) + '</button>',
          )
        })
        list.innerHTML =
          heading(query ? '匹配方案' : '已收录', rows.length + ' / ' + data.limit) +
          (rows.join('') || notice(items.length ? '没有匹配的方案。' : '在已恢复的故障详情中点击「收录方案」即可添加。'))
      }
      if (input) {
        input.value = query
        input.oninput = () => {
          query = input.value
          paint()
        }
      }
      list.onclick = (e) => {
        const b = e.target.closest('[data-index]')
        if (b) guideEditor(items[b.dataset.index], true, () => library(query))
      }
      paint()
      modal.scrollTop = 0
    })
  }
  function guideEditor(g, saved, back) {
    const change = (op, text) => programs.access(async () => {
      const form = modal.querySelector('form')
      await api('health', { op, id: g.id, text, confirm: true })
      if (!form.isConnected || !modal.open) return
      toast(op === 'guide' ? '已保存到故障知识库' : '已从知识库移除')
      await back()
    })
    const onCancel = (fn) => {
      const cancel = modal.querySelector('.dialogActions [data-do=close]')
      delete cancel.dataset.do
      cancel.onclick = fn
    }
    popup(
      saved ? '编辑修复方案' : '收录修复方案',
      notice(subject(g) + ' · ' + g.cause) +
        '<label>已验证的修复步骤<textarea class="diag-text" required name="steps" rows="6" maxlength="5000" placeholder="写下实际解决方法和验证结果">' +
        esc(g.text) + '</textarea></label>' +
        notice('请删除密码、密钥等敏感信息。保存后会在相同服务、端口和原因的故障中提示，需手动操作。') +
        (saved ? '<div class="lab-foot">' + button('forget', '移除方案', 'trash') + '</div>' : ''),
      '确认收录',
      (f) => change('guide', f.get('steps')),
    )
    modal.scrollTop = 0
    onCancel(back)
    if (!saved) return
    modal.querySelector('[data-health=forget]').onclick = () => {
      const text = modal.querySelector('[name=steps]').value
      popup(
        '移除修复方案',
        notice('将从知识库移除「' + subject(g) + '」的这条方案，保留原始故障和处理笔记。'),
        '确认移除',
        () => change('remove-guide'),
        true,
      )
      onCancel(() => guideEditor({ ...g, text }, true, back))
    }
  }
  function details(id, draft) {
    return programs.access(async () => {
      const { item: c, similar, prompt, guide, suggestions } = await api('health/case?id=' + encodeURIComponent(id))
      const samples = c.samples?.map(
        (s) =>
          time(s.at) +
          '   CPU ' +
          s.cpu.toFixed(0) +
          '% · 内存 ' +
          s.memory.toFixed(0) +
          '% · 磁盘 ' +
          s.disk.toFixed(0) +
          '%',
      )
      const prev = (similar || []).map((row) => row.when + ' · ' + row.note)
      popup(
        subject(c),
        pair('首次记录', time(c.at)) +
          pair(c.closed || '处理中', time(c.end)) +
          notice(c.cause) +
          notice(c.hints?.join(' ')) +
          pastGuides(suggestions) +
          snapshots(c.milestones) +
          chart(c.samples, c.at) +
          notes('资源变化', samples) +
          notes('日志片段', c.evidence) +
          notes('处理过程', c.actions) +
          notes('同一服务的历史经验', prev) +
          (c.analysis
            ? '<details class="diag-trace" open><summary>AI 分析建议</summary><pre>' +
              esc(c.analysis) +
              '</pre></details>'
            : '') +
          '<label>处理记录<textarea class="diag-text" name="note" rows="3" maxlength="5000" placeholder="实际原因、处理方法与验证结果">' +
          esc(draft ?? c.note) +
          '</textarea></label><div class="lab-foot">' +
          button('ai', '分析故障', 'orbit') +
          (guide || (c.end && c.closed === '已恢复')
            ? button('guide', guide ? '编辑方案' : '收录方案', 'check')
            : '') +
          (c.end ? button('delete', '删除记录', 'trash') : '') +
          '</div>',
        '保存笔记',
        (f) =>
          programs.access(async () => {
            await api('health', { op: 'note', id, text: f.get('note') })
            modal.close()
            toast('记录已保存')
            await refresh()
          }),
      )
      modal.scrollTop = 0
      const note = modal.querySelector('[name=note]')
      modal.querySelectorAll('[data-health=reuse]').forEach((b, i) => {
        b.onclick = () => {
          const text = [note.value, suggestions[i].text].filter(Boolean).join('\n')
          if (text.length > note.maxLength) return toast('超过笔记字数限制，请选取需要的内容。', true)
          note.value = text
          b.disabled = true
          note.focus()
          note.setSelectionRange(text.length, text.length)
        }
      })
      const save = modal.querySelector('[data-health=guide]')
      if (save) save.onclick = () =>
        guideEditor(guide || { ...c, text: note.value }, !!guide, () => details(id, note.value))
      modal.querySelector('[data-health=ai]').onclick = () => analyze(c, prompt)
      const del = modal.querySelector('[data-health=delete]')
      if (del)
        del.onclick = () =>
          popup(
            '删除故障记录',
            notice('将同时删除本次日志、分析和处理笔记。' + (guide ? '已收录方案会保留。' : '')),
            '确认删除',
            () =>
              programs.access(async () => {
                await api('health', { op: 'delete', id, confirm: true })
                modal.close()
                await refresh()
              }),
            true,
          )
    })
  }
  function analyze(c, prompt) {
    return programs.access(async () => {
      const items = (await api('apps')).items.filter((x) => x.kind === 'ai')
      if (!items.length) {
        popup(
          '配置分析接口',
          notice('先接入一个支持 Chat Completions 的本地或远程模型。分析时可预览并修改发送内容。') +
            '<a class="pick" href="#integrations">接入 AI 分析接口</a>',
        )
        modal.querySelector('.pick').onclick = () => {
          bench.takeTool = { kind: 'ai' }
        }
        return
      }
      popup(
        '核对发送内容',
        '<label>发送到<select name="client">' +
          items
            .map(
              (x) =>
                '<option value="' +
                x.id +
                '">' +
                esc(x.label + ' · ' + x.base + ' · ' + x.param) +
                '</option>',
            )
            .join('') +
          '</select></label><label>仅发送以下文本<textarea name="text" required class="diag-text" rows="9" maxlength="4800">' +
          esc(prompt) +
          '</textarea></label>' +
          notice(
            '默认排除程序名、日志和笔记。发送前请删除敏感内容。返回的建议只保存到本次故障，不执行任何命令。',
          ),
        '发送并分析',
        async (f) => {
          const el = modal.querySelector('[type=submit]')
          if (el.disabled) return
          el.disabled = true
          el.textContent = '正在分析…'
          try {
            await api('health', {
              op: 'analyze',
              id: c.id,
              client: f.get('client'),
              confirm: true,
              text: f.get('text'),
            })
            await refresh()
            if (el.isConnected && modal.open) details(c.id)
          } catch (e) {
            if (el.isConnected) {
              modal.querySelector('.form-error').textContent = e.message
              el.disabled = false
              el.textContent = '重试'
            }
          }
        },
      )
    })
  }
  return { show, hide, refresh, inspect }
})()
