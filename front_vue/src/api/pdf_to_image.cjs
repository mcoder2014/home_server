const axios = require('axios')
const { sha256 } = require('@noble/hashes/sha256')
const { bytesToHex } = require('@noble/hashes/utils')
const { browserHeaders, requestError, createBrowserRequest } = require('./browser_client.cjs')

const request = createBrowserRequest()
const base = '/api/pdf/to_image'
const files = '/api/temp-files'
const exportsPath = base + '/exports'
const key = (value) => encodeURIComponent(value)

async function upload(file, policy, uid, signal, progress) {
  const fingerprint = JSON.stringify([uid, file.name, file.lastModified, file.size, policy])
  const storageKey = 'pdf_to_image.' + bytesToHex(sha256(new TextEncoder().encode(fingerprint)))
  const requestId = sessionStorage.getItem(storageKey) || crypto.randomUUID()
  sessionStorage.setItem(storageKey, requestId)
  const body = {
    client_request_id: requestId,
    files: [
      {
        client_key: 'source',
        name: file.name,
        size_bytes: file.size,
        purpose: 'pdf_to_image',
        ...policy
      }
    ]
  }
  const registration = await request('POST', files, body)
  const source = registration.files[0]
  if (source.error) {
    sessionStorage.removeItem(storageKey)
    throw new Error(source.error)
  }
  const step = registration.chunk_bytes
  const url = files + '/' + key(source.temp_file_id) + '/content'
  const sum = sha256.create()
  let result = source
  for (let start = 0; start < file.size; start += step) {
    const end = Math.min(file.size, start + step)
    const bytes = new Uint8Array(await file.slice(start, end).arrayBuffer())
    signal.throwIfAborted()
    const chunk = bytesToHex(sha256(bytes))
    sum.update(bytes)
    if (start < source.offset) {
      if (source.chunks[start / step] !== chunk) {
        sessionStorage.removeItem(storageKey)
        throw new Error('与上次上传的内容不同，请重新选择文件')
      }
    } else {
      const headers = browserHeaders({
        'Content-Type': 'application/octet-stream',
        'Content-Range': 'bytes ' + start + '-' + (end - 1) + '/' + file.size,
        'X-Chunk-SHA256': chunk
      })
      if (end === file.size) headers['X-File-SHA256'] = bytesToHex(sum.digest())
      try {
        const response = await axios.put(url, bytes, {
          headers,
          signal,
          withCredentials: true,
          onUploadProgress: (event) => progress(start + event.loaded)
        })
        result = response.data.data
      } catch (e) {
        throw requestError(e, headers['X-CSRF-Token'])
      }
    }
    progress(end)
  }
  sessionStorage.removeItem(storageKey)
  return result
}

module.exports = {
  upload,
  inspect: (id, password) => request('POST', base + '/inspect', { source_temp_file_id: id, password }),
  thumbnail: (id, page) => base + '/thumbnails/' + key(id) + '/' + page,
  preview: (options) => request('POST', base + '/preview', options),
  submit: (options) => request('POST', exportsPath, options),
  list: (params) => request('GET', exportsPath, null, null, params),
  get: (id) => request('GET', exportsPath + '/' + key(id)),
  cancel: (id) => request('POST', exportsPath + '/' + key(id) + '/cancel'),
  remove: (id) => request('DELETE', exportsPath + '/' + key(id)),
  source: (id) => request('GET', files + '/' + key(id)),
  removeSource: (id) => request('DELETE', files + '/' + key(id)),
  content: (id, inline) => files + '/' + key(id) + '/content' + (inline ? '?preview=1' : '')
}
