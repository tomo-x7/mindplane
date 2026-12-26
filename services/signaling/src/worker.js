const roomLifetime = 135 * 60 * 1000
const capability = /^[A-Z2-7]{52}$/
const roomID = /^[A-Z2-7]{26}$/
const attemptID = /^[a-zA-Z0-9_-]{8,64}$/
const maxSDP = 64 * 1024

const json = (value, status = 200) => Response.json(value, {
  status, headers: { 'Cache-Control': 'no-store' },
})
const empty = () => new Response(null, { status: 204, headers: { 'Cache-Control': 'no-store' } })

function readBearer(request) {
  const value = request.headers.get('Authorization') ?? ''
  return value.startsWith('Bearer ') ? value.slice(7) : ''
}

async function digest(value) {
  const bytes = new TextEncoder().encode(value)
  const sum = await crypto.subtle.digest('SHA-256', bytes)
  return [...new Uint8Array(sum)].map((x) => x.toString(16).padStart(2, '0')).join('')
}

async function limitedJSON(request, limit) {
  const reader = request.body?.getReader()
  if (!reader) throw new Error('Request body required')
  const decoder = new TextDecoder()
  let text = ''
  let length = 0
  try {
    for (;;) {
      const { done, value } = await reader.read()
      if (done) break
      length += value.length
      if (length > limit) throw new Error('Request too large')
      text += decoder.decode(value, { stream: true })
    }
    return JSON.parse(text + decoder.decode())
  } finally {
    await reader.cancel()
    reader.releaseLock()
  }
}

function pathOf(url) {
  const match = /^\/rooms\/([A-Z2-7]{26})(?:\/(offer|answer|ice))?$/.exec(new URL(url).pathname)
  return match && roomID.test(match[1]) ? { room: match[1], action: match[2] ?? '' } : null
}

function withCORS(response, origin) {
  if (!origin) return response
  const headers = new Headers(response.headers)
  headers.set('Access-Control-Allow-Origin', origin)
  headers.set('Access-Control-Allow-Headers', 'Authorization, Content-Type')
  headers.set('Access-Control-Allow-Methods', 'GET, POST, DELETE, OPTIONS')
  headers.append('Vary', 'Origin')
  return new Response(response.body, { status: response.status, headers })
}

export default {
  async fetch(request, env) {
    const path = pathOf(request.url)
    if (!path) return json({ error: 'Unknown signaling route' }, 404)
    const origin = request.headers.get('Origin')
    if (origin && origin !== new URL(request.url).origin &&
        !(env.GUEST_ORIGINS ?? '').split(',').some((value) => value.trim() === origin)) {
      return json({ error: 'Guest origin is not allowed' }, 403)
    }
    if (request.method === 'OPTIONS') return withCORS(empty(), origin)
    const room = env.ROOMS.get(env.ROOMS.idFromName(path.room))
    return withCORS(await room.fetch(request), origin)
  },
}

export class SignalingRoom {
  constructor(state, env) {
    this.state = state
    this.env = env
  }

  fetch(request) {
    return this.state.blockConcurrencyWhile(() => this.handle(request))
  }

  async handle(request) {
    const path = pathOf(request.url)
    if (!path) return json({ error: 'Unknown signaling route' }, 404)
    const bearer = readBearer(request)
    const room = await this.state.storage.get('room')
    if (!path.action && request.method === 'POST') {
      if (bearer.length > 256 || !this.env.CREATE_TOKEN || !bearer ||
          await digest(bearer) !== await digest(this.env.CREATE_TOKEN)) {
        return json({ error: 'Host provisioning token required' }, 401)
      }
      if (room && room.expires > Date.now()) return json({ error: 'Room already exists' }, 409)
      let input
      try {
        input = await limitedJSON(request, 8192)
      } catch {
        return json({ error: 'Invalid room configuration' }, 400)
      }
      const { hostToken, joinToken, iceServers = [] } = input ?? {}
      if (typeof hostToken !== 'string' || typeof joinToken !== 'string' ||
          !capability.test(hostToken) || !capability.test(joinToken) || hostToken === joinToken ||
          !Array.isArray(iceServers) || iceServers.length > 8) {
        return json({ error: 'Invalid room configuration' }, 400)
      }
      const expires = Date.now() + roomLifetime
      await this.state.storage.put('room', { host: await digest(hostToken), guest: await digest(joinToken), expires, iceServers })
      await this.state.storage.setAlarm(expires)
      return json({ expires }, 201)
    }

    if (!room || room.expires <= Date.now()) return json({ error: 'Signaling room expired' }, 404)
    if (!capability.test(bearer)) return json({ error: 'Room credential required' }, 401)
    const hash = await digest(bearer)
    const host = room.host === hash
    if (!host && room.guest !== hash) return json({ error: 'Room credential required' }, 401)
    if (!path.action && request.method === 'DELETE' && host) {
      await this.state.storage.deleteAlarm()
      await this.state.storage.deleteAll()
      return empty()
    }
    if (path.action === 'ice' && request.method === 'GET') return json({ iceServers: room.iceServers })
    const query = new URL(request.url).searchParams
    if (path.action === 'offer' && request.method === 'GET' && host) {
      return room.offer && room.offer.attempt !== query.get('after') ? json(room.offer) : empty()
    }
    if (path.action === 'answer' && request.method === 'GET' && !host) {
      return room.answer && room.answer.attempt === query.get('attempt') ? json(room.answer) : empty()
    }
    const sender = (path.action === 'offer' && !host) || (path.action === 'answer' && host)
    if (!sender || request.method !== 'POST') return json({ error: 'Signaling operation is not allowed' }, 403)

    let body
    try {
      body = await limitedJSON(request, maxSDP + 4096)
    } catch {
      return json({ error: 'Invalid session description' }, 400)
    }
    if (!body || body.type !== path.action || typeof body.sdp !== 'string' ||
        !body.sdp.startsWith('v=0') || body.sdp.length > maxSDP ||
        typeof body.attempt !== 'string' || !attemptID.test(body.attempt)) {
      return json({ error: 'Invalid session description' }, 400)
    }
    const previous = room[path.action]
    if (previous?.attempt === body.attempt) {
      return previous.sdp === body.sdp ? empty() : json({ error: 'Description already submitted' }, 409)
    }
    if (path.action === 'answer' && room.offer?.attempt !== body.attempt) {
      return json({ error: 'Current offer required' }, 409)
    }
    if (path.action === 'offer') delete room.answer
    room[path.action] = { type: body.type, sdp: body.sdp, attempt: body.attempt }
    await this.state.storage.put('room', room)
    return empty()
  }

  async alarm() {
    await this.state.storage.deleteAll()
  }
}
