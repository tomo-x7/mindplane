export async function captureViewport(surface) {
  const rect = surface.getBoundingClientRect()
  const scale = Math.min(1, 1440 / rect.width, 1080 / rect.height)
  const canvas = document.createElement('canvas')
  canvas.width = Math.max(1, Math.floor(rect.width * scale))
  canvas.height = Math.max(1, Math.floor(rect.height * scale))
  const ctx = canvas.getContext('2d')
  ctx.scale(scale, scale)
  ctx.fillStyle = '#fbf9f4'
  ctx.fillRect(0, 0, rect.width, rect.height)

  function area(element) {
    const bounds = element.getBoundingClientRect()
    return [bounds.left - rect.left, bounds.top - rect.top, bounds.width, bounds.height]
  }
  const drawing = surface.querySelector('.qd-canvas')
  if (drawing?.width) ctx.drawImage(drawing, ...area(drawing))

  for (const card of surface.querySelectorAll('.canvas-card')) {
    const [x, y, w, h] = area(card)
    if (card.style.visibility === 'hidden' || x >= rect.width || y >= rect.height || x + w <= 0 || y + h <= 0) continue
    const title = card.querySelector('.card-title')?.textContent ?? card.querySelector('input')?.value ?? ''
    const zoom = card.offsetWidth ? w / card.offsetWidth : 1
    const head = card.querySelector('header')
    if (!card.classList.contains('frame-card')) {
      ctx.fillStyle = '#fff'
      ctx.fillRect(x, y, w, h)
    }
    ctx.strokeStyle = '#87a390'
    ctx.strokeRect(x, y, w, h)
    if (head) {
      ctx.fillStyle = '#eef3eb'
      ctx.fillRect(...area(head))
    }
    ctx.fillStyle = '#253f35'
    ctx.font = `${Math.max(6, 13 * zoom)}px sans-serif`
    ctx.fillText(title, x + 9 * zoom, y + 23 * zoom, Math.max(1, w - 16 * zoom))

    const diagram = card.querySelector('.diagram-body iframe:not([hidden])')
    const svg = diagram?.srcdoc.match(/<svg[\s\S]*<\/svg>/)?.[0]
    if (svg) {
      const image = new Image()
      const url = URL.createObjectURL(new Blob([svg], { type: 'image/svg+xml' }))
      try {
        image.src = url
        await image.decode()
        const [left, top, width, height] = area(diagram)
        const fit = Math.min(width / image.naturalWidth, height / image.naturalHeight, 1)
        if (Number.isFinite(fit) && fit > 0) {
          const iw = image.naturalWidth * fit
          const ih = image.naturalHeight * fit
          ctx.drawImage(image, left + (width - iw) / 2, top + (height - ih) / 2, iw, ih)
        }
      } catch {
        // The board still contains the card title if SVG rasterization fails.
      } finally {
        URL.revokeObjectURL(url)
      }
    }
  }
  const ink = surface.querySelector('.card-ink:not([hidden])')
  if (ink?.width) ctx.drawImage(ink, ...area(ink))
  return new Promise((resolve) => canvas.toBlob(resolve, 'image/png'))
}
