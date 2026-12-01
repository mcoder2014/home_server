// Exercises the built SPA against a synthetic same-origin service. Build front_vue/dist first.
const {test} = require('node:test')
const assert = require('node:assert/strict')
const fs = require('node:fs/promises')
const path = require('node:path')
const {chromium} = require(process.env.PLAYWRIGHT_PATH || 'playwright')
const dist = path.resolve(__dirname, '../dist')
const origin = 'http://localhost:19846'
const user = {id: '12', display_name: '读者', status: 'active', role: 'user', csrf_token: 'test-csrf'}
const pixel = Buffer.from('iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAQAAAC1HAwCAAAAC0lEQVR42mP8/x8AAwMCAO6+jh0AAAAASUVORK5CYII=', 'base64')

async function mount(browser, width, state) {
    const page = await browser.newPage({viewport: {width, height: 900}})
    const source = {id: '40', author: {user_id: '30', display_name: '档案作者', avatar_url: '/api/account/avatars/30/1'},
        published_at: '2026-01-02T22:00:00+08:00', body: [{type: 'paragraph', text: '一条可追溯的原帖'}],
        title: '冬日原帖', visibility: 'authenticated', source_url: 'https://example.org/notes/42', is_owner: false}
    state.posts = [source]
    state.attempts = []
    state.errors = []
    page.on('pageerror', error => state.errors.push(error.message))
    await page.route('**/*', async route => {
        const req = route.request(), url = new URL(req.url()), endpoint = url.pathname
        assert.equal(url.origin, origin)
        const reply = (data, status = 200) => route.fulfill({status, json: {code: status === 200 ? 0 : status, data, message: status === 200 ? 'success' : '请求未完成'}})
        if (endpoint === '/api/site/bootstrap') return reply({site: {title: '测试站点'}, modules: {blogs: state.enabled}})
        if (endpoint === '/api/auth/me') return state.guest ? reply(null, 401) : reply(user)
        if (endpoint === '/api/account/avatars/30/1' || endpoint.startsWith('/api/blogs/posts/42/images/'))
            return route.fulfill({contentType: 'image/png', body: pixel})
        if (endpoint === '/api/blogs/posts' && req.method() === 'GET') {
            if (url.searchParams.has('cursor')) {
                assert.equal(url.searchParams.get('cursor'), 'timeline/+')
                if (state.failPage) { state.failPage = false; return reply(null, 503) }
                return reply({items: [{...source, id: '39', title: '较早的原帖'}], next_cursor: '', can_publish: state.canPublish})
            }
            return reply({items: state.posts, can_publish: state.canPublish, next_cursor: 'timeline/+'})
        }
        if (endpoint === '/api/blogs/posts' && req.method() === 'POST') {
            assert.equal(req.headers()['x-csrf-token'], user.csrf_token)
            const type = req.headers()['content-type']
            let payload
            if (type.startsWith('multipart/form-data')) {
                const form = await new Response(req.postDataBuffer(), {headers: {'Content-Type': type}}).formData()
                payload = JSON.parse(form.get('payload'))
                for (const part of payload.body.filter(b => b.type === 'image')) {
                    assert.equal(form.get(part.file_ref).name, part.label)
                    assert.deepEqual(Buffer.from(await form.get(part.file_ref).arrayBuffer()), pixel)
                }
            } else payload = req.postDataJSON()
            const duplicate = state.attempts.some(p => p.client_request_id === payload.client_request_id)
            state.attempts.push(payload)
            if (!duplicate) state.posts.unshift({...payload, id: '42', author: user, published_at: '2026-01-03T09:00:00+08:00', is_owner: true,
                body: payload.body.map((part, i) => part.type === 'image' ? {type: 'image', image_id: String(i), url: '/api/blogs/posts/42/images/'+i, label: part.label} : part)})
            if (state.loseAck) { state.loseAck = false; return route.abort('connectionreset') }
            return reply({id: '42', status: duplicate ? 'unchanged' : 'created'})
        }
        if (endpoint === '/api/blogs/posts/42' && req.method() === 'PATCH') {
            assert.equal(req.headers()['x-csrf-token'], user.csrf_token)
            if (state.failPatch) { state.failPatch = false; return reply(null, 403) }
            state.posts[0].visibility = req.postDataJSON().visibility
            return reply({id: '42'})
        }
        if (endpoint.startsWith('/api/')) return reply(null, 404)
        const name = path.extname(endpoint) ? endpoint.substring(1) : 'index.html'
        const mime = {'.html': 'text/html', '.js': 'text/javascript', '.css': 'text/css', '.ico': 'image/x-icon', '.png': 'image/png', '.svg': 'image/svg+xml'}[path.extname(name)]
        return route.fulfill({contentType: mime, body: await fs.readFile(path.join(dist, name))})
    })
    await page.goto(origin+'/blogs')
    return page
}

