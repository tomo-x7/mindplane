function same(left, right) {
  if (left === right) return true
  if (left === null || right === null || typeof left !== 'object' || typeof right !== 'object') return false
  const keys = Object.keys(left)
  return keys.length === Object.keys(right).length && keys.every((key) => Object.hasOwn(right, key) && same(left[key], right[key]))
}

function mergeRecords(base, local, remote) {
  const result = { ...remote }
  for (const id of new Set([...Object.keys(base), ...Object.keys(local)])) {
    if (same(local[id], base[id])) continue
    if (!same(remote[id], base[id]) && !same(remote[id], local[id])) return null
    if (Object.hasOwn(local, id)) result[id] = local[id]
    else delete result[id]
  }
  return result
}

function chatMetadata(chats) {
  return Object.fromEntries(Object.entries(chats).map(([id, { messages, lastTurn, ...metadata }]) => [id, metadata]))
}

export function mergeToolEdit(base, local, remote, guest = false) {
  const drawing = mergeRecords(base.drawing.document.store, local.drawing.document.store, remote.drawing.document.store)
  const objects = mergeRecords(base.objects, local.objects, remote.objects)
  const views = guest ? remote.views : mergeRecords(base.views, local.views, remote.views)
  const metadata = guest ? chatMetadata(remote.chats) : mergeRecords(chatMetadata(base.chats), chatMetadata(local.chats), chatMetadata(remote.chats))
  const memory = local.memory ?? ''
  const newMemory = remote.memory ?? ''
  const oldMemory = base.memory ?? ''
  if (!drawing || !objects || !views || !metadata || (memory !== oldMemory && newMemory !== oldMemory && memory !== newMemory)) return null
  const chats = Object.fromEntries(Object.entries(metadata).map(([id, fields]) => [id, {
    ...fields, messages: (guest ? remote.chats[id]?.messages : local.chats[id]?.messages) ?? remote.chats[id]?.messages ?? [],
  }]))
  return { drawing, objects, views, chats, memory: memory === oldMemory ? newMemory : memory }
}

function syncRecords(current, next) {
  for (const id of Object.keys(current)) {
    if (!Object.hasOwn(next, id)) delete current[id]
  }
  for (const [id, record] of Object.entries(next)) {
    if (current[id]) Object.assign(current[id], record)
    else current[id] = record
  }
}

export function applyToolEdit(store, target, merged) {
  const local = store.getSnapshot().document.store
  const diff = { added: {}, updated: {}, removed: {} }
  for (const [id, record] of Object.entries(merged.drawing)) {
    if (!Object.hasOwn(local, id)) diff.added[id] = record
    else if (!same(local[id], record)) diff.updated[id] = [local[id], record]
  }
  for (const [id, record] of Object.entries(local)) {
    if (!Object.hasOwn(merged.drawing, id)) diff.removed[id] = record
  }
  store.applyDiff(diff, 'remote')

  for (const id of Object.keys(target.objects)) {
    if (!Object.hasOwn(merged.objects, id)) delete target.objects[id]
  }
  for (const [id, record] of Object.entries(merged.objects)) {
    const current = target.objects[id]
    if (current && current.type === record.type) Object.assign(current, record)
    else target.objects[id] = record
  }
  target.memory = merged.memory
  syncRecords(target.chats, merged.chats)
  syncRecords(target.views, merged.views)
}
