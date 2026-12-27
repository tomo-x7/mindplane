import { boardPath } from '../board/path.js'
import { MiB, boardTransferTimeout, maxSnapshotBytes } from '../board/limits.js'

const chunkSize = 12 * 1024
const maxBytes = maxSnapshotBytes + 1024

function waitFor(check, target, event, timeout) {
  if (check()) return Promise.resolve()
  return new Promise((resolve, reject) => {
    function cleanup() {
      clearTimeout(timer)
      target.removeEventListener(event, changed)
    }
    function changed() {
      if (!check()) return
      cleanup()
      resolve()
    }
    const timer = setTimeout(() => {
      cleanup()
      reject(new Error('WebRTC 接続がタイムアウトしました'))
    }, timeout)
    target.addEventListener(event, changed)
    changed()
  })
}

export async function connectPeer(relay) {
  if (typeof RTCPeerConnection !== 'function') return null
  const prefix = relay && relayRoom(relay)
  const attempt = relay && crypto.randomUUID()
  function signal(path, description) {
    if (!relay) {
      return fetch(boardPath(`/api/guest/rtc${path === 'ice' ? '' : '/offer'}`), description && {
        method: 'POST', headers: { 'Content-Type': 'application/json' }, body: JSON.stringify(description),
      })
    }
    const headers = { Authorization: `Bearer ${relay.token}` }
    if (description) headers['Content-Type'] = 'application/json'
    const request = new URL(`${prefix}/${path}`)
    if (path === 'answer') request.searchParams.set('attempt', attempt)
    return fetch(request, {
      credentials: 'omit', headers, method: description ? 'POST' : 'GET',
      body: description && JSON.stringify({ ...description.toJSON(), attempt }),
      signal: AbortSignal.timeout(8000),
    })
  }

  const response = await signal('ice')
  if (!response.ok) return null
  const config = await response.json()
  const connection = new RTCPeerConnection({ iceServers: config.iceServers })
  try {
    const channel = connection.createDataChannel('mindplane-board', { protocol: 'mindplane.board.v1' })
    channel.binaryType = 'arraybuffer'
    const api = peerAPI(connection, channel)

    await connection.setLocalDescription(await connection.createOffer())
    await waitFor(() => connection.iceGatheringState === 'complete', connection, 'icegatheringstatechange', 6500)
    let answer = await signal('offer', connection.localDescription)
    if (!answer.ok) throw new Error('WebRTC のオファーを渡せませんでした')
    if (relay) {
      const deadline = Date.now() + 25000
      do {
        await new Promise((resolve) => setTimeout(resolve, 650))
        answer = await signal('answer')
      } while (answer.status === 204 && Date.now() < deadline)
    }
    if (!answer.ok || answer.status === 204) throw new Error('WebRTC の応答を取得できませんでした')
    await connection.setRemoteDescription(await answer.json())
    await waitFor(() => channel.readyState === 'open', channel, 'open', 8000)
    return api
  } catch (error) {
    connection.close()
    throw error
  }
}

function relayRoom(relay) {
  const endpoint = new URL(relay.url)
  const allowed = endpoint.protocol === 'https:' || (endpoint.protocol === 'http:' &&
    ['localhost', '127.0.0.1', '[::1]'].includes(endpoint.hostname))
  if (!allowed || endpoint.username || endpoint.password || endpoint.search || endpoint.hash ||
      !/^[A-Z2-7]{26}$/.test(relay.room) || !/^[A-Z2-7]{52}$/.test(relay.token)) {
    throw new Error('シグナリングの招待情報が不正です')
  }
  return `${endpoint.href.replace(/\/$/, '')}/rooms/${relay.room}`
}

function peerAPI(connection, channel) {
  const pending = new Map()
  const listeners = new Set()
  const disconnects = new Set()
  const text = new TextEncoder()
  const decoder = new TextDecoder()
  let queue = Promise.resolve()
  let frames = []
  let frameBytes = 0
  let id = 0
  let latest
  let closed = false

  function close() {
    if (closed) return
    closed = true
    connection.close()
    for (const request of pending.values()) request.reject(new Error('WebRTC 接続が終了しました'))
    pending.clear()
    for (const fn of disconnects) fn()
    disconnects.clear()
  }

  channel.addEventListener('close', close)
  connection.addEventListener('connectionstatechange', () => {
    if (['failed', 'closed'].includes(connection.connectionState)) close()
  })
  channel.addEventListener('message', (event) => {
    if (!(event.data instanceof ArrayBuffer)) {
      close()
      return
    }
    const frame = new Uint8Array(event.data)
    if (frame.length < 2 || frame.length > chunkSize + 1 || frame[0] > 1 || frameBytes + frame.length - 1 > maxBytes) {
      close()
      return
    }
    frames.push(frame.subarray(1))
    frameBytes += frame.length - 1
    if (!frame[0]) return
    const joined = new Uint8Array(frameBytes)
    let offset = 0
    for (const part of frames) {
      joined.set(part, offset)
      offset += part.length
    }
    frames = []
    frameBytes = 0
    let message
    try {
      message = JSON.parse(decoder.decode(joined))
    } catch {
      close()
      return
    }
    if (Number.isSafeInteger(message.revision)) {
      latest = message.revision
      for (const fn of listeners) fn(latest)
    } else {
      const request = pending.get(message.id)
      if (request) request.resolve(new Response(
        message.status === 204 ? null : JSON.stringify(message.data ?? null),
        { status: message.status || 500 },
      ))
    }
  })

  async function send(bytes) {
    if (bytes.length > maxBytes) throw new Error('ボードが送信上限を超えています')
    const deadline = Date.now() + (bytes.length > MiB ? boardTransferTimeout : 8000)
    for (let offset = 0; offset < bytes.length; offset += chunkSize) {
      while (channel.bufferedAmount > 256 * 1024 && channel.readyState === 'open' && Date.now() < deadline) {
        await new Promise((resolve) => setTimeout(resolve, 10))
      }
      if (channel.readyState !== 'open' || Date.now() >= deadline) throw new Error('WebRTC で送信できませんでした')
      const data = bytes.subarray(offset, offset + chunkSize)
      const frame = new Uint8Array(data.length + 1)
      frame[0] = Number(offset + data.length === bytes.length)
      frame.set(data, 1)
      channel.send(frame)
    }
  }

  function request(op, data) {
    if (closed) return Promise.reject(new Error('WebRTC 接続が終了しました'))
    const messageID = ++id
    return new Promise((resolve, reject) => {
      const timeout = ['board', 'save', 'delta', 'patch'].includes(op) ? boardTransferTimeout : 16000
      const timer = setTimeout(() => pending.get(messageID)?.reject(new Error('WebRTC の応答を待てませんでした')), timeout)
      const finish = (callback) => (result) => {
        clearTimeout(timer)
        pending.delete(messageID)
        callback(result)
      }
      pending.set(messageID, { resolve: finish(resolve), reject: finish(reject) })
      queue = queue.then(() => {
        if (pending.has(messageID)) return send(text.encode(JSON.stringify({ id: messageID, op, data })))
      }).catch((error) => {
        pending.get(messageID)?.reject(error)
        close()
      })
    })
  }
  return {
    request, close, get active() { return !closed },
    subscribe(fn) {
      listeners.add(fn)
      if (latest !== undefined) fn(latest)
    },
    onClose(fn) {
      if (closed) fn()
      else disconnects.add(fn)
    },
  }
}
