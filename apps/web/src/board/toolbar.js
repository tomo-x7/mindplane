import { COLOR_IDS, DASH_IDS, FILL_IDS, GEO_IDS, GRID_IDS, SIZE_IDS } from '@quickdrawjs/core'
import { setupDisclosure } from '../ui/disclosure.js'
import './toolbar.css'

const icons = {
  select: 'M5 3l14 9-7 1-3 7z',
  hand: 'M7 13V7a1.5 1.5 0 013 0v4-6a1.5 1.5 0 013 0v6-5a1.5 1.5 0 013 0v6-3a1.5 1.5 0 013 0v6a5 5 0 01-5 5h-2a5 5 0 01-4-2l-4-5a1.5 1.5 0 012-2l2 2',
  draw: 'M4 20l5-1 11-11-4-4L5 15zM13 7l4 4',
  highlight: 'M6 18l-2-2 4-4 4 4zM8 12l6-8 6 6-8 6M3 21h12',
  eraser: 'M4 14l8-10a2 2 0 012 0l6 5a2 2 0 010 2l-7 9H9l-5-4a1.5 1.5 0 010-2zM9 9l7 6M12 20h8',
  laser: 'M3 20l9-9 3 3-9 9M18 4v4m-2-2h4M10 3v4m-2-2h4m7 7v4m-2-2h4',
  line: 'M5 19L19 5',
  arrow: 'M5 19L19 5m-7 0h7v7',
  geo: 'M5 19V5h14v14z',
  text: 'M5 6h14M12 6v13m-3 0h6',
  note: 'M5 4h14v11l-5 5H5zM14 20v-5h5M8 9h8m-8 4h4',
  image: 'M4 5h16v14H4zM5 17l5-5 3 3 2-2 4 4M15 9h.1',
  overflow: 'M5 6h14M5 12h8M5 18h5m6-3v6m-3-3h6',
  menu: 'M12 5h.1m-.1 7h.1m-.1 7h.1',
  fit: 'M9 4H4v5m11-5h5v5m-5 11h5v-5M9 20H4v-5',
  undo: 'M8 5l-4 5 4 5m-4-5h11a5 5 0 010 10',
  redo: 'M16 5l4 5-4 5m4-5H9a5 5 0 000 10',
}

const drawingTools = [
  ['select', '選択'], ['hand', '手のひら'], ['draw', 'ペン'],
  ['highlight', 'マーカー'], ['eraser', '消しゴム'], ['laser', 'レーザー'],
  ['line', '直線'], ['arrow', '矢印'], ['geo', '図形を選ぶ'],
  ['text', 'テキスト'], ['note', '付箋'], ['image', '画像を挿入'],
]

const colors = [
  '黒', 'グレー', '薄い紫', '紫', '青', '水色', '黄', 'オレンジ', '緑', '黄緑', 'ピンク', '赤',
]
const shapes = ['長方形', '楕円', '三角形', 'ひし形', '六角形', '星', '雲']
const grids = ['なし', '方眼', '横罫', 'ドット', '十字', '等角グリッド']
const compactTools = ['select', 'draw', 'geo']
const standardTools = [...compactTools, 'hand', 'highlight', 'eraser', 'laser']

function icon(name) {
  // These are fixed paths owned by the toolbar.
  const element = document.createElement('span')
  element.className = 'canvas-tool-icon'
  element.setAttribute('aria-hidden', 'true')
  element.innerHTML = `<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.65" stroke-linecap="round" stroke-linejoin="round"><path d="${icons[name]}"/></svg>`
  return element
}

function button(label, action, symbol) {
  const element = document.createElement('button')
  element.type = 'button'
  if (symbol) {
    element.append(icon(symbol))
    element.setAttribute('aria-label', label)
    element.title = label
  } else {
    element.textContent = label
  }
  element.addEventListener('click', action)
  return element
}

function addSelect(parent, label, values, names, onChange) {
  const row = document.createElement('label')
  const select = document.createElement('select')
  select.append(...values.map((value, index) => new Option(names[index], value)))
  select.addEventListener('change', () => onChange(select.value))
  row.append(label, select)
  parent.append(row)
  return select
}

