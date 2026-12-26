import assert from 'node:assert/strict'
import { chromium } from 'playwright'
import { preview } from 'vite'

const server = await preview({ preview: { host: '127.0.0.1', port: 0 } })
const address = server.httpServer.address()
assert.ok(address && typeof address === 'object')
const base = `http://127.0.0.1:${address.port}`
let browser
const reports = []

async function open(page, sdk, count) {
  await page.goto(`${base}/?sdk=${sdk}&count=${count}`)
  await page.waitForFunction(() => !!window.canvasPoC)
  await page.frameLocator('#chart iframe').locator('svg').waitFor({ state: 'attached' })
}

async function verify(page, sdk) {
  await open(page, sdk, 0)
  await page.evaluate(() => window.canvasPoC.move({ x: -70, y: -30, z: 1.1 }))
  await page.waitForFunction(() => {
    const x = (id) => new DOMMatrix(getComputedStyle(document.getElementById(id)).transform).e
    return Math.abs(x('chat') - 198) < 1 && Math.abs(x('chart') - 594) < 1
  })
  await page.evaluate(() => window.canvasPoC.move({ x: 0, y: 0, z: 1 }))
  await page.waitForFunction(() => Math.abs(new DOMMatrix(getComputedStyle(document.querySelector('#chat')).transform).e - 250) < 1)
  await page.mouse.move(435, 500)
  await page.mouse.wheel(0, -120)
  await page.waitForFunction(() => {
    const transform = new DOMMatrix(getComputedStyle(document.querySelector('#chat')).transform)
    return Math.abs(transform.e - 250) > 1 || Math.abs(transform.f - 140) > 1
  })
  await page.evaluate(() => window.canvasPoC.move({ x: 0, y: 0, z: 1 }))
  await page.getByRole('button', { name: 'ペン', exact: true }).click()
  await page.mouse.move(420, 510)
  await page.mouse.down()
  await page.mouse.move(565, 540, { steps: 14 })
  await page.mouse.up()
  await page.waitForFunction(() => window.canvasPoC.count() === 1)

  const input = page.getByRole('textbox', { name: 'チャット入力' })
  await input.fill('座標と保存を確認')
  await page.getByRole('button', { name: '保存', exact: true }).click()
  await page.reload()
  await page.waitForFunction(() => !!window.canvasPoC)
  assert.equal(await input.inputValue(), '座標と保存を確認')
  assert.equal(await page.evaluate(() => window.canvasPoC.count()), 1)
}

try {
  browser = await chromium.launch({ executablePath: process.env.CHROMIUM_PATH || undefined })
  for (const sdk of ['quickdraw', 'excalidraw']) {
    const page = await browser.newPage({ viewport: { width: 1280, height: 800 } })
    const errors = []
    page.on('pageerror', (error) => errors.push(error.message))
    try {
      await verify(page, sdk)
      assert.deepEqual(errors, [], sdk)
    } catch (error) {
      throw new Error(`${sdk}: ${errors.join('; ') || error.message}`, { cause: error })
    }
    await page.close()
  }
  for (const count of [300, 3000]) {
    for (const sdk of ['quickdraw', 'excalidraw']) {
      const page = await browser.newPage({ viewport: { width: 1280, height: 800 } })
      await open(page, sdk, count)
      assert.equal(await page.evaluate(() => window.canvasPoC.count()), count)
      await page.evaluate(() => window.canvasPoC.measure(30))
      const measurements = []
      for (let run = 0; run < 3; run++) {
        measurements.push(await page.evaluate(() => window.canvasPoC.measure()))
      }
      reports.push({ sdk, count, measurements })
      await page.close()
    }
  }
  console.log(JSON.stringify({ chromium: browser.version(), reports }, null, 2))
} finally {
  await browser?.close()
  await new Promise((resolve, reject) => {
    server.httpServer.close((error) => error ? reject(error) : resolve())
  })
}
