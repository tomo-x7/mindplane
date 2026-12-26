import { createQuickdraw, Store } from '@quickdrawjs/core'
import '@quickdrawjs/core/quickdraw.css'
import './style.css'
import { canvasCards } from './board/canvas-cards.js'
import { setupCharts } from './board/charts.js'
import { setupChats } from './chat/chats.js'
import { loadProvider } from './chat/connection.js'
import { setupContext } from './chat/context.js'
import { setupFrames } from './board/frames.js'

const status = document.querySelector('#status')
const retry = document.querySelector('#retry')
const endpoint = '/api/board'

function showStatus(message, state, retryAction) {
  status.textContent = message
  status.dataset.state = state
  retry.hidden = !retryAction
  retry.onclick = retryAction ?? null
}

async function openBoard() {
  showStatus('ボードを読み込み中', 'pending')
  let initial
  const loadingProvider = loadProvider()
  try {
    const response = await fetch(endpoint, { cache: 'no-store' })
    if (!response.ok) throw new Error('Could not load board')
    initial = await response.json()
  } catch {
    showStatus('ボードを読み込めませんでした', 'error', openBoard)
    return
  }

  const store = new Store()
  store.loadSnapshot(initial.drawing)
  const { editor } = createQuickdraw({
    container: document.querySelector('#board'),
    store,
    grid: 'dots',
  })
  showStatus('保存済み', 'saved')

  let revision = initial.revision
  let changes = 0
  let savedChanges = 0
  let inFlight
  let conflict = false
  let timer

  function save() {
    if (inFlight) return inFlight
    if (conflict) return Promise.resolve(false)
    if (changes === savedChanges) return Promise.resolve(true)
    const savingChanges = changes
    showStatus('保存中', 'pending')
    inFlight = persist(savingChanges).finally(() => {
      inFlight = undefined
      if (!conflict && changes > savingChanges) scheduleSave()
    })
    return inFlight
  }

  async function persist(savingChanges) {
    try {
      const response = await fetch(endpoint, {
        method: 'PUT',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify({
          version: initial.version,
          revision,
          drawing: store.getSnapshot(),
          objects: initial.objects,
          views: initial.views,
          chats: initial.chats,
          memory: initial.memory,
        }),
      })
      if (response.status === 409) {
        conflict = true
        showStatus('別のタブで更新されました。再読み込みが必要です', 'error')
        return false
      }
      if (response.status === 413) {
        showStatus('ボードが保存上限を超えています', 'error')
        return false
      }
      if (!response.ok) throw new Error('Could not save board')
      const saved = await response.json()
      revision = saved.revision
      savedChanges = savingChanges
      if (changes === savedChanges) showStatus('保存済み', 'saved')
      return true
    } catch {
      showStatus('ボードを保存できませんでした', 'error', save)
      return false
    }
  }

  async function flush() {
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
    context.scheduleRefresh()
    changes++
    if (conflict) return
    if (!inFlight) showStatus('未保存の変更', 'pending')
    scheduleSave()
  }

  const context = setupContext(initial, store, editor, changed)
  store.listen(changed, { source: 'user' })
  const cards = canvasCards(editor, document.querySelector('#cards'))
  setupCharts(initial.objects, cards, changed)
  setupFrames(initial.objects, cards, changed)
  setupChats(initial.chats, initial.views, cards, context, changed, flush, await loadingProvider)
  cards.fit()
  document.querySelector('#zoom-to-content').addEventListener('click', cards.fit)
  document.querySelector('.actions').hidden = false

  window.addEventListener('beforeunload', (event) => {
    if (changes !== savedChanges) event.preventDefault()
  })
}

openBoard()
