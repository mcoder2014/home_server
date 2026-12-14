const test = require('node:test')
const assert = require('node:assert/strict')
const { parsePages, options } = require('../src/utils/pdf_to_image.cjs')
const { routeDecision } = require('../src/utils/accounts_behavior.cjs')

test('page ranges preserve order, deduplicate pages and validate the bounds', () => {
  assert.deepEqual(parsePages('7，2-4, 3, 1', 7), [7, 2, 3, 4, 1])
  for (const input of ['0', '7-5', '', '1.2', '-1', '2,,3', '1-8', '7e9', '1-999999999']) assert.throws(() => parsePages(input, 7))
})
test('format and orientation determine the exact PDF conversion options', () => {
  const settings = {
    mode: 'horizontal',
    format: 'jpeg',
    quality: 93,
    zip: true,
    align: true,
    unit: 'px',
    pixels: 1600,
    background: 'transparent',
    gap: 4
  }
  const value = options('tf_a', [3, 1], { 1: 270 }, settings)
  assert.deepEqual(value.pages, [
    { number: 3, rotate: 0 },
    { number: 1, rotate: 270 }
  ])
  assert.deepEqual(value.size, { unit: 'px', height: 1600 })
  assert.equal(value.fit, 'equal_height')
  assert.equal(value.background, 'white')
  assert.equal(value.quality, 93)
  const png = options('tf_b', [1], {}, { ...settings, format: 'png', mode: 'separate', dpi: 300, unit: 'dpi' })
  assert.equal(png.gap_px, 0)
  assert.equal(png.background, 'transparent')
  assert.deepEqual(png.size, { unit: 'dpi', value: 300 })
  assert.equal(Object.hasOwn(png, 'quality'), false)
})
test('only a logged-in account on an enabled installation sees the PDF page', () => {
  const route = { path: '/pdf-to-image', meta: { requireAuth: true, module: 'pdf_to_image' } }
  const user = { id: '42', status: 'active' }
  assert.equal(routeDecision(route, null, { pdf_to_image: true }).path, '/login')
  assert.equal(routeDecision(route, user, {}).path, '/unavailable')
  assert.equal(routeDecision(route, user, { pdf_to_image: true }), null)
})
