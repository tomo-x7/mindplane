import { getDocument, GlobalWorkerOptions } from 'pdfjs-dist'
import workerURL from 'pdfjs-dist/build/pdf.worker.min.mjs?url'

const maxPages = 300
const maxBytes = 512 * 1024
const cmapAssets = import.meta.glob('../../node_modules/pdfjs-dist/cmaps/*.bcmap', {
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

export async function extractPdfText(data) {
  const task = getDocument({
    data, isEvalSupported: false, useWorkerFetch: false, CMapReaderFactory: PackagedCMaps,
    useSystemFonts: false, enableXfa: false,
  })
  const timer = setTimeout(() => task.destroy().catch(() => {}), 15000)
  task.onPassword = () => task.destroy().catch(() => {})
  const pages = []
  let truncated = false
  let length = 0
  const encoder = new TextEncoder()
  try {
    const document = await task.promise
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
    clearTimeout(timer)
    await task.destroy().catch(() => {})
  }
  return { text: pages.join('').trim(), ...(truncated ? { truncated: true } : {}) }
}
