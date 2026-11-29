const {test} = require('node:test')
const assert = require('node:assert/strict')
const {createBlogsApi} = require('../src/api/blogs.cjs')
const {normalizeScopes} = require('../src/utils/applications_behavior.cjs')

test('blog requests use the session and CSRF header, and keep cursors and IDs as opaque strings', async () => {
    const calls = []
    const transport = {async request(call) {
        calls.push(call)
        return {status: 200, data: {code: 0, data: {id: '9007199254740993'}}}
    }}
    const api = createBlogsApi(transport, () => 'session-csrf')
    await api.list('next/+')
    const post = {client_request_id: 'create-once', body: [{type: 'paragraph', text: '手记'}], visibility: 'owner'}
    const result = await api.publish(post, [])
    await api.setVisibility(result.id, 'authenticated')
    assert.deepEqual(calls.map(call => [call.method, call.url]), [
        ['get', '/api/blogs/posts'], ['post', '/api/blogs/posts'], ['patch', '/api/blogs/posts/9007199254740993'],
    ])
    assert.deepEqual(calls[0].params, {cursor: 'next/+'})
    assert.deepEqual(calls[1].data, post)
    assert.deepEqual(calls[2].data, {visibility: 'authenticated'})
    assert(calls.every(call => call.withCredentials && call.headers['X-CSRF-Token'] === 'session-csrf'))
    assert.deepEqual(normalizeScopes(['blogs:import', 'blogs:import']), ['blogs:import'])
})

test('multipart sends files by reference so duplicate original names preserve order', async () => {
    let sent
    const api = createBlogsApi({async request(call) { sent = call.data; return {status: 200, data: {code: 0, data: {}}} }}, () => 'csrf')
    const payload = {body: [{type: 'image', file_ref: 'photo-1'}, {type: 'image', file_ref: 'photo-2'}]}
    const photos = payload.body.map((block, index) => {
        const file = new Blob([String(index)], {type: 'image/png'})
        file.name = '同名.png'
        return {ref: block.file_ref, file}
    })
    await api.publish(payload, photos)
    assert.deepEqual(JSON.parse(sent.get('payload')), payload)
    assert.equal(await sent.get('photo-1').text(), '0')
    assert.equal(await sent.get('photo-2').text(), '1')
    assert.equal(sent.get('photo-2').name, '同名.png')
})
