import { pageBounds } from '@quickdrawjs/core'

const maxPoints = 512
const maxTargets = 8

function contains(points, point) {
  let inside = false
  for (let index = 0, previous = points.length - 1; index < points.length; previous = index++) {
    const a = points[index]
    const b = points[previous]
    if ((a.y > point.y) !== (b.y > point.y) &&
        point.x < a.x + (b.x - a.x) * (point.y - a.y) / (b.y - a.y)) {
      inside = !inside
    }
  }
  return inside
}

export function setupContextLasso(editor, store, cards, board) {
  const surface = editor.container.parentElement
  const workspace = surface.closest('.workspace')
  const overlay = document.createElement('div')
  overlay.className = 'context-lasso'
  overlay.hidden = true
  const canvas = document.createElement('canvas')
  canvas.setAttribute('aria-hidden', 'true')
  const hint = document.createElement('div')
  hint.className = 'context-lasso-hint'
  const status = document.createElement('span')
  status.setAttribute('role', 'status')
  const cancel = document.createElement('button')
  cancel.type = 'button'
  cancel.textContent = '囲みをやめる'
  hint.append(status, cancel)
  overlay.append(canvas, hint)
  surface.append(overlay)
  const ink = canvas.getContext('2d')
  let session, pointer, points = []

  function draw() {
    const { width, height } = canvas.getBoundingClientRect()
    const scale = Math.min(2, window.devicePixelRatio || 1)
    const pixelWidth = Math.round(width * scale)
    const pixelHeight = Math.round(height * scale)
    if (canvas.width !== pixelWidth) canvas.width = pixelWidth
    if (canvas.height !== pixelHeight) canvas.height = pixelHeight
    ink.setTransform(scale, 0, 0, scale, 0, 0)
    ink.clearRect(0, 0, width, height)
    if (points.length === 0) return

    ink.beginPath()
    for (const point of points) ink.lineTo(point.x, point.y)
    ink.lineJoin = ink.lineCap = 'round'
    ink.strokeStyle = '#126965'
    ink.lineWidth = 2
    ink.stroke()
    if (points.length > 2) {
      ink.closePath()
      ink.fillStyle = '#12696522'
      ink.fill()
    }
  }

  function setEnclosing(active) {
    if (!workspace || workspace.hasAttribute('data-enclosing') === active) return
    workspace.toggleAttribute('data-enclosing', active)
    workspace.dispatchEvent(new Event('chat-context-mode'))
  }

  function stop(restoreFocus = true) {
    const previous = session
    session = pointer = undefined
    points = []
    overlay.hidden = true
    setEnclosing(false)
    if (restoreFocus && previous?.button.isConnected) previous.button.focus()
  }

  function collect(polygon, chatID) {
    const candidates = store.shapes().map((shape) => ({
      kind: 'drawing', targetId: shape.id, bounds: pageBounds(shape),
    }))
    for (const { id, bounds } of cards.itemBounds()) {
      if (board.objects[id]) {
        candidates.push({ kind: 'object', targetId: id, bounds })
      } else {
        const targetId = board.views[id]?.chatId
        if (targetId && targetId !== chatID && board.chats[targetId]) {
          candidates.push({ kind: 'chat', targetId, bounds })
        }
      }
    }
    const seen = new Set()
    const center = polygon.reduce((sum, point) => ({ x: sum.x + point.x / polygon.length, y: sum.y + point.y / polygon.length }), { x: 0, y: 0 })
    const enclosed = []
    for (const { kind, targetId, bounds } of candidates) {
      if (!bounds || seen.has(targetId)) continue
      const point = { x: bounds.x + bounds.w / 2, y: bounds.y + bounds.h / 2 }
      if (!contains(polygon, point)) continue
      enclosed.push({ kind, targetId, distance: Math.hypot(center.x - point.x, center.y - point.y) })
      seen.add(targetId)
    }
    enclosed.sort((a, b) => a.distance - b.distance)
    return {
      targets: enclosed.slice(0, maxTargets).map(({ kind, targetId }) => ({ kind, targetId })),
      limited: enclosed.length > maxTargets,
    }
  }

  function append(event) {
    const rect = canvas.getBoundingClientRect()
    const point = { x: event.clientX - rect.left, y: event.clientY - rect.top }
    const last = points.at(-1)
    if (last && Math.hypot(last.x - point.x, last.y - point.y) < 2) return
    if (points.length >= maxPoints) points = points.filter((_, index) => index % 2 === 0)
    points.push(point)
  }

  canvas.addEventListener('pointerdown', (event) => {
    if (!session || pointer !== undefined || event.button !== 0 || !event.isPrimary ||
        (editor.penMode && event.pointerType === 'touch')) return
    pointer = event.pointerId
    points = []
    canvas.setPointerCapture(pointer)
    append(event)
    draw()
  })
  canvas.addEventListener('pointermove', (event) => {
    if (!session || pointer !== event.pointerId) return
    append(event)
    draw()
  })
  canvas.addEventListener('pointerup', (event) => {
    if (!session || pointer !== event.pointerId) return
    append(event)
    pointer = undefined
    const boardRect = editor.container.getBoundingClientRect()
    const rect = canvas.getBoundingClientRect()
    const polygon = points.map(({ x, y }) => editor.screenToPage(x + rect.left - boardRect.left, y + rect.top - boardRect.top))
    const selected = points.length >= 3 ? collect(polygon, session.chatID) : { targets: [] }
    points = []
    draw()
    if (!selected.targets.length) {
      status.textContent = '囲みの内側に参照対象がありません。もう一度囲んでください。'
      return
    }
    const { finish } = session
    stop(false)
    finish(selected.targets, selected.limited)
  })
  for (const name of ['pointercancel', 'lostpointercapture']) {
    canvas.addEventListener(name, (event) => {
      if (pointer !== event.pointerId) return
      pointer = undefined
      points = []
      draw()
    })
  }
  cancel.addEventListener('click', () => stop())
  document.addEventListener('keydown', (event) => {
    if (!session || event.key !== 'Escape') return
    event.preventDefault()
    stop()
  })
  return {
    start(chatID, button, finish) {
      session = { chatID, button, finish }
      status.textContent = '質問したい対象をペンで囲んでください。'
      overlay.hidden = false
      setEnclosing(true)
      draw()
      cancel.focus({ preventScroll: true })
    },
    stop,
  }
}
