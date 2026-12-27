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
  ink: 'M4 17c3-8 7-10 7-5s2 8 5 2l4-8M3 21h18',
  insert: 'M4 5h10v10H4zM17 10v10m-5-5h10',
  frame: 'M4 9V4h5m6 0h5v5m0 6v5h-5m-6 0H4v-5M8 9h8m-8 4h5',
  diagram: 'M3 4h6v5H3zm12 0h6v5h-6zM9 16h6v5H9zM6 9v4h12V9m-6 4v3',
  attachment: 'M8 13l6-6a2 2 0 013 3l-7 7a4 4 0 01-6-6l8-8a5 5 0 017 7l-8 8',
  chat: 'M20 12a7 7 0 01-7 7H5l1.7-3A7 7 0 0113 5m4-3 1.2 3.8L22 7l-3.8 1.2L17 12l-1.2-3.8L12 7l3.8-1.2z',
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
const inkToolIds = ['highlight', 'eraser', 'laser']
const shapeToolIds = ['line', 'arrow', 'text', 'note']

function icon(name) {
  // These are fixed paths owned by the toolbar.
  const element = document.createElement('span')
  element.className = 'canvas-tool-icon'
  element.setAttribute('aria-hidden', 'true')
  element.innerHTML = `<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.65" stroke-linecap="round" stroke-linejoin="round"><path d="${icons[name]}"/></svg>`
  return element
}

function labelIcon(element, label, symbol) {
  element.replaceChildren()
  if (symbol) element.append(icon(symbol))
  element.setAttribute('aria-label', label)
  element.dataset.tooltip = label
}

function labelButton(element, label, symbol) {
  labelIcon(element, label, symbol)
  const caption = document.createElement('span')
  caption.className = 'canvas-command-label'
  caption.textContent = label
  element.append(caption)
  return element
}

