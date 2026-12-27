let remotePreview = false
async function api(path, data, signal) {
  if (remotePreview && (data || path === 'operator'))
    throw Error('当前为只读预览，请在主机上的 Orbit 中操作')
  const res = await fetch('/api/' + path, {
    signal,
    method: data ? 'POST' : 'GET',
    headers: {
      'X-Orbit': '1',
      ...(sessionStorage.orbitOperator ? { 'X-Orbit-Key': sessionStorage.orbitOperator } : {}),
      'Content-Type': 'application/json',
    },
    body: data ? JSON.stringify(data) : undefined,
  })
  if (!res.ok) throw Error(await res.text())
  const dataOut = await res.json()
  if (path === 'state' || path.startsWith('state?')) {
    remotePreview = res.headers.get('X-Orbit-Preview') === '1'
    dataOut.remoteOwner = res.headers.get('X-Orbit-Owner') === '1'
    dataOut.canStream = !remotePreview && res.headers.get('X-Orbit-Stream') === '1'
  }
  return dataOut
}

// Overlap initial data collection with preparing the landscape.
let firstRead = api('state')
// The refresh handler presents startup failures after the UI is available.
firstRead.catch(() => {})

// Use fetch instead of EventSource to keep the API's same-origin header.
// This read-only stream never needs an operator key or a URL credential.
async function streamState(initial, seconds, controller, receive, connected) {
  const { signal } = controller
  const query = new URLSearchParams({ seconds, since: initial.collectedAt || '' })
  let deadline
  const resetDeadline = () => {
    clearTimeout(deadline)
    deadline = setTimeout(() => controller.abort(), 40000)
  }
  resetDeadline()
  try {
    const res = await fetch('/api/state/stream?' + query, {
      signal,
      mode: 'same-origin',
      redirect: 'error',
      headers: { 'X-Orbit': '1', Accept: 'text/event-stream' },
    })
    if (
      !res.ok ||
      !res.body ||
      !res.headers.get('Content-Type')?.startsWith('text/event-stream') ||
      res.headers.has('X-Orbit-Preview') ||
      initial.remoteOwner !== (res.headers.get('X-Orbit-Owner') === '1')
    ) return

    const reader = res.body.getReader()
    const decoder = new TextDecoder()
    let buffer = ''
    let current = initial
    while (!signal.aborted) {
      const { done, value } = await reader.read()
      if (done || signal.aborted) return
      buffer += decoder.decode(value, { stream: true })
      // Orbit writes only comment heartbeats and single-line JSON events.
      let end
      while ((end = buffer.indexOf('\n\n')) >= 0) {
        const frame = buffer.slice(0, end)
        buffer = buffer.slice(end + 2)
        resetDeadline()
        if (connected) {
          connected()
          connected = null
        }
        if (frame.startsWith(':')) continue
        const parts = frame.match(/^event: (state|patch)\ndata: (.+)$/s)
        if (!parts) return
        const data = JSON.parse(parts[2])
        if (!data || typeof data !== 'object' || (parts[1] === 'state' && !data.collectedAt)) return
        current = parts[1] === 'state'
          ? { ...data, remoteOwner: initial.remoteOwner, canStream: true }
          : { ...current, ...data }
        receive(current)
      }
    }
  } finally {
    clearTimeout(deadline)
    controller.abort()
  }
}
