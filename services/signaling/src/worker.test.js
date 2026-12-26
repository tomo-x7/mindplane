import assert from 'node:assert/strict'
import test from 'node:test'
import worker, { SignalingRoom } from './worker.js'

const creation = 'local service provisioning test'
const host = 'A'.repeat(52)
const guest = 'B'.repeat(52)

test('relay requires distinct credentials and erases temporary descriptions', async () => {
  const storage = new Map()
  const state = {
    blockConcurrencyWhile: (f) => f(),
    storage: {
      get: (key) => storage.get(key),
      put: (key, value) => storage.set(key, value),
      setAlarm: () => {},
      deleteAlarm: () => {},
      deleteAll: () => storage.clear(),
    },
  }
  const relay = new SignalingRoom(state, { CREATE_TOKEN: creation })
  const root = `https://relay.example/rooms/${'A'.repeat(26)}`
  const request = (method, path, token, data) => relay.fetch(new Request(root + path, {
    method, headers: { Authorization: `Bearer ${token}` }, body: data && JSON.stringify(data),
  }))
  const provision = { hostToken: host, joinToken: guest }
  assert.equal((await request('POST', '', guest, provision)).status, 401)
  assert.equal((await request('POST', '', creation, provision)).status, 201)
  assert.equal((await request('GET', '/offer', host)).status, 204)
  const offer = { type: 'offer', sdp: 'v=0\r\nexample offer', attempt: 'first-attempt' }
  const answer = { type: 'answer', sdp: 'v=0\r\nexample answer', attempt: 'first-attempt' }
  assert.equal((await request('POST', '/offer', host, offer)).status, 403)
  assert.equal((await request('POST', '/offer', guest, offer)).status, 204)
  assert.deepEqual(await (await request('GET', '/offer', host)).json(), offer)
  assert.equal((await request('POST', '/answer', guest, answer)).status, 403)
  assert.equal((await request('POST', '/answer', host, answer)).status, 204)
  assert.deepEqual(await (await request('GET', '/answer?attempt=first-attempt', guest)).json(), answer)
  const again = { ...offer, attempt: 'second-attempt' }
  assert.equal((await request('POST', '/offer', guest, again)).status, 204)
  assert.deepEqual(await (await request('GET', '/offer?after=first-attempt', host)).json(), again)
  assert.equal((await request('GET', '/answer?attempt=first-attempt', guest)).status, 204)
  assert.equal((await request('POST', '/answer', host, answer)).status, 409)
  await relay.alarm()
  assert.equal(storage.size, 0)
  assert.equal((await request('GET', '/answer', guest)).status, 404)
})

test('a guest UI can use its Worker origin and explicitly allowed external origins', async () => {
  const root = `https://relay.example/rooms/${'A'.repeat(26)}`
  const env = { GUEST_ORIGINS: 'https://other-guest.example' }
  for (const origin of ['https://relay.example', 'https://other-guest.example']) {
    const response = await worker.fetch(new Request(root, { method: 'OPTIONS', headers: { Origin: origin } }), env)
    assert.equal(response.status, 204)
    assert.equal(response.headers.get('Access-Control-Allow-Origin'), origin)
  }
  const response = await worker.fetch(new Request(root, {
    method: 'OPTIONS', headers: { Origin: 'https://unrelated.example' },
  }), env)
  assert.equal(response.status, 403)
  assert.equal(response.headers.has('Access-Control-Allow-Origin'), false)
})