export function setupCanvasToolbar(editor, { viewer, fit, addChat }) {
  const toolbar = document.querySelector('#canvas-tools')
  const drawing = toolbar.querySelector('#canvas-drawing-tools')
  const history = toolbar.querySelector('#canvas-history-tools')
  const overflow = toolbar.querySelector('#canvas-overflow')
  const style = toolbar.querySelector('#canvas-style')
  const insert = toolbar.querySelector('#canvas-insert')
  const menu = toolbar.querySelector('#canvas-menu')
  const actions = menu.querySelector('#canvas-menu-actions')
  const stylePanel = style.querySelector('.canvas-tool-panel')
  const settingsPanel = menu.querySelector('#canvas-view-settings')
  const notice = toolbar.querySelector('#canvas-tool-notice')
  const chat = toolbar.querySelector('#add-canvas-chat')
  const zoom = toolbar.querySelector('#zoom-to-content')
  const help = document.querySelector('#canvas-shortcuts')

  function showNotice(text) {
    notice.textContent = text
    notice.hidden = !text
  }

  const edit = (action) => () => {
    if (!editor.readonly) action()
  }
  async function exportPNG(background, selection, copy = false) {
    try {
      const blob = await editor.exportImage({ background, ids: selection ? new Set(editor.selection) : null })
      if (!blob) return showNotice('書き出せる描画がありません')
      if (copy) {
        await navigator.clipboard.write([new ClipboardItem({ 'image/png': blob })])
        return showNotice('描画をコピーしました')
      }
      const link = document.createElement('a')
      link.href = URL.createObjectURL(blob)
      link.download = 'mindplane.png'
      link.click()
      setTimeout(() => URL.revokeObjectURL(link.href), 5000)
    } catch {
      showNotice(copy ? '画像をコピーできませんでした' : 'PNG を保存できませんでした')
    }
  }

  function disclosure(label, symbol) {
    const details = document.createElement('details')
    details.setAttribute('name', 'canvas-tool-menu')
    const summary = document.createElement('summary')
    summary.append(icon(symbol))
    summary.setAttribute('aria-label', label)
    summary.title = label
    details.append(summary)
    setupDisclosure(details)
    return details
  }

  const geometry = disclosure('図形を選ぶ', 'geo')
  const shapePanel = document.createElement('div')
  shapePanel.className = 'canvas-tool-panel canvas-tool-options'
  const shapeButtons = GEO_IDS.map((kind, index) => button(shapes[index], edit(() => {
    if (editor.selectedGeoKind() !== undefined) editor.setSelectedGeoKind(kind)
    else {
      editor.setGeoKind(kind)
      editor.setTool('geo')
    }
    editor.container.focus({ preventScroll: true })
  })))
  shapePanel.append(...shapeButtons)
  geometry.append(shapePanel)

  const tools = new Map(drawingTools.map(([id, label]) => [id, id === 'geo' ? geometry :
    button(label, edit(() => {
      if (id === 'image') editor.pickImage()
      else {
        editor.setTool(id)
        editor.container.focus({ preventScroll: true })
      }
    }), id)]))
  const overflowList = overflow.querySelector('.canvas-tool-panel')
  overflow.querySelector('summary').append(icon('overflow'))
  menu.querySelector('summary').append(icon('menu'))
  zoom.append(icon('fit'))
  zoom.addEventListener('click', fit)
  help.querySelector('[data-close]').addEventListener('click', () => help.close())
  editor.on('help', () => { if (!help.open) help.showModal() })

  const swatches = document.createElement('div')
  swatches.className = 'canvas-swatches'
  swatches.setAttribute('role', 'group')
  swatches.setAttribute('aria-label', '色')
  const colorButtons = COLOR_IDS.map((id, index) => {
    const item = button(colors[index], edit(() => editor.setStyle('color', id)))
    item.setAttribute('aria-label', colors[index])
    item.title = colors[index]
    item.textContent = ''
    return item
  })
  swatches.append(...colorButtons)
  stylePanel.append(swatches)
  const styleFields = [
    ['size', addSelect(stylePanel, '線の太さ', SIZE_IDS, ['細', '中', '太', '特太'], editStyle('size'))],
    ['dash', addSelect(stylePanel, '線の種類', DASH_IDS, ['手描き', '実線', '破線', '点線'], editStyle('dash'))],
    ['fill', addSelect(stylePanel, '塗りつぶし', FILL_IDS, ['なし', '半透明', '単色', 'パターン'], editStyle('fill'))],
    ['font', addSelect(stylePanel, 'フォント', ['draw', 'sans', 'serif', 'mono'], ['手描き', 'ゴシック', '明朝', '等幅'], editStyle('font'))],
  ]
  function editStyle(key) {
    return (value) => { if (!editor.readonly) editor.setStyle(key, value) }
  }

  const undo = button('元に戻す', edit(() => editor.store.undo()), 'undo')
  const redo = button('やり直す', edit(() => editor.store.redo()), 'redo')
  const duplicate = button('選択を複製', edit(() => editor.duplicateSelection()))
  const remove = button('選択を削除', edit(() => editor.deleteSelection()))
  const clear = button('描画をすべて消去', edit(() => editor.clearBoard()))
  const selectionPNG = button('選択範囲を PNG で保存', () => exportPNG(true, true))
  const copy = button('画像としてコピー', () => exportPNG(true, editor.selection.size > 0, true))
  const menuHistory = document.createElement('div')
  menuHistory.className = 'canvas-menu-history'
  actions.append(menuHistory, duplicate, remove, button('PNG で保存', () => exportPNG(true, false)),
    button('背景なし PNG で保存', () => exportPNG(false, false)), selectionPNG, copy, clear,
    button('キーボード操作', () => help.showModal()))
  const grid = addSelect(settingsPanel, 'グリッド', GRID_IDS, grids, (value) => editor.setGrid(value))
  const theme = addSelect(settingsPanel, 'テーマ', ['light', 'dark'], ['ライト', 'ダーク'], (value) => editor.setTheme(value))

  for (const details of [overflow, style, insert, menu]) {
    setupDisclosure(details, { closeOnAction: details !== style })
  }
  toolbar.addEventListener('click', () => showNotice(''), { capture: true })
  insert.addEventListener('click', (event) => {
    if (editor.readonly && event.target.closest('button')) event.stopPropagation()
  }, { capture: true })
  if (addChat) chat.addEventListener('click', async () => {
    if (editor.readonly || chat.disabled) return
    chat.disabled = true
    try {
      await addChat()
    } finally {
      chat.disabled = editor.readonly
    }
  })

  let layout
  function fitControls() {
    const width = toolbar.parentElement.clientWidth
    const next = width >= 780 ? 'wide' : width >= 520 ? 'standard' : 'compact'
    toolbar.dataset.dense = String(width < 340)
    if (next === layout) return
    const focused = toolbar.contains(document.activeElement) && document.activeElement
    layout = next
    toolbar.dataset.layout = layout
    if (viewer) return
    const primary = layout === 'wide' ? [...tools.keys()] :
      layout === 'standard' ? standardTools : compactTools
    drawing.replaceChildren(...[...tools].filter(([id]) => primary.includes(id)).map(([, element]) => element))
    overflowList.replaceChildren(...[...tools].filter(([id]) => !primary.includes(id)).map(([id, element]) => {
      if (!element.querySelector('.canvas-overflow-label')) {
        const label = document.createElement('span')
        label.className = 'canvas-overflow-label'
        label.textContent = element.getAttribute('aria-label')
        element.append(label)
      }
      return element
    }))
    overflow.hidden = !overflowList.childElementCount
    overflow.open = false
    history.hidden = layout !== 'wide'
    const historyTarget = history.hidden ? menuHistory : history
    historyTarget.append(undo, redo)
    if (layout === 'compact') actions.prepend(zoom)
    else menu.before(zoom)
    if (focused && document.activeElement !== focused) {
      const target = focused.closest('details:not([open])')?.querySelector('summary') ?? focused
      target.focus({ preventScroll: true })
    }
  }

  function refresh() {
    const readonly = editor.readonly
    const current = editor.currentStyles()
    toolbar.dataset.theme = editor.theme.id
    const activeColor = editor.theme.colors[current.color]?.stroke ?? editor.theme.colors.black.stroke
    toolbar.querySelector('#canvas-current-color').style.backgroundColor = activeColor
    for (const [id, item] of tools) {
      if (item !== geometry) {
        item.disabled = readonly
        if (id !== 'image') item.setAttribute('aria-pressed', String(editor.tool === id))
      }
    }
    geometry.dataset.active = String(editor.tool === 'geo')
    overflow.dataset.active = String(overflowList.contains(tools.get(editor.tool)))
    const chosenShape = editor.selectedGeoKind() ?? editor.geoKind
    shapeButtons.forEach((item, index) => item.setAttribute('aria-pressed', String(chosenShape === GEO_IDS[index])))
    colorButtons.forEach((item, index) => {
      const color = COLOR_IDS[index]
      item.style.setProperty('--swatch', editor.theme.colors[color].stroke)
      item.setAttribute('aria-pressed', String(current.color === color))
    })
    for (const [key, select] of styleFields) select.value = current[key] ?? ''
    for (const item of [style, insert, geometry]) {
      item.inert = readonly
      if (readonly) item.open = false
    }
    style.hidden = viewer
    insert.hidden = viewer
    chat.hidden = !addChat || viewer
    chat.disabled = readonly
    menu.hidden = viewer
    undo.disabled = readonly || !editor.store.canUndo
    redo.disabled = readonly || !editor.store.canRedo
    duplicate.disabled = remove.disabled = readonly || !editor.selection.size
    clear.disabled = readonly || editor.store.size === 0
    selectionPNG.hidden = !editor.selection.size
    grid.value = editor.grid
    theme.value = editor.theme.id
  }

  for (const event of ['history', 'tool', 'selection', 'styles', 'theme', 'grid']) editor.on(event, refresh)
  const resize = new ResizeObserver(fitControls)
  resize.observe(toolbar.parentElement)
  toolbar.hidden = false
  fitControls()
  refresh()
  return { refresh }
}
