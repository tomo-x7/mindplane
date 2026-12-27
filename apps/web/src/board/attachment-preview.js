const automaticPreviewWidth = 225
const maxTextBytes = 64 * 1024
let pdfQueue = Promise.resolve()

export function attachmentBytes(data) {
  return Uint8Array.from(atob(data), (character) => character.charCodeAt(0))
}

function pdfCover(data, signal) {
  // Rendering can allocate a PDF worker and multiple decoded images per page.
  const render = pdfQueue.then(async () => {
    signal.throwIfAborted()
    const { renderPdfCover } = await import('./pdf-document.js')
    signal.throwIfAborted()
    return renderPdfCover(attachmentBytes(data), signal)
  })
  pdfQueue = render.catch(() => {})
  return render
}

async function renderPreview(file, signal) {
  if (file.format === 'pdf') {
    const { canvas, pageCount } = await pdfCover(file.data, signal)
    return { content: canvas, note: `1ページ目 / 全${pageCount}ページ` }
  }
  const prefixLength = 4 * Math.ceil(maxTextBytes / 3)
  const bytes = attachmentBytes(file.data.slice(0, prefixLength))
  const truncated = file.data.length > prefixLength || bytes.length > maxTextBytes
  const text = new TextDecoder().decode(bytes.subarray(0, maxTextBytes), { stream: truncated })
  const note = truncated ? '先頭 64 KiB を表示中' : ''
  if (file.format === 'md') {
    const [{ Marked }, { default: DOMPurify }] = await Promise.all([import('marked'), import('dompurify')])
    signal.throwIfAborted()
    const markdown = new Marked({ renderer: { html: () => '', image: () => '' } })
    const content = DOMPurify.sanitize(markdown.parse(text), {
      RETURN_DOM_FRAGMENT: true,
      ALLOWED_TAGS: ['p', 'br', 'strong', 'em', 'del', 'code', 'pre', 'blockquote', 'hr',
        'h1', 'h2', 'h3', 'h4', 'h5', 'h6', 'ul', 'ol', 'li', 'table', 'thead', 'tbody', 'tr', 'th', 'td'],
      ALLOWED_ATTR: ['start'],
      ALLOW_DATA_ATTR: false,
      ALLOW_ARIA_ATTR: false,
    })
    if (content.hasChildNodes()) return { content, note }
  }
  const content = document.createElement('pre')
  content.textContent = text
  return { content, note }
}

export function attachmentPreview(id, layout) {
  const toggle = document.createElement('button')
  toggle.type = 'button'
  toggle.setAttribute('aria-controls', `preview-${id}`)
  const element = document.createElement('section')
  element.id = `preview-${id}`
  element.className = 'attachment-preview'
  element.hidden = true
  const scroll = document.createElement('div')
  scroll.className = 'attachment-preview-content'
  scroll.tabIndex = 0
  scroll.setAttribute('role', 'region')
  const note = document.createElement('p')
  note.className = 'attachment-preview-note'
  note.hidden = true
  element.append(scroll, note)

  let file
  let visible = false
  let width = 0
  let choice
  let loading
  let rendered = false

  function clear() {
    loading?.abort()
    loading = undefined
    rendered = false
    scroll.replaceChildren()
    note.hidden = true
  }

  async function load() {
    const request = new AbortController()
    loading = request
    scroll.textContent = 'プレビューを読み込み中'
    try {
      const result = await renderPreview(file, request.signal)
      if (request.signal.aborted) return
      scroll.replaceChildren(result.content)
      note.hidden = !result.note
      note.textContent = result.note
    } catch {
      if (!request.signal.aborted) scroll.textContent = 'プレビューを表示できません。別タブで開けます。'
    } finally {
      if (loading === request) {
        loading = undefined
        rendered = true
        layout()
      }
    }
  }

  function update() {
    const expanded = choice ?? (width >= automaticPreviewWidth)
    if (element.hidden === expanded) {
      element.hidden = !expanded
      layout()
    }
    const label = expanded ? '折りたたむ' : 'プレビュー'
    if (toggle.textContent !== label) {
      toggle.textContent = label
      toggle.setAttribute('aria-expanded', String(expanded))
    }
    if (!expanded || !visible || !file) {
      if (loading || rendered) clear()
      return
    }
    if (!loading && !rendered) load()
  }

  toggle.addEventListener('click', () => {
    choice = element.hidden
    update()
  })
  update()
  return {
    toggle, element, dispose: clear,
    setFile(next, title) {
      scroll.setAttribute('aria-label', `${title} のプレビュー`)
      if (file?.data !== next.data || file?.format !== next.format) {
        clear()
        file = next
        update()
      }
    },
    onLayout(shown, screenWidth) {
      visible = shown
      width = screenWidth
      update()
    },
  }
}
