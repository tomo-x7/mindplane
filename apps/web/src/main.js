import { createQuickdraw, Store } from '@quickdrawjs/core'
import '@quickdrawjs/core/quickdraw.css'
import './style.css'
import { canvasCards } from './board/canvas-cards.js'
import { setupAttachments } from './board/attachments.js'
import { setupContextLasso } from './board/context-lasso.js'
import { maxSnapshotBytes } from './board/limits.js'
import { setupCharts } from './board/charts.js'
import { setupChats } from './chat/chats.js'
import { loadProvider } from './chat/connection.js'
import { setupContext } from './chat/context.js'
import { setupFrames } from './board/frames.js'
import { applyBoardDelta, applyToolEdit, boardChanges, mergeToolEdit } from './board/sync.js'
import { captureViewport } from './board/capture.js'
import { authenticateOwner } from './owner/devices.js'
import { setupDiagnostics } from './owner/diagnostics.js'
import { setupProviders } from './owner/providers.js'
import { setupNativeReleases, setupReleases } from './owner/releases.js'
import { guestSession, setupGuestChats, showGuestMode } from './share/guest.js'
import { setupSharing } from './share/owner.js'
import { nativeGuestSession, setupJoinAI, watchNativeGuest } from './share/join-ai.js'
import { setupPresence } from './share/presence.js'
import { boardPath } from './board/path.js'
import { setupBoards } from './owner/boards.js'
import { setNarrationRenderer, stopPlayback } from './chat/voice.js'
import { setupDisclosure } from './ui/disclosure.js'

const status = document.querySelector('#status')
const retry = document.querySelector('#retry')

function showStatus(message, state, retryAction) {
  status.textContent = message
  status.dataset.state = state
  retry.hidden = !retryAction
  retry.onclick = retryAction ?? null
}

