// The list keeps DOM nodes for unchanged rows, including across searches.
// Reveal long inventories in batches, while filtering the full data set.
const directory = (() => {
  const container = document.getElementById('content')
  const more = document.getElementById('more-results')
  const scope = document.getElementById('scope-select')
  const batch = 48
  let order = '',
    direction = 1,
    lastKey = '',
    limit = batch,
    layout = '',
    pool = new Map()
  const collator = new Intl.Collator('zh-CN', { numeric: true, sensitivity: 'base' })
  function sorted(items) {
    if (!order) return work.sorted(items)
    const by = {
      name: (s) => s.name,
      port: (s) => s.port,
      status,
      shared: (s) => +routeIndex.has(s.port),
    }[order]
    return [...items].sort((a, b) => direction * collator.compare(by(a), by(b)))
  }
  function filter(items) {
    switch (scope.value) {
      case 'running':
        return items.filter((s) => status(s) === 'running')
      case 'inactive':
        return items.filter((s) => status(s) !== 'running')
      case 'shared':
        return items.filter((s) => routeIndex.has(s.port))
      case 'managed':
        return items.filter((s) => (s.unit || s.managed) && status(s) !== 'unknown')
      default:
        return items
    }
  }
  function sort(key) {
    if (order !== key) {
      order = key
      direction = 1
    } else if (direction === 1) direction = -1
    else {
      order = ''
      direction = 1
    }
    render()
  }
  function header() {
    return (
      '<div class="columns">' +
      [
        ['name', '服务名称'],
        ['port', '本机端口'],
        ['status', '状态'],
        ['shared', 'Tailscale 共享'],
      ]
        .map(([key, title]) => {
          const active = order === key
          return `<button data-do="sort" type="button" data-sort="${key}" class="${active ? 'sorted' : ''}" title="${active ? (direction === 1 ? '改为降序' : '恢复添加顺序') : '按' + title + '排序'}">${title}${icon(active ? 'chevron' : 'sort', 14)}</button>`
        })
        .join('') +
      '<span>操作</span></div>'
    )
  }
  function paint(key, items, fn, empty, q) {
    const nextKey = [key, q, scope.value, unitFilter, order, direction].join('\n')
    if (nextKey !== lastKey) {
      limit = batch
      lastKey = nextKey
    }
    const count = items.length
    const atlasMode = key === 'atlas'
    more.hidden = atlasMode || count <= limit
    if (!more.hidden) more.textContent = '显示更多（还有 ' + (count - limit) + ' 项）'
    if (!count || atlasMode) {
      const html = count ? atlas.markup(items, q) : empty
      if (container.previous !== html) {
        container.innerHTML = html
        container.previous = html
      }
      layout = ''
      return
    }
    if (layout !== key) {
      if (container.poolKey !== key) pool.clear()
      container.poolKey = layout = key
      container.previous = ''
      container.innerHTML =
        key === 'list' ? '<div class="service-list"></div>' : '<div class="rows"></div>'
    }
    const list = container.lastElementChild
    if (key === 'list') {
      const heading = header()
      if (container.heading !== heading || !container.querySelector('.columns')) {
        container.querySelector('.columns')?.remove()
        container.insertAdjacentHTML('afterbegin', heading)
        container.heading = heading
        if (order && direction === 1) container.querySelector('.sorted svg').style.rotate = '180deg'
      }
    }
    const visible = new Set()
    let scratch
    const limitCount = Math.min(count, limit)
    for (let i = 0; i < limitCount; i++) {
      const item = items[i]
      const id =
        key === 'tailscale'
          ? item.remote
          : (item.port ?? item.remote ?? item.name ?? item.time + '-' + i)
      const html = fn(item)
      let entry = pool.get(id)
      if (!entry || entry.html !== html) {
        scratch ??= document.createElement('template')
        scratch.innerHTML = html.trim()
        entry = { html, el: scratch.content.firstElementChild }
        pool.set(id, entry)
      }
      visible.add(entry.el)
    }
    // Remove obsolete rows first. Otherwise a replaced row stays at the
    // cursor and every following sibling moves, disrupting keyboard focus.
    for (let node = list.firstElementChild; node; ) {
      const next = node.nextElementSibling
      if (!visible.has(node)) node.remove()
      node = next
    }
    let cursor = list.firstElementChild
    for (const node of visible) {
      if (node === cursor) cursor = cursor.nextElementSibling
      else list.insertBefore(node, cursor)
    }
    if (pool.size > Math.max(2 * batch, 2 * count)) pool.clear()
  }
  function extend() {
    if (more.hidden) return
    limit += batch
    render()
  }
  scope.onchange = () => render()
  if ('IntersectionObserver' in window)
    new IntersectionObserver(
      ([entry]) => {
        if (entry.isIntersecting) extend()
      },
      { rootMargin: '260px' },
    ).observe(more)
  return {
    paint,
    sorted,
    filter,
    sort,
    extend,
    reset() {
      order = ''
      direction = 1
      render()
    },
  }
})()
