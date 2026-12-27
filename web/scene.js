// One clock for the hero, with a frozen reference frame for reduced motion.
const scene = (() => {
  const { canvas, day } = landscape
  const hero = canvas.closest('.hero')
  const skyButton = document.querySelector('#stargaze')
  const modal = document.querySelector('dialog')
  const root = document.documentElement
  const reduced = matchMedia('(prefers-reduced-motion: reduce)')
  const ctx = canvas.getContext('2d', { alpha: false })
  const { sin, cos, PI, round } = Math
  const tau = PI * 2
  let seed = 45
  const random = () => (seed = (Math.imul(1664525, seed) + 1013904223) >>> 0) / 4294967296
  const samples = (n) => Array.from({ length: n }, () => [random(), random(), random(), random()])
  const stars = samples(65),
    sparks = samples(90),
    waves = samples(67),
    windows = samples(37)
  const flash = samples(24)
  const options = { full: 24, lite: 9, off: 0 }
  let requested = 'full',
    mode = 'full',
    weather = 'glow',
    visible = true
  let t = 0,
    last = 0,
    next = 0,
    frame = 0,
    timer = 0,
    activeUntil = 0,
    pendingX,
    pointer = 0,
    offset = 0,
    ping = -10
  let wishes = []
  let g = ctx
  function block(x, y, w, h, color) {
    g.fillStyle = color
    g.fillRect(round(x), round(y), w, h)
  }
  const lights = new Map()
  function glow(x, y, r, color) {
    if (!lights.has(color)) {
      const sprite = document.createElement('canvas')
      sprite.width = sprite.height = 48
      const brush = sprite.getContext('2d')
      const gradient = brush.createRadialGradient(24, 24, 0, 24, 24, 24)
      gradient.addColorStop(0, color)
      gradient.addColorStop(0.42, color + '68')
      gradient.addColorStop(1, color + '00')
      brush.fillStyle = gradient
      brush.fillRect(0, 0, 48, 48)
      lights.set(color, sprite)
    }
    g.drawImage(lights.get(color), round(x - r), round(y - r), r * 2, r * 2)
  }
  function glint(x, y, size, color) {
    block(x - size, y, 2 * size + 1, 1, color)
    block(x, y - size - 1, 1, 2 * size + 3, color)
    block(x, y, 1, 1, '#fff')
  }
  function meteor(x, y, length, slope, alpha) {
    for (let i = 0; i < length; i++) {
      g.globalAlpha = alpha * (1 - i / length) ** 1.6
      block(x + i, y - i * slope, 1, 1, '#ffebff')
    }
    g.globalAlpha = alpha * 0.55
    glow(x, y, 7, '#ffc8fb')
    g.globalAlpha = alpha
    glint(x, y, 1, '#fffbd8')
    g.globalAlpha = 1
  }
  // Batch the aurora's translucent columns into one screen blend. Its
  // slow drift doesn't need a new texture at every animated hero frame.
  let curtain,
    curtainTime = -1,
    curtainStep = 0
  function aurora(time, full) {
    if (!curtain) {
      const layer = document.createElement('canvas')
      layer.width = 580
      layer.height = 94
      curtain = layer.getContext('2d')
      const band = curtain.createLinearGradient(0, 0, 0, 94)
      band.addColorStop(0, '#32f5ec00')
      band.addColorStop(0.72, '#34ffc7')
      band.addColorStop(1, '#77eaff')
      curtain.fillStyle = band
    }
    const width = full ? 2 : 4
    if (width !== curtainStep || time < curtainTime || time - curtainTime >= 0.082) {
      curtainStep = width
      curtainTime = time
      curtain.clearRect(0, 0, 580, 94)
      for (let x = 320; x < 900; x += width) {
        const s = x * 0.019 + time * 0.18
        const h = round(52 + sin(s) * 19 + sin(s * 2.4 + time * 0.1) * 7)
        const opacity = (0.28 + 0.17 * cos(x * 0.036 - time * 0.35)) * (0.83 + 0.16 * sin(s * 21))
        curtain.globalAlpha = opacity
        curtain.fillRect(x - 320, 0, width, h)
        curtain.globalAlpha = opacity * 0.45
        curtain.fillRect(x - 320, 0, width, h + 5)
      }
    }
    g.globalCompositeOperation = 'screen'
    g.drawImage(curtain.canvas, 320, 0)
    g.globalCompositeOperation = 'source-over'
  }
  function sky(time, night, full) {
    if (night) aurora(time, full)
    for (const [a, b, c, d] of stars) {
      const x = a * 570 + 330,
        y = b * (night ? 90 : 62)
      const pulse = (0.5 + 0.5 * sin(time * (1 + d * 2) + c * tau)) ** 4
      g.globalAlpha = 0.15 + 0.85 * pulse
      if (pulse > 0.65 && c > 0.48) {
        glow(x, y, 4, '#ffddfa')
        glint(x, y, 1, '#fffdf4')
      } else block(x, y, 1, 1, '#fffcff')
    }
    g.globalAlpha = 1
    for (const [x, y, period, delay] of [
      [564, 4, 7.3, 0.37],
      [753, 7, 9.4, 3.55],
      [665, 0, 12.5, 7.4],
    ]) {
      const age = (time + delay) % period
      if (age < 1.25)
        meteor(
          x - age * 101,
          y + age * 47,
          full ? 52 : 34,
          0.47,
          Math.min(1, sin((PI * age) / 1.25) * 1.6),
        )
    }
  }
  function birds(time) {
    // Separate beats and short glides keep the flock from moving in lockstep.
    const center = 395 + ((time * 9 + 165) % 394)
    const alpha = Math.min(1, (center - 395) / 60, (789 - center) / 72)
    g.globalAlpha = alpha
    for (let i = 0; i < 6; i++) {
      const x = center - 10 * i + sin(time * 0.76 + i) * 2.4
      const y = 65 + sin(x * 0.037) * 6 + i * 1.8 + sin(time * 0.87 + i * 1.23) * 2.2
      const lift = sin(time * 7 + i * 2.1)
      const wing = sin(time * 0.95 + i) > 0.3 ? -1.65 : lift * 2.2
      for (let side of [-1, 1]) {
        for (let j = 0; j < 4; j++) {
          block(x + side * j, y + (wing * j) / 3 - sin(j * 0.95), 1, 1, '#39265e')
        }
      }
    }
    g.globalAlpha = 1
  }
  function water(image, time, night, full) {
    g.drawImage(image, 0, 0)
    if (full) {
      for (let y = 130; y < 180; y++) {
        const d = (y - 130) / 50
        const dx = round((sin(y * 1.3 + time * 2.2) + cos(y * 0.45 + time)) * d * 3)
        if (dx) g.drawImage(image, 512, y, 240, 1, 512 + dx, y, 240, 1)
      }
    }
    for (const [a, b, c, d] of waves) {
      const phase = c * tau + time * (1.3 + d * 2.3)
      g.globalAlpha = (0.5 + 0.5 * sin(phase)) ** 2 * 0.92
      const x = 627 + (a - 0.5) * (night ? 55 : 72) + b * 6 + sin(phase * 0.6) * 4
      block(x, 129 + b * 51, 1 + round(d * 9), 1, night ? '#c1f8ff' : '#fffbd7')
    }
    g.globalAlpha = 1
    if (!full) return
    // A slow crossing, masked behind both banks.
    const x = 546 + ((time * 3 + 58) % 163),
      y = 145 + round(sin(time * 2.5) * 0.6)
    block(x - 11, y + 1, 9, 1, '#ffcdcfad')
    block(x - 5, y - 1, 13, 1, '#252049')
    block(x - 4, y, 10, 1, '#252049')
    block(x - 3, y - 4, 6, 3, '#393165')
    block(x - 4, y - 5, 8, 1, '#191744')
    block(x - 2, y - 3, 4, 2, '#ffd18b')
    block(x + 4, y - 7, 1, 6, '#362a55')
    block(x + 4, y - 7, 3, 1, '#ff8169')
    g.globalAlpha = 0.6
    glow(x, y - 2, 5, '#ffb559')
    for (let i = 0; i < 4; i++) block(x - 2 + sin(time * 3 + i) * 2, y + 2 + i * 2, 4 - i, 1, '#ffe6a6')
    g.globalAlpha = 1
  }
  function radio(time, x, full) {
    const beacon = 0.5 + 0.5 * cos(time * 3.2)
    g.globalAlpha = 0.2 + 0.8 * beacon ** 3
    glow(x, 12, 12, '#ff4567')
    block(x - 1, 11, 3, 3, '#ff7869')
    block(x, 12, 1, 1, '#fff4c1')
    g.globalAlpha = 1
    if (!full) return
    const elapsed = time - ping
    const phase = elapsed < 2.5 ? elapsed : (time + 0.54) % 8
    for (let i = 0; i < 3; i++) {
      const p = (phase - i * 0.33) / 1.7
      if (p < 0 || p > 1) continue
      const r = 5 + p * 36
      g.globalAlpha = sin(PI * p) * 0.52
      for (let sign of [-1, 1]) {
        for (let j = -0.56; j < 0.56; j += 1 / r)
          block(x + sign * r * cos(j), 12 + r * sin(j), 1, 1, '#ffddd7')
      }
    }
    g.globalAlpha = 1
  }
  function drift(time, night, full) {
    if (weather === 'clear') return
    const glowBugs = weather === 'glow'
    const petals = weather === 'petals'
    const count = glowBugs ? 30 : petals ? 42 : 90
    for (let i = 0; i < (full ? count : count * 0.36); i++) {
      const [a, b, c, d] = sparks[i]
      const u = c * tau + time * (0.46 + d * 0.55)
      if (glowBugs) {
        const x = 327 + a * 575 + 14 * sin(u * 0.72) + offset * d * 6
        const y = 111 + b * 67 + 7 * cos(u)
        g.globalAlpha = (0.5 + 0.5 * cos(u * 1.6)) ** 2 * 0.92
        glow(x, y, 3 + round(d * 4), night ? '#72f5ff' : '#ffbb50')
        block(x, y, d > 0.72 ? 2 : 1, 1, night ? '#deffff' : '#fffcb7')
      } else {
        const x = 263 + ((a * 668 + time * (8 + 14 * c)) % 668) + sin(u) * (petals ? 14 : 6)
        const y = ((b * 202 + time * (9 + 15 * d)) % 202) - 10
        g.globalAlpha = 0.25 + 0.68 * d
        const w = 1 + round(d * (petals ? 2 : 1))
        block(x, y, w, petals ? 1 : w, petals ? '#ffbddd' : '#fcfaff')
        if (petals) block(x + sin(u * 2), y + round(cos(u * 3)), w, 1, '#fff0ee')
      }
    }
    g.globalAlpha = 1
  }
  function wish(time) {
    for (const event of wishes) {
      const p = time - event.time
      const { x, y } = event
      if (p < 0.42) {
        const dx = (0.42 - p) * 255
        meteor(x + dx, y - dx * 0.48, 46, 0.48, 1)
      } else {
        const age = p - 0.42
        if (age >= 1.25) continue
        g.globalAlpha = 0.9 * (1 - age / 1.25) ** 2
        glow(x, y, 16, '#ffd898')
        for (const [a, b, c] of flash) {
          const r = (10 + 28 * b) * (1 - Math.exp(-age * 3.5))
          block(
            x + r * cos(a * tau),
            y + r * sin(a * tau) + age * age * 24,
            2,
            1,
            c > 0.5 ? '#ffcff5' : '#fffac2',
          )
        }
        g.globalAlpha = 1
      }
    }
    if (wishes.length) wishes = wishes.filter((w) => time - w.time < 1.7)
  }
  function paint(time, full, night, preview = false) {
    if (!preview && root.dataset.wardrobe && !hero.classList.contains('immersive')) {
      g.clearRect(0, 0, 900, 180)
      if (mode !== 'off') {
        drift(time, night, full)
        if (full) wish(time)
      }
      return
    }
    const art = night ? landscape.midnight : day
    const move = full && !preview ? offset : 0
    const hillX = round(move * 4)
    g.drawImage(art.sky, 0, 0)
    sky(time, night, full)
    g.drawImage(art.clouds, round(sin(time * 0.09) * 15 + move * 3), 0)
    g.drawImage(art.sun, 0, 0)
    if (!night) birds(time)
    g.drawImage(art.peaks, round(move * 2), 0)
    water(art.lake, time, night, full)
    g.drawImage(art.shore, 0, 0)
    for (const [a, b, c] of windows) {
      g.globalAlpha = (0.5 + 0.5 * sin(c * 8 + time * 2)) ** 2
      block(560 + a * 113, 123 + b * 4, 1, 1, '#fff6a9')
    }
    g.globalAlpha = 1
    g.drawImage(art.towerHill, hillX, 0)
    if (hillX < 0) g.drawImage(art.towerHill, 899, 0, 1, 180, 900 + hillX, 0, -hillX, 180)
    radio(time, 766 + hillX, full && !preview)
    g.drawImage(art.forest, round(move * 8), 0)
    const gap = -round(move * 8)
    if (gap > 0) g.drawImage(art.forest, 899, 0, 1, 180, 900 - gap, 0, gap, 180)
    if (!preview && mode !== 'off') {
      drift(time, night, full)
      if (full) wish(time)
    }
  }
  function draw() {
    paint(mode === 'off' ? 0 : t, mode === 'full', root.dataset.sky === 'night')
  }
  function tick(now) {
    const dt = last ? Math.min(0.25, (now - last) * 0.001) : 0
    t += dt
    last = now
    if (pendingX !== undefined) {
      const r = hero.getBoundingClientRect()
      pointer = r.width ? 1 - (2 * (pendingX - r.left)) / r.width : 0
      pendingX = undefined
    }
    offset += (pointer - offset) * (1 - Math.exp(-dt * 5))
    draw()
    const active = now < activeUntil || hero.classList.contains('immersive')
    const fps = active ? options[mode] : mode === 'full' ? 12 : 6
    const period = 1000 / fps
    next = next && now - next < period ? next + period : now + period
    // Sleep between requested frames instead of waking at monitor frequency.
    timer = setTimeout(
      () => {
        frame = requestAnimationFrame(tick)
      },
      Math.max(0, next - performance.now() - 7),
    )
  }
  function sync() {
    clearTimeout(timer)
    cancelAnimationFrame(frame)
    last = next = 0
    if (mode !== 'off' && visible && !document.hidden && !modal?.open) {
      activeUntil = performance.now() + 3000
      frame = requestAnimationFrame(tick)
    }
  }
  function apply(choice, particles) {
    requested = Object.hasOwn(options, choice) ? choice : 'full'
    mode = root.dataset.motion = reduced.matches ? 'off' : requested
    weather = ['clear', 'glow', 'petals', 'snow'].includes(particles) ? particles : 'glow'
    skyButton.hidden = mode !== 'full'
    if (mode !== 'full') {
      wishes = []
      offset = pointer = 0
      pendingX = undefined
    }
    draw()
    sync()
  }
  const thumbnails = new Map()
  function preview(target, night) {
    let image = thumbnails.get(night)
    if (!image || image.width !== target.width || image.height !== target.height) {
      image = document.createElement('canvas')
      image.width = target.width
      image.height = target.height
      const thumb = image.getContext('2d')
      thumb.scale(target.width / 360, target.height / 180)
      thumb.translate(-481, 0)
      g = thumb
      try {
        paint(0, true, night, true)
      } finally {
        g = ctx
      }
      thumbnails.set(night, image)
    }
    target.getContext('2d').drawImage(image, 0, 0)
  }
  function signal() {
    activeUntil = performance.now() + 3000
    ping = t
  }
  hero.addEventListener('pointermove', (e) => {
    if (mode !== 'full' || e.pointerType === 'touch') return
    activeUntil = performance.now() + 3000
    pendingX = e.clientX
  })
  hero.addEventListener('pointerleave', () => {
    pendingX = undefined
    pointer = 0
  })
  skyButton.onclick = (e) => {
    activeUntil = performance.now() + 3000
    const r = canvas.getBoundingClientRect()
    const x = e.detail ? (900 * (e.clientX - r.left)) / r.width : 630
    const y = e.detail ? (180 * (e.clientY - r.top)) / r.height : 55
    if (Math.abs(x - 766) < 24 && y < 115) signal()
    else {
      if (wishes.length >= 5) wishes.shift()
      wishes.push({ x, y, time: t })
    }
  }
  root.dataset.sky = localStorage.orbitSky || 'dusk'
  apply(localStorage.orbitMotion, localStorage.orbitWeather)
  reduced.addEventListener('change', () => apply(requested, weather))
  document.addEventListener('visibilitychange', sync)
  if (modal) new MutationObserver(sync).observe(modal, { attributes: true, attributeFilter: ['open'] })
  const observer = new IntersectionObserver(([entry]) => {
    visible = entry.isIntersecting
    sync()
  })
  observer.observe(hero)
  return {
    draw,
    apply,
    preview,
    signal,
    reduced,
    get choice() {
      return requested
    },
    get weather() {
      return weather
    },
  }
})()
