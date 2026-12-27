const handles = [
  ['n', 0, -1], ['ne', 1, -1], ['e', 1, 0], ['se', 1, 1],
  ['s', 0, 1], ['sw', -1, 1], ['w', -1, 0], ['nw', -1, -1],
]
const arrowSteps = { ArrowLeft: [-12, 0], ArrowRight: [12, 0], ArrowUp: [0, -12], ArrowDown: [0, 12] }
const geometry = ['x', 'y', 'width', 'height', 'collapsed']
const maxSize = 4000

export function addCardResize({ element, position }, { label, minWidth, minHeight, size, save },
  { fromScreen, clampPosition, canEdit, preview }) {
  let drag

  function resize(start, xSide, ySide, dx, dy) {
    const next = {}
    function axis(origin, extent, side, delta, min) {
      if (!side || !delta) return
      const dimension = start[extent]
      let length = Math.min(maxSize, Math.max(min, dimension + side * delta))
      if (side < 0) {
        const farEdge = start[origin] + dimension
        const nearEdge = clampPosition(farEdge - length)
        length = farEdge - nearEdge
        if (nearEdge !== start[origin]) next[origin] = nearEdge
      }
      if (length !== dimension) next[extent] = length
    }
    axis('x', 'width', xSide, dx, minWidth)
    if (!start.collapsed) axis('y', 'height', ySide, dy, minHeight)
    return next
  }

  function dimensions() {
    return { ...position, width: position.width ?? element.offsetWidth, height: position.height ?? element.offsetHeight }
  }

  function commit(next) {
    if (!Object.keys(next).length) return
    Object.assign(position, next)
    save()
  }

  for (const [edge, xSide, ySide] of handles) {
    const keyboard = edge === 'se'
    const handle = document.createElement(keyboard ? 'button' : 'div')
    handle.className = 'card-resize-handle'
    handle.dataset.edge = edge
    if (keyboard) {
      handle.type = 'button'
      handle.title = `${label}のサイズを変更。矢印キーでも調整できます`
      handle.setAttribute('aria-label', `${label}のサイズ変更`)
      handle.addEventListener('keydown', (event) => {
        const step = Object.hasOwn(arrowSteps, event.key) && arrowSteps[event.key]
        if (!step || drag || !canEdit()) return
        event.preventDefault()
        commit(resize(dimensions(), xSide, ySide, ...step))
        size(position)
        preview()
      })
    } else {
      handle.setAttribute('aria-hidden', 'true')
    }

    handle.addEventListener('pointerdown', (event) => {
      if (event.button !== 0 || !event.isPrimary || drag || !canEdit()) return
      drag = { handle, pointer: event.pointerId, point: fromScreen(event.clientX, event.clientY),
        start: dimensions(), saved: geometry.map((key) => position[key]), next: {} }
      handle.setPointerCapture(event.pointerId)
    })
    function current(event) {
      return drag?.handle === handle && drag.pointer === event.pointerId
    }
    function canCommit() {
      return canEdit() && geometry.every((key, index) => position[key] === drag.saved[index])
    }
    handle.addEventListener('pointermove', (event) => {
      if (!current(event) || !canCommit()) return
      const point = fromScreen(event.clientX, event.clientY)
      drag.next = resize(drag.start, xSide, ySide, point.x - drag.point.x, point.y - drag.point.y)
      const displayed = { ...position, ...drag.next }
      size(displayed)
      preview(displayed)
    })
    function finish(event, canceled) {
      if (!current(event)) return
      const next = !canceled && canCommit() ? drag.next : {}
      drag = undefined
      commit(next)
      size(position)
      preview()
    }
    handle.addEventListener('pointerup', (event) => finish(event, false))
    handle.addEventListener('pointercancel', (event) => finish(event, true))
    handle.addEventListener('lostpointercapture', (event) => finish(event, true))
    element.append(handle)
  }
}
