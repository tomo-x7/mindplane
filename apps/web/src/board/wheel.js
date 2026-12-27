const zoomSpeed = 0.0008
const maxZoomDelta = 120
const linePixels = 16

export function setupBoardWheel(editor) {
  const board = editor.container
  const surface = board.parentElement

  // Capture board gestures before Quickdraw's wheel handler. Attachments keep
  // their native scrolling and Ctrl/Cmd can still zoom the board over a card.
  surface.addEventListener('wheel', (event) => {
    if (editor.readonly) return
    const target = event.target
    const zoom = event.ctrlKey || event.metaKey
    const overPreview = target.closest('.attachment-preview-content')
    const overDrawing = board.contains(target)
    const overCard = target.closest('.canvas-card')
    if (!overDrawing && !overCard) return
    if (!zoom && (overPreview || (!overDrawing && !event.shiftKey && !target.closest('.chart-card')))) return

    event.preventDefault()
    event.stopPropagation()
    const mode = event.deltaMode
    const pixels = (value, extent) => value * (
      mode === WheelEvent.DOM_DELTA_LINE ? linePixels : mode === WheelEvent.DOM_DELTA_PAGE ? extent : 1
    )
    const dx = pixels(event.deltaX, board.clientWidth)
    const dy = pixels(event.deltaY, board.clientHeight)
    if (zoom) {
      if (dy === 0) return
      const rect = board.getBoundingClientRect()
      const delta = Math.max(-maxZoomDelta, Math.min(maxZoomDelta, dy))
      editor.zoomAt(event.clientX - rect.left, event.clientY - rect.top, Math.exp(-delta * zoomSpeed))
    } else if (event.shiftKey) {
      editor.pan(-(Math.abs(dx) > Math.abs(dy) ? dx : dy), 0)
    } else {
      editor.pan(-dx, -dy)
    }
  }, { capture: true, passive: false })
}
