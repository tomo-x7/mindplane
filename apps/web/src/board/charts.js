const defaultSource = 'flowchart LR\n  A[アイデア] --> B[検討]\n  B --> C[次のアクション]'
const diagramCache = new Map()
const maxCachedDiagrams = 24
let renderQueue = Promise.resolve()
let renderID = 0
let engine

function renderDiagram(source) {
  const cached = diagramCache.get(source)
  if (cached) {
    diagramCache.delete(source)
    diagramCache.set(source, cached)
    return cached
  }

  const pending = renderQueue.then(async () => {
    // Configuration is controlled by the host for every chart.
    if (/^\s*---[\t ]*\r?\n|%%\s*\{/m.test(source)) {
      throw new Error('図のソースに設定ブロックは使用できません。')
    }
    engine ??= import('mermaid').then(({ default: mermaid }) => {
      mermaid.initialize({
        startOnLoad: false,
        securityLevel: 'strict',
        htmlLabels: false,
        suppressErrorRendering: true,
        maxTextSize: 10000,
        maxEdges: 400,
      })
      return mermaid
    })
    const mermaid = await engine
    const { svg } = await mermaid.render(`mindplane-diagram-${++renderID}`, source)
    return svg
  })
  renderQueue = pending.catch(() => {})
  diagramCache.set(source, pending)
  pending.catch(() => {
    if (diagramCache.get(source) === pending) diagramCache.delete(source)
  })
  if (diagramCache.size > maxCachedDiagrams) {
    diagramCache.delete(diagramCache.keys().next().value)
  }
  return pending
}

function diagramDocument(svg) {
  return `<!doctype html><html><head><meta charset="utf-8">
    <meta http-equiv="Content-Security-Policy" content="default-src 'none'; style-src 'unsafe-inline'; img-src data:">
    <style>
      html,body{margin:0;height:100%;overflow:hidden;background:#fff}
      body{display:grid;place-items:center;padding:8px;box-sizing:border-box}
      svg{display:block;width:100%;height:100%;max-width:100%;max-height:100%}
    </style></head><body>${svg}</body></html>`
}

export function setupCharts(objects, cards, changed, readOnly = false) {
  const dialog = document.querySelector('#chart-dialog')
  const form = document.querySelector('#chart-form')
  const title = document.querySelector('#chart-title')
  const source = document.querySelector('#chart-source')
  const error = document.querySelector('#chart-error')
  const submit = form.querySelector('[type="submit"]')
  const add = document.querySelector('#add-chart')
  const rendered = new Map()
  let editing
  let generation = 0

  function open(object, answerSource) {
    editing = object
    generation++
    submit.disabled = false
    title.value = object?.title ?? (answerSource ? 'AI のチャート' : '無題のチャート')
    source.value = object?.source ?? answerSource ?? defaultSource
    error.hidden = true
    dialog.showModal()
    source.focus()
  }

  function mount(object) {
    const article = document.createElement('article')
    article.className = 'canvas-card chart-card'
    const header = document.createElement('header')
    const handle = document.createElement('button')
    handle.type = 'button'
    handle.className = 'card-title drag-handle'
    handle.title = '移動。矢印キーでも移動できます'
    const edit = document.createElement('button')
    edit.type = 'button'
    edit.textContent = '編集'
    edit.addEventListener('click', () => open(object))
    const remove = document.createElement('button')
    remove.type = 'button'
    remove.textContent = '削除'
    remove.addEventListener('click', () => {
      if (!window.confirm(`「${object.title}」をボードから削除しますか？`)) return
      cards.remove(object.id)
      rendered.delete(object.id)
      delete objects[object.id]
      changed()
    })
    header.append(handle)
    if (!readOnly) header.append(edit, remove)

    const body = document.createElement('div')
    body.className = 'diagram-body'
    if (!readOnly) {
      body.addEventListener('dblclick', () => open(object))
      handle.addEventListener('dblclick', () => open(object))
    } else {
      handle.disabled = true
    }
    const frame = document.createElement('iframe')
    frame.setAttribute('sandbox', '')
    frame.tabIndex = -1
    frame.hidden = true
    const status = document.createElement('span')
    status.textContent = 'チャートを描画中'
    body.append(frame, status)
    article.append(header, body)
    const renderedChart = { object, handle, frame, status, started: false, source: object.source }
    rendered.set(object.id, renderedChart)
    handle.textContent = object.title
    cards.mount(object.id, article, object, readOnly ? null : handle, changed, {
      onVisibility(visible) {
        if (visible && !renderedChart.started) {
          renderedChart.started = true
          render(object)
        }
      },
    })
  }

  async function render(object) {
    const { handle, frame, status } = rendered.get(object.id)
    const currentSource = object.source
    handle.textContent = object.title
    frame.title = object.title
    try {
      const svg = await renderDiagram(currentSource)
      if (object.source !== currentSource || !rendered.has(object.id)) return
      frame.srcdoc = diagramDocument(svg)
      frame.hidden = false
      status.hidden = true
    } catch {
      if (object.source !== currentSource || !rendered.has(object.id)) return
      frame.hidden = true
      status.hidden = false
      status.textContent = '表示できません。ソースを編集してください'
    }
  }

  form.addEventListener('submit', async (event) => {
    event.preventDefault()
    const text = source.value.trim()
    const name = title.value.trim()
    if (!text || !name) {
      error.textContent = 'タイトルとソースを入力してください。'
      error.hidden = false
      return
    }

    const opened = generation
    submit.disabled = true
    error.hidden = true
    try {
      await renderDiagram(text)
      if (!dialog.open || opened !== generation) return
      if (editing) {
        editing.title = name
        editing.source = text
        rendered.get(editing.id).source = text
        await render(editing)
      } else {
        const id = `mermaid:${crypto.randomUUID()}`
        const object = { id, type: 'mermaid', title: name, source: text, ...cards.centered(350, 235) }
        objects[id] = object
        mount(object)
      }
      changed()
      if (dialog.open && opened === generation) dialog.close()
    } catch {
      if (!dialog.open || opened !== generation) return
      error.textContent = 'チャートを描画できません。Mermaid の構文を確認してください。'
      error.hidden = false
    } finally {
      if (opened === generation) submit.disabled = false
    }
  })

  add.addEventListener('click', () => open())
  document.querySelector('#cancel-chart').addEventListener('click', () => dialog.close())
  function sync() {
    for (const [id, renderedChart] of rendered) {
      if (objects[id] !== renderedChart.object) {
        cards.remove(id)
        rendered.delete(id)
      }
    }
    for (const object of Object.values(objects)) {
      if (object.type !== 'mermaid') continue
      const current = rendered.get(object.id)
      if (!current) {
        mount(object)
        continue
      }
      current.handle.textContent = object.title
      current.frame.title = object.title
      if (current.source !== object.source) {
        current.source = object.source
        if (current.started) render(object)
      }
    }
    cards.scheduleLayout()
  }
  sync()
  return { sync, fromAnswer: (source) => open(undefined, source) }
}