test('desktop and mobile publish the same proof, replay a lost response and keep reading when posting is denied', async () => {
    const browser = await chromium.launch({headless: true, executablePath: process.env.BROWSER_EXECUTABLE})
    try {
        for (const width of [1440, 390]) {
            const state = {enabled: true, canPublish: true, loseAck: true, failPatch: true, failPage: true}
            const page = await mount(browser, width, state)
            const button = text => page.getByRole('button', {name: text, exact: true})
            const entries = page.locator('.timeline article')
            const form = page.locator('.manuscript'), body = form.getByLabel('正文', {exact: true})
            await entries.first().waitFor()
            assert.equal(await entries.first().getByRole('link').getAttribute('href'), 'https://example.org/notes/42')
            assert.equal(await entries.first().locator('header img').getAttribute('src'), '/api/account/avatars/30/1')
            await form.getByLabel('文章标题（可空）').fill('海边手记')
            await body.fill('首段\n> 引文\n\n末段')
            await body.evaluate(el => el.select())
            await button('加粗所选文字').click()
            assert.equal(await body.inputValue(), '**首段**\n> **引文**\n\n**末段**')
            await button('看校样').click()
            assert.deepEqual(await page.locator('#blog-proof strong').allTextContents(), ['首段', '引文', '末段'])
            assert.equal(await page.locator('#blog-proof blockquote strong').textContent(), '引文')
            await button('写作').click()
            await body.fill('一个段落\n第二行\n<strong>原样显示</strong>')
            await body.evaluate(el => el.setSelectionRange(0, 4))
            await button('加粗所选文字').click()
            await body.evaluate(el => { const i = el.value.indexOf('第二行'); el.setSelectionRange(i, i) })
            await button('将当前行设为引用').click()
            await page.getByLabel('发布可见范围').selectOption('owner')
            await page.locator('input[type=file]').setInputFiles(['一.png', '二.png', '三.png'].map((name, i) =>
                ({name, mimeType: i === 0 ? 'application/octet-stream' : 'image/png', buffer: pixel})))
            await button('移除第 2 张配图').click()
            const position = await page.evaluate(() => {
                const article = document.querySelector('.manuscript').getBoundingClientRect(), photo = document.querySelector('.contact').getBoundingClientRect()
                return {beside: photo.left > article.left + article.width - 2, below: photo.top >= article.bottom - 2,
                    overflow: document.documentElement.scrollWidth > innerWidth + 1}
            })
            assert.equal(width === 390 ? position.below : position.beside, true)
            assert.equal(position.overflow, false)
            if (process.env.VISUAL_OUTPUT_DIR) await page.screenshot({path: path.join(process.env.VISUAL_OUTPUT_DIR, 'blogs-' + width + '.png')})
            await button('看校样').click()
            const proof = page.locator('#blog-proof article')
            const snapshot = el => [...el.querySelectorAll('h3,p,blockquote,img.entry-image')].map(n => [n.tagName, n.alt || n.innerHTML, getComputedStyle(n).fontFamily])
            const expected = await proof.evaluate(snapshot)
            assert.equal(await proof.locator('p strong').innerText(), '一个段落')
            assert.equal(await proof.locator('blockquote').innerText(), '第二行')
            assert.deepEqual(await proof.locator('img.entry-image').evaluateAll(imgs => imgs.map(i => i.alt)), ['一.png','三.png'])
            await button('发布文章').click()
            await page.locator('.studio .notice.error').waitFor()
            await button('发布文章').click()
            await entries.first().getByRole('heading', {name: '海边手记'}).waitFor()
            assert.deepEqual(state.attempts[0], state.attempts[1])
            assert.equal(await entries.count(), 2)
            assert.deepEqual(await entries.first().evaluate(snapshot), expected)
            const scope = entries.first().getByRole('combobox')
            await scope.selectOption('authenticated')
            await page.locator('.timeline [role=alert]').waitFor()
            assert.equal(await scope.inputValue(), 'owner')
            await scope.selectOption('authenticated')
            await page.waitForFunction(() => document.querySelector('.timeline select').value === 'authenticated')
            await button('阅读更早的文章').click()
            await button('重新读取').click()
            await entries.last().getByRole('heading', {name: '较早的原帖'}).waitFor()
            assert.equal(await entries.count(), 3)
            state.canPublish = false
            await page.reload()
            await page.getByText('当前账号已暂停发文，可以继续阅读文章。').waitFor()
            assert.equal(await button('发布文章').count(), 0)
            await entries.first().getByRole('combobox').selectOption('owner')
            await entries.first().getByText('仅自己可见').waitFor()
            assert.equal(state.posts[0].visibility, 'owner')
            assert.deepEqual(state.errors, [])
            await page.close()
        }
        const guest = await mount(browser, 390, {guest: true, enabled: true})
        await guest.waitForURL('**/login?redirect=/blogs')
        await guest.close()
        const disabled = await mount(browser, 390, {enabled: false})
        await disabled.getByText('文章收藏暂未开放').waitFor()
        await disabled.close()
        const leaving = await mount(browser, 1440, {enabled: true, canPublish: true})
        await leaving.getByLabel('正文', {exact: true}).fill('发布后离开页面')
        let acknowledge, received
        const pending = new Promise(resolve => { acknowledge = resolve })
        const submitted = new Promise(resolve => { received = resolve })
        let reads = 0
        await leaving.route('**/api/blogs/posts', async route => {
            if (route.request().method() === 'GET') { reads++; return route.fallback() }
            received()
            await pending
            return route.fulfill({json: {code: 0, data: {id: '43', status: 'created'}}})
        })
        await leaving.getByRole('button', {name: '发布文章'}).click()
        await submitted
        await leaving.getByRole('link', {name: '网站首页'}).click()
        await leaving.waitForURL(origin + '/')
        const finished = leaving.waitForResponse(response => response.url().endsWith('/api/blogs/posts'))
        acknowledge()
        await finished
        await leaving.evaluate(() => new Promise(done => requestAnimationFrame(() => requestAnimationFrame(done))))
        assert.equal(reads, 0, 'a completed write must not reload the timeline after leaving the page')
        await leaving.close()
    } finally { await browser.close() }
})
