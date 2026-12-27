import { MiB, maxAttachmentMiB } from './limits.js'

const maxAttachmentBytes = maxAttachmentMiB * MiB
const width = 285
const height = 85
const formats = {
  pdf: { label: 'PDF', mime: 'application/pdf' },
  txt: { label: 'テキスト', mime: 'text/plain' },
  md: { label: 'Markdown', mime: 'text/markdown' },
}

async function pdfText(data) {
  const { extractPdfText } = await import('./pdf-text.js')
  return extractPdfText(typeof data === 'string'
    ? Uint8Array.from(atob(data), (byte) => byte.charCodeAt(0))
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

function downloadAttachment(object) {
  const { format, data } = object.attachment
  const bytes = Uint8Array.from(atob(data), (byte) => byte.charCodeAt(0))
  const url = URL.createObjectURL(new Blob([bytes], { type: formats[format].mime }))
  const link = document.createElement('a')
  link.href = url
  link.download = object.title
  document.body.append(link)
  link.click()
  link.remove()
  setTimeout(() => URL.revokeObjectURL(url), 15000)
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
    const format = document.createElement('span')
    const download = document.createElement('button')
    download.type = 'button'
    download.textContent = 'ダウンロード'
    download.addEventListener('click', () => downloadAttachment(object))
    actions.append(format, download)
    if (!readOnly) {
      const remove = document.createElement('button')
      remove.type = 'button'
      remove.textContent = '資料を削除'
      remove.addEventListener('click', () => {
        if (!editable()) return
        delete objects[object.id]
        sync()
        changed()
      })
      actions.append(remove)
    }
    card.append(header, actions)
    cards.mount(object.id, card, object, readOnly ? null : handle, changed)
    mounted.set(object.id, { object, title, format, download })
  }

  function sync() {
    for (const [id, { object }] of mounted) {
      if (objects[id] === object) continue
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
        if (top < card.y + height && top + height > card.y) top = card.y + height + 12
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
