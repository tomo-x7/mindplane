import assert from 'node:assert/strict'
import { readFile } from 'node:fs/promises'
import { randomBytes } from 'node:crypto'
import { setTimeout as delay } from 'node:timers/promises'

const [workerURL, indexFile] = process.argv.slice(2)
const root = new URL('/', workerURL)
const expectedIndex = await readFile(indexFile)
const script = expectedIndex.toString().match(/<script\b[^>]*\bsrc="(\/assets\/[^"]+\.js)"/)?.[1]
assert.ok(script, 'The released guest UI must reference a bundled JavaScript asset')

const alphabet = 'ABCDEFGHIJKLMNOPQRSTUVWXYZ234567'
const room = Array.from(randomBytes(26), (value) => alphabet[value & 31]).join('')
const signalingURL = new URL(`/rooms/${room}`, root)
const headers = { Origin: root.origin }

async function get(url, options = {}) {
  return fetch(url, { ...options, redirect: 'error', signal: AbortSignal.timeout(7000) })
}

async function verify() {
  const [index, scriptAsset, cors, provision] = await Promise.all([
    get(root),
    get(new URL(script, root)),
    get(signalingURL, {
      method: 'OPTIONS', headers: { ...headers, 'Access-Control-Request-Method': 'POST' },
    }),
    get(signalingURL, { method: 'POST', headers }),
  ])
  assert.equal(index.status, 200, 'Guest UI is not reachable')
  const actualIndex = Buffer.from(await index.arrayBuffer())
  assert.ok(actualIndex.equals(expectedIndex), 'Guest UI does not match the published Release')
  assert.equal(scriptAsset.status, 200, 'Guest JavaScript asset is not reachable')
  assert.match(scriptAsset.headers.get('content-type') ?? '', /javascript/, 'Guest asset must be JavaScript')
  await scriptAsset.body?.cancel()
  assert.equal(cors.status, 204, 'Signaling preflight did not reach the Worker')
  assert.equal(cors.headers.get('access-control-allow-origin'), root.origin, 'Guest origin was rejected')
  assert.equal(provision.status, 401, 'The Durable Object did not reject unauthenticated room provisioning')
  assert.equal((await provision.json()).error, 'Host provisioning token required')
}

for (let attempt = 1; ; attempt++) {
  try {
    await verify()
    console.log(`Guest UI and Durable Object signaling verified at ${root.origin}`)
    break
  } catch (error) {
    if (attempt === 8) throw error
    console.log(`Worker check ${attempt} did not pass yet: ${error.message}`)
    await delay(3000)
  }
}
