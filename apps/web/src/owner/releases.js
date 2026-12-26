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