async function openBoard(guest) {
  const endpoint = guest?.prefix ? `${guest.prefix}/api/board` : boardPath(guest ? '/api/guest/board' : '/api/board')
  function readBoard(since) {
    if (guest?.peer?.active) {
      return since === undefined ? guest.peer.request('board') : guest.peer.request('delta', since)
    }
    if (guest?.relay) return Promise.reject(new Error('WebRTC 接続が終了しました'))
    const path = since === undefined ? endpoint : endpoint + '?since=' + since
    return fetch(path, { cache: 'no-store' })
  }
  function writeBoard(body) {
    if (guest?.peer?.active) return guest.peer.request(deltaEnabled ? 'patch' : 'save', JSON.parse(body))
    if (guest?.relay) return Promise.reject(new Error('WebRTC 接続が終了しました'))
    const headers = { 'Content-Type': 'application/json' }
    if (deltaEnabled && !guest) headers['X-Mindplane-Board-Epoch'] = boardEpoch
    return fetch(endpoint, { method: deltaEnabled ? 'PATCH' : 'PUT', headers, body })
  }
  const viewer = guest?.role === 'viewer'
  showStatus('ボードを読み込み中', 'pending')
  let initial
  let boardEpoch
  const loadingProvider = guest && !guest.prefix ? Promise.resolve({ enabled: false }) : loadProvider(guest?.prefix)
  try {
    const response = await readBoard()
    if (!response.ok) throw new Error('Could not load board')
    boardEpoch = response.headers.get('X-Mindplane-Board-Epoch')
    initial = await response.json()
  } catch {
    showStatus('ボードを読み込めませんでした', 'error', () => openBoard(guest))
    return
  }

  const store = new Store()
  store.loadSnapshot(initial.drawing)
  const canvasTools = document.querySelector('#canvas-tools')
  const { editor } = createQuickdraw({
    container: document.querySelector('#board'),
    store,
    grid: 'dots',
    readonly: viewer,
    dockAccessory: viewer ? undefined : canvasTools,
  })
  if (viewer) editor.setTool('hand')
  showStatus(viewer ? '閲覧中' : '保存済み', 'saved')

  const deltaEnabled = initial.syncVersion === 1
  let revision = initial.revision
  let base = structuredClone(initial)
  let syncing
  let toolRevision = 0
  let toolChange
  let remoteKind
  let chatUI
  const undo = document.querySelector('#undo-ai-edit')
  let changes = 0
  let savedChanges = 0
  let inFlight
  let conflict = false
  let timer

  function boardReplaced() {
    conflict = true
    context.stopLasso()
    stopPlayback()
    presence.stop()
    clearTimeout(timer)
    editor.setReadonly(true)
    showStatus('ボードを再読み込みしてください', 'error', () => location.reload())
  }

  function save() {
    if (inFlight) return inFlight
    if (syncing) return syncing.then((result) => result && save())
    if (conflict) return Promise.resolve(false)
    if (changes === savedChanges) return Promise.resolve(true)
    const savingChanges = changes
    showStatus('保存中', 'pending')
    inFlight = persist(savingChanges).finally(() => {
      inFlight = undefined
      if (!conflict && changes > savingChanges) scheduleSave()
      showUndo()
    })
    return inFlight
  }

  async function persist(savingChanges, retryConflict = true) {
    try {
      const local = localSnapshot()
      const patch = deltaEnabled && boardChanges(base, local, guest)
      if (deltaEnabled && !Object.keys(patch).length) {
        savedChanges = savingChanges
        if (changes === savedChanges) showStatus('保存済み', 'saved')
        return true
      }
      const body = JSON.stringify(deltaEnabled ? { revision, changes: patch } : local)
      const response = await writeBoard(body)
      if (response.status === 409) {
        if (deltaEnabled && retryConflict) {
          const before = revision
          const result = await importRemote()
          if (!result && conflict) return false
          if (revision > before) return persist(changes, false)
        }
        conflict = true
        showStatus('別の編集と競合しました。再読み込みが必要です', 'error', () => location.reload())
        return false
      }
      if (response.status === 413) {
        showStatus('ボードが保存上限を超えています', 'error')
        return false
      }
      if (!response.ok) throw new Error('Could not save board')
      const saved = await response.json()
      base = deltaEnabled ? applyBoardDelta(base, { from: revision, revision: saved.revision, changes: JSON.parse(body).changes })
        : JSON.parse(body)
      revision = saved.revision
      base.revision = revision
      savedChanges = savingChanges
      showUndo()
      if (changes === savedChanges) showStatus('保存済み', 'saved')
      return true
    } catch {
      showStatus('ボードを保存できませんでした', 'error', save)
      return false
    }
  }

  function localSnapshot() {
    return {
      version: initial.version, revision, drawing: store.getSnapshot(),
      objects: initial.objects, views: initial.views, chats: initial.chats, memory: initial.memory,
    }
  }

  function showUndo() {
    undo.hidden = !toolChange?.undo || toolChange.revision !== revision
    undo.disabled = changes !== savedChanges || Boolean(inFlight) || Boolean(syncing)
  }

  function syncToolEdit() {
    if (syncing || toolRevision <= revision) return
    syncing = drainToolEdits().finally(() => {
      syncing = undefined
      showUndo()
      if (!conflict && changes !== savedChanges) scheduleSave()
    })
  }

  async function drainToolEdits() {
    while (toolRevision > revision) {
      if (!await readToolEdit()) return false
    }
    return true
  }

  async function readToolEdit() {
    clearTimeout(timer)
    if (inFlight) await inFlight
    if (toolRevision <= revision) return true
    try {
      return await importRemote()
    } catch {
      showStatus('ボードの更新を読み込めませんでした', 'error', syncToolEdit)
      return false
    }
  }

  async function importRemote() {
    let incremental = deltaEnabled
    let response = await readBoard(incremental ? revision : undefined)
    if (incremental && response.status === 409) {
      incremental = false
      response = await readBoard()
    }
    if (!response.ok) throw new Error('Board sync unavailable')
    if (!guest && response.headers.get('X-Mindplane-Board-Epoch') !== boardEpoch) {
      boardReplaced()
      return false
    }
    const data = await response.json()
    const remote = incremental ? applyBoardDelta(base, data) : data
    if (remote.revision <= revision) return false
    const merged = mergeToolEdit(base, localSnapshot(), remote, guest, incremental)
    if (!merged) {
      conflict = true
      showStatus('別の編集と競合しました。再読み込みが必要です', 'error', () => location.reload())
      return false
    }
    applyToolEdit(store, initial, merged)
    revision = remote.revision
    base = remote
    conflict = false
    syncCharts()
    syncFrames()
    syncAttachments()
    context.scheduleRefresh()
    chatUI.sync()
    if (!guest) {
      const state = document.querySelector('#ai-board-status')
      state.hidden = remoteKind !== 'tool'
      state.textContent = toolChange?.undo ? 'AI 編集を反映しました' : 'AI 編集を元に戻しました'
    }
    if (changes === savedChanges) showStatus(viewer ? '閲覧中' : '保存済み', 'saved')
    return true
  }

  async function flush() {
    if (syncing && !await syncing) return false
    while (changes !== savedChanges) {
      clearTimeout(timer)
      if (!await save()) return false
    }
    return !conflict
  }

  function scheduleSave() {
    clearTimeout(timer)
    timer = setTimeout(save, 350)
  }

  function changed() {
    if (viewer) return
    context.scheduleRefresh()
    changes++
    showUndo()
    if (conflict) return
    if (!inFlight) showStatus('未保存の変更', 'pending')
    scheduleSave()
  }

  store.listen(changed, { source: 'user' })
  const cards = canvasCards(editor, document.querySelector('#cards'))
  const lasso = viewer ? null : setupContextLasso(editor, store, cards, initial)
  const context = setupContext(initial, store, editor, changed, Boolean(guest), lasso)
  const presence = setupPresence(editor, guest, boardEpoch, cards.scheduleLayout)
  setNarrationRenderer(presence.setNarrationStrokes)
  const { sync: syncCharts, fromAnswer } = setupCharts(initial.objects, cards, changed, viewer)
  const syncFrames = setupFrames(initial.objects, cards, changed, viewer)
  const syncAttachments = setupAttachments({
    objects: initial.objects, cards, changed, readOnly: viewer, editable: () => !editor.readonly && !conflict,
    fits(id, object) {
      const snapshot = localSnapshot()
      snapshot.objects = { ...snapshot.objects, [id]: object }
      const encoded = JSON.stringify(snapshot).replace(/[<>&\u2028\u2029]/g, (character) =>
        `\\u${character.charCodeAt(0).toString(16).padStart(4, '0')}`)
      return new TextEncoder().encode(encoded).byteLength + 16 <= maxSnapshotBytes
    },
  })
  const extract = viewer ? undefined : {
    text(text) {
      if (editor.readonly) return
      const id = `shape:${crypto.randomUUID()}`
      const width = 340
      store.put({
        id, typeName: 'shape', type: 'text', ...cards.centered(width, 120), rot: 0, z: store.maxZ() + 1,
        props: { text, w: width, autosize: false, font: 'sans', color: 'black', size: 'm', scale: 1 },
      }, 'user')
      editor.setTool('select')
      editor.setSelection([id])
    },
    diagram(source) {
      if (!editor.readonly) fromAnswer(source)
    },
  }
  const provider = await loadingProvider
  if (guest) {
    showGuestMode(guest)
    chatUI = setupGuestChats(initial, cards, context, guest, provider, flush, extract)
    function watchHTTPS() {
      const guestEvents = new EventSource(boardPath('/api/guest/events'))
      guestEvents.addEventListener('message', (event) => receiveRevision(Number(event.data), 'guest'))
      guestEvents.addEventListener('error', async () => {
        try {
          const response = await fetch(boardPath('/api/guest/session'), { cache: 'no-store' })
          if (response.status === 401) {
            guestEvents.close()
            location.reload()
          }
        } catch {
          // EventSource reconnects when the host becomes reachable again.
        }
      })
    }
    if (guest.prefix) {
      watchNativeGuest(guest, (incoming) => receiveRevision(incoming, 'guest'), () => {
        context.stopLasso()
        stopPlayback()
        presence.stop()
        editor.setReadonly(true)
        showStatus('ゲスト参加が終了しました', 'error', () => location.assign('/'))
      }, (connected) => {
        editor.setReadonly(!connected)
        const label = document.querySelector('#guest-status')
        label.textContent = connected ? '自分の AI で参加中 · 会話はホストに保存' : 'ホストへの再接続を待っています'
      })
    } else if (guest.peer?.active) {
      guest.peer.subscribe((revision) => receiveRevision(revision, 'guest'))
      guest.peer.onClose(() => {
        if (guest.relay) {
          context.stopLasso()
          stopPlayback()
          presence.stop()
          editor.setReadonly(true)
          showStatus('ゲスト接続が切れました', 'error', () => location.reload())
        } else {
          watchHTTPS()
        }
      })
    } else {
      watchHTTPS()
    }
  } else {
    chatUI = setupChats(initial.chats, initial.views, cards, context, changed, flush, provider, extract, { boardEpoch, boardReplaced })
    setupSharing((incoming) => receiveRevision(incoming, 'canvas'), deltaEnabled)
    setupBoards(flush)
    document.querySelector('#download-board').href = boardPath('/api/board/archive')
    setupJoinAI(flush)
    setupProviders(flush)
    setupDiagnostics(flush, () => revision)
    setupReleases(flush)
    setupNativeReleases(flush)
  }

  function receiveRevision(incoming, kind) {
    if (Number.isSafeInteger(incoming) && incoming >= toolRevision && incoming > revision) {
      toolRevision = incoming
      remoteKind = kind
      syncToolEdit()
    }
  }
  if (!guest && provider.boardTools) {
    const captured = new Set()
    async function sendCapture(ticket) {
      if (captured.has(ticket.id)) return
      if (syncing && !await syncing) return
      if (revision < ticket.revision) return
      captured.add(ticket.id)
      try {
        const blob = await captureViewport(document.querySelector('#surface'))
        if (blob) {
          await fetch(boardPath(`/api/board-tools/captures/${encodeURIComponent(ticket.id)}`), {
            method: 'POST', headers: { 'Content-Type': 'image/png', 'X-Mindplane-Revision': revision }, body: blob,
          })
        }
      } catch {
        captured.delete(ticket.id)
      }
    }

    const toolEvents = new EventSource(boardPath('/api/board-tools/events'))
    toolEvents.addEventListener('message', (event) => {
      let state
      try {
        state = JSON.parse(event.data)
      } catch {
        return
      }
      presence.setAIStrokes(state.strokes)
      if (state.change && state.change.revision >= toolRevision) {
        toolChange = state.change
        receiveRevision(state.change.revision, 'tool')
        showUndo()
      }
      const activeCaptures = new Set((state.captures ?? []).map((ticket) => ticket.id))
      for (const id of captured) {
        if (!activeCaptures.has(id)) captured.delete(id)
      }
      for (const ticket of state.captures ?? []) sendCapture(ticket)
    })
    toolEvents.addEventListener('error', () => presence.setAIStrokes([]))
    undo.addEventListener('click', async () => {
      if (undo.disabled || undo.hidden) return
      undo.disabled = true
      try {
        const response = await fetch(boardPath('/api/board-tools/undo'), {
          method: 'POST', headers: { 'Content-Type': 'application/json' }, body: JSON.stringify({ revision }),
        })
        if (!response.ok) throw new Error('Undo unavailable')
        toolChange = await response.json()
        receiveRevision(toolChange.revision, 'tool')
      } catch {
        showStatus('AI 編集を元に戻せませんでした', 'error')
        showUndo()
      }
    })
  }
  cards.fit()
  const insert = document.querySelector('#canvas-insert')
  const addChat = document.querySelector('#add-canvas-chat')
  canvasTools.dataset.viewer = String(viewer)
  insert.hidden = viewer
  setupDisclosure(insert)
  // Keep insert controls from acting on a replaced or disconnected board.
  insert.addEventListener('click', (event) => {
    if (editor.readonly && event.target.closest('button')) event.stopPropagation()
  }, { capture: true })
  if (chatUI.addToCanvas) {
    addChat.hidden = false
    addChat.addEventListener('click', async () => {
      if (editor.readonly || addChat.disabled) return
      addChat.disabled = true
      try {
        await chatUI.addToCanvas()
      } finally {
        addChat.disabled = false
      }
    })
  }
  document.querySelector('#zoom-to-content').addEventListener('click', cards.fit)
  canvasTools.hidden = false
  const settings = document.querySelector('#settings-menu')
  settings.hidden = Boolean(guest && !guest.shareDiscussion)
  if (guest) settings.querySelector('summary').textContent = 'ボード'
  setupDisclosure(settings)
  document.querySelector('.actions').hidden = false

  window.addEventListener('beforeunload', (event) => {
    if (changes !== savedChanges) event.preventDefault()
  })
}

async function start() {
  const invited = new URL(location.href).searchParams.get('my-ai')
  try {
    if (invited) await authenticateOwner()
    const guest = invited ? await nativeGuestSession(invited) : await guestSession()
    if (!guest) await authenticateOwner()
    await openBoard(guest)
  } catch (error) {
    showStatus(error.message || '接続できませんでした', 'error', invited ? () => location.assign('/') : start)
  }
}

start()
