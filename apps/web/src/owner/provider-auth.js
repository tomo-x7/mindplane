const loginCommands = {
  codex: 'codex login --device-auth',
  claude: 'claude auth login',
  antigravity: 'agy login',
}
const stateText = {
  signed_in: 'ホストの CLI はログイン済みです',
  login_required: 'ホストの CLI でログインが必要です',
  not_installed: 'ホストに公式 CLI をインストールしてください',
  unknown: 'ログイン状態を確認できませんでした',
}
const endpoint = '/api/ai/providers/auth'

export function setupProviderAuth(dialog, kind) {
  const root = dialog.querySelector('#provider-auth')
  const details = root.closest('details')
  const status = root.querySelector('[role="status"]')
  const command = root.querySelector('code')
  const refreshButton = root.querySelector('#provider-auth-refresh')
  const start = root.querySelector('#codex-auth-start')
  const stop = root.querySelector('#codex-auth-stop')
  const challenge = root.querySelector('#codex-device-challenge')
  const link = challenge.querySelector('a')
  const code = challenge.querySelector('output')
  let sequence = 0
  let request, attempt, timer

  function showChallenge() {
    start.hidden = kind.value !== 'codex'
    challenge.hidden = kind.value !== 'codex' || !attempt
  }

  async function refresh() {
    const current = ++sequence
    const provider = kind.value
    command.textContent = loginCommands[provider]
    showChallenge()
    refreshButton.disabled = true
    status.textContent = attempt && provider === 'codex' ? 'OpenAI での認証を待っています' : 'ログイン状態を確認中'
    try {
      const response = await fetch(`${endpoint}/${provider}`, { cache: 'no-store' })
      if (current !== sequence) return
      if (!response.ok) throw new Error()
      const { status: login } = await response.json()
      if (current !== sequence) return
      if (provider === 'codex') start.disabled = Boolean(attempt || request || login === 'not_installed')
      if (!attempt || provider !== 'codex') status.textContent = stateText[login] ?? stateText.unknown
    } catch {
      if (current === sequence) status.textContent = stateText.unknown
    } finally {
      if (current === sequence) refreshButton.disabled = false
    }
  }

  function clearChallenge() {
    clearTimeout(timer)
    attempt = undefined
    code.textContent = ''
    link.removeAttribute('href')
    showChallenge()
    start.disabled = false
  }

  async function monitor(id) {
    if (id !== attempt) return
    try {
      const response = await fetch(`${endpoint}/codex/device/${id}`, { cache: 'no-store' })
      const result = response.ok ? await response.json() : { status: 'failed' }
      if (id !== attempt) return
      if (result.status !== 'pending') {
        clearChallenge()
        if (kind.value === 'codex') status.textContent = stateText[result.status] ?? 'ログインが完了しませんでした'
        return
      }
    } catch {
      // Retry while the browser is temporarily disconnected.
    }
    if (id === attempt) timer = setTimeout(() => monitor(id), 1200)
  }

  start.addEventListener('click', async () => {
    if (request || attempt) return
    const controller = new AbortController()
    request = controller
    start.disabled = true
    try {
      const response = await fetch(`${endpoint}/codex/device`, { method: 'POST', signal: controller.signal })
      if (response.status === 409) throw new Error('別の Codex ログインが進行中です')
      if (!response.ok) throw new Error('Web でログインを開始できませんでした。ホストのログインコマンドを利用できます')
      const result = await response.json()
      if (controller.signal.aborted) return
      attempt = result.attempt
      code.textContent = result.code
      link.href = result.url
      showChallenge()
      if (kind.value === 'codex') status.textContent = 'OpenAI での認証を待っています'
      monitor(attempt)
    } catch (error) {
      if (!controller.signal.aborted && kind.value === 'codex') status.textContent = error.message
    } finally {
      request = undefined
      start.disabled = Boolean(attempt)
    }
  })

  function cancel() {
    ++sequence
    request?.abort()
    if (attempt) fetch(`${endpoint}/codex/device/${attempt}`, { method: 'DELETE', keepalive: true }).catch(() => {})
    clearChallenge()
  }

  stop.addEventListener('click', () => {
    cancel()
    status.textContent = 'ログインを中止しました'
  })
  dialog.addEventListener('close', cancel)
  details.addEventListener('toggle', () => {
    if (details.open && dialog.open) refresh()
  })
  kind.addEventListener('change', refresh)
  refreshButton.addEventListener('click', refresh)
  return () => { if (details.open) refresh() }
}
