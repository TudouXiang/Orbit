// One pointer-transparent layer handles all transient particles. It sleeps when idle.
const stardust = (() => {
  const root = document.documentElement,
    canvas = document.querySelector('#orbit-fx')
  const g = canvas.getContext('2d')
  const { sin, cos, PI, random } = Math
  const tau = 2 * PI
  const themes = {
    dusk: ['#c2a3ff', '#8edfff', '#ffacd7', '#fff4c6'],
    night: ['#6bfde2', '#93caff', '#b7a1ff', '#eaffff'],
    rose: ['#ff9ec9', '#ffd291', '#d6adff', '#fff5df'],
    blue: ['#70c9ff', '#8cf4e2', '#c6afff', '#effcff'],
  }
  const styles = { drop: '水滴', stars: '星芒', pulse: '光波', pixel: '像素', none: '关闭' }
  const palette = () => themes[root.dataset.sky] || themes.dusk
  let style = Object.hasOwn(styles, localStorage.orbitClicks) ? localStorage.orbitClicks : 'drop'
  const queue = []
  let frame = 0,
    last,
    logoClicks = [],
    lastShower = -5000
  const active = () => root.dataset.motion === 'full' && style !== 'none' && !document.hidden
  // Only the meteor shower needs the entire viewport. Reuse a small window
  // around ordinary clicks and pointer trails, with headroom for nearby moves.
  let bounds,
    changed,
    next = 0
  function fit() {
    let left = innerWidth,
      top = innerHeight,
      right = 0,
      bottom = 0
    for (const p of queue) {
      if (p.kind === 'comet') {
        left = top = 0
        right = innerWidth
        bottom = innerHeight
        break
      }
      const r = p.trail ? 22 : p.kind === 'ring' ? 81 : p.kind === 'pixel' ? 132 : 114
      left = Math.min(left, p.x - r)
      top = Math.min(top, p.y - r)
      right = Math.max(right, p.x + r)
      bottom = Math.max(bottom, p.y + r)
    }
    left = Math.max(0, Math.floor(left))
    top = Math.max(0, Math.floor(top))
    right = Math.min(innerWidth, Math.ceil(right))
    bottom = Math.min(innerHeight, Math.ceil(bottom))
    if (left >= right || top >= bottom) return false
    const w = Math.min(innerWidth, Math.ceil((right - left + 24) / 128) * 128)
    const h = Math.min(innerHeight, Math.ceil((bottom - top + 24) / 128) * 128)
    if (
      bounds &&
      bounds.w * bounds.h <= 2 * w * h &&
      left >= bounds.x &&
      top >= bounds.y &&
      right <= bounds.x + bounds.w &&
      bottom <= bounds.y + bounds.h
    )
      return true

    const x = Math.max(0, Math.min(innerWidth - w, Math.floor((left + right - w) / 2)))
    const y = Math.max(0, Math.min(innerHeight - h, Math.floor((top + bottom - h) / 2)))
    const scale = Math.min(1.5, devicePixelRatio, 2400 / w, 1800 / h)
    const width = Math.round(w * scale),
      height = Math.round(h * scale)
    if (canvas.width !== width) canvas.width = width
    if (canvas.height !== height) canvas.height = height
    canvas.style.width = w + 'px'
    canvas.style.height = h + 'px'
    canvas.style.transform = 'translate(' + x + 'px,' + y + 'px)'
    canvas.style.display = 'block'
    bounds = { x, y, w, h }
    g.setTransform(width / w, 0, 0, height / h, -x * (width / w), -y * (height / h))
    return true
  }
  function clear() {
    next = 0
    if (bounds) {
      canvas.style.display = 'none'
      if (bounds.w * bounds.h > 512 * 512) canvas.width = canvas.height = 0
      bounds = null
    }
  }
  function stop() {
    cancelAnimationFrame(frame)
    frame = 0
    queue.length = 0
    last = null
    document.querySelectorAll('.liquid-drop').forEach((el) => el.remove())
    clear()
  }
  function push(p) {
    if (queue.length >= 105) queue.shift()
    if (!p.trail && p.kind !== 'comet') p.delay = Math.max(0, p.start - performance.now())
    queue.push(p)
    changed = true
    if (!frame) frame = requestAnimationFrame(render)
  }
  function star(x, y, r, color, turn) {
    g.save()
    g.translate(x, y)
    g.rotate(turn)
    g.fillStyle = color
    g.beginPath()
    g.moveTo(0, -r * 1.35)
    g.quadraticCurveTo(0.14 * r, -0.15 * r, r, 0)
    g.quadraticCurveTo(0.14 * r, 0.15 * r, 0, r * 1.35)
    g.quadraticCurveTo(-0.14 * r, 0.15 * r, -r, 0)
    g.quadraticCurveTo(-0.14 * r, -0.15 * r, 0, -r * 1.35)
    g.fill()
    g.restore()
  }
  function ring(x, y, rx, ry, tilt, color, width, angle) {
    g.strokeStyle = color
    g.lineWidth = width
    g.beginPath()
    g.ellipse(x, y, rx, ry, tilt, 0, tau)
    g.stroke()
    if (angle === undefined) return
    const u = rx * cos(angle),
      v = ry * sin(angle)
    star(x + u * cos(tilt) - v * sin(tilt), y + u * sin(tilt) + v * cos(tilt), 5, '#fff', angle)
  }
  function draw(p, t) {
    const { x, y, color } = p
    const f = 1 - t
    const ease = 1 - f ** 3
    g.globalAlpha = f ** 1.2
    if (p.kind === 'drop') {
      if (p.trail) {
        // Tiny trail droplets don't need two rings or a gradient.
        ring(x + p.dx * ease, y + p.gravity * t * t, p.r * ease, p.r * ease, 0, color, 1)
        return
      }
      const r = p.r * (1 - f ** 2.7) + 1
      const gradient = g.createLinearGradient(x - r * 0.6, y - r, x + r * 0.6, y + r)
      gradient.addColorStop(0, '#ffffff')
      gradient.addColorStop(0.22, color + 'c0')
      gradient.addColorStop(0.49, color + '18')
      gradient.addColorStop(0.86, '#d6eeff99')
      gradient.addColorStop(1, '#ffffff')
      ring(x, y, r, r * 0.92, p.tilt, gradient, 0.5 + 2.9 * f)
      ring(x, y, r * 0.91, r * 0.84, p.tilt, color + '75', 0.5 + 5 * f)
      if (p.r > 50) {
        for (let i = 0; i < 7; i++) {
          const angle = (i * tau) / 7 + p.tilt
          const u = x + cos(angle) * r * 1.25,
            v = y + sin(angle) * r * 1.17 + 30 * t * t
          const size = (2 + (i % 3)) * (0.25 + f)
          ring(u, v, size, size, 0, gradient, 0.85)
          g.fillStyle = '#fff'
          g.fillRect(u - size * 0.6, v - size * 0.5, 1.5, 1.5)
        }
      }
    } else if (p.kind === 'ring') {
      const r = 5 + p.r * ease
      ring(
        x,
        y,
        r,
        r * p.ratio,
        p.tilt,
        color,
        1.65 * f + 0.35,
        p.satellite ? t * tau * 1.13 : undefined,
      )
    } else if (p.kind === 'comet') {
      const u = x - t * p.dx,
        v = y + t * p.dy
      g.globalAlpha = Math.min(1, t * 8, f * 5) * 0.86
      const tail = g.createLinearGradient(u, v, u + p.dx * 0.16, v - p.dy * 0.16)
      tail.addColorStop(0, color)
      tail.addColorStop(1, color + '00')
      g.strokeStyle = tail
      g.lineWidth = 1.6
      g.beginPath()
      g.moveTo(u, v)
      g.lineTo(u + p.dx * 0.16, v - p.dy * 0.16)
      g.stroke()
      star(u, v, 5.5, color, t * 4)
    } else {
      const u = x + p.dx * ease
      const v = y + p.dy * ease + p.gravity * t * t
      if (p.kind === 'pixel') {
        const r = Math.round(1 + p.r * f)
        g.fillStyle = color
        g.fillRect(Math.round(u), Math.round(v), r, r)
      } else {
        star(u, v, p.r * (0.5 + 0.55 * sin(PI * t)), color, p.angle + t * 1.7)
      }
    }
  }
  function render(now) {
    frame = 0
    if (!active()) return stop()
    if (now + 1 < next) {
      frame = requestAnimationFrame(render)
      return
    }
    const period = 1000 / 60
    next = next && now - next < period ? next + period : now + period
    if (changed) {
      changed = false
      if (!fit()) return stop()
    }
    const { x, y, w, h } = bounds
    g.clearRect(x - 1, y - 1, w + 2, h + 2)
    g.globalCompositeOperation = 'lighter'
    let live = 0
    for (const p of queue) {
      // On a busy GPU, the first presented frame can arrive after a tap.
      // Start bursts from that frame so slow devices still show feedback.
      if (p.delay !== undefined) {
        p.start = now + p.delay
        p.delay = undefined
      }
      const t = (now - p.start) / p.life
      if (t >= 1) continue
      if (t >= 0) draw(p, t)
      queue[live++] = p
    }
    queue.length = live
    g.globalAlpha = 1
    if (live) frame = requestAnimationFrame(render)
    else clear()
  }
  function burst(x, y, accent, kind = style) {
    if (!active() || kind === 'none') return
    const start = performance.now()
    const colors = palette(),
      color = accent || colors[0]
    if (kind === 'drop') {
      glass.drop(x, y)
      push({ kind, x, y, start, life: 720, r: 63, tilt: -0.35, color })
      push({ kind, x, y, start: start + 90, life: 610, r: 45, tilt: 0.12, color: colors[1] })
      return
    }
    if (kind !== 'pixel') {
      push({
        kind: 'ring',
        x,
        y,
        start,
        life: 585,
        r: kind === 'pulse' ? 54 : 34,
        tilt: 0,
        ratio: 1,
        color,
      })
      push({
        kind: 'ring',
        x,
        y,
        start: start + 38,
        life: 675,
        r: kind === 'pulse' ? 66 : 56,
        tilt: -0.48,
        ratio: kind === 'pulse' ? 1 : 0.39,
        color: accent || colors[1],
        satellite: kind === 'stars',
      })
    }
    if (kind === 'pulse') return
    const n = kind === 'pixel' ? 17 : 11
    for (let i = 0; i < n; i++) {
      const a = (tau * (i + random() * 0.7)) / n
      const r = 24 + random() * 47
      push({
        kind,
        x,
        y,
        start,
        life: 480 + random() * 510,
        dx: r * cos(a),
        dy: r * sin(a) - 12,
        r: 1.9 + random() * 4,
        gravity: kind === 'pixel' ? 64 : 26,
        angle: a,
        color: i % 3 ? colors[i % 4] : color,
      })
    }
  }
  function shower() {
    const now = performance.now()
    if (!active() || now - lastShower < 2600) return
    lastShower = now
    for (let i = 0; i < 22; i++) {
      const dx = innerWidth * (0.2 + random() * 0.48)
      push({
        kind: 'comet',
        x: innerWidth * (0.25 + random()),
        y: -30 - random() * 80,
        dx,
        dy: dx * 0.56 + 90,
        start: now + i * 69,
        life: 800 + random() * 700,
        color: palette()[i % 4],
      })
    }
    scene.signal()
  }
  function choose(value) {
    if (Object.hasOwn(styles, value)) style = value
    stop()
  }
  // The native dialog occupies a separate top layer, so put its short-lived spark inside it.
  function dialogSpark(dialog, x, y) {
    const r = dialog.getBoundingClientRect()
    const spark = document.createElement('i')
    spark.className = 'dialog-spark ' + style
    spark.style.left = x - r.left + 'px'
    spark.style.top = y - r.top + dialog.scrollTop + 'px'
    dialog.append(spark)
    setTimeout(() => spark.remove(), 650)
  }
  document.addEventListener(
    'click',
    (e) => {
      if (
        !active() ||
        e.button !== 0 ||
        e.target.closest('input,select,textarea,#stargaze,[data-click-choice],.trend-plot')
      )
        return
      const el = e.target.closest('button,a,.card') || e.target
      const rect = !e.detail && el.getBoundingClientRect()
      const x = e.detail ? e.clientX : rect.left + rect.width / 2
      const y = e.detail ? e.clientY : rect.top + rect.height / 2
      const dlg = el.closest('dialog')
      if (dlg) dialogSpark(dlg, x, y)
      else burst(x, y)
      if (el.matches('.brand')) {
        const now = performance.now()
        logoClicks = logoClicks.filter((t) => now - t < 1250)
        logoClicks.push(now)
        if (logoClicks.length === 3) {
          shower()
          logoClicks = []
        }
      }
    },
    true,
  )
  document.addEventListener(
    'pointermove',
    (e) => {
      if (
        !active() ||
        style === 'pulse' ||
        e.pointerType !== 'mouse' ||
        e.buttons ||
        e.target.closest('dialog,input,select')
      )
        return
      const now = performance.now(),
        x = e.clientX,
        y = e.clientY
      if (last && (now - last.time < 24 || Math.hypot(x - last.x, y - last.y) < 13)) return
      last = { x, y, time: now }
      push({
        kind: style,
        trail: true,
        x,
        y,
        start: now,
        life: 310 + random() * 170,
        dx: random() * 10 - 5,
        dy: random() * 5 - 2,
        r: 1.3 + random() * 2.3,
        gravity: 10,
        angle: random(),
        color: palette()[Math.floor(4 * random())],
      })
    },
    { passive: true },
  )
  window.addEventListener('resize', stop)
  document.addEventListener('visibilitychange', stop)
  new MutationObserver(() => {
    if (!active()) stop()
  }).observe(root, { attributes: true, attributeFilter: ['data-motion'] })
  canvas.style.display = 'none'
  return {
    burst,
    styles,
    choose,
    get style() {
      return style
    },
  }
})()
