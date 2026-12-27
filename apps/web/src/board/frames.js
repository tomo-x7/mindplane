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
    if (readOnly) {
      title.readOnly = true
      header.append(title)
    } else {
      header.append(handle, title, remove)
    }
    article.append(header)

    function size({ width, height }) {
      article.style.width = `${width}px`
      article.style.height = `${height}px`
    }

    size(frame)
    cards.mount(frame.id, article, frame, readOnly ? null : handle, changed, {
      resize: readOnly ? null : { label: 'フレーム', minWidth: 120, minHeight: 80, size },
    })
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
        view.size(object)
      }
    }
    cards.scheduleLayout()
  }
  sync()
  return sync
}
