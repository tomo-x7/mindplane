const chatTransfer = 'application/x-mindplane-chat'

function button(label, onClick) {
  const element = document.createElement('button')
  element.type = 'button'
  element.textContent = label
  element.addEventListener('click', onClick)
  return element
}

function transcript(messages) {
  const list = document.createElement('ol')
  list.className = 'transcript'
  list.setAttribute('aria-label', '会話履歴')
  for (const message of messages) {
    const item = document.createElement('li')
    item.dataset.role = message.role
    const author = document.createElement('span')
    author.className = 'author'
    author.textContent = message.role === 'assistant' ? 'AI' : '自分'
    const text = document.createElement('p')
    text.textContent = message.text
    item.append(author, text)
    list.append(item)
  }
  return list
}

function composer(onSubmit) {
  const form = document.createElement('form')
  form.className = 'chat-composer'
  const input = document.createElement('textarea')
  input.rows = 2
  input.maxLength = 8000
  input.required = true
  input.placeholder = 'メッセージを記録'
  input.setAttribute('aria-label', input.placeholder)
  const submit = document.createElement('button')
  submit.type = 'submit'
  submit.textContent = '記録'
  form.append(input, submit)
  form.addEventListener('submit', (event) => {
    event.preventDefault()
    const message = input.value.trim()
    if (!message) return
    input.value = ''
    onSubmit(message)
  })
  return form
}

export function setupChats(chats, views, cards, context, changed) {
  const sidebar = document.querySelector('#chat-panel')
  const toggle = document.querySelector('#toggle-chats')
  const list = document.querySelector('#chat-list')
  const current = document.querySelector('#current-chat')
  const newForm = document.querySelector('#new-chat-form')
  const newTitle = document.querySelector('#new-chat-title')
  const surface = document.querySelector('#surface')
  const mounted = new Map()
  let selected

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

  function open(id, reveal = true) {
    selected = id
    if (reveal) showSidebar(true)
    renderList()
    const chat = chats[id]
    const heading = document.createElement('h2')
    heading.textContent = chat.title
    const provider = document.createElement('p')
    provider.className = 'provider-status'
    provider.textContent = 'AI 未接続'
    const fork = button('フォーク', () => addChat(`${chat.title.slice(0, 110)} のフォーク`, chat))
    const controls = document.createElement('div')
    controls.className = 'chat-controls'
    controls.append(provider, fork)
    current.replaceChildren(heading, controls, context.panel(chat), transcript(chat.messages), composer((text) => record(chat, text)))
  }

  function refreshTranscript(container, messages) {
    const old = container.querySelector('.transcript')
    const next = transcript(messages)
    old.replaceWith(next)
    next.scrollTop = next.scrollHeight
  }

  function record(chat, text) {
    chat.messages.push({ role: 'user', text })
    if (selected === chat.id) refreshTranscript(current, chat.messages)
    for (const { card, view } of mounted.values()) {
      if (view.chatId === chat.id && !view.collapsed) refreshTranscript(card, chat.messages)
    }
    cards.scheduleLayout()
    changed()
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
    card.append(header, body)

    function refreshCard() {
      collapse.textContent = view.collapsed ? '展開' : '折りたたむ'
      collapse.setAttribute('aria-expanded', String(!view.collapsed))
      body.hidden = view.collapsed
      if (view.collapsed) {
        body.replaceChildren()
      } else {
        body.replaceChildren(transcript(chat.messages), composer((text) => record(chat, text)))
        const history = body.querySelector('.transcript')
        history.scrollTop = history.scrollHeight
      }
      cards.scheduleLayout()
    }

    mounted.set(view.id, { view, card })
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
}
