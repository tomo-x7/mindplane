const runLabels = {
  started: '開始', complete: '完了', canceled: '中断', failed: '失敗',
}

const problems = {
  login_required: '再認証が必要', save_failed: '保存できませんでした', board_tools: 'ボードツールを開始できませんでした',
}

export function setupDiagnostics() {
  const open = document.querySelector('#owner-diagnostics')
  const dialog = document.querySelector('#diagnostics-dialog')
  const board = dialog.querySelector('#diagnostics-board')
  const network = dialog.querySelector('#diagnostics-network')
  const backup = dialog.querySelector('#download-recovery')
  const history = dialog.querySelector('#diagnostics-ai')
  const error = dialog.querySelector('[role="alert"]')
  const formatter = new Intl.DateTimeFormat('ja-JP', { dateStyle: 'short', timeStyle: 'medium' })
  open.hidden = false
  dialog.querySelector('[data-close]').addEventListener('click', () => dialog.close())

  async function refresh() {
    try {
      const response = await fetch('/api/diagnostics', { cache: 'no-store' })
      if (!response.ok) throw new Error('運用状況を取得できませんでした')
      const { storage, ai, webrtc, relay } = await response.json()
      board.textContent = `ボードのリビジョン ${storage.revision} · AI 実行中 ${ai.running} 件`
      network.textContent = relay ? 'WebRTC と外部シグナリングが有効' : webrtc ? 'WebRTC が有効' : '直接接続が有効'
      backup.hidden = !storage.hasBackup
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

  open.addEventListener('click', () => {
    dialog.showModal()
    refresh()
  })
}
