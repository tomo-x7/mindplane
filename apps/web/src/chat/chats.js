import { connectChats } from './connection.js'
import { dictationButton, playbackButton, stopDictation } from './voice.js'

const chatTransfer = 'application/x-mindplane-chat'

function button(label, onClick) {
  const element = document.createElement('button')
  element.type = 'button'
  element.textContent = label
  element.addEventListener('click', onClick)
  return element
}

export function transcript(userLabel = '自分', extract) {
  const list = document.createElement('ol')
  list.className = 'transcript'
  list.setAttribute('aria-label', '会話履歴')
  let previous = []
  let narration = new Map()
  const draft = messageItem({ role: 'assistant', text: '' }, false)
  draft.classList.add('streaming-message')

  function update(messages, partial, drawings = []) {
    narration = new Map(drawings.map(({ index, cues }) => [index, cues]))
    const pinned = list.scrollHeight - list.clientHeight - list.scrollTop < 55
    if (messages.length < previous.length || (
      previous.length > 0 && previous.at(-1).text !== messages[previous.length - 1]?.text
    )) {
      list.replaceChildren()
      previous = []
    }
    for (let index = previous.length; index < messages.length; index++) {
      const item = messageItem(messages[index], true, userLabel, extract, () => narration.get(index) ?? [])
      list.insertBefore(item, draft.parentNode === list ? draft : null)
    }
    previous = messages
    if (partial) {
      draft.querySelector('p').textContent = partial
      if (draft.parentNode !== list) list.append(draft)
    } else {
      draft.remove()
    }
    if (pinned) list.scrollTop = list.scrollHeight
  }

  return { list, update }
}

