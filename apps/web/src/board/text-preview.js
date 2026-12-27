import { attachmentBytes } from './attachment-preview.js'
import { mountPreviewWindow } from './preview-window.js'

const formattedBytes = 64 * 1024
const blockLength = 4096

async function indexBlocks(text, columns, lineHeight, signal) {
  const boundaries = [0]
  const heights = []
  let deadline = performance.now() + 8
  for (let start = 0; start < text.length;) {
    const chunk = text.slice(start, start + blockLength)
    const newline = chunk.lastIndexOf('\n')
    let end = Math.min(start + blockLength, text.length)
    if (end < text.length && newline >= blockLength / 2) end = start + newline + 1
    // Do not split a supplementary character across two DOM text nodes.
    const last = text.charCodeAt(end - 1)
    if (end < text.length && last >= 0xd800 && last <= 0xdbff) end--
    let rows = 0
    let lineWidth = 0
    for (let index = start; index < end; index++) {
      const code = text.charCodeAt(index)
      if (code === 10) {
        rows += Math.max(1, Math.ceil(lineWidth / columns))
        lineWidth = 0
      } else {
        lineWidth += code === 9 ? 4 : code > 0x2ff ? 2 : 1
      }
    }
    if (text.charCodeAt(end - 1) !== 10) rows += Math.max(1, Math.ceil(lineWidth / columns))
    boundaries.push(end)
    heights.push(rows * lineHeight)
    start = end
    if (performance.now() > deadline) {
      await new Promise((resolve) => setTimeout(resolve, 0))
      signal.throwIfAborted()
      deadline = performance.now() + 8
    }
  }
  return { boundaries, heights }
}

function plainText(text) {
  const content = document.createElement('pre')
  // A final newline separates this block from the next. Keep empty rows but
  // avoid a second terminal line when Firefox wraps the next block separately.
  content.textContent = text.endsWith('\n') ? text.slice(0, -1) || '\u00a0' : text
  return content
}

export async function mountTextPreview(file, scroll, signal, position, showNote) {
  const bytes = attachmentBytes(file.data)
  const text = new TextDecoder().decode(bytes).replace(/\r\n?/g, '\n')
  if (bytes.length <= formattedBytes) {
    let content
    if (file.format === 'md') {
      const [{ Marked }, { default: DOMPurify }] = await Promise.all([import('marked'), import('dompurify')])
      signal.throwIfAborted()
      const markdown = new Marked({ renderer: { html: () => '', image: () => '' } })
      content = DOMPurify.sanitize(markdown.parse(text), {
        RETURN_DOM_FRAGMENT: true,
        ALLOWED_TAGS: ['p', 'br', 'strong', 'em', 'del', 'code', 'pre', 'blockquote', 'hr',
          'h1', 'h2', 'h3', 'h4', 'h5', 'h6', 'ul', 'ol', 'li', 'table', 'thead', 'tbody', 'tr', 'th', 'td'],
        ALLOWED_ATTR: ['start'],
        ALLOW_DATA_ATTR: false,
        ALLOW_ARIA_ATTR: false,
      })
    }
    scroll.replaceChildren(content?.hasChildNodes() ? content : plainText(text))
    scroll.scrollTop = position?.inside ?? 0
    return { position: () => ({ index: 0, inside: scroll.scrollTop }) }
  }

  // Index the entire text once and let the browser wrap only a few blocks at a time.
  const measure = plainText('0000000000')
  scroll.replaceChildren(measure)
  const style = getComputedStyle(measure)
  const columns = Math.max(1, Math.floor(measure.clientWidth / (parseFloat(style.fontSize) * 0.62)))
  const lineHeight = measure.offsetHeight
  measure.textContent = 'プレビューを読み込み中'
  const { boundaries, heights } = await indexBlocks(text, columns, lineHeight, signal)
  signal.throwIfAborted()
  if (file.format === 'md') showNote('長い Markdown を原文で表示中')
  return mountPreviewWindow(scroll, Float64Array.from(heights), {
    position,
    mount(element, index) {
      element.append(plainText(text.slice(boundaries[index], boundaries[index + 1])))
    },
  })
}
