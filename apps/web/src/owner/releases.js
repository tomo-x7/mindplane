export async function setupReleases(flush) {
  const endpoint = '/api/web-release'
  async function info() {
    const response = await fetch(endpoint, { cache: 'no-store' })
    if (!response.ok) return null
    return response.json()
  }
  try {
    if (!await info()) return
  } catch {
    return
  }
  const button = document.querySelector('#manage-web-release')
  const dialog = document.querySelector('#web-release-dialog')
  const form = dialog.querySelector('form')
  const output = dialog.querySelector('output')
  const error = dialog.querySelector('[role="alert"]')
  const rollback = dialog.querySelector('#rollback-web-release')
  const submit = form.querySelector('[type="submit"]')
  button.hidden = false

  function showError(failure) {
    error.textContent = failure.message
    error.hidden = false
  }

  button.addEventListener('click', async () => {
    error.hidden = true
    dialog.showModal()
    rollback.disabled = true
    try {
      const state = await info()
      if (!state) throw new Error('UI のバージョンを確認できませんでした')
      output.textContent = state.previous ? `${state.current} · 直前の版 ${state.previous}` : state.current
      rollback.disabled = !state.previous
    } catch (failure) {
      showError(failure)
    }
  })
  dialog.querySelector('[data-close]').addEventListener('click', () => dialog.close())
  form.addEventListener('submit', async (event) => {
    event.preventDefault()
    error.hidden = true
    submit.disabled = true
    try {
      if (!await flush()) throw new Error('更新前にボードを保存できませんでした')
      const signature = (await form.elements.signature.files[0].text()).trim()
      const response = await fetch(endpoint, {
        method: 'PUT',
        headers: { 'Content-Type': 'application/zip', 'X-Mindplane-Signature': signature },
        body: form.elements.archive.files[0],
      })
      if (!response.ok) throw new Error('署名と互換性を確認できなかったため更新を適用できませんでした')
      location.reload()
    } catch (failure) {
      showError(failure)
      submit.disabled = false
    }
  })
  rollback.addEventListener('click', async () => {
    if (!window.confirm('直前の Web UI に戻しますか？')) return
    error.hidden = true
    rollback.disabled = true
    try {
      if (!await flush()) throw new Error('切り替え前にボードを保存できませんでした')
      const response = await fetch(endpoint + '/rollback', { method: 'POST' })
      if (!response.ok) throw new Error('直前の版に戻せませんでした')
      location.reload()
    } catch (failure) {
      showError(failure)
      rollback.disabled = false
    }
  })
}

export async function setupNativeReleases(flush) {
  const endpoint = '/api/native-releases'
  const open = document.querySelector('#manage-native-release')
  const dialog = document.querySelector('#native-release-dialog')
  const form = dialog.querySelector('form')
  const list = form.querySelector('ul')
  const status = form.querySelector('[role="status"]')
  const alert = form.querySelector('[role="alert"]')
  const submit = form.querySelector('[type="submit"]')
  let busy = false

  function message(node, text) {
    node.textContent = text
    node.hidden = !text
  }

  async function refresh() {
    const response = await fetch(endpoint, { cache: 'no-store' })
    if (!response.ok) throw new Error('インストール済みの版を確認できませんでした')
    const releases = await response.json()
    list.replaceChildren()
    for (const { slot, current, previous } of releases) {
      const row = document.createElement('li')
      const label = document.createElement('span')
      label.textContent = `${slot === 'board-server' ? 'Board Server' : slot.slice(8)} ${current}`
      row.append(label)
      if (previous) {
        const rollback = document.createElement('button')
        rollback.type = 'button'
        rollback.textContent = `${previous} に戻す`
        rollback.addEventListener('click', () => change(async () => {
          const response = await fetch(`${endpoint}/${encodeURIComponent(slot)}/rollback`, { method: 'POST' })
          if (!response.ok) throw new Error('直前の版に戻せませんでした')
          return '直前の版に切り替えました'
        }))
        row.append(rollback)
      }
      list.append(row)
    }
  }

  async function change(request) {
    if (busy) return
    busy = true
    submit.disabled = true
    message(status, '')
    message(alert, '')
    try {
      if (!await flush()) throw new Error('更新前にボードを保存できませんでした')
      message(status, await request())
      await refresh()
    } catch (error) {
      message(alert, error.message)
    } finally {
      submit.disabled = false
      busy = false
    }
  }

  try {
    await refresh()
  } catch {
    return
  }
  open.hidden = false
  open.addEventListener('click', async () => {
    dialog.showModal()
    message(status, '')
    message(alert, '')
    try {
      await refresh()
    } catch (error) {
      message(alert, error.message)
    }
  })
  form.querySelector('[data-close]').addEventListener('click', () => dialog.close())
  form.addEventListener('submit', (event) => {
    event.preventDefault()
    change(async () => {
      const signature = (await form.elements.signature.files[0].text()).trim()
      const response = await fetch(endpoint, {
        method: 'PUT',
        headers: { 'Content-Type': 'application/zip', 'X-Mindplane-Signature': signature },
        body: form.elements.archive.files[0],
      })
      if (!response.ok) {
        throw new Error(response.status === 409 ? '同じ版がすでに登録されているか、別の更新を処理中です' : '署名、OS・CPU、バージョンの互換性を確認してください')
      }
      form.reset()
      return '署名を検証して登録しました'
    })
  })
}
