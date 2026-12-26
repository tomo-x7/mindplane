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
  if (!open) return
  const dialog = document.querySelector('#native-release-dialog')
  const form = dialog.querySelector('form')
  const list = form.querySelector('ul')
  const status = form.querySelector('[role="status"]')
  const alert = form.querySelector('[role="alert"]')
  const upload = form.querySelector('#native-release-upload')
  const repository = form.querySelector('#native-release-repository')
  let source
  let busy = false

  function message(node, text) {
    node.textContent = text
    node.hidden = !text
  }

  function button(text, action) {
    const control = document.createElement('button')
    control.type = 'button'
    control.textContent = text
    control.addEventListener('click', action)
    return control
  }

  function githubUpdate(slot) {
    const path = `${endpoint}/${encodeURIComponent(slot)}/update`
    const check = button('更新を確認', async () => {
      if (busy) return
      check.disabled = true
      message(status, '')
      message(alert, '')
      try {
        const response = await fetch(path, { cache: 'no-store' })
        if (response.status === 404) throw new Error('この環境で使える GitHub Release が見つかりませんでした')
        if (!response.ok) throw new Error('GitHub の更新情報を取得できませんでした')
        const update = await response.json()
        if (!update.available) {
          message(status, '登録済みの版より新しい Release はありません')
          return
        }
        const install = button(`${update.tag} を登録`, () => change(async () => {
          const result = await fetch(path, {
            method: 'POST',
            headers: { 'Content-Type': 'application/json' },
            body: JSON.stringify({ tag: update.tag }),
          })
          if (!result.ok) throw new Error('GitHub の配布ファイルを検証・登録できませんでした')
          return `${update.tag} を登録しました`
        }))
        check.replaceWith(install)
      } catch (error) {
        message(alert, error.message)
      } finally {
        check.disabled = false
      }
    })
    return check
  }

  async function refresh() {
    const response = await fetch(endpoint, { cache: 'no-store' })
    if (!response.ok) throw new Error('インストール済みの版を確認できませんでした')
    const releases = await response.json()
    if (source.repository && !releases.some(({ slot }) => slot === 'board-server')) {
      releases.unshift({ slot: 'board-server' })
    }
    list.replaceChildren()
    for (const { slot, current, previous } of releases) {
      const row = document.createElement('li')
      const label = document.createElement('span')
      const name = slot === 'board-server' ? (source.repository ? '本体と Web UI' : 'Board Server') : slot.slice(8)
      label.textContent = current ? `${name} · 登録版 ${current}` : name
      row.append(label)
      if (source.repository) row.append(githubUpdate(slot))
      if (previous) {
        row.append(button(`${previous} に戻す`, () => change(async () => {
          const response = await fetch(`${endpoint}/${encodeURIComponent(slot)}/rollback`, { method: 'POST' })
          if (!response.ok) throw new Error('直前の版に戻せませんでした')
          return '直前の版に切り替えました'
        })))
      }
      list.append(row)
    }
  }

  async function change(request) {
    if (busy) return
    busy = true
    const controls = [...dialog.querySelectorAll('button:not([data-close])')].filter((control) => !control.disabled)
    controls.forEach((control) => { control.disabled = true })
    message(status, '')
    message(alert, '')
    try {
      if (!await flush()) throw new Error('更新前にボードを保存できませんでした')
      message(status, await request())
      await refresh()
    } catch (error) {
      message(alert, error.message)
    } finally {
      controls.forEach((control) => { control.disabled = false })
      busy = false
    }
  }

  try {
    const response = await fetch(`${endpoint}/source`, { cache: 'no-store' })
    if (!response.ok && response.status !== 404) return
    source = response.ok ? await response.json() : { signedUpload: true }
    await refresh()
  } catch {
    return
  }
  upload.hidden = upload.disabled = !source.signedUpload
  if (source.repository) {
    repository.href = `${source.repository}/releases`
    repository.hidden = false
  }
  open.hidden = false
  open.addEventListener('click', async () => {
    dialog.showModal()
    if (busy) return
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
    if (!source.signedUpload) return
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
