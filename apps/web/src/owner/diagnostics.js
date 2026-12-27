import { boardPath } from '../board/path.js'

const runLabels = {
  started: '開始', complete: '完了', canceled: '中断', failed: '失敗',
}

const problems = {
  login_required: '再認証が必要', save_failed: '保存できませんでした', board_tools: 'ボードツールを開始できませんでした',
}

export function setupDiagnostics(flush, currentRevision) {
  const open = document.querySelector('#owner-diagnostics')
  const dialog = document.querySelector('#diagnostics-dialog')
  const board = dialog.querySelector('#diagnostics-board')
  const network = dialog.querySelector('#diagnostics-network')
  const backup = dialog.querySelector('#download-recovery')
  backup.href = boardPath('/api/board/backup')
  const restoreBackup = dialog.querySelector('#restore-recovery')
  const importForm = dialog.querySelector('#import-board-form')
  const importButton = importForm.querySelector('button')
  let restoring = false
  const history = dialog.querySelector('#diagnostics-ai')
  const error = dialog.querySelector('[role="alert"]')
  const iceSettings = dialog.querySelector('#ice-settings')
  const iceForm = iceSettings.querySelector('form')
  const iceFields = iceForm.elements
  const iceButton = iceForm.querySelector('button')
  const iceStatus = iceForm.querySelector('[role="status"]')
  const icePasswordStatus = iceForm.querySelector('#ice-password-status')
  const formatter = new Intl.DateTimeFormat('ja-JP', { dateStyle: 'short', timeStyle: 'medium' })
  open.hidden = false
  dialog.querySelector('[data-close]').addEventListener('click', () => dialog.close())

  async function refresh() {
    try {
      const response = await fetch(boardPath('/api/diagnostics'), { cache: 'no-store' })
      if (!response.ok) throw new Error('運用状況を取得できませんでした')
      const { storage, ai, webrtc, relay } = await response.json()
      board.textContent = `ボードのリビジョン ${storage.revision} · AI 実行中 ${ai.running} 件`
      network.textContent = relay ? 'WebRTC と外部シグナリングが有効' : webrtc ? 'WebRTC が有効' : '直接接続が有効'
      iceSettings.hidden = !webrtc
      if (webrtc && iceSettings.open) await refreshICE()
      backup.hidden = restoreBackup.hidden = !storage.hasBackup
      const rows = (ai.events ?? []).map((event) => {
        const line = document.createElement('li')
        const detail = problems[event.problem]
        line.textContent = `${formatter.format(new Date(event.time))} · ${event.provider} · ${runLabels[event.state] ?? event.state}${detail ? `（${detail}）` : ''}`
        return line
      })
      if (!rows.length) {
        const empty = document.createElement('li')
        empty.textContent = '記録された AI 実行はありません'
        rows.push(empty)
      }
      history.replaceChildren(...rows)
      error.hidden = true
    } catch (failure) {
      error.textContent = failure.message
      error.hidden = false
    }
  }

  async function refreshICE() {
    iceButton.disabled = true
    try {
      const response = await fetch(boardPath('/api/network/ice'), { cache: 'no-store' })
      if (!response.ok) throw new Error('接続設定を取得できませんでした')
      const config = await response.json()
      iceFields.stun.value = (config.stun ?? []).join('\n')
      iceFields.turn.value = (config.turn ?? []).join('\n')
      iceFields.username.value = config.username
      iceFields.credential.value = ''
      icePasswordStatus.textContent = config.hasCredential ? '空欄で保存すると設定済みのパスワードを引き継ぎます。' : ''
      iceStatus.textContent = ''
      iceButton.disabled = false
    } catch (failure) {
      iceStatus.textContent = failure.message
    }
  }

  iceSettings.addEventListener('toggle', () => {
    if (iceSettings.open) refreshICE()
  })
  iceForm.addEventListener('submit', async (event) => {
    event.preventDefault()
    if (iceButton.disabled) return
    iceButton.disabled = true
    iceStatus.textContent = ''
    const urls = (field) => field.value.split(/[\n,]/).map((url) => url.trim()).filter(Boolean)
    try {
      const response = await fetch(boardPath('/api/network/ice'), {
        method: 'PUT',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify({
          stun: urls(iceFields.stun), turn: urls(iceFields.turn),
          username: iceFields.username.value, credential: iceFields.credential.value,
        }),
      })
      if (response.status === 400) throw new Error('STUN・TURN URL と TURN の認証情報を確認してください。URL は合計 8 件までです')
      if (!response.ok) throw new Error('接続設定を保存できませんでした')
      await refreshICE()
      if (!iceButton.disabled) iceStatus.textContent = '保存しました。新しい招待と接続に適用されます。'
    } catch (failure) {
      iceButton.disabled = false
      iceStatus.textContent = failure.message
    }
  })

  async function replaceBoard(file) {
    if (restoring) return
    restoring = true
    restoreBackup.disabled = importButton.disabled = true
    error.hidden = true
    try {
      if (!await flush()) throw new Error('現在の変更を保存できませんでした')
      const revision = currentRevision()
      const action = file ? '選択したファイルを取り込みますか？' : '直前の保存版を復元しますか？'
      if (!window.confirm(`${action} 現在のボードを復旧用に保存し、既存の招待を終了します。`)) return
      const response = await fetch(boardPath(file ? '/api/board/restore' : '/api/board/backup/restore'), {
        method: 'POST',
        headers: { 'X-Mindplane-Revision': revision, ...(file ? { 'Content-Type': 'application/octet-stream' } : {}) },
        body: file,
      })
      if (response.status === 409) throw new Error('ボードの更新か実行中の AI があります。最新の状態を確認してから再試行してください')
      if (response.status === 413) throw new Error('ボードファイルが保存上限を超えています')
      if (response.status === 422) throw new Error('ボードファイルを読み込めませんでした')
      if (response.status === 404) throw new Error('復元できる保存版がありません')
      if (!response.ok) throw new Error('ボードを読み込めませんでした')
      location.reload()
    } catch (failure) {
      error.textContent = failure.message
      error.hidden = false
    } finally {
      restoring = false
      restoreBackup.disabled = importButton.disabled = false
    }
  }

  restoreBackup.addEventListener('click', () => replaceBoard())
  importForm.addEventListener('submit', (event) => {
    event.preventDefault()
    const file = importForm.elements.archive.files[0]
    if (file) replaceBoard(file)
  })

  open.addEventListener('click', () => {
    dialog.showModal()
    refresh()
  })
}
