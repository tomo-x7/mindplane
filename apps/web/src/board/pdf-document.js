import { getDocument, GlobalWorkerOptions } from 'pdfjs-dist'
import workerURL from 'pdfjs-dist/build/pdf.worker.min.mjs?url'

const maxPages = 300
const maxBytes = 512 * 1024
const cmapAssets = import.meta.glob('../../node_modules/pdfjs-dist/cmaps/*.bcmap', {
  eager: true, query: '?url', import: 'default',
})

const fontAssets = import.meta.glob('../../node_modules/pdfjs-dist/standard_fonts/*.{pfb,ttf}', {
  eager: true, query: '?url', import: 'default',
})

GlobalWorkerOptions.workerSrc = workerURL

class PackagedCMaps {
  async fetch({ name }) {
    const url = cmapAssets[`../../node_modules/pdfjs-dist/cmaps/${name}.bcmap`]
    if (!url) throw new Error('Unknown PDF character map')
    const response = await fetch(url)
    if (!response.ok) throw new Error('Could not read PDF character map')
    return { cMapData: new Uint8Array(await response.arrayBuffer()), isCompressed: true }
  }
}

class PackagedFonts {
  async fetch({ filename }) {
    const url = fontAssets[`../../node_modules/pdfjs-dist/standard_fonts/${filename}`]
    if (!url) throw new Error('Unknown PDF font')
    const response = await fetch(url)
    if (!response.ok) throw new Error('Could not read PDF font')
    return new Uint8Array(await response.arrayBuffer())
  }
}

function openPdf(data, signal) {
  signal?.throwIfAborted()
  const task = getDocument({
    data, isEvalSupported: false, useWorkerFetch: false, CMapReaderFactory: PackagedCMaps,
    StandardFontDataFactory: PackagedFonts, useSystemFonts: false, enableXfa: false,
  })
  let closing
  const stop = () => { closing ??= task.destroy().catch(() => {}) }
  const timer = setTimeout(stop, 15000)
  task.onPassword = stop
  signal?.addEventListener('abort', stop, { once: true })
  return {
    document: task.promise,
    close() {
      clearTimeout(timer)
      signal?.removeEventListener('abort', stop)
      stop()
      return closing
    },
  }
}

export async function renderPdfCover(data, signal) {
  const pdf = openPdf(data, signal)
  try {
    const source = await pdf.document
    const page = await source.getPage(1)
    const size = page.getViewport({ scale: 1 })
    const viewport = page.getViewport({ scale: Math.min(560 / size.width, 840 / size.height) })
    const canvas = document.createElement('canvas')
    canvas.width = Math.ceil(viewport.width)
    canvas.height = Math.ceil(viewport.height)
    canvas.setAttribute('aria-label', 'PDF の1ページ目')
    canvas.setAttribute('role', 'img')
    await page.render({ canvas, viewport, background: '#fff' }).promise
    signal?.throwIfAborted()
    return { canvas, pageCount: source.numPages }
  } finally {
    await pdf.close()
  }
}

export async function extractPdfText(data) {
  const pdf = openPdf(data)
  const pages = []
  let truncated = false
  let length = 0
  const encoder = new TextEncoder()
  try {
    const document = await pdf.document
    const count = Math.min(document.numPages, maxPages)
    truncated = count < document.numPages
    for (let number = 1; number <= count; number++) {
      const page = await document.getPage(number)
      try {
        const { items } = await page.getTextContent()
        const text = items.map((item) => 'str' in item ? item.str + (item.hasEOL ? '\n' : ' ') : '')
          .join('').replaceAll('\0', '').trim()
        if (!text) continue
        const section = `[p. ${number}]\n${text}\n\n`
        const remaining = maxBytes - length
        const encoded = encoder.encode(section)
        if (encoded.length > remaining) {
          const buffer = new Uint8Array(remaining)
          const { written } = encoder.encodeInto(section, buffer)
          pages.push(new TextDecoder().decode(buffer.subarray(0, written)))
          truncated = true
          break
        }
        pages.push(section)
        length += encoded.length
      } finally {
        page.cleanup()
      }
    }
  } catch {
    truncated = pages.length > 0
  } finally {
    await pdf.close()
  }
  return { text: pages.join('').trim(), ...(truncated ? { truncated: true } : {}) }
}
