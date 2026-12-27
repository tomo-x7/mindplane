const maxSnapshotBytes = 256 * 1024
const maxExcerptBytes = 32 * 1024
const shapeLabels = {
  draw: '手書き', highlight: 'ハイライト', geo: '図形', arrow: '矢印', line: '直線',
  text: 'テキスト', note: '付箋', image: '画像',
}

export function setupContext(board, store, editor, changed, readOnly = false) {
  const dialog = document.querySelector('#context-dialog')
  const select = document.querySelector('#context-target')
  const mode = document.querySelector('#context-mode')
  const error = document.querySelector('#context-error')
  const memoryDialog = document.querySelector('#memory-dialog')
  const memoryContent = document.querySelector('#memory-content')
  memoryContent.readOnly = readOnly
  memoryDialog.querySelector('[type=submit]').hidden = readOnly
  const encoder = new TextEncoder()
  let editingChat
  let targetGroups
  let viewed
  let frame
  let fingerprint

  function drawingTitle(shape) {
    const text = shape.props?.text ?? shape.props?.label
    return typeof text === 'string' && text.trim() ? text.trim().slice(0, 100) : shapeLabels[shape.type] ?? '描画'
  }

  function resolve({ kind, targetId }) {
    if (kind === 'object') {
      const object = Object.hasOwn(board.objects, targetId) && board.objects[targetId]
      if (object?.attachment) {
        const file = object.attachment
        const bytes = file.format === 'pdf' ? encoder.encode(file.text ?? '') :
          Uint8Array.from(atob(file.data.slice(0, 4 * Math.ceil(maxExcerptBytes / 3))), (byte) => byte.charCodeAt(0))
        const text = new TextDecoder().decode(bytes.subarray(0, maxExcerptBytes), { stream: true })
        const truncated = file.truncated || bytes.length > maxExcerptBytes ||
          (file.format !== 'pdf' && file.data.length > 4 * Math.ceil(maxExcerptBytes / 3))
        return { title: object.title, value: { ...object, attachment: { format: file.format, text, ...(truncated ? { truncated: true } : {}) } } }
      }
      if (object) return { title: object.title, value: object }
    } else if (kind === 'chat') {
      const chat = Object.hasOwn(board.chats, targetId) && board.chats[targetId]
      if (chat) return { title: chat.title, value: { messages: chat.messages } }
    } else {
      const shape = store.get(targetId)
      if (shape?.typeName === 'shape') {
        const asset = shape.type === 'image' ? store.asset(shape.props?.assetId) : undefined
        return { title: drawingTitle(shape), value: { shape, asset } }
      }
    }
  }

  function describe({ kind }, resolved) {
    const value = resolved.value
    if (kind === 'chat') {
      return value.messages.slice(-5).map(({ role, text }) => `${role === 'assistant' ? 'AI' : '自分'}　${text}`).join('\n') || 'メッセージはありません'
    }
    if (kind === 'object') {
      if (value.attachment) return value.attachment.text?.trim() || `添付資料（${value.attachment.format.toUpperCase()}）の本文を取得できませんでした`
      return value.source ?? `${Math.round(value.width)} × ${Math.round(value.height)}`
    }
    return value.shape.props?.text ?? value.shape.props?.label ?? shapeLabels[value.shape.type] ?? '描画'
  }

  function open(chat) {
    editingChat = chat
    targetGroups = []
    select.replaceChildren()
    const placeholder = new Option('参照先を選択', '', true, true)
    placeholder.disabled = true
    select.append(placeholder)

    function add(label, refs, parent = select) {
      const index = targetGroups.push(refs) - 1
      parent.append(new Option(label, String(index)))
    }

    const selected = [...editor.selection].filter((id) => store.get(id)?.typeName === 'shape')
    if (selected.length > 0) {
      add(`キャンバスで選択中の描画（${selected.length}件）`, selected.map((targetId) => ({ kind: 'drawing', targetId })))
    }
    function group(label, records, kind, titleOf) {
      if (records.length === 0) return
      const choices = document.createElement('optgroup')
      choices.label = label
      for (const record of records) add(titleOf(record), [{ kind, targetId: record.id }], choices)
      select.append(choices)
    }
    group('図、フレーム、資料', Object.values(board.objects), 'object', (object) => object.title)
    group('チャット', Object.values(board.chats).filter((other) => other.id !== chat.id), 'chat', (other) => other.title)
    group('描画', store.shapes(), 'drawing', drawingTitle)
    mode.value = 'live'
    error.textContent = targetGroups.length ? '' : '参照できる描画、図、チャットがありません。'
    error.hidden = targetGroups.length > 0
    dialog.querySelector('[type="submit"]').disabled = targetGroups.length === 0
    dialog.showModal()
  }

  function panel(chat) {
    const section = document.createElement('section')
    section.className = 'chat-context'
    section.setAttribute('aria-label', 'チャットのコンテキスト')
    const button = document.createElement('button')
    button.type = 'button'
    button.textContent = 'コンテキストを追加'
    button.addEventListener('click', () => open(chat))
    const list = document.createElement('ul')
    list.className = 'context-list'
    section.append(button, list)
    viewed = { chat, list }
    fingerprint = undefined
    refresh()
    return section
  }

  function refresh() {
    if (!viewed) return
    const { chat, list } = viewed
    const entries = (chat.references ?? []).map((ref) => {
      const resolved = ref.mode === 'snapshot' ? ref.snapshot : resolve(ref)
      return {
        id: ref.id,
        label: resolved?.title ?? '参照先が削除されました',
        mode: ref.mode === 'snapshot' ? 'スナップショット' : '変更に追従',
        text: resolved ? describe(ref, resolved) : '',
      }
    })
    const nextFingerprint = JSON.stringify(entries)
    if (nextFingerprint === fingerprint) return
    fingerprint = nextFingerprint
    const expanded = new Set([...list.querySelectorAll('details[open]')].map((item) => item.dataset.id))
    list.replaceChildren()
    for (const entry of entries) {
      const row = document.createElement('li')
      const details = document.createElement('details')
      details.dataset.id = entry.id
      details.open = expanded.has(entry.id)
      const summary = document.createElement('summary')
      summary.textContent = `${entry.label} · ${entry.mode}`
      const content = document.createElement('pre')
      content.textContent = entry.text
      details.append(summary, content)
      const remove = document.createElement('button')
      remove.type = 'button'
      remove.textContent = '外す'
      remove.setAttribute('aria-label', `「${entry.label}」の参照を外す`)
      remove.addEventListener('click', () => {
        chat.references = chat.references.filter((ref) => ref.id !== entry.id)
        changed()
        refresh()
      })
      row.append(details, remove)
      list.append(row)
    }
    list.hidden = entries.length === 0
  }

  function scheduleRefresh() {
    if (frame !== undefined) return
    frame = requestAnimationFrame(() => {
      frame = undefined
      refresh()
    })
  }

  document.querySelector('#context-form').addEventListener('submit', (event) => {
    event.preventDefault()
    const targets = targetGroups?.[Number(select.value)]
    if (!targets || select.value === '') return
    const references = []
    error.hidden = true
    for (const target of targets) {
      const resolved = resolve(target)
      if (!resolved) {
        error.textContent = '参照先が見つかりません。選び直してください。'
        error.hidden = false
        return
      }
      const ref = { id: `context:${crypto.randomUUID()}`, ...target, mode: mode.value }
      if (ref.mode === 'snapshot') {
        const serialized = JSON.stringify(resolved.value)
        // Match the HTML-safe escaping used by the board server's JSON encoder.
        const encoded = serialized.replace(/[<>&\u2028\u2029]/g, (character) =>
          `\\u${character.charCodeAt(0).toString(16).padStart(4, '0')}`)
        if (encoder.encode(encoded).length > maxSnapshotBytes) {
          error.textContent = 'スナップショットに収まらないため、変更に追従する参照を選んでください。'
          error.hidden = false
          return
        }
        ref.snapshot = { title: resolved.title, value: JSON.parse(serialized) }
      }
      references.push(ref)
    }
    editingChat.references = [...(editingChat.references ?? []), ...references]
    changed()
    refresh()
    dialog.close()
  })

  document.querySelector('#edit-memory').addEventListener('click', () => {
    memoryContent.value = board.memory ?? ''
    memoryDialog.showModal()
    memoryContent.focus()
  })
  document.querySelector('#memory-form').addEventListener('submit', (event) => {
    event.preventDefault()
    if (readOnly) return
    if ((board.memory ?? '') !== memoryContent.value) {
      board.memory = memoryContent.value
      changed()
    }
    memoryDialog.close()
  })
  for (const element of [dialog, memoryDialog]) {
    element.querySelector('[data-close]').addEventListener('click', () => element.close())
  }
  return { panel, scheduleRefresh }
}
