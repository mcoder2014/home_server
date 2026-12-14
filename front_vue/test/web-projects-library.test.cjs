const test = require('node:test')
const assert = require('node:assert/strict')
const {createWebShareApi} = require('../src/api/web_projects.cjs')
const {widthFor, normalizeSearch} = require('../src/utils/web_library.cjs')

test('sidebar limits preserve space for the project list', () => {
    assert.equal(widthFor(90, 1400), 200)
    assert.equal(widthFor(590, 1400), 520)
    assert.equal(widthFor(402, 970), 290)
    assert.equal(widthFor(402, 1440), 402)
})

test('pasted content URL excludes query, fragment and path suffix', () => {
    assert.equal(normalizeSearch('https://example.org:8443/p/atlas/sub/?key=value#detail'), '/p/atlas')
    assert.equal(normalizeSearch('  /p/atlas/ '), '/p/atlas')
    assert.equal(normalizeSearch('  雪 %_ '), '雪 %_')
})

test('library requests preserve string IDs, CSRF, revisions and cancellation', async () => {
    const calls = []
    const api = createWebShareApi({
        async request(input) {
            calls.push(input)
            return {status: 200, data: {code: 0, data: {}}}
        },
    }, () => 'test-csrf')
    const id = '9223372036854775806'
    const signal = new AbortController().signal
    await api.library({scope: 'all', q: '内容'}, signal)
    await api.folders('0', '', signal)
    await api.createFolder(id, '目录')
    await api.updateFolder({id, revision: 4}, {name: '新目录'})
    await api.deleteFolder({id, revision: 5})
    await api.moveProject({id, revision: 8}, '0')
    assert.equal(calls[0].url, '/api/web-share/library')
    assert.equal(calls[0].signal, signal)
    assert.equal(calls[1].params.parent_id, '0')
    assert.equal(calls[2].data.parent_id, id)
    assert.equal(calls[3].url, '/api/web-share/folders/' + id)
    assert.equal(calls[4].method, 'delete')
    assert.equal(calls[5].url, '/api/web-share/' + id + '/folder')
    assert.equal(calls[5].data.folder_id, '0')
    for (const call of calls.slice(2)) assert.equal(call.headers['X-CSRF-Token'], 'test-csrf')
    assert.deepEqual(calls.slice(3).map(c => c.headers['If-Match']), ['4','5','8'])
})
