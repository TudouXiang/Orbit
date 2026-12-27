function wardrobeGallery(paper) {
  const styles = {
    original: ['原版', '山湖暮色'],
    ink: ['云岫', '水墨江南 · 宋体排版'],
    coast: ['海角', '海岸灯塔 · 侧边导航'],
    pine: ['松林', '湖畔木屋 · 主机侧栏'],
    metro: ['都会', '霓虹天际线 · 宽幅清单'],
    space: ['星环', '行星与卫星 · 紧凑清单'],
    drift: ['风旅', '峡谷热气球 · 砂岩暖色'],
    tide: ['深蓝', '洄游的鲸 · 海水透光'],
  }
  const lighting = { auto: '跟随山景', day: '日景', night: '夜景' }
  const root = document.documentElement
  const key = 'orbitWardrobe'
  const compact = matchMedia('(max-width: 700px)')
  function read() {
    let prefs
    try {
      prefs = JSON.parse(localStorage.getItem(key))
    } catch {}
    return {
      style: Object.hasOwn(styles, prefs?.style) ? prefs.style : 'original',
      light: Object.hasOwn(lighting, prefs?.light) ? prefs.light : 'auto',
    }
  }
  let saved = read()
  let active = saved
  let artwork
  const sky = () => root.dataset.sky || 'dusk'
  const dark = (light) => light === 'night' || (light === 'auto' && sky() === 'night')
  const focus = { ink: 1178, coast: 1255, pine: 1162, metro: 1136, space: 1158, drift: 1194, tide: 1172 }
  // Only selected scenes need full-size canvases. On phones keep at most
  // three while previewing, then retain just the chosen scene and swatches.
  let gallery = null
  let artKey = ''
  const thumbnails = new Map()
  const signature = (id, light) =>
    id + ':' + (dark(light) ? 'night' : sky() === 'night' ? 'dusk' : sky())
  function landscapeFor(id, light) {
    const k = signature(id, light)
    if (artwork && k === artKey) return artwork
    if (gallery?.has(k)) return gallery.get(k)
    const result = wardrobeLandscape(id, dark(light), sky())
    while (compact.matches && gallery?.size >= 3) {
      gallery.delete(gallery.keys().next().value)
    }
    gallery?.set(k, result)
    return result
  }
  function miniature(id, light) {
    const k = signature(id, light)
    if (!thumbnails.has(k)) {
      const small = wardrobeLandscape(id, dark(light), sky(), focus[id])
      small.setAttribute('aria-hidden', 'true')
      thumbnails.set(k, small)
    }
    return thumbnails.get(k)
  }
  function avatar(target) {
    if (!artwork) return false
    target
      .getContext('2d')
      .drawImage(artwork, focus[active.style] - 173, 27, 346, 346, 0, 0, target.width, target.height)
    return true
  }
  function render(prefs) {
    const { style, light } = prefs
    active = prefs
    const next = style === 'original' ? null : landscapeFor(style, light)
    if (next === artwork) return
    const changingScene = !next || !artwork
    if (style === 'coast' && !document.querySelector('.wardrobe-waypoint')) {
      const marks = {
        home: 'home',
        discover: 'search',
        tailscale: 'tailscale',
        integrations: 'integrations',
        history: 'history',
      }
      for (const a of document.querySelectorAll('header nav a')) {
        const mark = marks[a.hash.slice(1)]
        if (mark)
          a.insertAdjacentHTML(
            'afterbegin',
            '<span class="wardrobe-waypoint">' + icon(mark, 18) + '</span>',
          )
      }
    }
    if (style !== 'coast' && root.dataset.wardrobe === 'coast') {
      for (const el of document.querySelectorAll('.wardrobe-waypoint')) el.remove()
    }
    artwork?.remove()
    artwork = next
    artKey = signature(style, light)
    if (style === 'original') {
      delete root.dataset.wardrobe
      delete root.dataset.wardrobeLight
      delete root.dataset.wardrobeSurface
    } else {
      const targetLight = dark(light) ? 'night' : 'day'
      const surface = targetLight === 'day' && paper[style] ? 'light' : 'dark'
      if (root.dataset.wardrobe !== style) root.dataset.wardrobe = style
      if (root.dataset.wardrobeLight !== targetLight) root.dataset.wardrobeLight = targetLight
      if (root.dataset.wardrobeSurface !== surface) root.dataset.wardrobeSurface = surface
      artwork.className = 'wardrobe-art'
      artwork.setAttribute('aria-hidden', 'true')
      document.querySelector('.hero').prepend(artwork)
    }
    if (changingScene) scene.draw()
    syncAvatar()
  }
  function init() {
    if (saved.style !== 'original') render(saved)
    // In reduced-motion mode there is no animation loop to switch the
    // foreground from weather to the clock's full landscape and back.
    new MutationObserver(() => {
      if (active.style !== 'original') scene.draw()
    }).observe(document.querySelector('.hero'), { attributes: true, attributeFilter: ['class'] })
    let lastTone = sky()
    new MutationObserver(() => {
      if (lastTone === sky()) return
      lastTone = sky()
      thumbnails.clear()
      if (active.style !== 'original') render(active)
    }).observe(root, { attributes: true, attributeFilter: ['data-sky'] })
    window.addEventListener('storage', (e) => {
      if (e.key !== key && e.key !== null) return
      saved = read()
      if (!root.classList.contains('wardrobe-open')) render(saved)
    })
  }
  function show() {
    if (root.classList.contains('wardrobe-open')) return
    gallery = new Map()
    if (artwork) gallery.set(artKey, artwork)
    let pending = { ...saved }
    const scroll = scrollY,
      hash = location.hash
    const swatches = Object.entries(styles)
      .map(
        ([id, [label, description]]) =>
          `<button type="button" role="radio" data-outfit="${id}" title="${description}">
        <canvas width="246" height="112" aria-hidden="true"></canvas>
        <span>${label}</span></button>`,
      )
      .join('')
    const lights = Object.entries(lighting)
      .map(([id, label]) => `<button type="button" data-lighting="${id}">${label}</button>`)
      .join('')
    popup(
      '界面风格',
      `
      <div id="wardrobe">
        <div class="wardrobe-strip" role="radiogroup" aria-label="选择界面风格">${swatches}</div>
        <div class="wardrobe-foot">
          <div class="wardrobe-lights" role="group" aria-label="景观明暗">${lights}</div>
          <small aria-live="polite"></small>
          <button type="submit" class="primary">应用</button>
        </div>
      </div>
    `,
      null,
      () => {
        try {
          localStorage.setItem(key, JSON.stringify(pending))
        } catch {
          modal.querySelector('.form-error').textContent = '暂时无法保存，请检查浏览器的存储权限'
          return
        }
        saved = pending
        modal.close()
      },
    )
    root.classList.add('wardrobe-open')
    window.scrollTo(0, 0)
    const panel = modal.querySelector('#wardrobe')
    const buttons = [...panel.querySelectorAll('[data-outfit]')]
    const strip = panel.querySelector('.wardrobe-strip')
    const switches = panel.querySelectorAll('[data-lighting]')
    const selection = () => buttons.find((b) => b.dataset.outfit === pending.style)
    function refresh(thumbnails = false) {
      buttons.forEach((b) => {
        const id = b.dataset.outfit
        const selected = id === pending.style
        if (b.getAttribute('aria-checked') !== String(selected)) {
          b.setAttribute('aria-checked', selected)
          b.tabIndex = selected ? 0 : -1
        }
        if (!thumbnails) return
        const c = b.querySelector('canvas')
        if (id === 'original') {
          if (c.dataset.tone !== sky()) scene.preview(c, sky() === 'night')
          c.dataset.tone = sky()
          return
        }
        c.replaceWith(miniature(id, pending.light))
      })
      for (const b of switches) {
        b.disabled = pending.style === 'original'
        b.setAttribute('aria-pressed', b.dataset.lighting === pending.light)
      }
      const label = panel.querySelector('small')
      if (label.textContent !== styles[pending.style][1]) label.textContent = styles[pending.style][1]
    }
    function revealSelection() {
      if (compact.matches)
        selection().scrollIntoView({ block: 'nearest', inline: 'center', behavior: 'instant' })
    }
    function pick(id) {
      if (pending.style === id) return
      pending = { ...pending, style: id }
      render(pending)
      refresh()
      revealSelection()
    }
    for (const b of buttons) b.onclick = () => pick(b.dataset.outfit)
    for (const b of switches)
      b.onclick = () => {
        if (pending.light === b.dataset.lighting) return
        const previous = dark(pending.light)
        pending = { ...pending, light: b.dataset.lighting }
        render(pending)
        refresh(previous !== dark(pending.light))
      }
    strip.onkeydown = (e) => {
      if (!['ArrowLeft', 'ArrowRight', 'ArrowUp', 'ArrowDown', 'Home', 'End'].includes(e.key)) return
      e.preventDefault()
      const pos = buttons.indexOf(selection())
      const n = buttons.length
      const step = e.key === 'ArrowLeft' || e.key === 'ArrowUp' ? -1 : 1
      const next = buttons[e.key === 'Home' ? 0 : e.key === 'End' ? n - 1 : (pos + step + n) % n]
      pick(next.dataset.outfit)
      next.focus({ preventScroll: true })
    }
    panel.onkeydown = (e) => {
      if (e.key === 'Enter' && e.target.matches('[data-outfit]')) {
        e.preventDefault()
        panel.closest('form').requestSubmit()
      }
    }
    modal.addEventListener('close', function finish() {
      // A queued close event from Ctrl+K may arrive after opening this form.
      if (modal.open && panel.isConnected) return
      modal.removeEventListener('close', finish)
      root.classList.remove('wardrobe-open')
      if (active.style !== saved.style || active.light !== saved.light) render(saved)
      gallery.clear()
      gallery = null
      if (!modal.open && panel.isConnected) modal.replaceChildren()
      if (location.hash === hash) window.scrollTo(0, scroll)
    })
    refresh(true)
    selection().focus({ preventScroll: true })
    revealSelection()
  }
  return { init, show, avatar, current: () => styles[saved.style][0] }
}