function button(label, action, symbol) {
  const element = document.createElement('button')
  element.type = 'button'
  if (symbol) labelButton(element, label, symbol)
  else element.textContent = label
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
  const history = toolbar.querySelector('#canvas-history-tools')
  const navigation = toolbar.querySelector('#canvas-navigation')
  const ink = toolbar.querySelector('#canvas-ink')
  const inkMenu = toolbar.querySelector('#canvas-ink-menu')
  const inkOptions = inkMenu.querySelector('.canvas-tool-panel')
  const figures = toolbar.querySelector('#canvas-shapes')
  const insertTools = toolbar.querySelector('#canvas-insert-tools')
  const style = toolbar.querySelector('#canvas-style')
  const insert = toolbar.querySelector('#canvas-insert')
  const insertOptions = insert.querySelector('.canvas-tool-panel')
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
    labelIcon(summary, label, symbol)
    details.append(summary)
    setupDisclosure(details)
    return details
  }

  const geometry = disclosure('図形を選ぶ', 'geo')
  const shapePanel = document.createElement('div')
  shapePanel.className = 'canvas-tool-panel'
  const compactShapes = document.createElement('div')
  compactShapes.className = 'canvas-tool-options'
  compactShapes.setAttribute('aria-label', '線と文字')
  const presetShapes = document.createElement('div')
  presetShapes.className = 'canvas-tool-options'
  const shapeButtons = GEO_IDS.map((kind, index) => button(shapes[index], edit(() => {
    if (editor.selectedGeoKind() !== undefined) editor.setSelectedGeoKind(kind)
    else {
      editor.setGeoKind(kind)
      editor.setTool('geo')
    }
    editor.container.focus({ preventScroll: true })
  })))
  presetShapes.append(...shapeButtons)
  shapePanel.append(compactShapes, presetShapes)
  geometry.append(shapePanel)

  const tools = new Map(drawingTools.map(([id, label]) => [id, id === 'geo' ? geometry :
    button(label, edit(() => {
      if (id === 'image') editor.pickImage()
      else {
        editor.setTool(id)
        editor.container.focus({ preventScroll: true })
      }
    }), id)]))
  labelIcon(inkMenu.querySelector('summary'), 'マーカー・消しゴム・レーザー', 'ink')
  labelIcon(insert.querySelector('summary'), 'キャンバスに追加', 'insert')
  labelIcon(menu.querySelector('summary'), '表示と書き出し', 'menu')
  style.querySelector('summary').setAttribute('aria-label', '色とスタイル')
  style.querySelector('summary').dataset.tooltip = '色とスタイル'
  labelButton(zoom, '全体を表示', 'fit')
  zoom.addEventListener('click', fit)
  const insertItems = [
    tools.get('image'),
    labelButton(toolbar.querySelector('#add-frame'), 'フレーム', 'frame'),
    labelButton(toolbar.querySelector('#add-chart'), 'Mermaid 図', 'diagram'),
    labelButton(toolbar.querySelector('#add-attachment'), '資料を添付', 'attachment'),
    labelButton(chat, 'AI チャットを追加', 'chat'),
  ]
  labelButton(toolbar.querySelector('#guest-laser'), 'レーザー', 'laser')
  if (!viewer) {
    navigation.append(tools.get('select'), tools.get('hand'))
    ink.prepend(tools.get('draw'))
    figures.append(geometry)
  }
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

  function positionMenu(details) {
    if (!details.open) return
    const panel = details.querySelector('.canvas-tool-panel')
    const trigger = details.querySelector('summary').getBoundingClientRect()
    const bar = toolbar.getBoundingClientRect()
    const centered = trigger.left + (trigger.width - panel.offsetWidth) / 2 - bar.left
    const left = Math.max(0, Math.min(centered, toolbar.clientWidth - panel.offsetWidth))
    panel.style.setProperty('--panel-left', `${left}px`)
  }

  const menus = [inkMenu, style, geometry, insert, menu]
  for (const details of menus) {
    if (details !== geometry) setupDisclosure(details, { closeOnAction: details !== style })
    details.addEventListener('toggle', () => positionMenu(details))
  }
  toolbar.addEventListener('click', () => showNotice(''), { capture: true })
  insert.addEventListener('click', (event) => {
    if (editor.readonly && event.target.closest('button')) event.stopPropagation()
  }, { capture: true })
  let placingChat = false
  if (addChat) chat.addEventListener('click', async () => {
    if (editor.readonly || placingChat) return
    placingChat = true
    chat.disabled = true
    try {
      await addChat()
    } finally {
      placingChat = false
      chat.disabled = editor.readonly
    }
  })

  let layout
  function fitControls() {
    const width = toolbar.parentElement.clientWidth
    const next = width >= 800 ? 'wide' : width >= 650 ? 'standard' : 'compact'
    toolbar.dataset.dense = String(width < 350)
    if (next === layout) {
      menus.forEach(positionMenu)
      return
    }
    const focused = toolbar.contains(document.activeElement) && document.activeElement
    layout = next
    toolbar.dataset.layout = layout
    if (viewer) return
    const compact = layout === 'compact'
    const expandedInsert = layout === 'wide'
    for (const details of menus) details.open = false
    for (const id of inkToolIds) {
      if (compact) inkOptions.append(tools.get(id))
      else inkMenu.before(tools.get(id))
    }
    for (const id of shapeToolIds) {
      if (compact) compactShapes.append(tools.get(id))
      else figures.append(tools.get(id))
    }
    geometry.querySelector('summary').setAttribute('aria-label', compact ? '図形と文字' : '図形を選ぶ')
    geometry.querySelector('summary').dataset.tooltip = compact ? '図形と文字' : '図形を選ぶ'
    compactShapes.hidden = !compact
    inkMenu.hidden = !compact
    for (const item of insertItems) {
      if (expandedInsert) insert.before(item)
      else insertOptions.append(item)
    }
    insert.hidden = expandedInsert
    history.hidden = compact
    const historyTarget = compact ? menuHistory : history
    historyTarget.append(undo, redo)
    if (compact) actions.prepend(zoom)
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
    inkMenu.dataset.active = String(inkToolIds.includes(editor.tool))
    const chosenShape = editor.selectedGeoKind() ?? editor.geoKind
    shapeButtons.forEach((item, index) => item.setAttribute('aria-pressed', String(chosenShape === GEO_IDS[index])))
    colorButtons.forEach((item, index) => {
      const color = COLOR_IDS[index]
      item.style.setProperty('--swatch', editor.theme.colors[color].stroke)
      item.setAttribute('aria-pressed', String(current.color === color))
    })
    for (const [key, select] of styleFields) select.value = current[key] ?? ''
    for (const item of [style, insert, geometry, inkMenu]) {
      item.inert = readonly
      if (readonly) item.open = false
    }
    style.hidden = viewer
    ink.hidden = viewer
    figures.hidden = viewer
    insertTools.hidden = viewer
    for (const item of insertItems) item.disabled = readonly
    chat.hidden = !addChat || viewer
    chat.disabled = readonly || placingChat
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
