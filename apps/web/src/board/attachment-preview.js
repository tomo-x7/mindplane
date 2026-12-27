const automaticPreviewWidth = 225
const icons = {
  preview: 'M2 12s3.5-6 10-6 10 6 10 6-3.5 6-10 6-10-6-10-6Zm13 0a3 3 0 1 1-6 0 3 3 0 0 1 6 0Z',
  close: 'm6 6 12 12M18 6 6 18',
  openTab: 'M13 4h7v7m0-7-9 9m-1-7H5a1 1 0 0 0-1 1v12a1 1 0 0 0 1 1h12a1 1 0 0 0 1-1v-5',
  download: 'M12 3v12m-5-5 5 5 5-5M4 16v4h16v-4',
  remove: 'M4 6h16m-14 0 1 14h10l1-14M9 6V3h6v3m-5 4v6m4-6v6',
}

export function labelAttachmentAction(button, icon, label) {
  button.type = 'button'
  button.title = label
  button.setAttribute('aria-label', label)
  // The SVG paths are fixed UI assets. File names are set only as text or attributes.
  button.innerHTML = `<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.65" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><path d="${icons[icon]}"/></svg>`
}

export function attachmentBytes(data) {
  if (Uint8Array.fromBase64) return Uint8Array.fromBase64(data)
  const binary = atob(data)
  const bytes = new Uint8Array(binary.length)
  for (let index = 0; index < binary.length; index++) bytes[index] = binary.charCodeAt(index)
  return bytes
}

export function attachmentPreview(id, layout) {
  const toggle = document.createElement('button')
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
    if (toggle.getAttribute('aria-expanded') !== String(expanded)) {
      labelAttachmentAction(toggle, expanded ? 'close' : 'preview', expanded ? '折りたたむ' : 'プレビュー')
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
