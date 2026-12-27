import { addCardResize } from './card-resize.js'

const minZoom = .05
const maxPosition = 1e7

export function canvasCards(editor, layer) {
  const cards = new Map()
  let frame
  const ink = document.createElement('canvas')
  ink.className = 'card-ink'
  ink.setAttribute('aria-hidden', 'true')
  const context = ink.getContext('2d')
  layer.append(ink)

  function updatePosition(card) {
    const zoom = editor.camera.z
    const position = card.preview ?? card.position
    const point = editor.pageToScreen(position.x, position.y)
    const width = card.element.offsetWidth
    const height = card.element.offsetHeight
    const visible = point.x < layer.clientWidth && point.y < layer.clientHeight &&
      point.x + width * zoom > 0 && point.y + height * zoom > 0
    card.element.style.visibility = visible ? '' : 'hidden'
    if (visible) {
      card.element.style.transform = `translate(${point.x}px, ${point.y}px) scale(${zoom})`
    }
    if (visible !== card.visible) {
      card.visible = visible
      card.onVisibility?.(visible)
    }
    card.onLayout?.(visible, width * zoom)
  }

  function scheduleLayout() {
    if (frame !== undefined) return
    frame = requestAnimationFrame(() => {
      frame = undefined
      for (const card of cards.values()) updatePosition(card)
      renderInk()
    })
  }

  function renderInk() {
    const diagrams = [...cards.values()].filter(({ element }) =>
      element.classList.contains('chart-card') && element.style.visibility !== 'hidden')
    ink.hidden = diagrams.length === 0
    if (ink.hidden) return

    const { w, h } = editor.viewSize()
    const dpr = Math.min(2, window.devicePixelRatio || 1)
    const width = Math.round(w * dpr)
    const height = Math.round(h * dpr)
    if (ink.width !== width) ink.width = width
    if (ink.height !== height) ink.height = height

    const zoom = editor.camera.z
    context.clearRect(0, 0, width, height)
    context.save()
    context.scale(dpr, dpr)
    context.beginPath()
    for (const { position, element } of diagrams) {
      const body = element.querySelector('.diagram-body')
      const start = editor.pageToScreen(position.x, position.y)
      context.rect(start.x + body.offsetLeft * zoom, start.y + body.offsetTop * zoom,
        body.offsetWidth * zoom, body.offsetHeight * zoom)
    }
    context.clip()
    // Draw only the ink that overlaps a chart. The original canvas still
    // owns the document, selection, pointer input and drawing history.
    editor.renderScene(context, editor.camera, w, h, { dpr, background: false, hideEditing: true })
    if (editor.overlay.width && editor.overlay.height) {
      context.drawImage(editor.overlay, 0, 0, width, height)
    }
    context.restore()
  }

  function fromScreen(x, y) {
    const rect = layer.getBoundingClientRect()
    return editor.screenToPage(x - rect.left, y - rect.top)
  }

  function mount(id, element, position, handle, savePosition, { onVisibility, onLayout, resize } = {}) {
    const card = { element, position, onVisibility, onLayout }
    cards.set(id, card)
    layer.append(element)
    if (resize) addCardResize(card, { ...resize, save: savePosition }, {
      fromScreen, clampPosition, canEdit: () => !editor.readonly,
      preview(position) {
        card.preview = position
        updatePosition(card)
        scheduleLayout()
      },
    })
    updatePosition(card)
    scheduleLayout()
    if (!handle) return

    let drag
    handle.addEventListener('pointerdown', (event) => {
      if (event.button !== 0 || !event.isPrimary) return
      const start = fromScreen(event.clientX, event.clientY)
      drag = { pointer: event.pointerId, start, x: position.x, y: position.y }
      handle.setPointerCapture(event.pointerId)
    })
    handle.addEventListener('pointermove', (event) => {
      if (drag?.pointer !== event.pointerId) return
      const point = fromScreen(event.clientX, event.clientY)
      position.x = clampPosition(drag.x + point.x - drag.start.x)
      position.y = clampPosition(drag.y + point.y - drag.start.y)
      updatePosition(card)
      scheduleLayout()
    })
    function finish(event, cancel) {
      if (drag?.pointer !== event.pointerId) return
      const previous = drag
      drag = undefined
      if (cancel) {
        position.x = previous.x
        position.y = previous.y
        updatePosition(card)
        scheduleLayout()
      } else if (position.x !== previous.x || position.y !== previous.y) {
        savePosition()
      }
    }
    handle.addEventListener('pointerup', (event) => finish(event, false))
    handle.addEventListener('pointercancel', (event) => finish(event, true))
    handle.addEventListener('lostpointercapture', (event) => finish(event, true))
    handle.addEventListener('keydown', (event) => {
      const delta = { ArrowLeft: [-12, 0], ArrowRight: [12, 0], ArrowUp: [0, -12], ArrowDown: [0, 12] }[event.key]
      if (!delta) return
      event.preventDefault()
      position.x = clampPosition(position.x + delta[0])
      position.y = clampPosition(position.y + delta[1])
      updatePosition(card)
      scheduleLayout()
      savePosition()
    })
  }

  function remove(id) {
    cards.get(id)?.element.remove()
    cards.delete(id)
    scheduleLayout()
  }

  function fit() {
    const bounds = editor.contentBounds()
    let left = bounds?.x ?? Infinity
    let top = bounds?.y ?? Infinity
    let right = bounds ? bounds.x + bounds.w : -Infinity
    let bottom = bounds ? bounds.y + bounds.h : -Infinity
    for (const { element, position } of cards.values()) {
      left = Math.min(left, position.x)
      top = Math.min(top, position.y)
      right = Math.max(right, position.x + element.offsetWidth)
      bottom = Math.max(bottom, position.y + element.offsetHeight)
    }
    if (!Number.isFinite(left)) return
    const { w, h } = editor.viewSize()
    const margin = Math.min(w, h) * .12
    const zoom = Math.max(minZoom, Math.min(1, (w - 2 * margin) / Math.max(1, right - left),
      (h - 2 * margin) / Math.max(1, bottom - top)))
    editor.setCamera({ z: zoom, x: w / (2 * zoom) - (left + right) / 2, y: h / (2 * zoom) - (top + bottom) / 2 })
  }

  function centered(width, height) {
    const { w, h } = editor.viewSize()
    const center = editor.screenToPage(w / 2, h / 2)
    return { x: center.x - width / 2, y: center.y - height / 2 }
  }

  function itemBounds() {
    return [...cards].filter(([, card]) => card.visible).map(([id, card]) => ({
      id, bounds: { x: card.position.x, y: card.position.y, w: card.element.offsetWidth, h: card.element.offsetHeight },
    }))
  }

  function clampPosition(value) {
    return Math.max(-maxPosition, Math.min(maxPosition, value))
  }

  for (const event of ['camera', 'change', 'edit', 'scribbles', 'selection', 'theme']) {
    editor.on(event, scheduleLayout)
  }
  function syncTool() {
    layer.dataset.drawThrough = editor.tool !== 'select'
    scheduleLayout()
  }
  editor.on('tool', syncTool)
  syncTool()
  new ResizeObserver(scheduleLayout).observe(layer)
  return { mount, remove, fit, centered, fromScreen, scheduleLayout, itemBounds }
}
