import { boardPath } from '../board/path.js'

const roles = { owner: 'ホスト', editor: '編集ゲスト', viewer: '閲覧ゲスト', 'host-ai': 'ホスト AI', 'guest-ai': 'ゲスト AI' }

function roundedPoint(point) {
  return { x: Math.round(point.x * 10) / 10, y: Math.round(point.y * 10) / 10 }
}

function latestStroke(editor, viewerStroke) {
  const stroke = viewerStroke ?? editor.getScribbles().at(-1)
  if (!stroke?.opacity) return undefined
  const stride = Math.max(1, Math.ceil((stroke.points.length - 1) / 79))
  const points = stroke.points.filter((_, index) =>
    index === stroke.points.length - 1 || index % stride === 0,
  )
  return { points: points.map(roundedPoint), opacity: stroke.opacity }
}

export function setupPresence(editor, guest, boardEpoch, layoutCards) {
  const surface = document.querySelector('#surface')
  const board = document.querySelector('#board')
  const layer = document.createElement('div')
  layer.className = 'shared-pointers'
  layer.setAttribute('aria-hidden', 'true')
  surface.append(layer)
  const viewerButton = document.querySelector('#guest-laser')
  const tab = guest ? undefined : crypto.randomUUID()
  const cursors = new Map()
  let pointer, viewerStroke, drawing
  let remoteStrokes = [], aiStrokes = [], spokenStrokes = []
  let timer, expiry
  let disabled = false

  function drawStrokes() {
    editor.setRemoteScribbles([...aiStrokes, ...remoteStrokes, ...spokenStrokes, ...(viewerStroke ? [viewerStroke] : [])])
    layoutCards()
  }

  function positionCursors() {
    for (const [node, point] of cursors.values()) {
      const { x, y } = editor.pageToScreen(point.x, point.y)
      node.style.transform = `translate(${x}px, ${y}px)`
    }
  }

  function display(peers) {
    const present = new Set()
    for (const { id, role, cursor } of peers) {
      if (!cursor || !Object.hasOwn(roles, role)) continue
      present.add(id)
      let node = cursors.get(id)?.[0]
      if (!node) {
        node = document.createElement('span')
        node.className = 'shared-pointer'
        node.dataset.role = role
        node.textContent = roles[role]
        layer.append(node)
      }
      cursors.set(id, [node, cursor])
    }
    for (const [id, [node]] of cursors) {
      if (present.has(id)) continue
      node.remove()
      cursors.delete(id)
    }
    positionCursors()
    const strokes = peers.flatMap(({ stroke }) => stroke ? [stroke] : [])
    if (remoteStrokes.length || strokes.length) {
      remoteStrokes = strokes
      drawStrokes()
    }
  }

  function pagePoint(screen) {
    const rect = board.getBoundingClientRect()
    return editor.screenToPage(screen.clientX - rect.left, screen.clientY - rect.top)
  }

  surface.addEventListener('pointermove', (event) => {
    if (!event.isPrimary) return
    pointer = { clientX: event.clientX, clientY: event.clientY }
    if (drawing === event.pointerId) {
      viewerStroke.points.push(pagePoint(pointer))
      if (viewerStroke.points.length > 220) viewerStroke.points.shift()
      drawStrokes()
    }
  })
  const clearPointer = () => { pointer = undefined }
  surface.addEventListener('pointerleave', clearPointer)
  surface.addEventListener('pointercancel', clearPointer)
  window.addEventListener('blur', clearPointer)
  document.addEventListener('visibilitychange', () => {
    if (document.hidden) {
      clearPointer()
      display([])
    }
  })
  editor.on('camera', positionCursors)

  if (guest?.role === 'viewer') {
    viewerButton.hidden = false
    viewerButton.addEventListener('click', () => {
      const enabled = viewerButton.getAttribute('aria-pressed') === 'false'
      viewerButton.setAttribute('aria-pressed', enabled)
      board.style.cursor = enabled ? 'crosshair' : ''
    })
    board.addEventListener('pointerdown', (event) => {
      if (disabled || !event.isPrimary || event.button !== 0 || viewerButton.getAttribute('aria-pressed') !== 'true') return
      if (event.target !== editor.canvas && event.target !== editor.overlay && event.target !== board) return
      drawing = event.pointerId
      board.setPointerCapture(event.pointerId)
      viewerStroke = { points: [pagePoint(event)], opacity: 1 }
      drawStrokes()
    })
    const finish = (event) => {
      if (drawing !== event.pointerId) return
      drawing = undefined
      if (event.pointerType !== 'mouse') clearPointer()
      const stroke = viewerStroke
      const started = performance.now()
      function fade(now) {
        if (stroke !== viewerStroke) return
        stroke.opacity = Math.max(0, 1 - Math.max(0, now - started - 250) / 850)
        if (stroke.opacity) requestAnimationFrame(fade)
        else viewerStroke = undefined
        drawStrokes()
      }
      requestAnimationFrame(fade)
    }
    board.addEventListener('pointerup', finish)
    board.addEventListener('lostpointercapture', finish)
  }

  async function exchange() {
    if (disabled) return
    let interval = guest ? 125 : 1300
    try {
      const input = {
        tab,
        cursor: pointer && roundedPoint(pagePoint(pointer)),
        stroke: document.hidden ? undefined : latestStroke(editor, viewerStroke),
      }
      let response
      if (guest?.peer?.active) {
        response = await guest.peer.request('presence', input)
      } else if (guest?.relay) {
        stop()
        return
      } else {
        const path = guest?.prefix ? `${guest.prefix}/api/presence` : boardPath(guest ? '/api/guest/presence' : '/api/share/presence')
        const headers = { 'Content-Type': 'application/json' }
        if (tab) headers['X-Mindplane-Board-Epoch'] = boardEpoch
        response = await fetch(path, {
          method: 'POST', headers, body: JSON.stringify(input), signal: AbortSignal.timeout(3500),
        })
      }
      if ([401, 404, 412].includes(response.status)) {
        stop()
        return
      }
      if (response.ok) {
        const { peers, active } = await response.json()
        if (active) interval = 125
        if (!disabled && !document.hidden) {
          display(peers)
          clearTimeout(expiry)
          expiry = setTimeout(() => display([]), 1450)
        }
      }
    } catch {
      // The last known pointers expire while the board reconnects.
    } finally {
      if (!disabled) timer = setTimeout(exchange, document.hidden ? 700 : interval)
    }
  }

  function stop() {
    disabled = true
    clearTimeout(timer)
    clearTimeout(expiry)
    display([])
    viewerButton.hidden = true
    board.style.cursor = ''
  }

  exchange()
  return {
    stop,
    setAIStrokes(strokes) {
      aiStrokes = strokes ?? []
      drawStrokes()
    },
    setNarrationStrokes(strokes) {
      spokenStrokes = strokes
      drawStrokes()
    },
  }
}
