import { mountExcalidraw, mountQuickdraw } from './adapters.js'
import './style.css'

const parameters = new URLSearchParams(location.search)
const name = parameters.get('sdk') === 'excalidraw' ? 'excalidraw' : 'quickdraw'
const requested = Number(parameters.get('count') ?? 300)
const count = [0, 300, 3000].includes(requested) ? requested : 300
const key = `mindplane-sdk-poc:${name}:${count}`
const controls = document.querySelector('form')
controls.elements.sdk.value = name
controls.elements.count.value = String(count)
const status = document.querySelector('#status')
const container = document.querySelector('#sdk')
const diagram = document.querySelector('#chart iframe')
const input = document.querySelector('#chat textarea')
const cards = [
  { element: document.querySelector('#chat'), x: 250, y: 140 },
  { element: document.querySelector('#chart'), x: 610, y: 200 },
]
const scene = Array.from({ length: count }, (_, index) => ({
  id: `sample-${index}`, x: (index % 60) * 76 + 32,
  y: Math.floor(index / 60) * 58 + 60, width: 48, height: 28,
}))

function positionCards({ x = 0, y = 0, z = 1 }) {
  for (const card of cards) {
    card.element.style.transform = `translate(${(card.x + x) * z}px, ${(card.y + y) * z}px) scale(${z})`
  }
}

let saved
try {
  saved = JSON.parse(localStorage.getItem(key))
} catch {
  status.value = '保存データを読み込めませんでした'
}

input.value = saved?.chat ?? ''
positionCards({})
const mount = name === 'quickdraw' ? mountQuickdraw : mountExcalidraw
const adapter = await mount(container, scene, saved?.scene, positionCards)
await new Promise((resolve) => requestAnimationFrame(() => requestAnimationFrame(resolve)))

const mermaid = await import('mermaid').then(({ default: engine }) => engine)
mermaid.initialize({ startOnLoad: false, securityLevel: 'strict', htmlLabels: false })
const { svg } = await mermaid.render('comparison-flow', 'flowchart LR\n A[入力] --> B[検討] --> C[保存]')
diagram.srcdoc = `<!doctype html><meta charset="utf-8">
<meta http-equiv="Content-Security-Policy" content="default-src 'none'; style-src 'unsafe-inline'">
<style>body{margin:0}svg{display:block;width:100%;height:auto}</style>${svg}`

async function measure(frames = 100) {
  const intervals = []
  let previous
  for (let i = 0; i <= frames; i++) {
    const current = await new Promise((resolve) => requestAnimationFrame(resolve))
    if (previous !== undefined) intervals.push(current - previous)
    previous = current
    adapter.move({ x: -i * 2, y: -i * .8, z: 1 + Math.sin(i / 18) * .12 })
  }
  adapter.move({ x: 0, y: 0, z: 1 })
  intervals.sort((left, right) => left - right)
  return {
    sample: intervals.length,
    p50: Number(intervals[Math.floor(intervals.length * .5)].toFixed(2)),
    p95: Number(intervals[Math.ceil(intervals.length * .95) - 1].toFixed(2)),
    over25ms: intervals.filter((interval) => interval > 25).length,
  }
}

document.querySelector('#save').addEventListener('click', () => {
  localStorage.setItem(key, JSON.stringify({ chat: input.value, scene: adapter.save() }))
  status.value = `保存済み · ${adapter.count()}要素`
})
document.querySelector('#pen').addEventListener('click', adapter.pen)
document.querySelector('#benchmark').addEventListener('click', async (event) => {
  const button = event.currentTarget
  button.disabled = true
  status.value = '計測中'
  try {
    const result = await measure()
    status.value = `p50 ${result.p50} ms · p95 ${result.p95} ms · 25 ms超 ${result.over25ms}/${result.sample}`
  } finally {
    button.disabled = false
  }
})
window.canvasPoC = { measure, move: adapter.move, count: adapter.count }
for (const control of document.querySelectorAll('.controls button:disabled')) control.disabled = false
status.value = `準備完了 · ${adapter.count()}要素`
