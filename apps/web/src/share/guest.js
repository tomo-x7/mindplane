export async function guestSession() {
  const url = new URL(location.href)
  const fragment = new URLSearchParams(url.hash.slice(1))
  const token = fragment.get('join')
  if (!token && url.searchParams.get('guest') !== '1') return null
  if (token) {
    url.hash = ''
    url.searchParams.set('guest', '1')
    history.replaceState(null, '', url)
    const response = await fetch('/api/guest/join', {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({ token }),
    })
    if (!response.ok) throw new Error('この招待を利用できません。有効な招待リンクで開いてください')
  }
  const response = await fetch('/api/guest/session', { cache: 'no-store' })
  if (!response.ok) throw new Error('ゲスト参加は終了しました')
  return response.json()
}

export function setupGuestChats(board, cards, context, session) {
  const sidebar = document.querySelector('#chat-panel')
  const toggle = document.querySelector('#toggle-chats')
  const list = document.querySelector('#chat-list')
  const current = document.querySelector('#current-chat')
  const gallery = new Set()
  let selected

  document.querySelector('#new-chat-form').hidden = true
  toggle.hidden = !session.shareDiscussion
  toggle.addEventListener('click', () => {
    sidebar.hidden = !sidebar.hidden
    toggle.setAttribute('aria-expanded', String(!sidebar.hidden))
    cards.scheduleLayout()
  })

  function messages(chat) {
    const transcript = document.createElement('ol')
    transcript.className = 'transcript'
    transcript.setAttribute('aria-label', '会話履歴')
    for (const message of chat.messages) {
      const row = document.createElement('li')
      row.dataset.role = message.role
      const author = document.createElement('span')
      author.className = 'author'
      author.textContent = message.role === 'assistant' ? 'AI' : 'オーナー'
      const content = document.createElement('p')
      content.textContent = message.text
      row.append(author, content)
      transcript.append(row)
    }
    return transcript
  }

  function open(id) {
    selected = id
    sidebar.hidden = false
    toggle.setAttribute('aria-expanded', 'true')
    update()
  }

  function update() {
    for (const id of gallery) cards.remove(id)
    gallery.clear()
    list.replaceChildren()
    if (!session.shareDiscussion) return
    for (const chat of Object.values(board.chats)) {
      const row = document.createElement('li')
      const link = document.createElement('button')
      link.type = 'button'
      link.className = 'chat-link'
      link.textContent = chat.title
      link.addEventListener('click', () => open(chat.id))
      if (selected === chat.id) link.setAttribute('aria-current', 'true')
      row.append(link)
      list.append(row)
    }
    for (const view of Object.values(board.views)) {
      const chat = board.chats[view.chatId]
      if (!chat) continue
      const card = document.createElement('article')
      card.className = 'canvas-card chat-card'
      const header = document.createElement('header')
      const title = document.createElement('button')
      title.type = 'button'
      title.className = 'card-title'
      title.textContent = chat.title
      title.addEventListener('click', () => open(chat.id))
      header.append(title)
      card.append(header)
      if (!view.collapsed) {
        const body = document.createElement('div')
        body.className = 'chat-body'
        body.append(messages(chat))
        card.append(body)
      }
      cards.mount(view.id, card, view)
      gallery.add(view.id)
    }
    const conversation = board.chats[selected]
    if (conversation) {
      const title = document.createElement('h2')
      title.textContent = conversation.title
      current.replaceChildren(title, messages(conversation))
    } else {
      current.replaceChildren()
    }
    context.scheduleRefresh()
  }

  update()
  return update
}

export function showGuestMode(session) {
  const status = document.querySelector('#guest-status')
  status.hidden = false
  status.textContent = session.role === 'editor' ? 'ゲスト編集' : 'ゲスト閲覧'
  document.querySelector('#share-board').hidden = true
  document.querySelector('#download-board').hidden = true
  document.querySelector('#edit-memory').hidden = !session.shareDiscussion
  if (session.role === 'viewer') {
    document.querySelector('#add-chart').hidden = true
    document.querySelector('#add-frame').hidden = true
  }
  document.querySelector('#leave-guest').hidden = false
  document.querySelector('#leave-guest').addEventListener('click', async () => {
    try {
      await fetch('/api/guest/session', { method: 'DELETE' })
    } finally {
      const address = new URL(location.href)
      address.searchParams.delete('guest')
      location.replace(address)
    }
  })
}
