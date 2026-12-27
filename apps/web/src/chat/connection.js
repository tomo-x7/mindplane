import { boardPath } from '../board/path.js'

export async function loadProvider(prefix = '') {
  try {
    const response = await fetch(`${prefix || boardPath('')}/api/ai`, { cache: 'no-store' })
    if (response.ok) return await response.json()
  } catch {
    // The board can still be opened when the capability request fails.
  }
  return { enabled: false, cancel: false }
}

export function connectChats(hasChat, visibleChats, applyState, prefix = '', lifecycle = {}) {
  const base = prefix || boardPath('')
  const root = `${base}/api/chats`
  const versions = new Map()
  const refreshes = new Map()
  let generation = 0

  function accept(id, state, epoch = generation) {
    if (epoch !== generation || !hasChat(id) || state.sequence < (versions.get(id) ?? -1)) return
    versions.set(id, state.sequence)
    applyState(id, state)
  }

  async function refresh(id) {
    if (!hasChat(id)) return
    const pending = refreshes.get(id)
    if (pending) {
      pending.again = true
      return
    }
    const request = { again: false }
    refreshes.set(id, request)
    try {
      do {
        request.again = false
        const epoch = generation
        const response = await fetch(`${root}/${encodeURIComponent(id)}`, { cache: 'no-store' })
        if (response.ok) accept(id, await response.json(), epoch)
      } while (request.again)
    } catch {
      // A reconnect, a subsequent event, or opening the chat will retry.
    } finally {
      refreshes.delete(id)
    }
  }

  const events = new EventSource(`${base}/api/chat-events`)
  events.addEventListener('open', () => {
    generation++
    versions.clear()
    for (const id of visibleChats()) refresh(id)
  })
  events.addEventListener('message', (event) => {
    let id
    try {
      id = JSON.parse(event.data)
    } catch {
      return
    }
    if (id === '') lifecycle.boardReplaced?.()
    else if (typeof id === 'string') refresh(id)
  })

  async function submit(id, submission, text) {
    const epoch = generation
    const headers = { 'Content-Type': 'application/json' }
    if (lifecycle.boardEpoch) headers['X-Mindplane-Board-Epoch'] = lifecycle.boardEpoch
    const response = await fetch(`${root}/${encodeURIComponent(id)}/turns`, {
      method: 'POST',
      headers,
      body: JSON.stringify({ id: submission, text }),
    })
    if (response.status === 412) {
      lifecycle.boardReplaced?.()
      throw new Error('ボードを再読み込みしてから送信してください')
    }
    if (response.status === 409) {
      refresh(id)
      throw new Error('このチャットではすでに応答を生成しています')
    }
    if (response.status === 429) throw new Error('送信予約または同時実行の上限に達しました')
    if (response.status === 413) throw new Error('ボードの保存上限を超えています')
    if (!response.ok) throw new Error('メッセージを保存できませんでした')
    accept(id, await response.json(), epoch)
    if (epoch !== generation) refresh(id)
  }

  async function cancel(id, turnID) {
    const response = await fetch(`${root}/${encodeURIComponent(id)}/turns/${encodeURIComponent(turnID)}`, { method: 'DELETE' })
    refresh(id)
    if (!response.ok && response.status !== 404) throw new Error('中断できませんでした')
  }

  async function remove(id) {
    const headers = lifecycle.boardEpoch ? { 'X-Mindplane-Board-Epoch': lifecycle.boardEpoch } : {}
    const response = await fetch(`${root}/${encodeURIComponent(id)}`, { method: 'DELETE', headers })
    if (response.status === 412) lifecycle.boardReplaced?.()
    if (response.status === 409) throw new Error('応答や送信予約を中断してから削除してください')
    if (!response.ok) throw new Error('チャットを削除できませんでした')
    versions.delete(id)
    const { revision } = await response.json()
    await lifecycle.changedRevision?.(revision)
  }

  async function resumeQueue(id) {
    const epoch = generation
    const response = await fetch(`${root}/${encodeURIComponent(id)}/queue/resume`, { method: 'POST' })
    if (!response.ok) throw new Error('送信予約を再開できませんでした')
    accept(id, await response.json(), epoch)
    if (epoch !== generation) refresh(id)
  }

  async function approve(id, turnID, approvalID, optionId) {
    const response = await fetch(`${root}/${encodeURIComponent(id)}/turns/${encodeURIComponent(turnID)}/approval`, {
      method: 'POST', headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({ id: approvalID, optionId }),
    })
    refresh(id)
    if (!response.ok) throw new Error('承認の反映を確認できませんでした')
  }

  async function steer(id, turn, submission, text) {
    const epoch = generation
    const headers = { 'Content-Type': 'application/json' }
    if (lifecycle.boardEpoch) headers['X-Mindplane-Board-Epoch'] = lifecycle.boardEpoch
    const response = await fetch(`${root}/${encodeURIComponent(id)}/turns/${encodeURIComponent(turn)}/steer`, {
      method: 'POST', headers, body: JSON.stringify({ id: submission, text }),
    })
    if (response.status === 412) {
      lifecycle.boardReplaced?.()
      throw new Error('ボードを再読み込みしてから送信してください')
    }
    if (response.status === 409) {
      refresh(id)
      throw new Error('実行中の応答に追加入力できません。送信予約を使えます')
    }
    if (response.status === 507) throw new Error('追加入力は AI に届きましたが、ボードに保存できませんでした')
    if (response.status === 504) throw new Error('追加入力の受付を確認中です。同じ入力で再確認できます')
    if (!response.ok) throw new Error('追加入力を送信できませんでした')
    accept(id, await response.json(), epoch)
    if (epoch !== generation) refresh(id)
  }

  return { refresh, submit, cancel, approve, resumeQueue, steer, remove }
}
