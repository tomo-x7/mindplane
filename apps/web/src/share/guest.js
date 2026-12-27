import { connectPeer } from './peer.js'
import { chooseGuestMode } from './join-ai.js'
import { composer, transcript } from '../chat/chats.js'
import { connectChats } from '../chat/connection.js'
import { boardPath } from '../board/path.js'

export async function guestSession() {
  const url = new URL(location.href)
  const fragment = new URLSearchParams(url.hash.slice(1))
  const token = fragment.get('join')
  if (token && fragment.get('ai') === '1') await chooseGuestMode(url)
  if (fragment.has('signal') || url.searchParams.get('guest') === 'relay') {
    return relayedSession(url, fragment, token)
  }
  if (!token && url.searchParams.get('guest') !== '1') return null
  if (token) {
    url.hash = ''
    url.searchParams.set('guest', '1')
    history.replaceState(null, '', url)
    const response = await fetch(boardPath('/api/guest/join'), {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({ token }),
    })
    if (!response.ok) throw new Error('この招待を利用できません。有効な招待リンクで開いてください')
  }
  const response = await fetch(boardPath('/api/guest/session'), { cache: 'no-store' })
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

export function setupGuestChats(board, cards, context, session, provider, flush, extract) {
  const sidebar = document.querySelector('#chat-panel')
  const toggle = document.querySelector('#toggle-chats')
  const list = document.querySelector('#chat-list')
  const current = document.querySelector('#current-chat')
  const form = document.querySelector('#new-chat-form')
  const titleInput = document.querySelector('#new-chat-title')
  const notice = document.createElement('p')
  notice.setAttribute('role', 'alert')
  notice.className = 'chat-error'
  notice.hidden = true
  form.after(notice)
  const gallery = new Map()
  const runs = new Map()
  let selected
  let selectedView

  function writable(chat) {
    return session.prefix && chat.guestOwner === session.id
  }

  function error(text) {
    notice.textContent = text
    notice.hidden = !text
  }

  function apply(id, state) {
    const chat = board.chats[id]
    if (!chat) return
    chat.messages = state.messages
    runs.set(id, state)
    if (selected === id) selectedView?.update()
    for (const card of gallery.values()) if (card.chatId === id) card.conversation?.update()
    context.scheduleRefresh()
    cards.scheduleLayout()
  }

  const connection = session.prefix && connectChats(
    (id) => Boolean(board.chats[id] && writable(board.chats[id])),
    () => new Set([selected, ...Array.from(gallery.values(), ({ chatId }) => chatId)].filter(Boolean)),
    apply, session.prefix,
  )

  async function refresh(id) {
    if (!board.chats[id]) return
    if (writable(board.chats[id])) return connection.refresh(id)
    const payload = { action: 'read', chat: id }
    try {
      const res = session.peer?.active ? await session.peer.request('chat', payload) : session.prefix ?
        await fetch(`${session.prefix}/api/chats/${encodeURIComponent(id)}`, { cache: 'no-store' }) :
        await fetch(boardPath('/api/guest/chat'), {
          method: 'POST', headers: { 'Content-Type': 'application/json' }, body: JSON.stringify(payload),
        })
      if (res.ok) apply(id, await res.json())
    } catch {
      // The next refresh will use the reconnected transport.
    }
  }

  function button(text, click) {
    const button = document.createElement('button')
    button.type = 'button'
    button.textContent = text
    button.addEventListener('click', click)
    return button
  }

  async function contribute(data) {
    error('')
    try {
      if (!await flush()) throw new Error('ボードの変更を保存してから続けてください')
      const res = await fetch(`${session.prefix}/api/contribution`, {
        method: 'POST', headers: { 'Content-Type': 'application/json' }, body: JSON.stringify(data),
      })
      if (!res.ok) throw new Error('ホストのボードに保存できませんでした')
      if (data.action === 'context' && board.chats[data.chat]) {
        const result = await res.json()
        board.chats[data.chat].references = result.references ?? []
        context.scheduleRefresh()
      }
      if (data.action === 'create') {
        board.chats[data.chat] ??= {
          id: data.chat, title: data.title, guestOwner: session.id, messages: [],
        }
        open(data.chat)
      }
      return true
    } catch (failure) {
      error(failure.message)
      return false
    }
  }

  function newChat(title, source) {
    return contribute({ action: 'create', chat: `chat:${crypto.randomUUID()}`, title, source })
  }

  function conversation(chat) {
    const history = transcript(writable(chat) ? '自分' : chat.guestOwner ? 'ゲスト' : 'オーナー', extract)
    const input = writable(chat) ? composer(provider, async (id, text) => {
      if (!await flush()) throw new Error('メッセージ送信前にボードを保存できませんでした')
      await connection.submit(chat.id, id, text)
    }, (id) => connection.cancel(chat.id, id), (turn, request, option) => connection.approve(chat.id, turn, request, option),
    () => connection.resumeQueue(chat.id),
    (turn, id, text) => connection.steer(chat.id, turn, id, text)) : null
    function update() {
      const state = runs.get(chat.id)
      history.update(chat.messages, state?.turn?.partial, state?.narrations)
      input?.update(state?.turn, state?.queued, state?.queuePaused)
    }
    update()
    return { nodes: input ? [history.list, input.box] : [history.list], update }
  }

  function open(id) {
    selected = id
    sidebar.hidden = false
    toggle.setAttribute('aria-expanded', 'true')
    const chat = board.chats[id]
    const heading = document.createElement('h2')
    heading.textContent = chat.title
    current.replaceChildren(heading)
    if (session.prefix) {
      const controls = document.createElement('div')
      controls.className = 'chat-controls'
      controls.append(button('フォーク', () => newChat(`${chat.title.slice(0, 110)} のフォーク`, chat.id)))
      if (writable(chat)) {
        controls.append(button('キャンバスに配置', () => contribute({
          action: 'place', chat: chat.id, ...cards.centered(305, 195),
        })))
      }
      current.append(controls)
    }
    selectedView = conversation(chat)
    if (writable(chat)) {
      current.append(context.panel(chat, {
        save: async (change) => {
          if (!await contribute({ action: 'context', chat: chat.id, ...change })) {
            throw new Error('参照先をホストのボードに保存できませんでした')
          }
        },
        focusQuestion: () => current.querySelector('.chat-composer textarea')?.focus(),
      }))
    } else context.stopLasso()
    current.append(...selectedView.nodes)
    update()
    refresh(id)
  }

  function update() {
    for (const [id, card] of gallery) {
      const layout = board.views[id]
      if (layout && layout.chatId === card.chatId && layout.collapsed === card.collapsed) continue
      cards.remove(id)
      gallery.delete(id)
    }
    list.replaceChildren()
    for (const chat of Object.values(board.chats)) {
      const row = document.createElement('li')
      const link = button(chat.title, () => open(chat.id))
      link.className = 'chat-link'
      if (selected === chat.id) link.setAttribute('aria-current', 'true')
      row.append(link)
      list.append(row)
    }
    for (const layout of Object.values(board.views)) {
      const chat = board.chats[layout.chatId]
      if (!chat) continue
      const existing = gallery.get(layout.id)
      if (existing) {
        Object.assign(existing.layout, layout)
        existing.conversation?.update()
        continue
      }
      const card = document.createElement('article')
      card.className = 'canvas-card chat-card'
      const header = document.createElement('header')
      const name = button(chat.title, () => open(chat.id))
      name.className = 'card-title'
      header.append(name)
      card.append(header)
      let contents
      if (!layout.collapsed) {
        const body = document.createElement('div')
        body.className = 'chat-body'
        contents = conversation(chat)
        body.append(...contents.nodes)
        card.append(body)
      }
      cards.mount(layout.id, card, layout)
      gallery.set(layout.id, { chatId: chat.id, collapsed: layout.collapsed, layout, conversation: contents })
    }
    if (selected && !board.chats[selected]) {
      selected = undefined
      selectedView = undefined
      current.replaceChildren()
    }
    selectedView?.update()
    context.scheduleRefresh()
    cards.scheduleLayout()
  }

  form.hidden = !session.prefix
  toggle.hidden = !(session.prefix || session.shareDiscussion)
  toggle.addEventListener('click', () => {
    sidebar.hidden = !sidebar.hidden
    toggle.setAttribute('aria-expanded', String(!sidebar.hidden))
    cards.scheduleLayout()
  })
  form.addEventListener('submit', async (event) => {
    event.preventDefault()
    const title = titleInput.value.trim()
    if (title && await newChat(title)) titleInput.value = ''
  })
  if (session.shareDiscussion) {
    setInterval(() => {
      const visible = new Set(Array.from(gallery.values(), ({ chatId }) => chatId))
      if (selected && !sidebar.hidden) visible.add(selected)
      for (const id of visible) if (board.chats[id] && !writable(board.chats[id])) refresh(id)
    }, 2500)
  }
  update()
  return update
}

export function showGuestMode(session) {
  const status = document.querySelector('#guest-status')
  status.hidden = false
  const role = session.role === 'editor' ? 'ゲスト編集' : 'ゲスト閲覧'
  status.textContent = session.prefix ? '自分の AI で参加中 · 会話はホストに保存' : session.peer?.active ? `${role} · WebRTC` : role
  session.peer?.onClose(() => { status.textContent = session.relay ? 'WebRTC 接続が終了しました' : `${role} · HTTPS` })
  document.querySelector('#join-ai').hidden = true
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
      if (session.prefix) await fetch(`${session.prefix}/api/session`, { method: 'DELETE' })
      else if (session.peer?.active) await session.peer.request('leave')
      else if (!session.relay) await fetch(boardPath('/api/guest/session'), { method: 'DELETE' })
    } catch {
      // An ended peer already removed the live connection.
    } finally {
      session.peer?.close()
      const address = new URL(location.href)
      if (session.prefix) address.searchParams.delete('my-ai')
      else if (session.relay) sessionStorage.removeItem(savedRelay)
      else address.searchParams.delete('guest')
      location.replace(address)
    }
  })
}
