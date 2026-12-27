// Cache terrain and sky separately so a frame never has to rebuild the landscape.
const landscape = (() => {
  const canvas = document.querySelector('#dusk')
  const W = (canvas.width = 900),
    H = (canvas.height = 180)
  let g
  function layer() {
    const c = document.createElement('canvas')
    c.width = W
    c.height = H
    g = c.getContext('2d')
    return c
  }
  const sky = layer()
  let seed = 1433
  const rand = () => (seed = (Math.imul(seed, 1664525) + 1013904223) >>> 0) / 4294967296
  const int = (a, b) => Math.floor(a + rand() * (b + 1 - a))
  const rect = (x, y, w, h, c) => {
    g.fillStyle = c
    g.fillRect(Math.round(x), Math.round(y), Math.round(w), Math.round(h))
  }
  const dot = (x, y, c) => rect(x, y, 1, 1, c)
  function line(x, y, u, v, c) {
    let n = Math.max(Math.abs(x - u), Math.abs(y - v), 1)
    for (let i = 0; i <= n; i++) dot(x + ((u - x) * i) / n, y + ((v - y) * i) / n, c)
  }
  function gradient(y, h, colors) {
    const fill = g.createLinearGradient(0, y, 0, y + h)
    colors.forEach((c, i) => fill.addColorStop(i / (colors.length - 1), c))
    rect(0, y, W, h, fill)
  }
  function glow(x, y, r, c) {
    let f = g.createRadialGradient(x, y, 0, x, y, r)
    f.addColorStop(0, c)
    f.addColorStop(1, c.slice(0, 7) + '00')
    rect(x - r, y - r, 2 * r, 2 * r, f)
  }
  gradient(0, 128, ['#29266e', '#5941b0', '#9e65d3', '#e884c3', '#ff999b', '#ffbd87', '#ffd590'])
  glow(631, 103, 185, '#ff6d777f')
  glow(625, 98, 104, '#ffbe6899')
  for (let i = 0; i < 220; i++) {
    let x = int(100, 899),
      y = int(1, 74)
    dot(x, y, rand() < 0.15 ? '#fff4df' : '#ffe6ff70')
    if (i % 29 == 0) {
      rect(x - 1, y, 3, 1, '#fff4ff90')
      rect(x, y - 2, 1, 5, '#fff6ff89')
    }
  }
  const clouds = layer()
  // Stepped banks of cloud and sunlit edges.
  function cloud(x, y, w, h, c, light) {
    for (let i = 0; i < 16; i++) {
      const a = rand(),
        dy = Math.round(Math.sin(a * 3.14) * h * rand())
      const l = x + a * w,
        r = l + int(6, w / 3)
      rect(l, y - dy, r - l, dy + 1, c)
      if (i % 2 === 0) rect(l - int(0, 8), y + 1, r - l, 1, light)
    }
    for (let i = 0; i < 10; i++) rect(x + int(-12, w + 20), y + int(2, 5), int(4, w * 0.4), 1, light)
  }
  for (let [x, y, w, h] of [
    [272, 33, 137, 18],
    [366, 50, 91, 13],
    [449, 59, 54, 6],
    [527, 67, 38, 3],
    [756, 32, 155, 23],
    [708, 45, 74, 7],
    [818, 55, 94, 14],
    [675, 60, 56, 5],
    [338, 76, 126, 10],
  ]) {
    cloud(x, y, w, h, y < 36 ? '#493293' : y < 54 ? '#8647b7' : '#d264b0', '#ffa1bc8a')
  }
  const sun = layer()
  const sx = 627,
    sy = 83
  glow(sx, sy, 54, '#ffe6a8d9')
  for (let j = -27; j <= 27; j++) {
    let r = Math.sqrt(27.5 ** 2 - j * j)
    rect(sx - r, sy + j, 2 * r, 1, j < 5 ? '#fffbd5' : '#ffe9b1')
  }
  for (let i = 0; i < 76; i++) rect(int(430, 850), int(77, 104), int(5, 47), 1, '#ffb48b7d')
  for (let i = 0; i < 28; i++) rect(int(480, 715), int(69, 95), int(3, 42), 1, '#ffefb993')
  const peaks = layer()
  function pine(x, y, h, c) {
    rect(x, y - h, 1, h, c)
    for (let i = 2; i < h * 0.94; i++) {
      let d = i * 0.23 * (0.45 + rand() * 0.65)
      rect(x - d, y - h + i, 2 * d + 1, 1, c)
      if (i % 3 == 0) {
        dot(x - d, y - h + i + 1, c)
        dot(x + d, y - h + i + 1, c)
      }
    }
  }
  function ridge(points, c, rough, trees = 0, detail = null) {
    let noise = 0
    for (let i = 1; i < points.length; i++) {
      let [x, y] = points[i - 1],
        [u, v] = points[i]
      for (let k = x; k < u; k++) {
        noise = noise * 0.87 + (rand() - 0.5) * rough
        let t = (k - x) / (u - x),
          top = Math.round(y + t * (v - y) + noise)
        rect(k, top, 1, H - top, c)
        if (detail && rand() < 0.42) {
          let d = int(2, 14)
          line(k, top, k - d, top + d * 1.2, detail)
        }
        if (trees && rand() < 0.39) pine(k, top + 2, int(2, trees), c)
      }
    }
  }
  ridge(
    [
      [0, 60],
      [410, 61],
      [483, 91],
      [518, 82],
      [556, 98],
      [571, 91],
      [610, 110],
      [632, 108],
      [663, 92],
      [673, 96],
      [714, 77],
      [754, 95],
      [876, 62],
      [900, 76],
    ],
    '#c568a6',
    2,
    '',
    '#e17ca8',
  )
  ridge(
    [
      [0, 70],
      [394, 89],
      [485, 102],
      [506, 95],
      [553, 114],
      [578, 109],
      [607, 120],
      [658, 113],
      [692, 99],
      [718, 106],
      [791, 83],
      [837, 84],
      [875, 63],
      [900, 74],
    ],
    '#8952ac',
    2,
    0,
    '#a15db4',
  )
  ridge(
    [
      [0, 82],
      [355, 73],
      [450, 110],
      [494, 103],
      [563, 126],
      [635, 125],
      [709, 112],
      [778, 89],
      [820, 105],
      [888, 79],
      [900, 82],
    ],
    '#563e99',
    1.8,
    4,
  )
  const lake = layer()
  // Water and reflections
  gradient(125, 55, ['#f09dc1', '#9969cd', '#574cae', '#242866'])
  for (let i = 0; i < 850; i++) {
    const y = int(125, 179),
      x = int(405, 798)
    rect(x, y, int(1, 13), 1, rand() < 0.5 ? '#ffc2e141' : '#3f2a9040')
    if (i % 5 === 0)
      rect(
        sx + int(-33, 23) + (y - 125) * 0.32,
        y,
        int(1, 17),
        1,
        rand() < 0.25 ? '#fff2b2' : '#ffb8967a',
      )
  }
  const shore = layer()
  // Distant town.
  const windows = ['#ffc686', '#ff876c', '#ffdd96', '#f68cb7']
  for (let x = 410; x < 804; x += int(2, 5)) {
    let h = Math.round((0.3 + Math.min(1, Math.abs(x - 619) / 71)) * int(1, 11))
    let y = 127 - h
    rect(x, y, 5, h, '#48367c')
    if (rand() < 0.2) rect(x + 2, y - 3, 1, 4, '#48367c')
    for (let j = 0; j < 4; j++) dot(x + int(0, 3), int(y + 1, 127), windows[int(0, 3)])
    if (rand() < 0.7) rect(x, 129, 1, int(1, 5), '#ffe19989')
  }
  ridge(
    [
      [0, 70],
      [320, 63],
      [397, 86],
      [480, 119],
      [521, 122],
      [544, 138],
      [553, 142],
      [568, 146],
      [573, 151],
      [574, 153],
      [584, 165],
      [592, 173],
      [601, 181],
    ],
    '#322972',
    1,
    6,
  )
  ridge(
    [
      [654, 143],
      [676, 132],
      [704, 130],
      [790, 105],
      [820, 90],
      [882, 72],
      [900, 64],
    ],
    '#342970',
    1.4,
    6,
  )
  for (let y = 145; y < 180; y++) {
    let stop = 575 + (y - 145) * 0.79
    for (let i = 0; i < 3; i++) rect(stop + int(-6, 7), y, int(3, 14), 1, '#30266780')
  }
  for (let x = 441; x < 567; x += 2)
    if (rand() < 0.44) rect(x, 135 + (x - 558) * 0.11, int(1, 3), 1, windows[int(0, 3)])
  function tower(x, y, s) {
    const ink = '#1b1549',
      rim = '#a45490',
      shadow = '#34215e'
    const wire = (a, b, u, v, c = ink) => line(x + a * s, y + b * s, x + u * s, y + v * s, c)
    const box = (a, b, w, h, c = ink) => rect(x + a * s, y + b * s, w * s, h * s, c)
    for (let side of [-1, 1]) {
      wire(0, 24, side * 58, 125, '#44236197')
      wire(0, 47, side * 74, 120, '#40235ca1')
      wire(0, 0, side * 2, 54)
      for (let j = 0; j < 7; j++) {
        let a = 2 + Math.pow(j, 1.55) * 0.77,
          b = 2 + Math.pow(j + 1, 1.55) * 0.77,
          t = 46 + j * 10
        wire(side * a, t, side * b, t + 10)
        wire(side * (a - 1), t, side * (b - 1), t + 10, side < 0 ? rim : shadow)
        wire(-a, t, b, t + 10)
        wire(a, t, -b, t + 10)
        wire(-a, t, a, t)
        wire(-a, t + 2, a, t + 2, shadow)
      }
    }
    box(-1, 19, 3, 88)
    for (let [h, w] of [
      [22, 3],
      [34, 6],
      [46, 9],
      [66, 11],
      [87, 15],
    ]) {
      box(-w, h, w * 2 + 1, 3)
      box(-w, h - 3, w * 2 + 1, 1)
      box(-w, h - 3, 1, 4)
      box(w, h - 3, 1, 4)
      for (let i = -w; i <= w; i += 3) box(i, h - 2, 1, 3)
      box(-w, h, w, 1, rim)
    }
    for (let i of [-1, 1]) {
      box(i * 5, 24, 1, 11)
      box(i * 7, 36, 2, 9)
      box(i * 4, 52, 2, 8)
    }
    for (let [a, b] of [
      [0, 0],
      [-6, 32],
      [6, 32],
      [-10, 64],
      [10, 64],
    ]) {
      glow(x + a * s, y + b * s, 7 * s, '#ff3a64dd')
      box(a - 1, b, 2, 2, '#ff6b69')
      dot(x + a * s, y + b * s, '#fffacc')
    }
  }
  const towerHill = layer()
  tower(704, 87, 0.38)
  tower(766, 12, 1)
  ridge(
    [
      [637, 181],
      [675, 154],
      [709, 145],
      [738, 126],
      [775, 120],
      [819, 130],
      [856, 105],
      [900, 92],
    ],
    '#191846',
    2,
    10,
  )
  for (let [x, y, w] of [
    [729, 122, 19],
    [747, 115, 32],
    [779, 120, 15],
    [705, 134, 15],
  ]) {
    rect(x, y, w, 12, '#1a1441')
    rect(x - 2, y, w + 4, 2, '#151235')
    for (let i = 2; i < w - 1; i += 4) {
      rect(x + i, y + 4, 2, 3, windows[int(0, 3)])
      glow(x + i, y + 5, 5, '#ff754979')
    }
  }
  for (let j = 0; j < 2; j++) {
    const coords = [
      [790, 102],
      [835, 92],
      [881, 72],
      [907, 67],
    ]
    coords.forEach(([x, y], i) => {
      rect(x, y, 2, 47, '#191637')
      rect(x - 4, y + 3, 10, 1, '#191637')
      if (!i) return
      let [a, b] = coords[i - 1]
      for (let k = a; k <= x; k++) {
        let t = (k - a) / (x - a)
        dot(k, b + (y - b) * t + Math.sin(t * Math.PI) * (4 + j * 2) + 3 + j * 2, '#191637')
      }
    })
  }
  const forest = layer()
  ridge(
    [
      [0, 100],
      [345, 102],
      [436, 130],
      [507, 148],
      [584, 180],
    ],
    '#171539',
    2,
    15,
  )
  ridge(
    [
      [670, 180],
      [761, 152],
      [829, 134],
      [900, 103],
    ],
    '#0f102f',
    2,
    25,
  )
  for (let i = 0; i < 75; i++) {
    let x = int(351, 510)
    pine(x, 160 + (x - 422) * 0.31, int(12, 59), '#11132f')
  }
  for (let x of [819, 840, 853, 864, 877, 890, 897])
    pine(x, 157 - (x - 819) * 0.28, int(43, 92), '#0e102b')

  // A user who never selects night or opens the palette can skip the
  // moon, star field and four filtered canvases entirely.
  function makeNight() {
    const night = layer()
    gradient(0, 132, ['#0c1142', '#162766', '#224792', '#4665b8', '#9671cc', '#ed9cce'])
    for (let i = 0; i < 620; i++) {
      const x = int(200, 899),
        y = int(0, 103)
      dot(x, y, rand() < 0.3 ? '#fff6dbcc' : '#c5deff70')
    }
    const moon = layer()
    glow(627, 68, 72, '#a2d3ff93')
    glow(627, 68, 35, '#c6eeffb9')
    for (let j = -21; j <= 21; j++) {
      const r = Math.sqrt(21.5 ** 2 - j * j)
      rect(627 - r, 68 + j, r * 2, 1, j < 9 ? '#eefffa' : '#cbeaff')
    }
    for (let [x, y, d] of [
      [616, 58, 4],
      [621, 63, 3],
      [615, 64, 2],
      [612, 68, 3],
      [638, 75, 4],
      [632, 80, 2],
      [633, 54, 2],
      [639, 58, 1],
    ]) {
      for (let j = -d; j <= d; j++) {
        const r = Math.sqrt(d * d - j * j)
        rect(x - r, y + j, 2 * r, 1, '#9ccced66')
      }
    }
    // Night colours are computed once. Keep warm light in windows and on the towers.
    function tint(source, filter) {
      const image = layer()
      g.filter = filter
      g.drawImage(source, 0, 0)
      g.filter = 'none'
      return image
    }
    return {
      sky: night,
      sun: moon,
      clouds: tint(clouds, 'hue-rotate(-40deg) brightness(.64)'),
      peaks: tint(peaks, 'hue-rotate(-45deg) saturate(1.35) brightness(.64)'),
      lake: tint(lake, 'hue-rotate(-47deg) saturate(1.35) brightness(.77)'),
      shore: tint(shore, 'hue-rotate(-22deg) brightness(.74)'),
      towerHill,
      forest,
    }
  }
  let midnight
  return {
    canvas,
    day: { sky, clouds, sun, peaks, lake, shore, towerHill, forest },
    get midnight() {
      return (midnight ??= makeNight())
    },
  }
})()
