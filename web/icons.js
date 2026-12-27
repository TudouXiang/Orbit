const paths = {
  clashCore: 'M3 14V4l5 4a12 12 0 0 1 8 0l5-4v10c0 9-18 9-18 0ZM8 12v2m8-2v2m-5 2 1 1 1-1',
  pin: 'M9 4h10l-2 2v5l3 3H8l3-3V6zM14 14v6',
  style:
    'M12 3a9 9 0 1 0 0 18h1a2 2 0 0 0 1.1-3.7 1.8 1.8 0 0 1 1-3.3h2.4a3.5 3.5 0 0 0 3.5-3.5C21 6 16.5 3 12 3ZM7 12h.1M10 8h.1M15 8h.1',
  integrations: 'M4 4h6v6H4zM14 4h6v6h-6zM4 14h6v6H4zM17 14v6m-3-3h6',
  chevron: 'M6 9l6 6 6-6',
  sort: 'M8 10l4-4 4 4M8 14l4 4 4-4',
  command: 'M9 9V6a3 3 0 1 0-3 3h12a3 3 0 1 0-3-3v12a3 3 0 1 0 3-3H6a3 3 0 1 0 3 3V9',
  orbit:
    'M14 12a2 2 0 1 1-4 0 2 2 0 1 1 4 0M17 12a5 5 0 0 1-10 0M7 12a5 5 0 0 1 8-4M21 12a9 9 0 0 1-17 4m-1-4a9 9 0 0 1 17-4M5 14a2 2 0 1 1-4 0 2 2 0 0 1 4 0M19 9a2 2 0 1 1-4 0 2 2 0 1 1 4 0',
  home: 'M3 4a1 1 0 0 1 1-1h6v7H3z M14 3h6a1 1 0 0 1 1 1v6h-7z M3 14h7v7H4a1 1 0 0 1-1-1z M14 14h7v6a1 1 0 0 1-1 1h-6z',
  discover:
    'M3 9V5a2 2 0 0 1 2-2h4m6 0h4a2 2 0 0 1 2 2v4m0 6v4a2 2 0 0 1-2 2h-4m-6 0H5a2 2 0 0 1-2-2v-4M2 12h20M8 8h8M8 16h8',
  history: 'M3 11a9 9 0 1 1 2 7M3 5v6h6M12 7v5l3 2',
  refresh: 'M20.5 10A8.6 8.6 0 0 0 5 7.4L3 10m0-6v6h6m-5.5 4A8.6 8.6 0 0 0 19 16.6l2-2.6m0 6v-6h-6',
  settings:
    'M9.5 3l.6-1h3.8l.8 2.5 2.4 1.4 2.6-.6 1.9 3.4-1.8 2v2.6l1.8 2-1.9 3.4-2.6-.6-2.4 1.4-.8 2.5h-3.8l-.8-2.5-2.4-1.4-2.6.6-1.9-3.4 1.8-2v-2.6l-1.8-2 1.9-3.4 2.6.6 2.4-1.4zM15.5 12a3.5 3.5 0 1 1-7 0 3.5 3.5 0 0 1 7 0',
  cpu: 'M5 7q0-2 2-2h10q2 0 2 2v10q0 2-2 2H7q-2 0-2-2z M9 9h6v6H9z M9 2v3m6-3v3M9 19v3m6-3v3M2 9h3m-3 6h3M19 9h3m-3 6h3',
  memory: 'M2 6h20v11H2zM5 17v2m3-2v2m4-2v2m4-2v2m3-2v2M6 10v3m4-3v3m4-3v3m4-3v3',
  disk: 'M2 13l3-8h14l3 8v5q0 1-1 1H3q-1 0-1-1zM2 13h20M6 16h.2m3 0h.2',
  clock: 'M21 12a9 9 0 1 1-18 0 9 9 0 0 1 18 0M12 6v6l4 2',
  copy: 'M9 9h12v12H9zM5 15H3V3h12v2',
  search: 'M17.5 10.5a7 7 0 1 1-14 0 7 7 0 0 1 14 0M16 16l5 5',
  plus: 'M5 12h14M12 5v14',
  close: 'M6 6l12 12M6 18L18 6',
  list: 'M3 5h1m4 0h13M3 12h1m4 0h13M3 19h1m4 0h13',
  power: 'M12 2v10M6 5.8a9 9 0 1 0 12 0',
  open: 'M14 3h7v7m0-7L11 13M10 5H5a2 2 0 0 0-2 2v12a2 2 0 0 0 2 2h12a2 2 0 0 0 2-2v-5',
  edit: 'M3 21l1-5L17 3q1-1 2 0l2 2q1 1 0 2L8 20zM14 6l4 4',
  trash: 'M3 6h18M6 6l1 15h10l1-15M9 6V3h6v3m-5 4v7m4-7v7',
  arrow: 'M3 12h18m-6-6 6 6-6 6',
  check: 'M4 12l5 5L20 6',
  server: 'M3 4h18v6H3zM3 14h18v6H3zM6 7h1m-1 10h1',
  monitor: 'M2 4h20v13H2zM12 17v4m-4 0h8',
  globe: 'M22 12a10 10 0 1 1-20 0 10 10 0 0 1 20 0M2 12h20M12 2c-6 5-6 15 0 20 6-5 6-15 0-20',
  database: 'M21 6a9 4 0 1 1-18 0 9 4 0 0 1 18 0M3 6v12a9 4 0 0 0 18 0V6M3 12a9 4 0 0 0 18 0',
  cube: 'M12 2l9 5v10l-9 5-9-5V7zM3 7l9 5 9-5M12 12v10',
  alert: 'M12 8v5m0 3v.1M22 12a10 10 0 1 1-20 0 10 10 0 0 1 20 0',
  code: 'M7 7l-5 5 5 5m10-10 5 5-5 5m-3-14-4 18',
  link: 'M9 15l6-6m-5-2 3-3a5 5 0 0 1 7 7l-3 3M7 10l-3 3a5 5 0 0 0 7 7l3-3',
  lock: 'M5 10h14v11H5zM8 10V6a4 4 0 1 1 8 0v4M12 14v3',
  play: 'M6 3l15 9-15 9z',
  folder: 'M2 5h8l2 3h10v12H2z',
  bolt: 'M14 2L3 14h8l-1 8 11-12h-8z',
}
function icon(name, size = 18) {
  let content = '<path d="' + paths[name] + '"/>'
  if (name === 'more' || name === 'tailscale') {
    content = Array.from({ length: name === 'more' ? 3 : 9 }, (_, i) => {
      const y = name === 'more' ? 1 : Math.floor(i / 3)
      return (
        '<circle cx="' +
        (4.4 + 7.6 * (i % 3)) +
        '" cy="' +
        (4.4 + 7.6 * y) +
        '" r="' +
        (name === 'more' ? 1.8 : 2.84) +
        '" stroke="none" fill="currentColor" opacity="' +
        (y === 1 || i === 7 ? 1 : 0.43) +
        '"/>'
      )
    }).join('')
  }
  if (name === 'windows')
    content =
      '<path stroke="none" fill="currentColor" d="M2 4l8.5-1v8H2zM12 2.8l10-1.4V11H12zM2 12.5h8.5v8L2 19.4zM12 12.5h10V22l-10-1.3z"/>'
  return (
    '<svg width="' +
    size +
    '" height="' +
    size +
    '" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.75" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true">' +
    content +
    '</svg>'
  )
}
// Local artwork for service tiles. Nothing is fetched from a remote favicon service.
const marks = {
  paseo: [
    '#73b5ff',
    '#315bf2',
    '<path d="M8 22 18 9l7 9 4-5 10 13-5 6-5-7-4 5-7-9-5 7zM8 34l10-12 5 7-6 7h-7z"/>',
  ],
  meta: [
    '#c795ff',
    '#6c38ef',
    '<path d="m24 5 17 10-7 4-10-6-10 6-7-4zm-17 13 7 4v8l7 4v-8l-5-3 8-5 8 5-5 3v8l7-4v-8l7-4v16L24 44 7 34z"/>',
  ],
  harbor: [
    '#58ddda',
    '#028595',
    '<path d="M16 31l3-14h10l3 14-8-3zm2-18 6-7 6 7h-2v3h-8v-3zM6 32q5 5 12 1t12 0 12-1v4q-5 4-12 1t-12 0-12-1zM9 12l9 1v2l-9 2zm30 0-9 1v2l9 2z"/>',
  ],
  clash: [
    '#ff9bb7',
    '#e1538e',
    '<path d="M9 10l9 6q6-2 12 0l9-6v14c5 18-35 18-30 0z"/><path stroke="#ee6e9a" stroke-width="3" stroke-linecap="round" d="M17 24v3m14-3v3"/><path fill="#ec5891" d="m25 20-5 7h4l-1 5 6-8h-5z"/>',
  ],
  mysql: [
    '#46aed6',
    '#14538c',
    '<path fill="none" stroke="white" stroke-width="1.8" d="M7 10Q28 9 34 27l8 6-9-2 1 6-9-11c-1 7-5 7-6-4Q7 16 7 10Z"/><circle cx="14" cy="14" r="1.3"/>',
  ],
  magpie: ['#74deff', '#4962d6', '<path d="M6 8 22 21 41 7 31 24 22 27 14 41l3-15z"/>'],
  database: ['#ff917d', '#dc3f58'],
  cube: ['#9b9aff', '#4843e7'],
  server: ['#a390ff', '#6743dd'],
  folder: ['#ffca73', '#ff832d'],
  code: ['#61c0ff', '#3465ec'],
  play: ['#f792c6', '#db407b'],
  globe: ['#4bdac7', '#099c91'],
  bolt: ['#ffb66e', '#e76239'],
  lock: ['#5a93fc', '#3742ac'],
  monitor: ['#8fa6c4', '#50647e'],
}
function tile(key) {
  if (!Object.hasOwn(marks, key)) key = 'server'
  const [a, b, d] = marks[key]
  return (
    '<span class="tile" style="--a:' +
    a +
    ';--b:' +
    b +
    '">' +
    (d
      ? '<svg width="82%" height="82%" viewBox="0 0 48 48" fill="white">' + d + '</svg>'
      : icon(key, 27)) +
    '</span>'
  )
}
