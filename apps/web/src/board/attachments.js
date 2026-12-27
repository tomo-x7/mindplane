import { MiB, maxAttachmentMiB } from './limits.js'
import { attachmentBytes, attachmentPreview } from './attachment-preview.js'

const maxAttachmentBytes = maxAttachmentMiB * MiB
const width = 285
const height = 85
const formats = {
  pdf: { label: 'PDF', mime: 'application/pdf' },
  txt: { label: 'テキスト', mime: 'text/plain' },
  md: { label: 'Markdown', mime: 'text/markdown' },
}

async function pdfText(data) {
  const { extractPdfText } = await import('./pdf-document.js')
  return extractPdfText(typeof data === 'string'
    ? attachmentBytes(data)
    : data)
}

async function attachmentFromFile(file) {
  const format = /\.(pdf|txt|md)$/i.exec(file.name)?.[1].toLowerCase()
  if (!format || /[/\\\p{Cc}]/u.test(file.name) || new TextEncoder().encode(file.name).length > 512) {
    throw new Error('PDF、UTF-8 のテキスト、Markdown のいずれかを選んでください')
  }
  if (!file.size || file.size > maxAttachmentBytes) throw new Error(`1 バイト以上、${maxAttachmentMiB} MiB 以内のファイルを選んでください`)
  const decoder = new TextDecoder('utf-8', { fatal: true })
  try {
    if (format === 'pdf') {
      if (await file.slice(0, 5).text() !== '%PDF-') throw new Error()
    } else {
      if (decoder.decode(await file.arrayBuffer()).includes('\0')) throw new Error()
    }
  } catch {
    throw new Error('ファイルの内容を確認してください。テキストと Markdown は UTF-8 に対応しています')
  }
  const data = await new Promise((resolve, reject) => {
    const reader = new FileReader()
    reader.addEventListener('load', () => resolve(reader.result.split(',', 2)[1]))
    reader.addEventListener('error', () => reject(new Error('ファイルを読み込めませんでした')))
    reader.readAsDataURL(file)
  })
  if (format === 'pdf') {
    const excerpt = await pdfText(new Uint8Array(await file.arrayBuffer())).catch(() => ({}))
    return { format, data, ...excerpt }
  }
  return { format, data }
}

function openAttachment(object, download) {
  const { format, data } = object.attachment
  // Markdown and text are opened as plain text, with no executable content.
  const type = download ? formats[format].mime : format === 'pdf' ? 'application/pdf' : 'text/plain;charset=utf-8'
  const url = URL.createObjectURL(new Blob([attachmentBytes(data)], { type }))
  const link = document.createElement('a')
  link.href = url
  if (download) link.download = object.title
  else {
    link.target = '_blank'
    link.rel = 'noopener'
  }
  document.body.append(link)
  link.click()
  link.remove()
  setTimeout(() => URL.revokeObjectURL(url), 60000)
}

