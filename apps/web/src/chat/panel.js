export function chatButton(label, onClick) {
  const button = document.createElement('button')
  button.type = 'button'
  button.textContent = label
  button.addEventListener('click', onClick)
  return button
}

export function chatDraft(owner) {
  return {
    id: `chat:${crypto.randomUUID()}`, title: '新しいチャット', autoTitle: true, messages: [],
    ...(owner && { guestOwner: owner }),
  }
}

export function setupChatPanel(cards, context, { available = true, create } = {}) {
  const sidebar = document.querySelector('#chat-panel')
  const rail = document.querySelector('#chat-rail')
  const toggle = document.querySelector('#toggle-chats')
  const history = document.querySelector('#chat-history')
  const list = document.querySelector('#chat-list')
  const current = document.querySelector('#current-chat')
  const notice = document.querySelector('#chat-notice')
  const newChat = document.querySelector('#new-chat')
  const inputs = new Map()

  function show(open) {
    if (!available) return
    sidebar.hidden = !open
    toggle.setAttribute('aria-expanded', String(open))
    toggle.title = open ? 'チャットを閉じる' : 'チャットを開く'
    if (!open) {
      history.open = false
      context.stopLasso()
    }
    cards.scheduleLayout()
  }

  function close() {
    show(false)
    toggle.focus()
  }

  rail.hidden = !available
  newChat.hidden = !create
  if (create) newChat.addEventListener('click', () => {
    history.open = false
    create()
  })
  toggle.addEventListener('click', () => show(sidebar.hidden))
  document.querySelector('#close-chats').addEventListener('click', close)
  sidebar.addEventListener('keydown', (event) => {
    if (event.key !== 'Escape' || !history.open) return
    event.stopPropagation()
    history.open = false
    history.querySelector('summary').focus()
  })
  document.addEventListener('pointerdown', (event) => {
    if (!history.contains(event.target)) history.open = false
  })
  show(true)

  function renderHistory(chats, selected, open, customize) {
    list.replaceChildren()
    for (const chat of Object.values(chats)) {
      const row = document.createElement('li')
      const item = chatButton(chat.title, () => {
        history.open = false
        open(chat.id)
        const target = current.querySelector('textarea') ?? current.querySelector('h3')
        if (target) {
          if (target.tagName === 'H3') target.tabIndex = -1
          target.focus()
        }
      })
      item.className = 'chat-link'
      item.title = chat.title
      if (selected === chat.id) item.setAttribute('aria-current', 'true')
      row.append(item)
      customize?.(row, chat)
      list.append(row)
    }
    if (!list.childElementCount) {
      const empty = document.createElement('li')
      empty.textContent = 'チャット履歴はまだありません'
      empty.className = 'empty-chat'
      list.append(empty)
    }
  }

  return {
    current, show, renderHistory,
    get visible() { return !sidebar.hidden },
    notify(message = '') {
      notice.textContent = message
      notice.hidden = !message
    },
    draft(id) {
      if (!inputs.has(id)) inputs.set(id, { text: '' })
      return inputs.get(id)
    },
  }
}
