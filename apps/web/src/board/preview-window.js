// Keep scrollTop inside browser layout limits even for files with millions of lines.
const maxTrackHeight = 8_000_000

export function mountPreviewWindow(scroll, sizes, { mount, position, onPosition }) {
  const offsets = new Float64Array(sizes.length + 1)
  const items = new Map()
  const measurements = new Map()
  const track = document.createElement('div')
  track.className = 'attachment-preview-track'
  scroll.dataset.virtual = 'true'
  scroll.replaceChildren(track)
  let frame
  let trackHeight

  function setTrackHeight() {
    for (let index = 0; index < sizes.length; index++) {
      offsets[index + 1] = offsets[index] + sizes[index]
    }
    trackHeight = Math.min(maxTrackHeight, offsets.at(-1))
    track.style.height = `${trackHeight}px`
  }

  function scrollScale() {
    const visible = scroll.clientHeight
    return Math.max(1, (offsets.at(-1) - visible) / Math.max(1, trackHeight - visible))
  }

  function indexAt(y) {
    let low = 0
    let high = sizes.length - 1
    while (low < high) {
      const mid = (low + high) >>> 1
      if (offsets[mid + 1] <= y) low = mid + 1
      else high = mid
    }
    return low
  }

  function getPosition() {
    const y = scroll.scrollTop * scrollScale()
    const index = indexAt(y)
    return { index, inside: y - offsets[index] }
  }

  function setPosition({ index, inside }) {
    if (index >= sizes.length) return
    scroll.scrollTop = (offsets[index] + Math.min(inside, sizes[index] - 1)) / scrollScale()
  }

  function forget(index, item) {
    item.stop?.()
    observer.unobserve(item.element)
    item.element.remove()
    measurements.delete(index)
    items.delete(index)
  }

  function render() {
    frame = undefined
    const height = scroll.clientHeight
    if (!height) return
    if (measurements.size) {
      const anchor = getPosition()
      const atEnd = scroll.scrollTop > 0 && scroll.scrollHeight - scroll.scrollTop - height < 2
      for (const [index, value] of measurements) sizes[index] = value
      measurements.clear()
      setTrackHeight()
      if (atEnd) scroll.scrollTop = trackHeight
      else setPosition(anchor)
    }
    const physicalTop = scroll.scrollTop
    const logicalTop = physicalTop * scrollScale()
    const first = indexAt(Math.max(0, logicalTop - height))
    const last = indexAt(logicalTop + 2 * height)
    for (const [index, item] of items) {
      if (index < first || index > last) forget(index, item)
    }
    for (let index = first; index <= last; index++) {
      let item = items.get(index)
      if (!item) {
        const element = document.createElement('div')
        element.className = 'attachment-preview-item'
        element.dataset.index = index
        // Keep reading and focus order even when a user scrolls backwards.
        let after = track.firstElementChild
        while (after && Number(after.dataset.index) < index) after = after.nextElementSibling
        track.insertBefore(element, after)
        item = { element, stop: mount(element, index, sizes[index]) }
        items.set(index, item)
        observer.observe(element)
      }
      item.element.style.top = `${physicalTop + offsets[index] - logicalTop}px`
    }
    onPosition?.(indexAt(logicalTop))
  }

  function schedule() {
    if (frame === undefined) frame = requestAnimationFrame(render)
  }

  const observer = new ResizeObserver((entries) => {
    for (const { target } of entries) {
      if (target === scroll) continue
      const index = Number(target.dataset.index)
      if (items.get(index)?.element !== target) continue
      const size = target.offsetHeight
      if (size > 0 && size !== sizes[index]) measurements.set(index, size)
    }
    schedule()
  })

  setTrackHeight()
  if (position) setPosition(position)
  observer.observe(scroll)
  scroll.addEventListener('scroll', schedule, { passive: true })
  schedule()

  return {
    position: getPosition,
    destroy() {
      cancelAnimationFrame(frame)
      observer.disconnect()
      scroll.removeEventListener('scroll', schedule)
      for (const [index, item] of items) forget(index, item)
      track.remove()
      delete scroll.dataset.virtual
    },
  }
}
