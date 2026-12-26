import { connectPeer } from './peer.js'

export async function guestSession() {
  const url = new URL(location.href)
  const fragment = new URLSearchParams(url.hash.slice(1))
  const token = fragment.get('join')
  if (fragment.has('signal') || url.searchParams.get('guest') === 'relay') {
    return relayedSession(url, fragment, token)
  }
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
  const session = await response.json()
  try {
    session.peer = await connectPeer()
  } catch (error) {
    console.warn('WebRTC:', error.message)
    // The direct HTTPS route is available if ICE cannot establish a path.
  }
  return session
}

const savedRelay = 'mindplane:guest-relay'

async function relayedSession(url, fragment, token) {
  let relay
  let resume = false
  if (token && fragment.has('signal')) {
    relay = { url: fragment.get('signal'), room: fragment.get('room'), token: fragment.get('relay') }
    sessionStorage.removeItem(savedRelay)
    url.hash = ''
    url.searchParams.set('guest', 'relay')
    history.replaceState(null, '', url)
  } else {
    const saved = JSON.parse(sessionStorage.getItem(savedRelay) ?? 'null')
    if (!saved?.relay || !saved?.resume) {
      throw new Error('ゲスト参加は終了しました。新しい招待リンクで開いてください')
    }
    relay = saved.relay
    token = saved.resume
    resume = true
  }
  const peer = await connectPeer(relay)
  if (!peer) throw new Error('WebRTC に対応するブラウザで招待リンクを開いてください')
  try {
    const response = await peer.request(resume ? 'resume' : 'join', { token })
    if (!response.ok) {
      sessionStorage.removeItem(savedRelay)
      throw new Error('招待またはゲストセッションが終了しました')
    }
    const state = await response.json()
    sessionStorage.setItem(savedRelay, JSON.stringify({ relay, resume: state.resume }))
    return { ...state.session, peer, relay: true }
  } catch (error) {
    peer.close()
    throw error
  }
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
  const role = session.role === 'editor' ? 'ゲスト編集' : 'ゲスト閲覧'
  status.textContent = session.peer?.active ? `${role} · WebRTC` : role
  session.peer?.onClose(() => { status.textContent = session.relay ? 'WebRTC 接続が終了しました' : `${role} · HTTPS` })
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
      if (session.peer?.active) await session.peer.request('leave')
      else if (!session.relay) await fetch('/api/guest/session', { method: 'DELETE' })
    } catch {
      // An ended peer already removed the live connection.
    } finally {
      session.peer?.close()
      const address = new URL(location.href)
      if (session.relay) sessionStorage.removeItem(savedRelay)
      else address.searchParams.delete('guest')
      location.replace(address)
    }
  })
}
