const initialWidth = 450
const initialHeight = 290

export function setupFrames(objects, cards, changed, readOnly = false) {
  const mounted = new Map()
  function mount(frame) {
    const article = document.createElement('article')
    article.className = 'canvas-card frame-card'
    const header = document.createElement('header')
    const handle = document.createElement('button')
    handle.type = 'button'
    handle.className = 'drag-handle'
    handle.textContent = '移動'
    handle.title = 'フレームを移動。矢印キーでも移動できます'
    const title = document.createElement('input')
    title.value = frame.title
    title.maxLength = 100
    title.setAttribute('aria-label', 'フレーム名')
    title.addEventListener('change', () => {
      const next = title.value.trim()
      if (!next) {
        title.value = frame.title
      } else if (next !== frame.title) {
        frame.title = next
        changed()
      }
    })
    const remove = document.createElement('button')
    remove.type = 'button'
    remove.textContent = 'フレームを削除'
    remove.addEventListener('click', () => {
      cards.remove(frame.id)
      mounted.delete(frame.id)
      delete objects[frame.id]
      changed()
    })
    const resize = document.createElement('button')
    resize.type = 'button'
    resize.className = 'frame-resize'
    resize.textContent = '↘'
    resize.setAttribute('aria-label', 'フレームのサイズ変更')
    resize.title = 'ドラッグまたは矢印キーでサイズ変更'
    if (readOnly) {
      title.readOnly = true
      header.append(title)
      article.append(header)
    } else {
      header.append(handle, title, remove)
      article.append(header, resize)
    }

    function size(width, height) {
      frame.width = Math.max(120, Math.min(4000, width))
      frame.height = Math.max(80, Math.min(4000, height))
      article.style.width = `${frame.width}px`
      article.style.height = `${frame.height}px`
      cards.scheduleLayout()
    }

    let drag
    resize.addEventListener('pointerdown', (event) => {
      if (event.button !== 0 || !event.isPrimary) return
      const point = cards.fromScreen(event.clientX, event.clientY)
      drag = { pointer: event.pointerId, point, width: frame.width, height: frame.height }
      resize.setPointerCapture(event.pointerId)
    })
    resize.addEventListener('pointermove', (event) => {
      if (drag?.pointer !== event.pointerId) return
      const point = cards.fromScreen(event.clientX, event.clientY)
      size(drag.width + point.x - drag.point.x, drag.height + point.y - drag.point.y)
    })
    function finish(event, cancel) {
      if (drag?.pointer !== event.pointerId) return
      const previous = drag
      drag = undefined
      if (cancel) {
        size(previous.width, previous.height)
      } else if (frame.width !== previous.width || frame.height !== previous.height) {
        changed()
      }
    }
    resize.addEventListener('pointerup', (event) => finish(event, false))
    resize.addEventListener('pointercancel', (event) => finish(event, true))
    resize.addEventListener('lostpointercapture', (event) => finish(event, true))
    resize.addEventListener('keydown', (event) => {
      const delta = { ArrowLeft: [-12, 0], ArrowRight: [12, 0], ArrowUp: [0, -12], ArrowDown: [0, 12] }[event.key]
      if (!delta) return
      event.preventDefault()
      size(frame.width + delta[0], frame.height + delta[1])
      changed()
    })

    size(frame.width, frame.height)
    cards.mount(frame.id, article, frame, readOnly ? null : handle, changed)
    mounted.set(frame.id, { frame, title, size })
  }

  document.querySelector('#add-frame').addEventListener('click', () => {
    const id = `frame:${crypto.randomUUID()}`
    const frame = {
      id, type: 'frame', title: 'フレーム', width: initialWidth, height: initialHeight,
      ...cards.centered(initialWidth, initialHeight),
    }
    objects[id] = frame
    mount(frame)
    changed()
  })
  function sync() {
    for (const [id, view] of mounted) {
      if (objects[id] !== view.frame) {
        cards.remove(id)
        mounted.delete(id)
      }
    }
    for (const object of Object.values(objects)) {
      if (object.type !== 'frame') continue
      const view = mounted.get(object.id)
      if (!view) mount(object)
      else {
        if (document.activeElement !== view.title) view.title.value = object.title
        view.size(object.width, object.height)
      }
    }
    cards.scheduleLayout()
  }
  sync()
  return sync
}