export function setupAttachments({ objects, cards, changed, editable, readOnly, fits }) {
  const open = document.querySelector('#add-attachment')
  const dialog = document.querySelector('#attachment-dialog')
  const form = document.querySelector('#attachment-form')
  form.querySelector('label[for="attachment-file"]').textContent = `PDF、テキスト、Markdown（1 件 ${maxAttachmentMiB} MiB まで）`
  const submit = form.querySelector('[type="submit"]')
  const error = form.querySelector('[role="alert"]')
  const mounted = new Map()
  const attempted = new WeakSet()
  let indexing = false

  async function indexExisting() {
    if (indexing || !editable()) return
    indexing = true
    try {
      while (editable()) {
        const object = Object.values(objects).find(({ attachment }) =>
          attachment?.format === 'pdf' && attachment.text === undefined && !attempted.has(attachment))
        if (!object) break
        const file = object.attachment
        attempted.add(file)
        const excerpt = await pdfText(file.data).catch(() => null)
        if (excerpt && editable() && objects[object.id]?.attachment === file) {
          Object.assign(file, excerpt)
          changed()
        }
      }
    } finally {
      indexing = false
    }
  }

  function mount(object) {
    const card = document.createElement('article')
    card.className = 'canvas-card attachment-card'
    const header = document.createElement('header')
    const title = document.createElement('strong')
    const handle = document.createElement('button')
    handle.type = 'button'
    handle.className = 'drag-handle'
    handle.textContent = '移動'
    handle.setAttribute('aria-label', '添付資料を移動')
    if (!readOnly) header.append(handle)
    header.append(title)
    const actions = document.createElement('div')
    actions.className = 'attachment-actions'
    const preview = attachmentPreview(object.id, cards.scheduleLayout)
    const format = document.createElement('span')
    const download = document.createElement('button')
    download.type = 'button'
    download.textContent = '保存'
    download.title = 'ダウンロード'
    download.addEventListener('click', () => openAttachment(object, true))
    const openTab = document.createElement('button')
    openTab.type = 'button'
    openTab.textContent = '別タブ'
    openTab.title = '別タブで開く'
    openTab.addEventListener('click', () => openAttachment(object, false))
    actions.append(format, preview.toggle, openTab, download)
    if (!readOnly) {
      const remove = document.createElement('button')
      remove.type = 'button'
      remove.textContent = '削除'
      remove.title = '資料を削除'
      remove.setAttribute('aria-label', '資料を削除')
      remove.addEventListener('click', () => {
        if (!editable()) return
        delete objects[object.id]
        sync()
        changed()
      })
      actions.append(remove)
    }
    card.append(header, actions, preview.element)
    cards.mount(object.id, card, object, readOnly ? null : handle, changed, { onLayout: preview.onLayout })
    mounted.set(object.id, { object, card, title, format, download, openTab, preview })
  }

  function sync() {
    for (const [id, { object, preview }] of mounted) {
      if (objects[id] === object) continue
      preview.dispose()
      cards.remove(id)
      mounted.delete(id)
    }
    for (const object of Object.values(objects)) {
      if (object.type !== 'attachment') continue
      if (!mounted.has(object.id)) mount(object)
      const view = mounted.get(object.id)
      view.title.textContent = object.title
      view.title.title = object.title
      view.format.textContent = formats[object.attachment.format].label
      view.download.setAttribute('aria-label', `${object.title} をダウンロード`)
      view.openTab.setAttribute('aria-label', `${object.title} を別タブで開く`)
      view.preview.setFile(object.attachment, object.title)
    }
    cards.scheduleLayout()
    if (!readOnly) setTimeout(indexExisting, 0)
  }

  open.hidden = readOnly
  open.addEventListener('click', () => {
    if (!editable()) return
    form.reset()
    error.hidden = true
    dialog.showModal()
  })
  dialog.querySelector('[data-close]').addEventListener('click', () => dialog.close())
  form.addEventListener('submit', async (event) => {
    event.preventDefault()
    const file = form.elements.file.files[0]
    if (submit.disabled || !editable() || !file) return
    submit.disabled = true
    error.hidden = true
    try {
      const attachment = await attachmentFromFile(file)
      if (!dialog.open || !editable()) return
      const id = `attachment:${crypto.randomUUID()}`
      const { x, y } = cards.centered(width, height)
      const column = Object.values(objects).filter((card) => card.type === 'attachment' && Math.abs(card.x - x) < width)
      let top = y
      for (const card of column.sort((left, right) => left.y - right.y)) {
        const bottom = card.y + (mounted.get(card.id)?.card.offsetHeight || height)
        if (top < bottom && top + height > card.y) top = bottom + 12
      }
      const object = { id, type: 'attachment', title: file.name, x, y: top, attachment }
      if (!fits(id, object)) throw new Error('ボードの保存上限を超えるため添付できません')
      objects[id] = object
      sync()
      changed()
      dialog.close()
    } catch (failure) {
      error.textContent = failure.message
      error.hidden = false
    } finally {
      submit.disabled = false
    }
  })
  sync()
  return sync
}
