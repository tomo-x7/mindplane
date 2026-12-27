const automaticPreviewWidth = 225
export function attachmentBytes(data) {
  if (Uint8Array.fromBase64) return Uint8Array.fromBase64(data)
  const binary = atob(data)
  const bytes = new Uint8Array(binary.length)
  for (let index = 0; index < binary.length; index++) bytes[index] = binary.charCodeAt(index)
  return bytes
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
  let view
  let position
  let rendered = false

  function clear() {
    if (view) position = view.position()
    loading?.abort()
    view?.destroy?.()
    loading = undefined
    view = undefined
    rendered = false
    scroll.replaceChildren()
    note.hidden = true
  }

  async function load() {
    const request = new AbortController()
    loading = request
    scroll.textContent = 'プレビューを読み込み中'
    try {
      const showNote = (text) => {
        note.textContent = text
        note.hidden = !text
      }
      const { format, data } = file
      const next = format === 'pdf'
        ? await import('./pdf-preview.js').then(({ mountPdfPreview }) => {
          request.signal.throwIfAborted()
          return mountPdfPreview(data, scroll, request.signal, position, showNote)
        })
        : await import('./text-preview.js').then(({ mountTextPreview }) => {
          request.signal.throwIfAborted()
          return mountTextPreview(file, scroll, request.signal, position, showNote)
        })
      if (request.signal.aborted) {
        next.destroy?.()
        return
      }
      view = next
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
    const shouldRender = expanded && visible && Boolean(file)
    if (!shouldRender && (loading || rendered)) clear()
    if (element.hidden === expanded) {
      element.hidden = !expanded
      layout()
    }
    const label = expanded ? '折りたたむ' : 'プレビュー'
    if (toggle.textContent !== label) {
      toggle.textContent = label
      toggle.setAttribute('aria-expanded', String(expanded))
    }
    if (shouldRender && !loading && !rendered) load()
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
        position = undefined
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