function mermaidBlocks(answer) {
  const diagrams = []
  let fence
  for (const line of answer.split('\n')) {
    const match = /^ {0,3}(`{3,}|~{3,})(.*)$/.exec(line)
    if (!fence) {
      if (match) fence = { marker: match[1], diagram: /^mermaid(?:\s|$)/i.test(match[2].trim()), lines: [] }
    } else if (match && match[1].startsWith(fence.marker) && !match[2].trim()) {
      const source = fence.lines.join('\n').trim()
      if (source) diagrams.push(source)
      fence = undefined
    } else if (fence.diagram) {
      fence.lines.push(line)
    }
  }
  return diagrams
}

function messageItem(message, saved = true, userLabel = '自分', extract, drawingCues) {
  const item = document.createElement('li')
  item.dataset.role = message.role
  const author = document.createElement('span')
  author.className = 'author'
  author.textContent = message.role === 'assistant' ? 'AI' : userLabel
  const text = document.createElement('p')
  text.textContent = message.text
  item.append(author, text)
  if (saved && message.role === 'assistant') {
    const actions = document.createElement('div')
    actions.className = 'answer-actions'
    const play = playbackButton(message.text, drawingCues)
    if (play) actions.append(play)
    if (extract && message.text.trim()) {
      actions.append(button('回答を配置', () => extract.text(message.text)))
      const diagrams = mermaidBlocks(message.text)
      for (const [index, source] of diagrams.entries()) {
        const label = diagrams.length === 1 ? 'Mermaid を配置' : `Mermaid ${index + 1} を配置`
        actions.append(button(label, () => extract.diagram(source)))
      }
    }
    if (actions.childElementCount) item.append(actions)
  }
  return item
}

export function composer(provider, send, stop, approve, resumeQueue, steer) {
  const box = document.createElement('div')
  box.className = 'chat-input'
  const status = document.createElement('p')
  status.className = 'provider-status'
  status.setAttribute('role', 'status')
  const form = document.createElement('form')
  form.className = 'chat-composer'
  const input = document.createElement('textarea')
  input.rows = 2
  input.maxLength = 8000
  input.required = true
  input.placeholder = provider.enabled ? 'AI にメッセージを送信' : 'メッセージを記録'
  input.setAttribute('aria-label', input.placeholder)
  const submit = document.createElement('button')
  submit.type = 'submit'
  submit.textContent = provider.enabled ? '送信' : '記録'
  const cancel = button('中断', async () => {
    if (!running || stopping) return
    stopping = true
    cancel.disabled = true
    setSubmitState()
    try {
      await stop(running)
    } catch {
      status.textContent = '中断できませんでした'
      stopping = false
      cancel.disabled = false
      setSubmitState()
    }
  })
  cancel.hidden = true
  const failure = document.createElement('p')
  failure.className = 'chat-error'
  failure.setAttribute('role', 'alert')
  failure.hidden = true
  form.append(input, submit, cancel)
  const voice = dictationButton(input, failure)
  if (voice) form.append(voice)
  const steerButton = button('応答中に追加入力', () => {
    if (running && !steerButton.disabled) sendMessage(running)
  })
  steerButton.hidden = true
  const approvals = document.createElement('section')
  approvals.className = 'chat-approval'
  approvals.hidden = true
  const queue = document.createElement('section')
  queue.className = 'chat-queue'
  queue.setAttribute('aria-label', '送信予約')
  queue.hidden = true
  box.append(status, approvals, queue, form, steerButton, failure)

  let pending = false
  let stopping = false
  let running
  let unconfirmed
  let visibleApproval
  let queuedCount = 0
  let queueKey

  function setSubmitState() {
    submit.disabled = pending || (!provider.enabled && Boolean(running || queuedCount))
    steerButton.disabled = pending || stopping
    submit.textContent = !provider.enabled ? '記録' : running || queuedCount ? '送信予約' : '送信'
  }

  async function changeQueue(control, change) {
    control.disabled = true
    failure.hidden = true
    try {
      await change()
    } catch (error) {
      failure.textContent = error.message
      failure.hidden = false
      control.disabled = false
    }
  }

  function updateQueue(queued, paused) {
    const key = JSON.stringify([paused, ...queued.map(({ id }) => id)])
    if (key === queueKey) return
    queueKey = key
    queue.replaceChildren()
    queue.hidden = queued.length === 0
    if (!queued.length) return
    const list = document.createElement('ol')
    for (const entry of queued) {
      const row = document.createElement('li')
      const text = document.createElement('span')
      text.textContent = entry.text
      const remove = button('予約を取り消す', () => changeQueue(remove, () => stop(entry.id)))
      row.append(text, remove)
      list.append(row)
    }
    queue.append(list)
    if (paused) {
      const resume = button('送信予約を再開', () => changeQueue(resume, resumeQueue))
      queue.append(resume)
    }
  }

  function update(turn, queued = [], paused = false) {
    const active = turn?.status === 'running'
    if (!active || turn.id !== running) stopping = false
    running = active ? turn.id : undefined
    queuedCount = queued.length
    updateQueue(queued, paused)
    setSubmitState()
    cancel.hidden = !active || !provider.cancel
    cancel.disabled = stopping
    steerButton.hidden = !active || !turn?.steer
    const states = {
      running: 'AI 実行中',
      canceled: 'AI の応答を中断しました',
      interrupted: 'サーバー再起動時に実行を終了しました',
      failed: 'AI の応答を取得できませんでした',
    }
    const problems = { save_failed: 'AI の応答を保存できませんでした', login_required: 'AI プロバイダーの認証を更新してください' }
    status.textContent = turn?.approval ? 'オーナーの承認待ち' :
      (problems[turn?.problem] ?? states[turn?.status] ?? (provider.enabled ? `${provider.name} 接続` : 'AI 未接続'))
    if (turn?.approval?.id !== visibleApproval) {
      visibleApproval = turn?.approval?.id
      approvals.replaceChildren()
      approvals.hidden = !turn?.approval
      if (turn?.approval) {
        const title = document.createElement('p')
        title.textContent = turn.approval.title || 'プロバイダーからの許可要求'
        approvals.append(title)
        if (turn.approval.details) {
          const details = document.createElement('pre')
          details.textContent = turn.approval.details
          approvals.append(details)
        }
        for (const option of turn.approval.options) {
          approvals.append(button(option.name || (option.kind === 'allow_once' ? '今回だけ許可' : '拒否'), async () => {
            for (const control of approvals.querySelectorAll('button')) control.disabled = true
            try {
              await approve(turn.id, turn.approval.id, option.optionId)
            } catch (error) {
              failure.textContent = error.message
              failure.hidden = false
              for (const control of approvals.querySelectorAll('button')) control.disabled = false
            }
          }))
        }
      }
    }
  }

  form.addEventListener('submit', async (event) => {
    event.preventDefault()
    if (!submit.disabled) await sendMessage()
  })

  async function sendMessage(turn) {
    const text = input.value.trim()
    if (!text || pending) return
    if (unconfirmed?.text !== text) unconfirmed = { id: crypto.randomUUID(), text }
    pending = true
    setSubmitState()
    failure.hidden = true
    try {
      if (turn) await steer(turn, unconfirmed.id, text)
      else await send(unconfirmed.id, text)
      if (input.value.trim() === text) input.value = ''
      unconfirmed = undefined
    } catch (error) {
      failure.textContent = error instanceof TypeError ? 'サーバーに接続できませんでした' : error.message
      failure.hidden = false
    } finally {
      pending = false
      setSubmitState()
    }
  }
  update()
  return { box, update }
}

export function setupChats(chats, views, cards, context, changed, flush, provider, extract, lifecycle) {
  const sidebar = document.querySelector('#chat-panel')
  const toggle = document.querySelector('#toggle-chats')
  const list = document.querySelector('#chat-list')
  const current = document.querySelector('#current-chat')
  const newForm = document.querySelector('#new-chat-form')
  const newTitle = document.querySelector('#new-chat-title')
  const surface = document.querySelector('#surface')
  const mounted = new Map()
  const runs = new Map()
  let selected
  let sidebarView

  const connection = connectChats(
    (id) => Object.hasOwn(chats, id),
    () => new Set([selected, ...[...mounted.values()].map(({ view }) => view.chatId)].filter(Boolean)),
    (id, state) => {
      const chat = chats[id]
      chat.messages = state.messages
      runs.set(id, state)
      if (selected === id) sidebarView?.()
      for (const { view, update } of mounted.values()) {
        if (view.chatId === id && !view.collapsed) update()
      }
      context.scheduleRefresh()
      cards.scheduleLayout()
    }, '', lifecycle,
  )

  function showSidebar(open) {
    sidebar.hidden = !open
    toggle.setAttribute('aria-expanded', String(open))
    cards.scheduleLayout()
  }

  function renderList() {
    list.replaceChildren()
    for (const chat of Object.values(chats)) {
      const row = document.createElement('li')
      row.draggable = true
      row.addEventListener('dragstart', (event) => {
        event.dataTransfer.effectAllowed = 'copy'
        event.dataTransfer.setData(chatTransfer, chat.id)
      })
      const show = button(chat.title, () => open(chat.id))
      show.className = 'chat-link'
      if (selected === chat.id) show.setAttribute('aria-current', 'true')
      const place = button('配置', () => addView(chat.id, cards.centered(305, 195)))
      place.setAttribute('aria-label', `「${chat.title}」をキャンバスに配置`)
      row.append(show, place)
      list.append(row)
    }
  }

  function addChat(title, source) {
    const id = `chat:${crypto.randomUUID()}`
    const chat = { id, title, messages: [] }
    if (source) {
      chat.sourceChatId = source.id
      chat.messages = structuredClone(source.messages)
      chat.references = structuredClone(source.references ?? []).map((ref) => ({
        ...ref, id: `context:${crypto.randomUUID()}`,
      }))
    }
    chats[id] = chat
    changed()
    open(id)
  }

  function conversation(chat) {
    const history = transcript(chat.guestOwner ? 'ゲスト' : '自分', extract)
    const input = chat.guestOwner ? null : composer(provider, async (id, text) => {
      if (!await flush()) throw new Error('メッセージ送信前にボードを保存できませんでした')
      await connection.submit(chat.id, id, text)
    }, (id) => connection.cancel(chat.id, id), (turn, request, option) => connection.approve(chat.id, turn, request, option),
    () => connection.resumeQueue(chat.id),
    (turn, id, text) => connection.steer(chat.id, turn, id, text))

    function update() {
      const state = runs.get(chat.id)
      history.update(chat.messages, state?.turn?.partial, state?.narrations)
      input?.update(state?.turn, state?.queued, state?.queuePaused)
    }
    update()
    return { history: history.list, input: input?.box, update }
  }

  function open(id, reveal = true) {
    stopDictation()
    selected = id
    if (reveal) showSidebar(true)
    renderList()
    const chat = chats[id]
    const heading = document.createElement('h2')
    heading.textContent = chat.title
    const fork = button('フォーク', () => addChat(`${chat.title.slice(0, 110)} のフォーク`, chat))
    const controls = document.createElement('div')
    controls.className = 'chat-controls'
    controls.append(fork)
    const view = conversation(chat)
    current.replaceChildren(heading, controls)
    if (!chat.guestOwner) current.append(context.panel(chat, { focusQuestion: () => view.input?.querySelector('textarea')?.focus() }))
    else context.stopLasso()
    current.append(view.history)
    if (view.input) current.append(view.input)
    sidebarView = view.update
    connection.refresh(id)
  }

  function mount(view) {
    const chat = chats[view.chatId]
    const card = document.createElement('article')
    card.className = 'canvas-card chat-card'
    const header = document.createElement('header')
    const handle = document.createElement('button')
    handle.type = 'button'
    handle.textContent = chat.title
    handle.className = 'card-title drag-handle'
    handle.title = '移動。矢印キーでも移動できます'
    const openInSidebar = button('開く', () => open(chat.id))
    const collapse = button('', () => {
      stopDictation()
      view.collapsed = !view.collapsed
      refreshCard()
      changed()
    })
    const remove = button('外す', () => {
      cards.remove(view.id)
      mounted.delete(view.id)
      delete views[view.id]
      changed()
    })
    header.append(handle, openInSidebar, collapse, remove)
    const body = document.createElement('div')
    body.className = 'chat-body'
    const content = conversation(chat)
    body.append(content.history)
    if (content.input) body.append(content.input)
    card.append(header, body)

    function refreshCard() {
      collapse.textContent = view.collapsed ? '展開' : '折りたたむ'
      collapse.setAttribute('aria-expanded', String(!view.collapsed))
      body.hidden = view.collapsed
      if (!view.collapsed) {
        content.update()
        connection.refresh(chat.id)
      }
      cards.scheduleLayout()
    }

    mounted.set(view.id, { view, update: content.update, refresh: refreshCard })
    cards.mount(view.id, card, view, handle, changed)
    refreshCard()
  }

  function addView(chatID, position) {
    const id = `view:${crypto.randomUUID()}`
    const view = { id, chatId: chatID, ...position }
    views[id] = view
    mount(view)
    changed()
  }

  newForm.addEventListener('submit', (event) => {
    event.preventDefault()
    const title = newTitle.value.trim()
    if (!title) return
    addChat(title)
    newTitle.value = ''
  })
  toggle.addEventListener('click', () => showSidebar(sidebar.hidden))
  surface.addEventListener('dragover', (event) => {
    if (!event.dataTransfer.types.includes(chatTransfer)) return
    event.preventDefault()
    event.dataTransfer.dropEffect = 'copy'
  }, { capture: true })
  surface.addEventListener('drop', (event) => {
    if (!event.dataTransfer.types.includes(chatTransfer)) return
    event.preventDefault()
    event.stopPropagation()
    const id = event.dataTransfer.getData(chatTransfer)
    if (Object.hasOwn(chats, id)) addView(id, cards.fromScreen(event.clientX, event.clientY))
  }, { capture: true })

  for (const view of Object.values(views)) mount(view)
  const first = Object.values(chats)[0]
  if (first) open(first.id, false)
  renderList()

  return () => {
    for (const id of mounted.keys()) {
      if (Object.hasOwn(views, id)) continue
      cards.remove(id)
      mounted.delete(id)
    }
    for (const view of Object.values(views)) {
      const card = mounted.get(view.id)
      if (card) card.refresh()
      else if (chats[view.chatId]) mount(view)
    }
    renderList()
    if (selected && !chats[selected]) {
      selected = undefined
      sidebarView = undefined
      current.replaceChildren()
    } else {
      sidebarView?.()
    }
  }
}
