function same(left, right) {
  if (left === right) return true
  if (left === null || right === null || typeof left !== 'object' || typeof right !== 'object') return false
  const keys = Object.keys(left)
  return keys.length === Object.keys(right).length && keys.every((key) => Object.hasOwn(right, key) && same(left[key], right[key]))
}

function recordChanges(before, after, transform = (record) => record) {
  const changes = new Map()
  for (const [id, record] of Object.entries(after)) {
    const previous = Object.hasOwn(before, id) ? before[id] : undefined
    if (!same(previous, record)) changes.set(id, transform(record, previous))
  }
  for (const id of Object.keys(before)) {
    if (!Object.hasOwn(after, id)) changes.set(id, null)
  }
  return changes.size ? Object.fromEntries(changes) : undefined
}

export function boardChanges(base, local, guest) {
  const changes = {
    drawing: recordChanges(base.drawing.document.store, local.drawing.document.store),
    objects: recordChanges(base.objects, local.objects, (record, previous) => {
      if (!record.attachment || record.attachment.data !== previous?.attachment?.data ||
          record.attachment.format !== previous?.attachment?.format) return record
      const { data, ...attachment } = record.attachment
      return { ...record, attachment }
    }),
  }
  if (!guest) {
    changes.views = recordChanges(base.views, local.views)
    changes.chats = recordChanges(chatMetadata(base.chats), chatMetadata(local.chats),
      (record, previous) => previous ? record : { ...record, messages: local.chats[record.id].messages })
    if ((base.memory ?? '') !== (local.memory ?? '')) changes.memory = local.memory ?? ''
  }
  return Object.fromEntries(Object.entries(changes).filter(([, change]) => change !== undefined))
}

function patchRecords(before, changes, restore = (record) => record) {
  if (!changes) return before
  const entries = new Map(Object.entries(before))
  for (const [id, record] of Object.entries(changes)) {
    if (record === null) entries.delete(id)
    else entries.set(id, restore(record, entries.get(id)))
  }
  return Object.fromEntries(entries)
}

export function applyBoardDelta(base, { from, revision, changes }) {
  if (from !== base.revision || !Number.isSafeInteger(revision) || revision < from ||
      changes === null || typeof changes !== 'object') throw new Error('Invalid board delta')
  return {
    ...base, revision,
    drawing: { document: { store: patchRecords(base.drawing.document.store, changes.drawing) } },
    objects: patchRecords(base.objects, changes.objects, (record, previous) => {
      if (!record.attachment || Object.hasOwn(record.attachment, 'data')) return record
      const data = previous?.attachment?.data
      if (typeof data !== 'string' || previous.attachment.format !== record.attachment.format) {
        throw new Error('Attachment data unavailable')
      }
      return { ...record, attachment: { ...record.attachment, data } }
    }),
    views: patchRecords(base.views, changes.views),
    chats: patchRecords(base.chats, changes.chats, (record, previous) =>
      ({ ...record, messages: record.messages ?? previous?.messages ?? [] })),
    memory: changes.memory ?? base.memory,
  }
}

function mergeRecords(base, local, remote) {
  const result = new Map(Object.entries(remote))
  for (const id of new Set([...Object.keys(base), ...Object.keys(local)])) {
    const prior = Object.hasOwn(base, id) ? base[id] : undefined
    const edited = Object.hasOwn(local, id) ? local[id] : undefined
    const incoming = result.get(id)
    if (same(edited, prior)) continue
    if (!same(incoming, prior) && !same(incoming, edited)) return null
    if (edited !== undefined) result.set(id, edited)
    else result.delete(id)
  }
  return Object.fromEntries(result)
}

function chatMetadata(chats) {
  return Object.fromEntries(Object.entries(chats).map(([id, { messages, lastTurn, ...metadata }]) => [id, metadata]))
}

export function mergeToolEdit(base, local, remote, guest, incremental) {
  const drawing = mergeRecords(base.drawing.document.store, local.drawing.document.store, remote.drawing.document.store)
  const objects = mergeRecords(base.objects, local.objects, remote.objects)
  const views = guest ? remote.views : mergeRecords(base.views, local.views, remote.views)
  const metadata = guest ? chatMetadata(remote.chats) : mergeRecords(chatMetadata(base.chats), chatMetadata(local.chats), chatMetadata(remote.chats))
  const memory = local.memory ?? ''
  const newMemory = remote.memory ?? ''
  const oldMemory = base.memory ?? ''
  if (!drawing || !objects || !views || !metadata || (memory !== oldMemory && newMemory !== oldMemory && memory !== newMemory)) return null
  const chats = Object.fromEntries(Object.entries(metadata).map(([id, fields]) => {
    const localMessages = local.chats[id]?.messages
    const messages = localMessages?.length && !(guest && !incremental) ? localMessages : remote.chats[id]?.messages
    return [id, { ...fields, messages: messages ?? [] }]
  }))
  return { drawing, objects, views, chats, memory: memory === oldMemory ? newMemory : memory }
}

function syncRecords(current, next) {
  for (const id of Object.keys(current)) {
    if (!Object.hasOwn(next, id)) delete current[id]
  }
  for (const [id, record] of Object.entries(next)) {
    const existing = Object.hasOwn(current, id) && current[id]
    if (!existing || existing.type !== record.type) {
      Object.defineProperty(current, id, {
        value: structuredClone(record), enumerable: true, configurable: true, writable: true,
      })
      continue
    }
    for (const key of Object.keys(existing)) {
      if (!Object.hasOwn(record, key)) delete existing[key]
    }
    for (const [key, value] of Object.entries(record)) {
      if (!same(existing[key], value)) existing[key] = structuredClone(value)
    }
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

  syncRecords(target.objects, merged.objects)
  target.memory = merged.memory
  syncRecords(target.chats, merged.chats)
  syncRecords(target.views, merged.views)
}
