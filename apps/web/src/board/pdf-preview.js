import { attachmentBytes } from './attachment-preview.js'
import { openPdf } from './pdf-document.js'
import { mountPreviewWindow } from './preview-window.js'

const minPageHeight = 80
const maxPageHeight = 660
const gap = 8
let renderQueue = Promise.resolve()

export async function mountPdfPreview(data, scroll, signal, position, showNote) {
  const pdf = openPdf(attachmentBytes(data), { signal, preview: true })

  try {
    const source = await pdf.document
    const firstPage = await source.getPage(1)
    const initialSize = firstPage.getViewport({ scale: 1 })
    const itemWidth = Math.max(1, scroll.clientWidth - 20)
    const heightFor = ({ width, height }) => Math.max(minPageHeight,
      Math.min(maxPageHeight, itemWidth * height / width)) + gap
    const sizes = new Float64Array(source.numPages).fill(heightFor(initialSize))
    const view = mountPreviewWindow(scroll, sizes, {
      position,
      onPosition(index) {
        showNote(`${index + 1} / ${source.numPages} ページ`)
      },
      mount(element, index, estimatedHeight) {
        const item = document.createElement('div')
        item.className = 'attachment-pdf-page'
        item.style.height = `${estimatedHeight - gap}px`
        item.textContent = `${index + 1} ページを読み込み中`
        element.classList.add('attachment-pdf-item')
        element.append(item)
        let dropped = false
        let renderTask
        const next = renderQueue.then(async () => {
          if (dropped || signal.aborted) return
          const page = await source.getPage(index + 1)
          let canvas
          try {
            if (dropped || signal.aborted) return
            const size = page.getViewport({ scale: 1 })
            const height = heightFor(size) - gap
            item.style.height = `${height}px`
            const scale = Math.min(itemWidth / size.width, height / size.height) * 2
            const viewport = page.getViewport({ scale })
            canvas = document.createElement('canvas')
            canvas.width = Math.ceil(viewport.width)
            canvas.height = Math.ceil(viewport.height)
            canvas.setAttribute('role', 'img')
            canvas.setAttribute('aria-label', `PDF の ${index + 1} ページ目`)
            renderTask = page.render({ canvas, viewport, background: '#fff' })
            const timer = setTimeout(() => renderTask.cancel(), 15000)
            try {
              await renderTask.promise
              if (!dropped && !signal.aborted) item.replaceChildren(canvas)
            } finally {
              clearTimeout(timer)
              renderTask = undefined
            }
          } finally {
            if (canvas && !canvas.isConnected) canvas.width = canvas.height = 0
            page.cleanup()
          }
        }).catch(() => {
          if (!dropped && !signal.aborted) item.textContent = 'このページを表示できません。別タブで開けます。'
        })
        renderQueue = next
        return () => {
          dropped = true
          renderTask?.cancel()
          const canvas = item.querySelector('canvas')
          if (canvas) canvas.width = canvas.height = 0
        }
      },
    })
    return {
      position: view.position,
      destroy() {
        view.destroy()
        pdf.close()
      },
    }
  } catch (error) {
    await pdf.close()
    throw error
  }
}
