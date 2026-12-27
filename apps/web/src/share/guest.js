import { connectPeer } from './peer.js'
import { chooseGuestMode } from './join-ai.js'
import { composer, sizeChatCard, transcript } from '../chat/chats.js'
import { chatButton as button, chatDraft, draggableChat, setupChatDrop, setupChatPanel } from '../chat/panel.js'
import { connectChats } from '../chat/connection.js'
import { stopDictation } from '../chat/voice.js'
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

export function setupGuestChats(board, cards, context, session, provider, flush, extract, lifecycle) {
  const gallery = new Map()
  const runs = new Map()
  let selected
  let selectedView
  let draft
  const creating = new Map()
  const panel = setupChatPanel(cards, context, {
    available: Boolean(session.prefix || session.shareDiscussion),
    create: session.prefix ? () => startDraft(true) : undefined,
  })
  const { current, notify } = panel

  function writable(chat) {
    return session.prefix && chat.guestOwner === session.id
  }

  function apply(id, state) {
    const chat = board.chats[id]
    if (!chat) return
    const wasListed = chat.messages.length > 0
    chat.messages = state.messages
    if (wasListed !== (chat.messages.length > 0)) renderList()
    runs.set(id, state)
    if (selected === id) selectedView?.update()
    for (const card of gallery.values()) if (card.chatId === id) card.conversation?.update()
    context.scheduleRefresh()
    cards.scheduleLayout()
  }

  const connection = session.prefix && connectChats(
    (id) => Boolean(board.chats[id] && writable(board.chats[id])),
    () => new Set([selected, ...Array.from(gallery.values(), ({ chatId }) => chatId)].filter(Boolean)),
    apply, session.prefix, lifecycle,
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

  async function contribute(data) {
    if (!await flush()) throw new Error('ボードの変更を保存してから続けてください')
    const res = await fetch(`${session.prefix}/api/contribution`, {
      method: 'POST', headers: { 'Content-Type': 'application/json' }, body: JSON.stringify(data),
    })
    if (!res.ok) throw new Error('ホストのボードに保存できませんでした')
    if (data.action === 'context' || data.action === 'create') return res.json()
  }

  async function saveChat(chat) {
    if (creating.has(chat.id)) return creating.get(chat.id)
    if (board.chats[chat.id]) {
      if (draft === chat) {
        Object.assign(chat, board.chats[chat.id])
        board.chats[chat.id] = chat
        draft = undefined
      }
      return
    }
    const request = (async () => {
      const result = await contribute({
        action: 'create', chat: chat.id, title: chat.title, autoTitle: chat.autoTitle, source: chat.sourceChatId,
        targets: (chat.references ?? []).map(({ kind, targetId }) => ({ kind, targetId })),
      })
      Object.assign(chat, board.chats[chat.id], { references: result.references ?? [] })
      board.chats[chat.id] = chat
      if (draft === chat) draft = undefined
      renderList()
      context.scheduleRefresh()
    })().finally(() => creating.delete(chat.id))
    creating.set(chat.id, request)
    return request
  }

  async function forkChat(source) {
    const chat = chatDraft(session.id)
    chat.title = `${source.title.slice(0, 110)} のフォーク`
    delete chat.autoTitle
    chat.sourceChatId = source.id
    chat.messages = structuredClone(source.messages)
    await saveChat(chat)
    open(chat.id, true, true)
  }

  async function placeChat(chat, point = cards.centered(305, 195)) {
    await saveChat(chat)
    await contribute({ action: 'place', chat: chat.id, ...point })
  }

  async function runAction(action) {
    notify()
    try {
      await action()
    } catch (error) {
      notify(error.message)
    }
  }

  function conversation(chat, draftInput) {
    const history = transcript(writable(chat) ? '自分' : chat.guestOwner ? 'ゲスト' : 'オーナー', extract)
    const input = writable(chat) ? composer(provider, async (id, text) => {
      if (!board.chats[chat.id] && draft !== chat) throw new Error('このチャットは削除されました')
      await saveChat(chat)
      if (!await flush()) throw new Error('メッセージ送信前にボードを保存できませんでした')
      await connection.submit(chat.id, id, text)
    }, (id) => connection.cancel(chat.id, id), (turn, request, option) => connection.approve(chat.id, turn, request, option),
    () => connection.resumeQueue(chat.id),
    (turn, id, text) => connection.steer(chat.id, turn, id, text), {
      draft: draftInput,
      context: (focusQuestion) => context.panel(chat, {
        focusQuestion,
        onChange: context.scheduleRefresh,
        save: async (change) => {
          if (creating.has(chat.id)) await creating.get(chat.id)
          if (!board.chats[chat.id]) return false
          const result = await contribute({ action: 'context', chat: chat.id, ...change })
          chat.references = result.references ?? []
        },
      }),
    }) : null
    function update() {
      const state = runs.get(chat.id)
      history.update(chat.messages, state?.turn?.partial, state?.narrations)
      input?.update(state?.turn, state?.queued, state?.queuePaused)
    }
    update()
    return { nodes: input ? [history.list, input.box] : [history.list], update }
  }

  function renderList() {
    panel.renderHistory(board.chats, selected, open, {
      draggable: writable,
      remove: (chat) => writable(chat) && (() => runAction(async () => {
        if (!await flush()) throw new Error('ボードの変更を保存してから続けてください')
        await connection.remove(chat.id)
      })),
    })
  }

  function open(id, reveal = true, focus = false) {
    const chat = board.chats[id] ?? (draft?.id === id ? draft : undefined)
    if (!chat) return
    stopDictation()
    context.stopLasso()
    selected = id
    if (reveal) panel.show(true)
    notify()
    const heading = document.createElement('h3')
    if (writable(chat)) draggableChat(heading, chat)
    current.replaceChildren(heading)
    const fork = session.prefix && button('会話を分岐', () => runAction(() => forkChat(chat)))
    if (session.prefix) {
      const controls = document.createElement('div')
      controls.className = 'chat-controls'
      controls.append(fork)
      if (writable(chat)) controls.append(button('キャンバスに配置', () => runAction(() => placeChat(chat))))
      current.append(controls)
    }
    const view = conversation(chat, panel.draft(id))
    current.append(...view.nodes)
    selectedView = { update() {
      if (heading.textContent !== chat.title) heading.textContent = heading.title = chat.title
      heading.draggable = Boolean(writable(chat) && chat.messages.length)
      if (fork) fork.hidden = !chat.messages.length
      view.update()
    } }
    renderList()
    selectedView.update()
    if (board.chats[id]) refresh(id)
    if (focus) current.querySelector('.chat-composer textarea')?.focus()
  }

  function startDraft(focus = false, reveal = true) {
    if (!session.prefix) {
      const empty = document.createElement('p')
      empty.className = 'empty-chat'
      empty.textContent = '共有されたチャットはまだありません'
      current.replaceChildren(empty)
      return
    }
    draft ??= chatDraft(session.id)
    open(draft.id, reveal, focus)
  }

  function update() {
    for (const [id, card] of gallery) {
      const layout = board.views[id]
      if (layout && layout.chatId === card.chatId && layout.collapsed === card.collapsed) continue
      cards.remove(id)
      gallery.delete(id)
    }
    renderList()
    for (const layout of Object.values(board.views)) {
      const chat = board.chats[layout.chatId]
      if (!chat) continue
      const existing = gallery.get(layout.id)
      if (existing) {
        Object.assign(existing.position, { x: layout.x, y: layout.y })
        sizeChatCard(existing.card, layout)
        existing.name.textContent = chat.title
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
      sizeChatCard(card, layout)
      const position = { x: layout.x, y: layout.y }
      cards.mount(layout.id, card, position)
      gallery.set(layout.id, { chatId: chat.id, collapsed: layout.collapsed, position, card, name, conversation: contents })
    }
    if (selected && !board.chats[selected] && draft?.id !== selected) {
      selected = undefined
      selectedView = undefined
      initialChat()
    } else if (!selected && Object.keys(board.chats).length) {
      initialChat()
    }
    selectedView?.update()
    context.scheduleRefresh()
    cards.scheduleLayout()
  }

  function initialChat() {
    const first = Object.values(board.chats).find((chat) => chat.messages.length)
    if (first) open(first.id, false)
    else startDraft(false, false)
  }

  if (session.prefix) setupChatDrop(cards, (id, point) => {
    const chat = Object.hasOwn(board.chats, id) && board.chats[id]
    if (chat?.messages.length && writable(chat)) runAction(() => placeChat(chat, point))
  })

  if (session.shareDiscussion) {
    setInterval(() => {
      const visible = new Set(Array.from(gallery.values(), ({ chatId }) => chatId))
      if (selected && panel.visible) visible.add(selected)
      for (const id of visible) if (board.chats[id] && !writable(board.chats[id])) refresh(id)
    }, 2500)
  }
  initialChat()
  update()
  return {
    sync: update,
    addToCanvas: session.prefix ? async () => {
      startDraft(true)
      const chat = draft
      await runAction(() => placeChat(chat))
    } : undefined,
  }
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
