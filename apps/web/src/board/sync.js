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
  // A tool changes drawing, chart/frame data or shared memory. A separate
  // editor may also change chat metadata; the board's CAS catches that case.
  if (!guest && (!same(base.views, remote.views) || !same(chatMetadata(base.chats), chatMetadata(remote.chats)))) return null
  const drawing = mergeRecords(base.drawing.document.store, local.drawing.document.store, remote.drawing.document.store)
  const objects = mergeRecords(base.objects, local.objects, remote.objects)
  const memory = local.memory ?? ''
  const newMemory = remote.memory ?? ''
  const oldMemory = base.memory ?? ''
  if (!drawing || !objects || (memory !== oldMemory && newMemory !== oldMemory && memory !== newMemory)) return null
  return { drawing, objects, memory: memory === oldMemory ? newMemory : memory }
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
}
