// Reuse the moving landscape rather than running a separate animation in clock mode.
const cinema = (() => {
  const hero = document.querySelector('.hero')
  const launch = hero.querySelector('[data-do="cinema"]')
  const hud = hero.querySelector('.clockFace')
  const root = document.documentElement
  const exit = hud.querySelector('button')
  let timer = 0,
    previous = 0
  const active = () => hero.classList.contains('immersive')
  function update() {
    const date = new Date()
    const [h, m, s] = [date.getHours(), date.getMinutes(), date.getSeconds()].map((n) =>
      String(n).padStart(2, '0'),
    )
    hud.querySelector('time').textContent = h + ':' + m
    hud.querySelector('sup').textContent = s
    hud.querySelector('p').textContent = date.toLocaleDateString('zh-CN', {
      month: 'long',
      day: 'numeric',
      weekday: 'long',
    })
  }
  function toggle() {
    const on = !active()
    hero.classList.toggle('immersive', on)
    root.classList.toggle('viewing', on)
    for (const el of document.querySelectorAll('header,main>:not(.hero),#machine')) el.inert = on
    if (on) {
      previous = scrollY
      update()
      timer = setInterval(update, 1000)
      exit.focus({ preventScroll: true })
      if (hero.requestFullscreen) hero.requestFullscreen().catch(() => {})
    } else {
      clearInterval(timer)
      if (document.fullscreenElement === hero) document.exitFullscreen().catch(() => {})
      launch.focus({ preventScroll: true })
      window.scrollTo(0, previous)
    }
  }
  exit.onclick = toggle
  document.addEventListener('fullscreenchange', () => {
    if (!document.fullscreenElement && active()) toggle()
  })
  document.addEventListener(
    'keydown',
    (e) => {
      if (!active()) return
      if (e.key === 'Escape') toggle()
      if (e.key === '/' || e.key.toLowerCase() === 'k') e.preventDefault()
      e.stopImmediatePropagation()
    },
    true,
  )
  return { toggle }
})()

// Reveal a new palette outwards from the chosen swatch.
function wash(button, apply) {
  if (!document.startViewTransition || document.documentElement.dataset.motion !== 'full') {
    apply()
    return
  }
  const r = button.getBoundingClientRect()
  const x = r.left + r.width / 2,
    y = r.top + r.height / 2
  const maxR = Math.ceil(Math.hypot(Math.max(x, innerWidth - x), Math.max(y, innerHeight - y)))
  const vt = document.startViewTransition(apply)
  vt.ready
    .then(() => {
      document.documentElement.animate(
        [
          { clipPath: 'circle(0 at ' + x + 'px ' + y + 'px)' },
          { clipPath: 'circle(' + maxR + 'px at ' + x + 'px ' + y + 'px)' },
        ],
        {
          duration: 500,
          easing: 'cubic-bezier(.24,.8,.25,1)',
          pseudoElement: '::view-transition-new(root)',
        },
      )
    })
    .catch(() => {})
}
