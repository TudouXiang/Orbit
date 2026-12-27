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
  }
  return dataOut
}

// Overlap initial data collection with preparing the landscape.
let firstRead = api('state')
// The refresh handler presents startup failures after the UI is available.
firstRead.catch(() => {})
