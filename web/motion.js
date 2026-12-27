// Animate intentional changes, never replay entrance effects on a polling tick.
const effects = (() => {
  const root = document.documentElement
  const full = () => root.dataset.motion === 'full'
  const off = () => root.dataset.motion === 'off'
  let section,
    previousMeters = []
  const ease = 'cubic-bezier(.19,.85,.29,1)'
  function animate(el, steps, duration, delay = 0) {
    if (!el || off()) return
    el.animate(steps, { duration, delay, fill: 'backwards', easing: ease })
  }
  function enter(el, delay = 0) {
    animate(
      el,
      [
        { opacity: 0.55, translate: '0 5px' },
        { opacity: 1, translate: '0 0' },
      ],
      220,
      delay,
    )
  }

  function snapshot() {
    if (!full()) return
    const before = new Map()
    const box = document.querySelector('#content')
    for (const el of box.querySelectorAll('.card,.satellite')) {
      const r = el.getBoundingClientRect()
      if (r.top >= innerHeight && el.classList.contains('card')) break
      if (r.top < innerHeight && r.bottom > 0)
        before.set(el.dataset.port, {
          el,
          rect: r,
          tile: el.querySelector('.tile').getBoundingClientRect(),
        })
    }
    return before
  }
  function content(current, previous) {
    const old = section
    section = current
    if (!old || !full()) return
    const container = document.querySelector('#content')
    if (old !== current) enter(document.querySelector('h1'))
    const moving = previous?.size && ['home', 'list', 'atlas'].includes(old)
    const nodes = container.querySelectorAll('.card,.satellite')
    if (!nodes.length) {
      if (old !== current) enter(container)
      return
    }
    for (const [i, el] of Array.from(nodes).slice(0, 24).entries()) {
      const last = moving && previous.get(el.dataset.port)
      if (last?.el === el && old !== 'list') continue
      const now = el.getBoundingClientRect()
      if (now.top > innerHeight || now.bottom < 0) continue
      if (!last) {
        if (el.classList.contains('satellite'))
          animate(
            el,
            [
              { opacity: 0, scale: 0.4 },
              { opacity: 1, scale: 1 },
            ],
            480,
            i * 40,
          )
        else enter(el, i * (moving ? 7 : 15))
      } else if (old !== current) {
        // Move only the icon between layouts. Hit areas are already at their destinations.
        const tile = el.querySelector('.tile')
        const end = tile.getBoundingClientRect()
        const dx = last.tile.x + last.tile.width / 2 - end.x - end.width / 2
        const dy = last.tile.y + last.tile.height / 2 - end.y - end.height / 2
        tile.style.zIndex = '3'
        const flight = tile.animate(
          [
            { translate: dx + 'px ' + dy + 'px', scale: last.tile.width / end.width },
            { translate: '0 0', scale: 1 },
          ],
          { duration: 475, easing: ease, delay: Math.min(110, i * 15), fill: 'backwards' },
        )
        flight.onfinish = () => tile.style.removeProperty('z-index')
        animate(el, [{ opacity: 0.55 }, { opacity: 1 }], 430)
      } else {
        const dx = last.rect.x - now.x,
          dy = last.rect.y - now.y
        if (dx || dy)
          animate(
            el,
            [{ transform: 'translate(' + dx + 'px,' + dy + 'px)' }, { transform: 'translate(0,0)' }],
            290,
          )
      }
    }
  }
  function nav(old, next) {
    if (!full() || !old || !next || next === old) return
    const a = old.getBoundingClientRect(),
      b = next.getBoundingClientRect()
    next.animate(
      [
        { translate: a.x - b.x + 'px 0', scale: a.width / b.width + ' 1' },
        { translate: '0 0', scale: '1 1' },
      ],
      { duration: 430, easing: ease, pseudoElement: '::after' },
    )
    animate(
      next.querySelector('svg'),
      [
        { scale: 0.65, rotate: '-17deg' },
        { scale: 1.16, rotate: '6deg', offset: 0.42 },
        { scale: 1, rotate: '0deg' },
      ],
      470,
    )
  }
  function search() {
    if (!full()) return
    animate(
      document.querySelector('h1 span'),
      [{ scale: 0.72 }, { scale: 1.13, offset: 0.45 }, { scale: 1 }],
      320,
    )
    animate(document.querySelector('#glass'), [{ rotate: '-28deg' }, { rotate: '0deg' }], 340)
  }
  function open(dialog) {
    if (!full()) return
    const form = dialog.querySelector('form')
    animate(
      form,
      [
        { opacity: 0.24, translate: '0 9px', scale: 0.98 },
        { opacity: 1, translate: '0 0', scale: 1 },
      ],
      260,
    )
    form.querySelectorAll('.icons .tile,.palette canvas,.serviceHero .tile').forEach((el, i) =>
      animate(
        el,
        [
          { scale: 0.72, opacity: 0.2 },
          { scale: 1, opacity: 1 },
        ],
        280,
        40 + 14 * i,
      ),
    )
  }
  function sample(el, style) {
    if (!full() || style === 'none') return
    const r = el.getBoundingClientRect()
    const d = el.closest('dialog')
    const bounds = d.getBoundingClientRect()
    const spark = document.createElement('i')
    spark.className = 'dialog-spark ' + style
    spark.style.left = r.left - bounds.left + r.width / 2 + 'px'
    spark.style.top = r.top - bounds.top + r.height / 2 + d.scrollTop + 'px'
    d.append(spark)
    setTimeout(() => spark.remove(), 680)
  }
  function reject(el) {
    if (!el) return
    animate(
      el,
      [
        { translate: '0' },
        { translate: '-5px' },
        { translate: '4px' },
        { translate: '-2px' },
        { translate: '0' },
      ],
      380,
    )
  }
  function notify(el, bad) {
    const duration = bad ? 6000 : 2800
    el.style.setProperty('--duration', duration + 'ms')
    if (bad) reject(el)
    if (full())
      animate(
        el.querySelector('svg'),
        [
          { scale: 0.55, rotate: '-55deg' },
          { scale: 1.15, rotate: '5deg' },
          { scale: 1, rotate: '0deg' },
        ],
        440,
      )
    setTimeout(() => {
      animate(el, [{ opacity: 1 }, { opacity: 0, translate: '0 10px' }], 190)
    }, duration - 180)
    setTimeout(() => el.remove(), duration)
  }
  function copied(el) {
    if (!el?.isConnected) return
    const check = document.createElement('span')
    check.className = 'copyOk'
    check.innerHTML = icon('check', 16)
    el.querySelector('.copyOk')?.remove()
    el.append(check)
    if (full()) animate(check, [{ scale: 0.4 }, { scale: 1.2 }, { scale: 1 }], 370)
    setTimeout(() => check.remove(), 1300)
  }
  function scan() {
    if (!full()) return
    const hero = document.querySelector('.hero')
    const sweep = document.createElement('span')
    sweep.className = 'sweep'
    hero.append(sweep)
    setTimeout(() => sweep.remove(), 980)
    document.querySelectorAll('.card .state,.satellite .satIcon,.row .tile').forEach((el, i) => {
      if (i < 15)
        animate(
          el,
          [{ filter: 'brightness(1)' }, { filter: 'brightness(1.75)' }, { filter: 'brightness(1)' }],
          460,
          i * 45,
        )
    })
  }
  function meters() {
    const bars = document.querySelectorAll('.bar>div')
    bars.forEach((el, i) => {
      const before = previousMeters[i] || '0%'
      const now = el.style.width
      if (before !== now) {
        animate(el, [{ width: before }, { width: now }], 780, previousMeters[i] ? 0 : 120 + i * 70)
        previousMeters[i] = now
      }
    })
  }
  function action(name, port) {
    const card = document.querySelector('.card[data-port="' + port + '"]')
    if (name === 'mount' || name === 'unmount') {
      scene.signal()
      card?.querySelector('.switch')?.classList.add('swapped')
    }
    if (!card) return
    if (name === 'save') enter(card)
    const tile = card.querySelector('.tile').getBoundingClientRect()
    stardust.burst(tile.x + tile.width / 2, tile.y + tile.height / 2, '#6fe6bd')
    animate(card, [{ backgroundColor: 'var(--tint)' }, { backgroundColor: 'transparent' }], 990)
  }
  let hoverFrame = 0
  document.addEventListener('pointermove', (e) => {
    if (!full() || e.pointerType === 'touch') return
    const card = e.target.closest('.card')
    if (!card) return
    cancelAnimationFrame(hoverFrame)
    hoverFrame = requestAnimationFrame(() => {
      if (!card.isConnected) return
      const r = card.getBoundingClientRect()
      card.style.setProperty('--spot-x', e.clientX - r.left + 'px')
      card.style.setProperty('--spot-y', e.clientY - r.top + 'px')
    })
  })
  document.addEventListener('pointerdown', (e) => {
    if (!full() || e.button !== 0) return
    const el = e.target.closest('.mini,.primary,.tools button,#views button,.ts,.more,.ip')
    if (!el) return
    const r = el.getBoundingClientRect()
    const wave = document.createElement('span')
    wave.className = 'ink'
    wave.style.left = e.clientX - r.left + 'px'
    wave.style.top = e.clientY - r.top + 'px'
    el.append(wave)
    setTimeout(() => wave.remove(), 540)
  })
  const stopMotion = () => {
    if (off()) document.getAnimations().forEach((a) => a.cancel())
  }
  new MutationObserver(stopMotion).observe(root, { attributes: true, attributeFilter: ['data-motion'] })
  return { content, meters, action, snapshot, nav, open, sample, search, reject, notify, copied, scan }
})()