// These panoramas are painted only on demand. The original weather and
// shooting stars remain in Orbit's existing foreground canvas.
function wardrobeLandscape(style, night, tone, thumbnailCenter) {
  const canvas = document.createElement('canvas')
  const W = 1600, H = 400
  canvas.width = thumbnailCenter ? 246 : W
  canvas.height = thumbnailCenter ? 112 : H
  const g = canvas.getContext('2d', { alpha: false })
  if (thumbnailCenter) {
    // Clip and scale the same illustration directly into its swatch. Opening
    // the picker used to allocate a 1600×400 intermediate for every theme.
    g.scale(canvas.width / 748, canvas.height / 341)
    g.translate(374 - thumbnailCenter, -20)
  }
  let seed = 837
  const rand = () => (seed = (Math.imul(1664525, seed) + 1013904223) >>> 0) / 4294967296
  const { sin, cos, PI, abs } = Math
  const colors = (grad, stops) => {
    stops.forEach((c, i) => grad.addColorStop(i / (stops.length - 1), c))
    return grad
  }
  const shade = (top, bottom, ...stops) => colors(g.createLinearGradient(0, top, 0, bottom), stops)
  function box(x, y, w, h, c) {
    g.fillStyle = c
    g.fillRect(x, y, w, h)
  }
  function oval(x, y, w, h, c) {
    g.fillStyle = c
    g.beginPath()
    g.ellipse(x, y, w, h, 0, 0, 2 * PI)
    g.fill()
  }
  function glow(x, y, r, c) {
    const fog = colors(g.createRadialGradient(x, y, 0, x, y, r), [c + 'cc', c + '44', c + '00'])
    box(x - r, y - r, r * 2, r * 2, fog)
  }
  function shape(d, fill, stroke, width = 1) {
    const p = new Path2D(d)
    if (fill) {
      g.fillStyle = fill
      g.fill(p)
    }
    if (stroke) {
      g.strokeStyle = stroke
      g.lineWidth = width
      g.stroke(p)
    }
  }
  function at(x, y, scale, paint) {
    g.save()
    g.translate(x, y)
    g.scale(scale, scale)
    paint()
    g.restore()
  }
  function stars(count, height) {
    for (let i = 0; i < count; i++) {
      const x = rand() * W,
        y = rand() * height,
        r = rand() ** 5 * 1.45 + 0.35
      if (i % 33 === 0) {
        glow(x, y, 10, '#83cfe9')
        box(x - 0.55, y - 5, 1, 10, '#fff8')
        box(x - 4, y - 0.5, 8, 1, '#fff9')
      }
      oval(x, y, r, r, rand() < 0.42 ? '#fff6' : '#fffdf4cc')
    }
  }
  function birds(x, y, color) {
    for (const [dx, dy, s] of [
      [0, 0, 1],
      [31, -12, 0.7],
      [48, -6, 0.52],
      [-19, 13, 0.55],
      [20, 9, 0.43],
    ]) {
      at(x + dx, y + dy, s, () =>
        shape('M-12 -2 Q-7 -3 0 1 Q3 -5 11 -6 Q6 -4 1 4 L-1 4 Q-7 -1 -12 -2', color),
      )
    }
  }
  // A fractal silhouette with a fixed shoreline. Extra brush strokes break
  // up the edge of the ink wash; the other landscapes use harder shapes.
  function ridge(points, color, noise = 1, bleed = false) {
    const edge = []
    function segment(x, y, a, b, n) {
      if (a - x < 3) {
        edge.push([x, y])
        return
      }
      const mx = (x + a) / 2,
        my = (y + b) / 2 + (rand() - 0.5) * n
      segment(x, y, mx, my, n * 0.6)
      segment(mx, my, a, b, n * 0.6)
    }
    for (let i = 1; i < points.length; i++) {
      const [x, y] = points[i - 1],
        [a, b] = points[i]
      segment(x, y, a, b, noise * Math.sqrt(a - x))
    }
    edge.push(points.at(-1))
    g.beginPath()
    g.moveTo(edge[0][0], H)
    for (const [x, y] of edge) g.lineTo(x, y)
    g.lineTo(edge.at(-1)[0], H)
    g.fillStyle = color
    g.fill()
    if (bleed) {
      for (const [x, y] of edge) {
        const n = rand() * 18
        g.globalAlpha = 0.035 + rand() * 0.11
        oval(x, y + n * 0.6, rand() * 6 + 2, n + 3, color)
        if (rand() < 0.22) oval(x, y - 2 - rand() * 5, 1.6, 1.6, color)
      }
      g.globalAlpha = 1
    }
  }
  function ripples(y, count, color, length = 1) {
    for (let i = 0; i < count; i++) {
      const depth = rand()
      g.globalAlpha = rand() * 0.62 + 0.15
      box(
        540 + rand() * 1100,
        y + (H - y) * depth,
        2 + (4 + 22 * depth) * rand() * length,
        0.55 + depth,
        color,
      )
    }
    g.globalAlpha = 1
  }
  function reflection(x, y, c, w) {
    for (let i = 0; i < 130; i++) {
      const t = rand()
      const width = 4 + rand() * w * (1.4 - t)
      g.globalAlpha = (1 - t) * rand() * 0.68
      box(x - width / 2 + (rand() - 0.5) * (t + 0.25) * w, y + t * (H - y), width, 1 + rand() * 2, c)
    }
    g.globalAlpha = 1
  }
  function fir(x, y, h, c) {
    g.fillStyle = c
    g.beginPath()
    g.moveTo(x, y - h)
    for (let j = 1; j <= 9; j++) {
      const t = j / 10
      g.lineTo(x + h * t * (0.16 + rand() * 0.08), y - h * (1 - t))
      g.lineTo(x + h * t * 0.078, y - h * (1.1 - t))
    }
    g.lineTo(x, y)
    for (let j = 9; j >= 1; j--) {
      const t = j / 10
      g.lineTo(x - h * t * (0.17 + rand() * 0.07), y - h * (1 - t))
      g.lineTo(x - h * t * 0.069, y - h * (1.1 - t))
    }
    g.fill()
    box(x - h * 0.012, y - h * 0.15, h * 0.024, h * 0.16, c)
  }
  function woodcut() {
    const paper = night ? '#393f43' : '#f7f2e7',
      ink = night ? '#10191e' : '#293b3c'
    box(0, 0, W, H, shade(0, 295, night ? '#16292f' : '#eee8da', paper, night ? '#7a7770' : '#fff8e7'))
    if (night) stars(105, 158)
    glow(1098, 154, 138, night ? '#ca9a67' : '#ffe5c6')
    oval(
      1098,
      154,
      45,
      45,
      shade(110, 194, night ? '#fff6c6' : '#df624d', night ? '#ffa371' : '#e89165'),
    )
    const layers = night
      ? ['#5c6464', '#3a5052', '#203a42', '#111e26']
      : ['#cdd3c8', '#9eafa7', '#667f79', '#304d4d']
    ridge(
      [
        [405, 298],
        [604, 200],
        [696, 179],
        [728, 189],
        [813, 121],
        [868, 165],
        [910, 157],
        [970, 203],
        [1010, 185],
        [1150, 235],
        [1260, 127],
        [1312, 172],
        [1460, 87],
        [1610, 164],
      ],
      shade(124, 252, layers[0], paper),
      2.8,
      true,
    )
    ridge(
      [
        [421, 299],
        [735, 227],
        [793, 187],
        [847, 205],
        [918, 158],
        [948, 194],
        [990, 201],
        [1084, 259],
        [1142, 216],
        [1188, 191],
        [1203, 207],
        [1320, 133],
        [1354, 146],
        [1430, 97],
        [1610, 182],
      ],
      shade(124, 269, layers[1], paper),
      3,
      true,
    )
    ridge(
      [
        [540, 290],
        [656, 217],
        [696, 240],
        [768, 197],
        [808, 230],
        [860, 212],
        [985, 266],
        [1175, 247],
        [1256, 210],
        [1302, 213],
        [1370, 163],
        [1400, 185],
        [1500, 120],
        [1610, 85],
      ],
      shade(185, 287, layers[2], paper),
      2.9,
      true,
    )
    birds(1008, 126, ink)
    box(0, 272, W, 128, shade(272, 380, paper, night ? '#354348' : '#dce3da', paper))
    ripples(276, 275, night ? '#a8aea244' : '#56685a47', 1.8)
    reflection(1098, 275, night ? '#ffc39a' : '#fff7df', 50)
    ridge(
      [
        [1116, 296],
        [1178, 267],
        [1240, 262],
        [1290, 224],
        [1340, 232],
        [1380, 218],
        [1425, 230],
        [1535, 173],
        [1610, 187],
      ],
      shade(195, 313, layers[3], layers[2], paper + '00'),
      2.2,
      true,
    )
    for (let i = 0; i < 72; i++) {
      const x = 1280 + rand() * 340
      fir(x, 244 - 0.19 * (x - 1280) + rand() * 27, 8 + rand() * 35, layers[3])
    }
    // A tiered temple and a small sampan in a broad expanse of water.
    at(1285, 224, 0.95, () => {
      box(-0.9, -94, 1.8, 90, ink)
      for (let i = 0; i < 5; i++) {
        at(0, -66 + 14 * i, 0.84 + i * 0.115, () => {
          box(-9, 0, 18, 16, ink)
          shape('M-21 -5 Q-14 2 0 -12 Q16 3 21 -5 Q18 3 0 2 Q-17 4 -21 -5', ink)
          for (let j = -1; j <= 1; j++) box(j * 5 - 1, 3, 2, 4, night ? '#ffcd91' : '#d5cdb6')
        })
      }
    })
    at(1004, 302, 0.85, () => {
      shape('M-36 -6 Q5 1 37 -6 L26 1 Q0 4 -25 0Z M-22 -3 Q-8 -23 8 -5', ink)
      shape('M17 -1 L16 -12 L18 -17 L14 -20 M20 -13 L36 3', null, ink, 2)
      shape('M10 -18 L15 -22 L21 -18Z', ink)
      box(-27, 6, 61, 1, ink + '60')
      box(6, 10, 18, 1, ink + '55')
    })
    // Near rocks, reed silhouettes and the lower edge of the wash.
    ridge(
      [
        [1322, 399],
        [1418, 328],
        [1484, 313],
        [1548, 253],
        [1610, 269],
      ],
      shade(260, 400, ink, layers[3], paper),
      3,
      true,
    )
    for (let i = 0; i < 13; i++) fir(1440 + rand() * 170, 340 + rand() * 18, 38 + rand() * 94, ink)
  }
  function coast() {
    box(
      0,
      0,
      W,
      H,
      shade(0, 259, ...(night ? ['#102441', '#315381', '#b78787'] : ['#57b9dc', '#96dbed', '#ffeed5'])),
    )
    if (night) stars(225, 208)
    glow(1044, 147, 162, night ? '#decdcc' : '#fff4c9')
    oval(1044, 147, 37, 37, night ? '#ffefd2' : '#fff9e3')
    // Small flat-bottomed cumulus banks.
    for (const [x, y, s] of [
      [770, 134, 1],
      [1410, 174, 1.3],
      [931, 197, 0.53],
      [1340, 103, 0.31],
      [607, 86, 0.66],
    ]) {
      at(x, y, s, () => {
        const c = shade(-52, 0, night ? '#af95aa' : '#fffdf3', night ? '#706c90' : '#d6ecf0')
        for (let i = 0; i < 14; i++) {
          const d = rand() * 134 - 67
          oval(d, -4 - rand() * 9, 10 + rand() * 22, 3 + (68 - abs(d)) * rand() * 0.6, c)
        }
        box(-93, 0, 187, 4, c)
        box(-109, 10, 63, 2, c)
      })
    }
    birds(1130, 122, night ? '#ebdacb' : '#40728a')
    birds(957, 158, night ? '#f8ded4' : '#426981')
    ridge(
      [
        [395, 250],
        [752, 228],
        [842, 197],
        [957, 243],
        [1030, 253],
        [1125, 214],
        [1170, 224],
        [1230, 198],
        [1420, 220],
        [1610, 191],
      ],
      night ? '#454e71' : '#7fb5be',
      1.7,
    )
    box(
      0,
      246,
      W,
      154,
      shade(
        246,
        404,
        ...(night ? ['#4d7593', '#123d5e', '#162b46'] : ['#57c5ce', '#0684a3', '#034e70']),
      ),
    )
    ripples(246, 680, '#b6f1ffa1', 1.4)
    reflection(1044, 246, '#fff9dd', 64)
    for (const [x, y, s] of [
      [981, 309, 1],
      [1090, 269, 0.48],
      [840, 269, 0.35],
    ]) {
      at(x, y, s, () => {
        shape('M-24 -7H23L16 0H-16Z', night ? '#141c34' : '#944f3c')
        shape('M-3 -10L-2 -58Q-20 -27 -21 -10Z M1 -12L2 -51L18 -13Z', '#fff8e6')
        box(-1, -61, 1, 56, '#18425b')
        box(-33, 4, 64, 1.5, '#fffa')
        box(-20, 9, 21, 1, '#ffc8c1')
      })
    }
    const rock = night ? '#152535' : '#205267',
      edge = night ? '#31445d' : '#688e90'
    shape(
      'M1150 351L1141 323L1181 302L1184 280L1207 275L1215 250L1269 233L1310 230L1360 249L1408 237L1468 205L1600 178V400H1024Z',
      rock,
    )
    shape(
      'M1141 323L1181 302L1184 280L1207 275L1215 250L1269 233L1323 243L1288 259L1273 279L1217 286L1196 315L1163 332Z M1310 330L1360 249L1408 237L1468 205L1442 248L1380 266Z',
      edge,
    )
    shape(
      'M1207 251Q1227 222 1280 223Q1343 228 1353 236L1497 183L1600 149V210L1360 258Q1290 232 1207 251Z',
      night ? '#324857' : '#6d9e63',
    )
    shape(
      'M1207 251Q1227 222 1280 223Q1343 228 1353 236L1497 183L1600 149V166L1360 244Q1290 219 1207 251Z',
      night ? '#5f817d' : '#d2d98c',
    )
    at(1252, 227, 1, () => {
      const red = night ? '#a14945' : '#eb5c42',
        white = night ? '#99b2c1' : '#fffbe9'
      if (night)
        shape(
          'M-6 -124L-246 -152V-88Z',
          colors(g.createLinearGradient(0, 0, -246, 0), ['#ffe4a96e', '#ffe4a900']),
        )
      shape('M-24 0L-13 -108H13L24 0Z', white)
      shape('M-18 -68H18L21 -40H-21Z M-14 -107H14L16 -91H-16Z', red)
      shape('M5 -108H13L24 0H11Z', '#20314a42')
      box(-18, -110, 36, 6, '#283b49')
      box(-13, -132, 26, 23, '#233646')
      box(-10, -128, 20, 15, '#fff5a8')
      for (let i = -1; i <= 1; i++) box(i * 6 - 1, -129, 2, 17, rock)
      shape('M-18 -132L0 -147L18 -132Z', red)
      box(-1, -151, 2, 8, rock)
      box(-6, -21, 11, 21, rock)
      box(-3, -80, 6, 11, rock)
      box(-3, -59, 6, 9, rock)
      box(24, -21, 41, 23, white)
      shape('M16 -21L29 -36H60L71 -21Z', red)
      box(42, -17, 9, 19, rock)
      glow(-4, -121, night ? 57 : 14, '#ffe79c')
    })
    for (let i = 0; i < 21; i++) fir(1410 + rand() * 190, 224 - rand() * 37, 43 + rand() * 101, rock)
    shape(
      'M1090 363 Q1142 336 1171 340 T1255 310 M1140 316 l-12 5 M1273 305 l16 -6',
      null,
      '#f0ffffc4',
      3,
    )
  }
  function forest() {
    const back = night ? '#071920' : '#123235'
    box(0, 0, W, H, shade(0, 250, back, night ? '#144750' : '#537977', night ? '#7dc3b2' : '#efd2a6'))
    stars(400, 153)
    glow(1098, 132, 91, night ? '#81cbb9' : '#ffd4aa')
    oval(1098, 132, 24, 24, night ? '#c0e4d4' : '#ffebbf')
    if (night) {
      for (let i = 0; i < 36; i++) {
        const y = 112 - i * 2.9
        shape(
          `M500 ${y - 40} Q890 ${y - 145} 1060 ${y - 43} T1510 ${y - 26} V${y - 25} Q1230 ${y + 28} 1060 ${y - 41} T500 ${y - 39}`,
          null,
          '#52ffca15',
          1.2,
        )
      }
    }
    ridge(
      [
        [452, 163],
        [835, 84],
        [920, 152],
        [985, 123],
        [1050, 168],
        [1093, 141],
        [1118, 157],
        [1230, 86],
        [1295, 150],
        [1404, 90],
        [1610, 177],
      ],
      shade(87, 222, night ? '#225862' : '#456364', night ? '#77a69c' : '#b2aea2'),
      2.8,
    )
    ridge(
      [
        [508, 207],
        [908, 104],
        [987, 184],
        [1009, 173],
        [1100, 204],
        [1176, 159],
        [1222, 181],
        [1325, 147],
        [1410, 115],
        [1610, 140],
      ],
      shade(120, 237, '#1d4749', night ? '#427c77' : '#6e9187'),
      1.5,
    )
    // Three bands of firs frame the little cabin with space for its roof.
    for (let depth = 0; depth < 3; depth++) {
      const c = ['#265555', '#143b3d', '#092c2f'][depth]
      for (let x = 724; x < 1598; x += 1 + rand() * 6) {
        const gap = Math.min(1, abs(x - 1165) / 170)
        const y = 242 - Math.min(abs(1116 - x) * 0.18, 62) + depth * 10
        const h = 12 + rand() * (20 + gap * 71) + depth * gap * 22
        fir(x, y, h, c)
      }
      shape(`M650 154 Q1040 ${298 + depth * 15} 1600 177V287H650`, c)
    }
    box(0, 254, W, 146, shade(254, H, night ? '#316966' : '#87a39a', '#193b40', '#0c2529'))
    ripples(254, 380, '#bbf6d751', 1.1)
    reflection(1098, 254, night ? '#a7d3bf' : '#eee2ae', 37)
    ridge(
      [
        [1108, 277],
        [1148, 247],
        [1210, 243],
        [1300, 222],
        [1410, 178],
        [1610, 140],
      ],
      shade(243, 295, '#081f22', '#0a252700'),
      1.6,
    )
    reflection(1188, 258, '#ff9145', 33)
    at(1188, 249, 0.93, () => {
      shape('M-42 -4V-33L-10 -61L45 -35V-4Z', '#693f30')
      for (let i = 0; i < 8; i++) box(-41, -5 - i * 4, 83, 1, '#311b1a88')
      shape('M-53 -29L-16 -61L-8 -61L-40 -29Z', '#f9cf96')
      shape('M-15 -61 H25 L53 -29 H10Z', '#102626')
      shape('M-16 -60 H28 L52 -31 M4 -45 L-12 -45', null, '#bf9877', 1.7)
      box(23, -67, 8, 14, '#332426')
      shape('M26 -65 Q14 -79 30 -93 T19 -126', null, '#d4ded83f', 3)
      box(-27, -29, 20, 20, '#ffbc64')
      box(-21, -29, 2, 21, '#55382a')
      box(-27, -22, 20, 2, '#704b36')
      box(20, -22, 8, 12, '#ffdb93')
      box(4, -24, 9, 22, '#261b18')
      box(-47, -4, 95, 5, '#161e21')
      glow(-18, -19, 29, '#ff9947')
      glow(24, -17, 15, '#ffbf59')
      box(-1, 4, 62, 2, '#694b31')
    })
    for (let i = 0; i < 53; i++) {
      const x = 1230 + rand() * 355
      fir(x, 253 - (x - 1200) * 0.12, 39 + rand() * 119, '#091f22')
    }
    for (let i = 0; i < 58; i++) {
      const x = 740 + rand() * 298
      fir(x, 300 - (x - 880) * 0.18, 36 + rand() * 128, '#0b2629')
    }
    ridge(
      [
        [680, 308],
        [960, 247],
        [1058, 276],
        [1136, 309],
      ],
      shade(277, 333, '#0b2427', '#0b242700'),
      1.5,
    )
    for (let i = 0; i < 34; i++) {
      const x = 995 + rand() * 364,
        y = 244 + rand() * 110
      glow(x, y, 3, '#ffcf73')
      oval(x, y, 0.75, 0.75, '#ffeb8f')
    }
  }
  function skyline() {
    box(
      0,
      0,
      W,
      H,
      shade(0, 267, ...(night ? ['#100f2b', '#2d2255', '#9c5893'] : ['#26255c', '#975493', '#f79779'])),
    )
    stars(193, 153)
    glow(1048, 176, 152, night ? '#8e76e9' : '#ff865d')
    oval(
      1048,
      176,
      49,
      49,
      shade(139, 209, night ? '#ddcaff' : '#ffecab', night ? '#d291f3' : '#ff8783'),
    )
    for (let i = 0; i < 7; i++) box(985, 181 + i * 5.6, 140, 1 + i * 0.4, night ? '#6a4d93' : '#ea8079')
    // Distant haze and rows of illuminated windows. Towers have varied roof
    // profiles, and individual windows follow a fixed seed across every draw.
    for (let i = 0; i < 24; i++) {
      const y = 78 + rand() * 142
      box(700 + rand() * 850, y, 28 + rand() * 155, 0.8 + rand() * 2, '#ffc4d638')
    }
    const city = ['#513c73', '#302956', '#181a39']
    for (let row = 0; row < 3; row++) {
      for (let x = 435; x < W; x += 13 + rand() * 22) {
        const w = 13 + rand() * 47
        const h =
          (30 + rand() * 117) * (1 - 0.65 * Math.exp(-((x - 1020) ** 2) / 12000)) +
          0.07 * (x - 1020) -
          14 * row
        const y = 289 - h,
          c = city[row]
        box(x, y, w, h, c)
        if (rand() > 0.32) box(x + 4, y - 7, w * 0.71, 9, c)
        if (rand() > 0.57) {
          box(x + w * 0.65, y - 24, 1, 22, c)
          box(x + w * 0.65 - 1, y - 25, 3, 2, '#ffaaa3')
        }
        if (row === 0) continue
        box(x + 2, y, 2, h, row === 1 ? '#a474aa' : '#534675')
        const warm = rand() > 0.45
        for (let k = 0; k < h - 9; k += 6) {
          for (let j = 5; j < w - 3; j += 6)
            if (rand() > 0.61) box(x + j, y + 6 + k, 2.8, 2, warm ? '#ffb59b9d' : '#829bfccf')
        }
      }
    }
    at(1222, 284, 1, () => {
      shape('M-32 0L-16 -106L-8 -206L17 -222L18 -157L28 -79L37 0Z', '#272850')
      shape('M-16 -109L-7 -207L17 -221L10 -162L25 -53Z', '#49447a')
      shape('M-25 -24L-9 -198L18 -217L26 -56', null, '#e497c9', 2)
      for (let i = 0; i < 35; i++) {
        const x = -24 + i * 0.52
        box(x, -14 - i * 5, 24 + rand() * 6, 1.7, i % 3 ? '#97a6f77c' : '#778dff')
      }
      box(7, -238, 1, 28, '#ff878a')
      glow(7, -238, 11, '#fb7285')
    })
    at(1102, 289, 1, () => {
      shape('M-29 0L-5 -77L0 -191L6 -77L28 0L2 -50Z', '#25264b')
      for (const [y, s] of [
        [-125, 8],
        [-64, 17],
      ]) {
        oval(0, y, s, s, '#292751')
        box(-s, y - 3, s * 2, 4, '#ff9ba3')
        box(-s * 0.85, y + 3, s * 1.7, 2, '#ee587b')
      }
      box(-0.7, -204, 1.4, 53, '#ddd3ff')
      glow(0, -204, 10, '#ff7187')
    })
    box(0, 289, W, 111, shade(289, 400, '#4e416e', '#202144', '#17192e'))
    for (const x of [855, 939, 1049, 1102, 1165, 1218, 1348, 1435, 1501]) {
      reflection(x, 289, rand() > 0.45 ? '#f78ba7' : '#b29cfd', 29)
    }
    ripples(290, 344, '#c3c2ee91', 1.4)
    // Cable bridge in silhouette.
    for (const x of [908, 1404]) {
      box(x, 215, 5, 129, '#17152d')
      for (let i = -3; i <= 3; i++) {
        shape(`M${x} 221 L${x + i * 41} 304`, null, '#1a1730', 1.3)
      }
      box(x, 214, 5, 4, '#ffa797')
    }
    box(490, 304, 1110, 8, '#121128')
    for (let i = 0; i < 129; i++) box(560 + i * 9, 303, 5, 1.5, rand() > 0.4 ? '#ffba93' : '#de76ca')
  }
  function planet() {
    box(0, 0, W, H, shade(0, H, night ? '#090f1e' : '#29231f', night ? '#102442' : '#181c22', '#0c1018'))
    stars(515, H)
    const gas = night ? '#74ccfe' : '#ffb870'
    glow(1132, 129, 287, night ? '#123e68' : '#6f402a')
    at(1158, 207, 1, () => {
      g.rotate(-0.235)
      function rings(front) {
        // Cassini gap between the two main bands and fainter outer dust.
        for (let i = 0; i < 110; i++) {
          const r = 166 + i * 1.43
          if (i >= 67 && i <= 74) continue
          g.beginPath()
          g.ellipse(0, 0, r, r * 0.188, 0, front ? 0 : PI, front ? PI : 2 * PI)
          g.strokeStyle = i % 12 === 0 ? '#fff5dd' : gas
          g.globalAlpha = (i < 24 ? 0.19 : i < 68 ? 0.8 : 0.39) * (0.3 + rand() * 0.65)
          g.lineWidth = i % 5 === 0 ? 2.2 : 1.25
          g.stroke()
        }
        g.globalAlpha = 1
      }
      rings(false)
      g.save()
      g.beginPath()
      g.arc(0, 0, 132, 0, 2 * PI)
      g.clip()
      box(
        -133,
        -133,
        266,
        266,
        shade(
          -132,
          125,
          ...(night
            ? ['#c4edff', '#4d8eb5', '#446baf', '#163555']
            : ['#fff0cf', '#edbc84', '#bd795b', '#492b25']),
        ),
      )
      for (let i = 0; i < 195; i++) {
        const y = rand() * 264 - 132
        g.globalAlpha = rand() * 0.33
        shape(
          `M-145 ${y} Q-24 ${y + 17} 145 ${y + 2}`,
          null,
          rand() > 0.4 ? '#ffebd8' : '#2e3147',
          rand() ** 3 * 9 + 0.5,
        )
      }
      g.globalAlpha = 1
      const shadow = colors(g.createRadialGradient(-100, -102, 0, -100, -102, 238), [
        '#fff1da54',
        '#1e243900',
        '#0911258a',
        '#070e18f9',
      ])
      box(-135, -135, 270, 270, shadow)
      g.restore()
      rings(true)
      shape('M-122 -49A132 132 0 0 1 20 -130', null, '#ffedcd96', 1.25)
    })
    for (const [x, y, r] of [
      [936, 126, 12],
      [1422, 266, 34],
      [1316, 62, 5],
      [819, 309, 5],
    ]) {
      const gradient = colors(
        g.createRadialGradient(x - r * 0.65, y - r * 0.7, 0, x - r * 0.65, y - r * 0.7, 1.2 * r),
        [gas, '#747689', '#0d1420'],
      )
      oval(x, y, r, r, gradient)
    }
  }
  function drift() {
    const sun = night ? '#fff2cd' : '#fffcdf'
    box(0, 0, W, H, shade(0, 311, ...(night
      ? ['#231c3c', '#5e497a', '#d47376', '#ffc883']
      : ['#89b6c8', '#ffcfaa', '#ffe0a1', '#f9a572'])))
    if (night) stars(210, 172)
    const glowColor = night ? '#ffb07c' : '#fff4a3'
    glow(1010, 159, 142, glowColor)
    oval(1010, 159, 45, 45, sun)
    // Horizontal wisps catch the light just above the mesas.
    for (const [x, y, s] of [[850, 90, 0.72], [975, 171, 0.6], [1370, 72, 1], [1080, 58, 0.3]]) {
      at(x, y, s, () => {
        shape('M-125 6 Q-85 -2 -40 0 Q-8 -19 28 -7 Q42 -6 68 1 L144 4 L39 8 L23 6 Z',
          shade(-12, 10, '#fff4e000', night ? '#ffbfb14f' : '#fffbe1a8'))
        box(-60, 12, 108, 1.4, '#fff2cb73')
      })
    }
    const hills = night
      ? ['#b7747b', '#81516b', '#573856', '#35233f', '#21192e']
      : ['#edab7c', '#d57951', '#ad543d', '#843b32', '#512832']
    ridge([[0, 218], [791, 194], [856, 209], [930, 186], [1009, 223], [1112, 207],
      [1166, 217], [1350, 172], [1560, 206], [W, 203]], hills[0], 1.35)
    function mesa(x, y, scale, color, edge) {
      at(x, y, scale, () => {
        shape('M-84 65 L-31 24 -25 3 -13 0 -9 -48 0 -52 38 -51 44 -47 48 -11 65 -9 72 23 113 57 118 106 -84 106Z', color)
        shape('M-84 65 L-31 24 -25 3 -13 0 -9 -48 0 -52 38 -51 11 -48 7 -39 2 3 -16 9 -21 28Z', edge)
        shape('M10 -47 L11 -5 17 -12 15 -47 M23 -46 L25 -15 27 -36 31 -49 M-7 14 L4 11 -28 45', '#f9c98153')
        shape('M18 12 L26 3 64 1 M-22 23 L-9 18 11 18 M23 -29 H42', null, '#ffcba54a', 1.5)
      })
    }
    mesa(887, 202, 0.62, hills[1], hills[0])
    mesa(1332, 214, 0.56, hills[1], hills[0])
    ridge([[0, 247], [700, 176], [830, 213], [931, 240], [1080, 249], [1221, 236],
      [1460, 192], [W, 183]], hills[1], 0.8)
    // A bright river vanishes in the pass below the balloon.
    shape('M1035 235 C934 254 1225 253 1142 270 C1081 284 941 274 920 301 L983 305 C985 284 1106 295 1169 274 C1239 249 987 254 1035 235',
      night ? '#ffb993' : '#ffe8bf')
    mesa(1373, 216, 1.45, hills[2], hills[1])
    mesa(1449, 210, 1.88, hills[2], hills[1])
    ridge([[0, 200], [715, 201], [913, 280], [1075, 316], [1254, 268], [1390, 212],
      [W, 203]], hills[2], 1.4)
    shape('M1236 280 L1330 242 1311 259 1391 239 1298 290Z M707 225 L866 273 829 275Z', hills[1])
    ridge([[0, 205], [718, 246], [840, 302], [1068, 348], [1300, 305], [1432, 249],
      [W, 224]], hills[3], 1.1)
    ridge([[0, 266], [704, 301], [865, 356], [1160, 384], [1404, 306], [W, 252]],
      hills[4], 1.5)
    function balloon(x, y, size, red, cream) {
      at(x, y, size, () => {
        const outline = new Path2D('M-12 84 C-28 59 -72 32 -72 -6 C-72 -91 72 -91 72 -6 C72 32 28 59 12 84Z')
        for (const side of [-1, 1]) {
          shape('M'+(side*14)+' 79 L'+(side*7)+' 103 M'+(side*4)+' 80 V100',
            null, '#6e4334', 1.5)
        }
        g.save()
        g.clip(outline)
        box(-74, -75, 148, 165, red)
        for (const flip of [1, -1]) {
          g.save()
          g.scale(flip, 1)
          shape('M5 -70 C27 -47 27 6 4 85 L9 85 C67 -24 43 -63 5 -70 M17 -70 C87 -44 55 22 11 85 L15 86 C73 16 104 -56 17 -70', cream)
          g.restore()
        }
        shape('M-73 3 Q-36 29 0 13 Q35 29 73 3 L73 8 Q35 35 0 19 Q-36 35 -73 8Z', '#d49a56')
        box(-75, -77, 150, 164, colors(g.createRadialGradient(-60, -39, 0, -60, -39, 132),
          ['#fff4c975', '#f7a34000', '#66223843', '#38163398']))
        g.restore()
        g.strokeStyle = '#ffe6b566'
        g.stroke(outline)
        box(-13, 81, 26, 4, '#512637')
        shape('M-9 99 H9 L7 113 H-7Z', '#502536')
        box(-10, 99, 20, 3, '#a5542c')
        if (night) glow(0, 90, 16, '#ffc765')
      })
    }
    balloon(833, 135, 0.32, '#c96441', '#ffe6ab')
    balloon(1094, 192, 0.22, '#825761', '#ffd595')
    balloon(1203, 164, 1, night ? '#b33647' : '#d8422b', '#ffedbf')
    birds(1030, 94, hills[3])
  }
  function tide() {
    const water = night ? ['#11558a', '#0a254f', '#080f28'] : ['#37cfcb', '#096b91', '#032b4d']
    box(0, 0, W, H, shade(0, H, ...water))
    glow(1116, 15, 249, night ? '#3e9bee' : '#88f4ec')
    // Refracted beams share the same surface, then open up with depth.
    for (let i = 0; i < 20; i++) {
      const x = 940 + rand()*405, w = rand()**3 * 60 + 4
      g.beginPath()
      g.moveTo(x, 0)
      g.lineTo(x + w, 0)
      g.lineTo(x + w*2.5 - 115, H)
      g.lineTo(x - 142, H)
      g.fillStyle = shade(20, H, i % 2 ? '#c4fefa3d' : '#abf2ff22', '#83edff00')
      g.fill()
    }
    for (let i = 0; i < 175; i++) {
      const x = 581 + rand()*1060, y = rand()**2 * 58
      box(x, y, 9 + rand()*47, 0.5 + rand()*2, '#c0ffff57')
    }
    for (let i = 0; i < 310; i++) {
      const x = 530 + rand()*1150, y = rand()*352, r = 0.4 + rand()**4*1.7
      oval(x, y, r, r, '#d5faff83')
    }
    ridge([[0, 100], [624, 159], [890, 224], [994, 282], [1276, 316], [1465, 218],
      [W, 156]], night ? '#11254890' : '#00527197', 2)
    function whale(x, y, size, opacity) {
      at(x, y, size, () => {
        g.globalAlpha = opacity
        const back = shade(-44, 72, '#47cdd1', '#184c72', '#0c274c', '#071935')
        // Pectorals sit below the belly, the near fin overlaps the pleats.
        shape('M-69 5 Q-94 50 -125 56 Q-115 78 -19 32Z', '#10284c')
        shape('M-170 -10 Q-177 -32 -149 -42 C-94 -65 -14 -43 47 -14 Q64 -8 78 -15 Q86 -17 79 -5 C103 13 133 33 161 40 L157 49 C108 45 82 38 49 42 C-81 66 -163 23 -170 -10Z', back)
        shape('M-170 -8 C-109 28 -40 -7 30 19 Q76 37 151 47 C71 33 41 48 -18 49 Q-129 49 -170 -8',
          shade(3, 50, '#a8edef', '#5fb2cc', '#357595'))
        shape('M-166 -18 Q-158 -40 -111 -44 Q-59 -51 8 -26 C-46 -45 -122 -64 -163 -30Z', '#a1f3eb')
        for (let j = 0; j < 7; j++) {
          shape('M-163 0 Q-118 '+(30+j*4)+' '+(-38+j*7)+' '+(16+j*5), null, '#1d456993', 1.5)
        }
        shape('M-37 8 C-22 43 31 101 84 104 Q82 94 66 82 Q30 60 20 23Z', '#77c4d2')
        shape('M-40 4 Q-5 54 80 102 C68 80 50 76 35 38 Q14 1 -40 4', back)
        shape('M137 38 Q160 43 165 25 Q180 2 224 9 Q205 18 193 34 L166 46 Q184 56 191 91 Q182 84 158 72 Q147 63 137 38', back)
        shape('M151 39 Q161 41 168 21 Q185 6 223 8 M152 64 Q159 77 181 83', null, '#79d9df90', 2)
        oval(-95, -4, 4, 3, '#031332')
        oval(-96, -5, 1.35, 1.35, '#f8fffd')
        for (let j = 0; j < 46; j++) {
          const t = rand()
          oval(-111 + t*168, -31 + rand()*16 + 32*t*t, 0.8 + rand()*1.8, 0.95, '#86e7f16b')
        }
      })
    }
    whale(928, 218, 0.38, 0.72)
    whale(1172, 163, 1, 1)
    for (let i = 0; i < 39; i++) {
      const left = i > 20
      const x = (left ? 802 : 1275) + rand()*181
      const y = (left ? 66 : 215) + rand()*43 + sin(x*0.03)*17
      at(x, y, 0.3 + rand()*0.63, () => {
        shape('M-9 0 Q-2 -6 6 -1 L11 -4 11 4 6 1 Q-2 5 -9 0', left ? '#095075b5' : '#9ff9edb3')
      })
    }
    for (let i = 0; i < 15; i++) {
      const x = 1009 + rand()*25, y = 65 + rand()*67
      g.beginPath()
      g.arc(x, y, 1 + rand()*4, 0, 2 * PI)
      g.strokeStyle = '#deffffad'
      g.lineWidth = 1.2
      g.stroke()
    }
    const reef = night ? '#06122e' : '#032a46'
    ridge([[0, 294], [704, 190], [912, 304], [1242, 357], [1406, 284], [W, 189]], reef, 2.6)
    for (let i = 0; i < 36; i++) {
      const x = i < 18 ? 1412 + rand()*186 : 690 + rand()*172
      const y = i < 18 ? 292 - (x-1412)*0.36 : 220 + (x-690)*0.53
      at(x, y, 0.27 + rand()*0.94, () => {
        g.rotate(0.31 - rand()*0.68)
        shape('M-6 40 Q-4 20 -13 -17 C-24 -52 10 -77 -17 -110 C17 -90 -6 -52 5 -31 Q10 -15 7 40Z', reef)
      })
    }
  }
  ;({ ink: woodcut, coast, pine: forest, metro: skyline, space: planet, drift, tide })[style]()
  if (!night && tone === 'rose') box(0, 0, W, H, '#ff738b16')
  if (!night && tone === 'blue') box(0, 0, W, H, '#3089ff0f')
  return canvas
}
