// Orbit's ambient silk and a normal map for the curved edges of the glass.
const glass = (() => {
  const root = document.documentElement
  const field = document.querySelector('#silk')
  const ctx = field.getContext('2d', { alpha: false })
  const { sin, PI, round } = Math
  let lastPalette = ''
  const palettes = {
    dusk: ['#7340ee', '#4271fc', '#c05bfc', '#ff929b'],
    blue: ['#274cff', '#0dc5e5', '#5f69ff', '#60defd'],
    night: ['#2b49df', '#0cbaa4', '#5771ff', '#60ffe3'],
    rose: ['#ad387d', '#9651ff', '#ee65a2', '#ffb16e'],
  }
  function paint() {
    const tone = root.dataset.sky || 'dusk'
    const narrow = innerWidth < 700
    if (lastPalette === tone + narrow) return
    lastPalette = tone + narrow
    const colors = palettes[tone] || palettes.dusk
    // This layer is diffuse and behind glass. Keep its aspect ratio but spend
    // only 16% of the original pixels regardless of the display's DPR.
    const W = (field.width = narrow ? 288 : 704),
      H = (field.height = 488)
    ctx.fillStyle = '#0b0c19'
    ctx.fillRect(0, 0, W, H)
    function aura(x, y, r, color, opacity) {
      const light = ctx.createRadialGradient(x * W, y * H, 0, x * W, y * H, r * H)
      light.addColorStop(0, color)
      light.addColorStop(1, color + '00')
      ctx.globalAlpha = opacity
      ctx.fillStyle = light
      ctx.fillRect(x * W - r * H, (y - r) * H, 2 * r * H, 2 * r * H)
    }
    aura(0.24, 0.05, 0.52, colors[0], 0.27)
    aura(0.89, 0.14, 0.39, colors[2], 0.19)
    aura(0.13, 0.66, 0.43, colors[0], 0.35)
    aura(0.96, 0.81, 0.54, colors[1], 0.31)
    aura(0.63, 0.96, 0.43, colors[0], 0.16)
    // Stack translucent Bézier sections rather than repaint a shader every frame.
    function silk(curve, drift, color, strength) {
      const bands = 36
      for (let i = 0; i < bands; i++) {
        const p = i / bands
        const a = curve.map((v, j) => (v + p * drift[j]) * (j % 2 ? H : W))
        ctx.beginPath()
        ctx.moveTo(a[0], a[1])
        ctx.bezierCurveTo(...a.slice(2, 8))
        ctx.bezierCurveTo(...a.slice(8))
        ctx.strokeStyle = color
        ctx.globalAlpha = strength * ((1 - p) ** 2 * 0.108 + (i === 0 ? 0.1 : 0))
        ctx.lineWidth = 3.2 + p * 5
        ctx.stroke()
      }
    }
    silk(
      [-0.2, 0.73, 0.03, 0.03, 0.17, 1.12, 0.5, 0.69, 0.72, 0.39, 0.88, 0.49, 1.2, 0.2],
      [0, -0.25, 0.13, 0.01, 0.09, 0.24, 0, 0.12, -0.03, -0.06, 0.12, 0.19, 0, 0.25],
      colors[0],
      0.81,
    )
    silk(
      [-0.2, 0.34, 0.08, 0.16, 0.21, 0.92, 0.47, 0.78, 0.77, 0.6, 0.9, 0.1, 1.2, 0.36],
      [0, 0.4, -0.11, 0.1, 0.19, 0.21, 0.05, -0.11, 0.17, -0.12, 0.17, 0.16, 0, 0.24],
      colors[2],
      0.48,
    )
    silk(
      [-0.12, 1.2, 0.32, 0.93, 0.66, 1.15, 0.78, 0.79, 0.88, 0.46, 0.99, 0.88, 1.13, 0.45],
      [0, -0.16, 0.15, 0.2, 0.12, 0.09, 0.08, 0.09, 0, -0.03, -0.17, -0.23, 0, 0.2],
      colors[1],
      0.9,
    )
    silk(
      [-0.21, 0.62, 0.06, 0.29, 0.13, 0.92, 0.4, 1.03, 0.72, 1.18, 0.9, 0.52, 1.11, 0.75],
      [0, 0.05, 0, 0.24, 0.01, -0.1, 0, 0.15, 0.15, -0.02, -0.1, 0.14, 0, -0.35],
      colors[3],
      0.25,
    )
    // Fine dust stays behind the panels.
    let seed = 75
    const rnd = () => (seed = (Math.imul(1664525, seed) + 1013904223) >>> 0) / 4294967296
    ctx.fillStyle = '#e1ddff'
    for (let i = 0; i < 630; i++) {
      ctx.globalAlpha = 0.08 + rnd() * 0.34
      const n = i % 9 ? 0.4 : 0.8
      ctx.fillRect(round(rnd() * W), round(rnd() * H), n, n)
    }
    ctx.globalAlpha = 1
  }
  function dropLens() {
    const target = document.querySelector('#drop-map')
    if (!target || target.hasAttribute('href')) return
    const r = 56
    const map = document.createElement('canvas')
    map.width = map.height = 2 * r
    const c = map.getContext('2d', { willReadFrequently: true })
    const pixels = c.createImageData(map.width, map.height)
    // Normal displacement for the circular droplet. No map is needed before
    // the first click, or when using the classic or reduced motion settings.
    for (let y = 0; y < map.height; y++) {
      for (let x = 0; x < map.width; x++) {
        const dx = x + 0.5 - r,
          dy = y + 0.5 - r
        const length = Math.sqrt(dx * dx + dy * dy)
        const shift = length < r ? (94 * sin(PI * Math.sqrt(1 - length / r))) / length : 0
        const i = (y * map.width + x) * 4
        pixels.data[i] = 128 - dx * shift
        pixels.data[i + 1] = 128 - dy * shift
        pixels.data[i + 3] = 255
      }
    }
    c.putImageData(pixels, 0, 0)
    target.setAttribute('href', map.toDataURL())
  }
  function update() {
    if (root.dataset.surface === 'glass') paint()
  }
  function choose(style) {
    root.dataset.surface = style === 'classic' ? 'classic' : 'glass'
    update()
  }
  window.addEventListener('resize', update)
  new MutationObserver(update).observe(root, {
    attributes: true,
    attributeFilter: ['data-sky'],
  })
  document.addEventListener('pointerdown', (e) => {
    if (root.dataset.surface !== 'glass' || root.dataset.motion !== 'full' || e.button !== 0) return
    const el = e.target.closest(
      '.mini,.primary,#views button,.choices button,.palette button,.satellite .tile,.tools button',
    )
    if (!el) return
    el.animate(
      [
        { scale: '1 1' },
        { scale: '.89 .84', offset: 0.19 },
        { scale: '1.028 .974', offset: 0.47 },
        { scale: '.99 1.025', offset: 0.72 },
        { scale: '1 1' },
      ],
      { duration: 415, easing: 'ease-out' },
    )
  })
  choose(localStorage.orbitSurface)
  function handles() {
    const positions = []
    for (const group of document.querySelectorAll('#views,.choices')) {
      const selected = group.querySelector('button.active,button[aria-pressed=true]')
      if (!selected || !selected.offsetWidth) continue
      positions.push([group, selected.offsetLeft, selected.offsetWidth])
    }
    for (const [group, x, width] of positions) {
      group.style.setProperty('--x', x + 'px')
      group.style.setProperty('--width', width + 'px')
    }
  }
  window.addEventListener('resize', handles)
  function drop(x, y) {
    if (root.dataset.surface !== 'glass' || root.dataset.motion !== 'full') return
    dropLens()
    const live = document.querySelectorAll('.liquid-drop')
    if (live.length >= 3) live[0].remove()
    const bubble = document.createElement('i')
    bubble.className = 'liquid-drop'
    bubble.setAttribute('aria-hidden', 'true')
    bubble.style.left = x + 'px'
    bubble.style.top = y + 'px'
    document.body.append(bubble)
    setTimeout(() => bubble.remove(), 780)
  }
  return { choose, handles, drop }
})()
