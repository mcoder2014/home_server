const { test, before, after } = require('node:test')
const { createHash } = require('node:crypto')
const assert = require('node:assert/strict')
const path = require('node:path'),
  fs = require('node:fs')
let playwrightPath = process.env.PLAYWRIGHT_PATH
if (!playwrightPath) {
  try {
    playwrightPath = require.resolve('playwright')
  } catch (_) {
    playwrightPath = path.join(
      require('node:os').homedir(),
      '.cache/codex-runtimes/codex-primary-runtime/dependencies/node/node_modules/playwright'
    )
  }
}
const { chromium } = require(playwrightPath)
const origin = 'https://home.example.test'
const base = '/api/pdf/to_image'
const sample = Buffer.from('%PDF-1.7\nfixture\n%%EOF')
const dist = path.join(__dirname, '../dist')
let browser
before(async () => {
  browser = await chromium.launch({ headless: true, executablePath: process.env.CHROME_BIN })
})
after(async () => {
  await browser?.close()
})
for (const width of [1280, 390, 320]) {
  test('login, upload, select, rotate, stitch and download at ' + width + 'px', async (t) => {
    const page = await browser.newPage({
      viewport: { width, height: width === 320 ? 640 : 900 },
      isMobile: width < 760,
      hasTouch: width < 760
    })
    t.after(() => page.close())
    page.setDefaultTimeout(6000)
    const failures = []
    page.on('pageerror', (e) => failures.push(e.message))
    let signedIn = false,
      submitted,
      uploadHeaders,
      busy = false
    const result = {
      pdf_to_image_export_id: 'p2i_result',
      name: 'sample.pdf',
      status: 'completed',
      created_at: '2026-01-01T12:00:00Z',
      expires_at: '2026-01-02T12:00:00Z',
      total: 3,
      done: 3,
      outputs: [{ name: 'sample.jpg', width: 720, height: 3060, size_bytes: 72000, temp_file_id: 'tf_output' }]
    }
    const file = {
      temp_file_id: 'tf_source',
      name: 'sample.pdf',
      size_bytes: sample.length,
      retention: 'ttl',
      offset: 0,
      expires_at: result.expires_at
    }
    await page.route('**/*', (route) => {
      const req = route.request()
      const url = new URL(req.url()),
        p = url.pathname
      if (url.origin !== origin) return route.abort()
      const json = (data, status = 200) => route.fulfill({ status, json: { code: 0, data } })
      if (p === '/api/site/bootstrap')
        return json({
          modules: { pdf_to_image: true, file_sharing: true, manuals: true, blogs: true },
          site: { title: 'CQ Home Server' }
        })
      if (p === '/api/auth/me')
        return signedIn
          ? json({ status: 'active', role: 'admin', id: '12', library_enabled: true, user_name: 'Tester', csrf_token: 'test-csrf' })
          : route.fulfill({ status: 401, json: { code: 1 } })
      if (p === '/api/temp-files') return json({ chunk_bytes: 1024, files: [file] })
      if (p === '/api/temp-files/tf_source') return json({ ...file, expires_at: '2026-02-15T12:00:00Z' })
      if (p === '/api/temp-files/tf_source/content') {
        uploadHeaders = req.headers()
        return json({ ...file, offset: sample.length })
      }
      if (p === base + '/inspect') return json({ page_count: 6 })
      if (p === base + '/preview') {
        const v = req.postDataJSON(),
          ns = v.pages.map((i) => i.number)
        const segments = v.mode === 'separate' ? ns.map((n) => [n]) : [ns]
        return json({ segments, sheets: segments.map((a) => ({ width: 720, height: 1020 * a.length })) })
      }
      if (p === base + '/exports' && req.method() === 'POST') {
        submitted = req.postDataJSON()
        busy = true
        return json({ ...result, outputs: [], done: 0, status: 'queued', client_request_id: submitted.client_request_id }, 202)
      }
      if (p === base + '/exports/p2i_result') return json({ ...result, client_request_id: submitted.client_request_id })
      if (p === base + '/exports') return json({ items: busy ? [result] : [], pending_count: 0, pending_limit: 1000 })
      if (p.startsWith(base + '/thumbnails/') || p.startsWith('/api/temp-files/tf_output/')) {
        const label = p.split('/').pop()
        return route.fulfill({
          contentType: 'image/svg+xml',
          body:
            '<svg xmlns="http://www.w3.org/2000/svg" width="200" height="280"><rect width="200" height="280" fill="#fffde7"/><text x="10" y="55" font-size="20">Chapter ' +
            label +
            '</text><path d="M0 200L80 90L200 180V280H0Z" fill="#477c78"/></svg>'
        })
      }
      if (p.startsWith('/api/')) return json({})
      const asset = /^\/(js|css|img|fonts)\//.test(p) || p === '/favicon.svg' || p === '/home-server-logo.webp'
      return route.fulfill({ path: path.join(dist, asset ? p : 'index.html') })
    })
    const shot = async (name) => {
      assert.equal(
        await page.evaluate(() => document.documentElement.scrollWidth <= window.innerWidth),
        true,
        name + ' overflows viewport'
      )
      if (process.env.VISUAL_OUTPUT_DIR)
        await page.screenshot({ path: path.join(process.env.VISUAL_OUTPUT_DIR, 'pdf-' + width + '-' + name + '.png') })
    }
    await page.goto(origin + '/pdf-to-image')
    await page.waitForURL(/\/login\?redirect=/)
    signedIn = true
    await page.goto(origin + '/pdf-to-image')
    await page.locator('.droparea').waitFor()
    await page.locator('.header-logo img').evaluate((img) => img.decode())
    await shot('home')
    await page.locator('input[type=file]').setInputFiles({ name: file.name, mimeType: 'application/pdf', buffer: sample })
    await page.locator('.preview-box').first().waitFor()
    assert.equal(uploadHeaders['x-csrf-token'], 'test-csrf')
    assert.equal(uploadHeaders['x-file-sha256'], createHash('sha256').update(sample).digest('hex'))
    await page.getByRole('button', { name: '页码范围' }).click()
    await page.locator('.page-range input').fill('5,1,3')
    await page.locator('.page-range .primary').click()
    await page.getByLabel('旋转第 3 页').click()
    await page.evaluate(() => window.scrollTo(0, 0))
    await shot('select')
    if (width < 760) await page.locator('.mobile-bar .primary').click()
    await page.getByRole('button', { name: '纵向拼接' }).click()
    await page.getByRole('button', { name: 'JPG' }).click()
    await page.selectOption('#resolution', '300')
    await page.locator('.sum').waitFor()
    await shot('settings')
    await page.locator('.params .primary').click()
    await page.locator('.save-actions a').waitFor()
    assert.deepEqual(submitted.segments, [[5, 1, 3]])
    assert.equal(submitted.pages[2].rotate, 90)
    assert.equal(submitted.size.value, 300)
    assert.equal(submitted.format, 'jpeg')
    assert.equal(await page.locator('.save-actions a').getAttribute('href'), '/api/temp-files/tf_output/content')
    assert.equal(await page.locator('.save-actions a').getAttribute('download'), 'sample.jpg')
    await shot('done')
    await page.locator('.hist').click()
    await page.locator('.recent-link').click()
    await page.locator('.redo button').first().click()
    await page.locator('.preview-box').first().waitFor()
    assert.match(await page.locator('.filename').textContent(), /2.*15/)
    assert.deepEqual(failures, [])
  })
}
