// Only loaded by the loopback phone gateway. The second factor lives in this
// page's memory, never in a URL, cookie, localStorage or sessionStorage.
const modal = document.querySelector('dialog')
const escapeText = (v) =>
  String(v ?? '').replace(
    /[&<>"']/g,
    (c) => ({ '&': '&amp;', '<': '&lt;', '>': '&gt;', '"': '&quot;', "'": '&#39;' })[c],
  )
let mobileToken = ''
async function api(path, data, signal) {
  const res = await fetch('/api/' + path, {
    signal,
    method: data ? 'POST' : 'GET',
    credentials: 'omit',
    redirect: 'error',
    cache: 'no-store',
    headers: {
      'X-Orbit': '1',
      'Content-Type': 'application/json',
      Authorization: 'Bearer ' + mobileToken,
    },
    body: data ? JSON.stringify(data) : undefined,
  })
  if (!res.ok) throw Error(await res.text())
  return res.json()
}
function toast(message, bad) {
  const item = document.createElement('div')
  item.textContent = message
  if (bad) item.className = 'bad'
  document.querySelector('#toasts').append(item)
  setTimeout(() => item.remove(), 3200)
}
function popup(title, html, accept, submit, danger) {
  modal.innerHTML = `<form><div class="dialogTitle">${escapeText(title)}<button type="button" aria-label="关闭">${icon('close')}</button></div>${html}
    <div class="form-error" role="alert"></div>
    ${accept ? `<div class="dialogActions"><button type="button">取消</button><button type="submit" class="primary ${danger ? 'danger' : ''}">${accept}</button></div>` : ''}</form>`
  modal.querySelectorAll('button[type=button]').forEach((b) => (b.onclick = () => modal.close()))
  modal.querySelector('form').onsubmit = (e) => {
    e.preventDefault()
    submit?.(new FormData(e.target))
  }
  modal.showModal()
}
function fleetSignIn(error = '') {
  fleet.hide()
  mobileToken = ''
  modal.close()
  const root = document.getElementById('devices')
  root.innerHTML = `<form class="fleet-login"><h1>${icon('orbit', 25)}Orbit</h1>
   <h2>设备控制</h2><p>使用控制端生成的手机令牌。退出或刷新页面后需重新登录。</p>
   <label>访问令牌<input name="token" required type="password" autocomplete="off" placeholder="粘贴手机访问令牌"></label>
   <div class="form-error" role="alert">${escapeText(error)}</div>
   <button class="primary" type="submit">查看我的设备 ${icon('arrow', 17)}</button></form>`
  root.querySelector('form').onsubmit = async (e) => {
    e.preventDefault()
    mobileToken = e.target.elements.token.value.trim()
    e.target.reset()
    root.innerHTML = '<p class="notice">正在验证…</p>'
    await fleet.show(root)
  }
}
window.addEventListener('pagehide', () => fleetSignIn())
fleetSignIn()
