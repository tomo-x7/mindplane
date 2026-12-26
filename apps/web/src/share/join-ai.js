export async function chooseGuestMode(url) {
  const dialog = document.querySelector('#guest-choice')
  const invite = dialog.querySelector('input')
  invite.value = url.href
  dialog.showModal()
  dialog.querySelector('[data-copy]').onclick = async (event) => {
    try {
      await navigator.clipboard.writeText(invite.value)
      event.target.textContent = 'コピーしました'
    } catch {
      invite.select()
    }
  }
  return new Promise((resolve) => {
    dialog.querySelector('[data-browser]').onclick = () => {
      dialog.close()
      resolve()
    }
    dialog.addEventListener('cancel', (event) => event.preventDefault(), { once: true })
  })
}

export function setupJoinAI(flush) {
  const open = document.querySelector('#join-ai')
  const dialog = document.querySelector('#join-ai-dialog')
  const form = dialog.querySelector('form')
  const notice = form.querySelector('[role="alert"]')
  const submit = form.querySelector('button[type="submit"]')
  open.hidden = false
  open.addEventListener('click', () => {
    notice.hidden = true
    dialog.showModal()
  })
  dialog.querySelector('[data-close]').addEventListener('click', () => dialog.close())
  form.addEventListener('submit', async (event) => {
    event.preventDefault()
    submit.disabled = true
    notice.hidden = true
    try {
      if (!await flush()) throw new Error('現在のボードを保存してから参加してください')
      const response = await fetch('/api/join', {
        method: 'POST', headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify({ url: form.elements.invitation.value.trim() }),
      })
      if (response.status === 412) throw new Error('AI 設定から自分のプロバイダーを選んでください')
      if (!response.ok) throw new Error('招待で参加できませんでした。自分の AI が許可された有効な招待リンクを確認してください')
      const { id } = await response.json()
      const address = new URL('/', location.origin)
      address.searchParams.set('my-ai', id)
      location.assign(address)
    } catch (error) {
      notice.hidden = false
      notice.textContent = error.message
    } finally {
      submit.disabled = false
    }
  })
}

export async function nativeGuestSession(id) {
  if (!/^[A-Z2-7]{26}$/.test(id)) throw new Error('参加が終了しました')
  const prefix = `/api/join/${id}`
  const response = await fetch(`${prefix}/api/session`, { cache: 'no-store' })
  if (!response.ok) throw new Error('参加が終了したか、ホストに接続できません')
  return { ...await response.json(), prefix }
}

export function watchNativeGuest(session, onRevision, onEnd, onConnection) {
  let stopped = false
  async function poll() {
    if (stopped) return
    try {
      const response = await fetch(`${session.prefix}/api/revision`, { cache: 'no-store' })
      if (response.status === 401 || response.status === 403) {
        stopped = true
        onEnd()
        return
      }
      if (!response.ok) throw new Error('host unreachable')
      onRevision((await response.json()).revision)
      onConnection(true)
    } catch {
      onConnection(false)
    }
    if (!stopped) setTimeout(poll, 1500)
  }
  poll()
}
