import { boardPath } from '../board/path.js'

export function setupSharing(onRevision, canvasEvents) {
  const open = document.querySelector('#share-board')
  const dialog = document.querySelector('#share-dialog')
  const form = document.querySelector('#share-form')
  const result = document.querySelector('#share-result')
  const invite = document.querySelector('#share-url')
  const qr = document.querySelector('#share-qr')
  const list = dialog.querySelector('ul')
  const notice = dialog.querySelector('[role="alert"]')
  const copy = document.querySelector('#share-copy')
  const submit = form.querySelector('[type="submit"]')
  form.elements.role.addEventListener('change', () => {
    const allow = form.elements.role.value === 'editor'
    form.elements.allowAI.disabled = !allow
    if (!allow) form.elements.allowAI.checked = false
  })

  function showError(error) {
    notice.textContent = error.message
    notice.hidden = false
  }

  function clearInvite() {
    invite.value = ''
    qr.removeAttribute('src')
    qr.hidden = true
    result.hidden = true
  }

  async function renderQR(url) {
    try {
      const { default: QRCode } = await import('qrcode')
      const image = await QRCode.toDataURL(url, { margin: 4, scale: 6 })
      if (invite.value !== url || result.hidden) return
      qr.src = image
      qr.hidden = false
    } catch {
      // The invitation link remains available even if the QR image cannot be rendered.
    }
  }

  const events = new EventSource(boardPath(canvasEvents ? '/api/share/events?canvas=1' : '/api/share/events'))
  events.addEventListener('message', (event) => {
    const revision = Number(event.data)
    if (Number.isSafeInteger(revision) && revision > 0) onRevision(revision)
  })

  async function refresh() {
    try {
      const response = await fetch(boardPath('/api/share/invitations'), { cache: 'no-store' })
      if (!response.ok) throw new Error('招待の一覧を読み込めませんでした')
      const invitations = await response.json()
      list.replaceChildren()
      for (const info of invitations) {
        const row = document.createElement('li')
        const name = document.createElement('span')
        const role = info.role === 'editor' ? '編集' : '閲覧'
        const current = info.joined ? '参加中' : '招待中'
        name.textContent = `${role}${info.allowAI ? '・ゲスト AI を許可' : ''} · ${current} · ${new Date(info.expires).toLocaleTimeString()} まで`
        const revoke = document.createElement('button')
        revoke.type = 'button'
        revoke.textContent = '終了'
        revoke.addEventListener('click', async () => {
          try {
            const response = await fetch(boardPath(`/api/share/invitations/${encodeURIComponent(info.id)}`), { method: 'DELETE' })
            if (!response.ok && response.status !== 404) throw new Error('共有を終了できませんでした')
            clearInvite()
            await refresh()
          } catch (error) {
            showError(error)
          }
        })
        row.append(name, revoke)
        list.append(row)
      }
    } catch (error) {
      showError(error)
    }
  }

  form.addEventListener('submit', async (event) => {
    event.preventDefault()
    if (submit.disabled) return
    submit.disabled = true
    clearInvite()
    notice.hidden = true
    try {
      const response = await fetch(boardPath('/api/share/invitations'), {
        method: 'POST', headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify({ role: form.elements.role.value, shareDiscussion: form.elements.discussion.checked, allowAI: form.elements.allowAI.checked }),
      })
      if (!response.ok) throw new Error('招待を作成できませんでした')
      const issued = await response.json()
      const url = issued.relay ? new URL(issued.relay.guestWeb) : new URL(boardPath('/'), location.origin)
      const fragment = new URLSearchParams({ join: issued.token })
      if (issued.allowAI) fragment.set('ai', '1')
      if (issued.relay) {
        fragment.set('signal', issued.relay.url)
        fragment.set('room', issued.relay.room)
        fragment.set('relay', issued.relay.token)
      }
      url.hash = fragment.toString()
      invite.value = url.toString()
      result.hidden = false
      invite.select()
      renderQR(invite.value)
      await refresh()
    } catch (error) {
      showError(error)
    } finally {
      submit.disabled = false
    }
  })

  copy.addEventListener('click', async () => {
    try {
      await navigator.clipboard.writeText(invite.value)
      copy.textContent = 'コピーしました'
    } catch {
      invite.select()
    }
  })
  const close = dialog.querySelector('[data-close]')
  close.addEventListener('click', () => dialog.close())
  open.hidden = false
  open.addEventListener('click', () => {
    notice.hidden = true
    copy.textContent = 'コピー'
    dialog.showModal()
    refresh()
  })
  refresh()
}
