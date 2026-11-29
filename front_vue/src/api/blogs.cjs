const {createBrowserRequest} = require('./browser_client.cjs')

function createBlogsApi(transport, getCSRF) {
    const request = createBrowserRequest(transport, getCSRF)
    const posts = '/api/blogs/posts'
    return {
        list(cursor) {
            return request('get', posts, undefined, undefined, cursor ? {cursor} : undefined)
        },
        publish(payload, photos) {
            if (!photos.length) return request('post', posts, payload)
            const form = new FormData()
            form.append('payload', JSON.stringify(payload))
            for (const photo of photos) form.append(photo.ref, photo.file, photo.file.name)
            return request('post', posts, form)
        },
        setVisibility(postID, visibility) {
            return request('patch', posts + '/' + encodeURIComponent(postID), {visibility})
        },
    }
}

module.exports = {createBlogsApi, blogsApi: createBlogsApi()}
