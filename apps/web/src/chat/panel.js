import { chatIcon } from './icons.js'

const chatTransfer = 'application/x-mindplane-chat'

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

export function draggableChat(element, chat) {
  element.draggable = true
  element.addEventListener('dragstart', (event) => {
    if (event.target.closest('.chat-history-delete')) {
      event.preventDefault()
      return
    }
    event.dataTransfer.effectAllowed = 'copy'
    event.dataTransfer.setData(chatTransfer, chat.id)
  })
}

export function setupChatDrop(cards, place) {
  const surface = document.querySelector('#surface')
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
    if (id) place(id, cards.fromScreen(event.clientX, event.clientY))
  }, { capture: true })
}

export function setupChatPanel(cards, context, { available = true, create } = {}) {
  const sidebar = document.querySelector('#chat-panel')
  const rail = document.querySelector('#chat-rail')
  const toggle = document.querySelector('#toggle-chats')
  const mobileToggle = document.querySelector('#toggle-mobile-chats')
  const sheet = document.querySelector('#mobile-chat-sheet')
  const workspace = sidebar.parentElement
  const mobile = window.matchMedia('(max-width: 720px), (pointer: coarse) and (max-height: 540px)')
  const viewport = window.visualViewport
  const history = document.querySelector('#chat-history')
  const list = document.querySelector('#chat-list')
  const current = document.querySelector('#current-chat')
  const notice = document.querySelector('#chat-notice')
  const newChat = document.querySelector('#new-chat')
  const inputs = new Map()

  let desktopOpen = available
  let mobileOpen = false

  function updateSheetSize() {
    if (!viewport || !mobileOpen) return
    sheet.style.setProperty('--chat-viewport-top', `${viewport.offsetTop}px`)
    sheet.style.setProperty('--chat-viewport-height', `${viewport.height}px`)
  }

  function renderPanel() {
    if (mobile.matches) {
      if (sidebar.parentElement !== sheet) sheet.append(sidebar)
      sidebar.hidden = !available
      if (mobileOpen && !workspace.hasAttribute('data-enclosing')) {
        updateSheetSize()
        if (!sheet.open) {
          sheet.showModal()
          sidebar.querySelector('#chat-panel-title').focus({ preventScroll: true })
        }
      } else if (sheet.open) {
        sheet.close()
      }
    } else {
      if (sheet.open) sheet.close()
      if (sidebar.parentElement !== workspace) rail.before(sidebar)
      sidebar.hidden = !desktopOpen
    }
    toggle.setAttribute('aria-expanded', String(desktopOpen))
    toggle.title = desktopOpen ? 'チャットを閉じる' : 'チャットを開く'
    mobileToggle.setAttribute('aria-expanded', String(sheet.open))
    cards.scheduleLayout()
  }

  function show(open) {
    if (!available) return
    if (mobile.matches) mobileOpen = open
    else desktopOpen = open
    if (!open) {
      history.open = false
      context.stopLasso()
    }
    renderPanel()
  }

  function close() {
    show(false)
    const trigger = mobile.matches ? mobileToggle : toggle
    trigger.focus({ preventScroll: true })
  }

  rail.hidden = !available
  mobileToggle.hidden = !available
  newChat.hidden = !create
  if (create) newChat.addEventListener('click', () => {
    history.open = false
    create()
  })
  toggle.addEventListener('click', () => show(!desktopOpen))
  mobileToggle.addEventListener('click', () => show(!mobileOpen))
  document.querySelector('#close-chats').addEventListener('click', close)
  sheet.addEventListener('cancel', (event) => {
    event.preventDefault()
    close()
  })
  sidebar.addEventListener('keydown', (event) => {
    if (event.key !== 'Escape' || !history.open) return
    event.preventDefault()
    event.stopPropagation()
    history.open = false
    history.querySelector('summary').focus()
  })
  document.addEventListener('pointerdown', (event) => {
    if (!history.contains(event.target)) history.open = false
  })
  mobile.addEventListener('change', () => {
    history.open = false
    renderPanel()
  })
  workspace.addEventListener('chat-context-mode', renderPanel)
  viewport?.addEventListener('resize', updateSheetSize)
  viewport?.addEventListener('scroll', updateSheetSize)
  renderPanel()

  function renderHistory(chats, selected, open, { draggable, remove } = {}) {
    const focused = list.contains(document.activeElement) && document.activeElement.closest('li')?.dataset.id
    list.replaceChildren()
    for (const chat of Object.values(chats)) {
      if (!chat.messages.length) continue
      const row = document.createElement('li')
      row.dataset.id = chat.id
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
      if (draggable?.(chat)) draggableChat(row, chat)
      const onRemove = remove?.(chat)
      if (onRemove) {
        const trash = chatButton('', async () => {
          if (!window.confirm(`「${chat.title}」の会話とキャンバス上のカードを削除しますか？`)) return
          trash.disabled = true
          try {
            await onRemove()
          } finally {
            trash.disabled = false
          }
        })
        trash.className = 'chat-history-delete'
        chatIcon(trash, 'remove', `「${chat.title}」を削除`, 'チャットを削除')
        row.append(trash)
      }
      list.append(row)
    }
    if (!list.childElementCount) {
      const empty = document.createElement('li')
      empty.textContent = 'チャット履歴はまだありません'
      empty.className = 'empty-chat'
      list.append(empty)
    }
    if (focused && history.open) {
      const row = [...list.children].find((entry) => entry.dataset.id === focused)
      const target = row?.firstElementChild ?? history.querySelector('summary')
      target.focus({ preventScroll: true })
    }
  }

  return {
    current, show, renderHistory,
    get visible() { return mobile.matches ? sheet.open : !sidebar.hidden },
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
