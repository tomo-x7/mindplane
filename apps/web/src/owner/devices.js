export async function authenticateOwner() {
  const response = await fetch('/api/owner/session', { cache: 'no-store' })
  if (!response.ok) throw new Error('オーナー認証の状態を確認できませんでした')
  const session = await response.json()
  if (session.authenticated) {
    if (session.mode === 'pairing') manageDevices()
    return
  }
  if (session.mode !== 'pairing') throw new Error('Cloudflare Access を通じてボードを開いてください')
  await pairBrowser()
  manageDevices()
}

function pairBrowser() {
  const dialog = document.querySelector('#owner-pair-dialog')
  const form = dialog.querySelector('form')
  const notice = dialog.querySelector('[role="alert"]')
  const submit = form.querySelector('[type="submit"]')
  dialog.showModal()
  dialog.addEventListener('cancel', (event) => event.preventDefault())
  return new Promise((resolve) => {
    form.addEventListener('submit', async (event) => {
      event.preventDefault()
      submit.disabled = true
      notice.hidden = true
      try {
        const response = await fetch('/api/owner/pair', {
          method: 'POST',
          headers: { 'Content-Type': 'application/json' },
          body: JSON.stringify({ code: form.elements.code.value, name: form.elements.device.value }),
        })
        if (response.status === 401) throw new Error('コードが違うか、有効期限が切れています')
        if (!response.ok) throw new Error('この端末を登録できませんでした')
        dialog.close()
        resolve()
      } catch (error) {
        notice.textContent = error.message
        notice.hidden = false
      } finally {
        submit.disabled = false
      }
    })
  })
}

function manageDevices() {
  const button = document.querySelector('#owner-devices')
  const dialog = document.querySelector('#owner-device-dialog')
  const list = dialog.querySelector('ul')
  const error = dialog.querySelector('[role="alert"]')
  const newCode = dialog.querySelector('#owner-new-code')
  const code = dialog.querySelector('output')
  button.hidden = false

  async function refresh() {
    error.hidden = true
    try {
      const response = await fetch('/api/owner/devices', { cache: 'no-store' })
      if (!response.ok) throw new Error('端末一覧を取得できませんでした')
      const devices = await response.json()
      list.replaceChildren()
      for (const device of devices) {
        const item = document.createElement('li')
        const title = document.createElement('span')
        title.textContent = device.current ? `${device.name}（この端末）` : device.name
        const revoke = document.createElement('button')
        revoke.type = 'button'
        revoke.textContent = '失効'
        revoke.addEventListener('click', async () => {
          if (!window.confirm(`「${device.name}」のアクセスを失効しますか？`)) return
          try {
            const response = await fetch(`/api/owner/devices/${encodeURIComponent(device.id)}`, { method: 'DELETE' })
            if (!response.ok) throw new Error('端末を失効できませんでした')
            if (device.current) location.reload()
            else await refresh()
          } catch (failure) {
            error.textContent = failure.message
            error.hidden = false
          }
        })
        item.append(title, revoke)
        list.append(item)
      }
    } catch (failure) {
      error.textContent = failure.message
      error.hidden = false
    }
  }

  button.addEventListener('click', () => {
    code.hidden = true
    dialog.showModal()
    refresh()
  })
  dialog.querySelector('[data-close]').addEventListener('click', () => dialog.close())
  newCode.addEventListener('click', async () => {
    error.hidden = true
    try {
      const response = await fetch('/api/owner/pairing-code', {
        method: 'POST', headers: { 'Content-Type': 'application/json' },
      })
      if (!response.ok) throw new Error('コードを発行できませんでした')
      const pairing = await response.json()
      code.textContent = `${pairing.code} · ${new Date(pairing.expires).toLocaleTimeString()} まで`
      code.hidden = false
    } catch (failure) {
      error.textContent = failure.message
      error.hidden = false
    }
  })
}
