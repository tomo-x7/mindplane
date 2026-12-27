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
