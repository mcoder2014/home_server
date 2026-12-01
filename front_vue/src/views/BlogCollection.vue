<template>
  <MyHeader />
  <main class="blog-page">
    <h1>文章收藏</h1>
    <div class="studio">
      <template v-if="canPublish">
        <div ref="toolbar" class="topbar">
          <div class="modes" role="group" aria-label="编辑或预览草稿">
            <button class="mode" type="button" :aria-pressed="!proof" aria-controls="blog-write" @click="setProof(false)">写作</button>
            <button class="mode" type="button" :aria-pressed="proof" aria-controls="blog-proof" @click="setProof(true)">看校样</button>
          </div>
          <div class="commit">
            <select v-model="visibility" aria-label="发布可见范围" :disabled="publishing">
              <option value="authenticated">登录用户可见</option>
              <option value="owner">仅自己可见</option>
            </select>
            <button class="publish" type="button" :disabled="publishing" @click="publish">{{ publishing ? '发布中…' : '发布文章' }} <span aria-hidden="true">↗</span></button>
          </div>
        </div>
        <p v-if="editorMessage" class="notice" :class="{error: editorError}" role="status">{{ editorMessage }}</p>
        <div v-show="!proof" id="blog-write" class="write-spread" :class="{'with-photos': photos.length}">
          <div class="manuscript">
            <div class="byline">
              <UserIdentity :user="user" :size="24" />
              <span>{{ wordCount }} 字</span>
            </div>
            <textarea :value="title" rows="1" class="title" aria-label="文章标题（可空）" placeholder="给这篇手记起个名字"
                      :disabled="publishing" @input="title = $event.target.value.replace(/[\r\n]+/g, ' ')" @keydown.enter="focusBody" />
            <div class="under-title" aria-hidden="true"></div>
            <textarea v-model="text" ref="body" rows="3" class="body" aria-label="正文" placeholder="从想记下的那一刻写起……" :disabled="publishing" />
            <div class="tools" role="group" aria-label="正文格式与配图">
              <button class="tool" type="button" :disabled="publishing" aria-label="加粗所选文字" @click="format('bold')"><b aria-hidden="true">B</b> 加粗</button>
              <button class="tool" type="button" :disabled="publishing" aria-label="将当前行设为引用" @click="format('quote')"><i aria-hidden="true">“</i> 引用</button>
              <button class="tool photo" type="button" :disabled="publishing" @click="$refs.files.click()"><i aria-hidden="true">＋</i> 配图</button>
              <input ref="files" type="file" accept="image/jpeg,image/png,image/gif,image/webp,.jpg,.jpeg,.png,.gif,.webp" multiple hidden @change="addPhotos" />
            </div>
          </div>
          <aside v-if="photos.length" aria-label="当前文章的配图" class="contact">
            <h2>文章配图</h2>
            <div class="images">
              <figure v-for="(photo, i) in photos" :key="photo.ref">
                <img :src="photo.url" :alt="photo.file.name" />
                <button type="button" :aria-label="'移除第 ' + (i + 1) + ' 张配图'" :disabled="publishing" @click="removePhoto(i)">×</button>
                <figcaption>{{ photo.file.name }}</figcaption>
              </figure>
            </div>
          </aside>
        </div>
        <div v-if="proof" id="blog-proof" class="reader" aria-label="当前草稿的阅读校样">
          <BlogArticle v-if="draftBody.length" :post="preview" />
          <p v-else class="muted">写下正文或添加配图即可查看校样。</p>
        </div>
      </template>
      <p v-else-if="canPublish === false" class="notice">当前账号已暂停发文，可以继续阅读文章。</p>
    </div>

    <section class="timeline" aria-labelledby="blog-feed">
      <h2 id="blog-feed">文章时间线</h2>
      <p v-if="visibilityError" class="notice error" role="alert">{{ visibilityError }}</p>
      <BlogArticle v-for="post in posts" :key="post.id" :post="post" :can-publish="canPublish === true"
                   :saving="Boolean(changingID) || loading" @visibility="changeVisibility(post, $event)" />
      <p v-if="!posts.length && !loading && !listError" class="muted">时间线上还没有可见的文章。</p>
      <div v-if="loading || listError || cursor" class="pagination">
        <p v-if="listError" class="error" role="alert">{{ listError }}</p>
        <span v-if="loading" class="muted" role="status">正在读取文章…</span>
        <button v-else type="button" @click="loadPage(listError ? retryCursor : cursor)">{{ listError ? '重新读取' : '阅读更早的文章' }}</button>
      </div>
    </section>
  </main>
</template>

<script>
import MyHeader from '@/components/MyHeader.vue'
import UserIdentity from '@/components/UserIdentity.vue'
import BlogArticle from '@/components/BlogArticle.vue'
import {blogsApi} from '@/api/blogs.cjs'
import {requestID} from '@/utils/accounts_behavior.cjs'

export default {
  name: 'BlogCollection',
  components: {MyHeader, UserIdentity, BlogArticle},
  data() {
    return {
      title: '', text: '', photos: [], visibility: 'authenticated', proof: false,
      editorMessage: '', editorError: false, lastAttempt: null, publishing: false,
      posts: [], cursor: '', canPublish: null, loading: false, listError: '', retryCursor: '',
      listVersion: 0, sessionVersion: 0, changingID: '', visibilityError: '',
    }
  },
  computed: {
    user() { return this.$store.state.userInfo },
    userID() { return this.user?.id || this.user?.user_id },
    wordCount() { return Array.from(this.text.replace(/[\s*>]/g, '')).length },
    draftBody() {
      const blocks = []
      for (const line of this.text.split(/\r?\n/)) {
        const quote = line.startsWith('> ')
        const value = (quote ? line.slice(2) : line).trim()
        if (value) blocks.push({type: quote ? 'quote' : 'paragraph', text: value})
      }
      for (const photo of this.photos) blocks.push({type: 'image', file_ref: photo.ref, label: photo.file.name})
      return blocks
    },
    preview() {
      const urls = new Map(this.photos.map(photo => [photo.ref, photo.url]))
      return {title: this.title.trim(), author: this.user, visibility: this.visibility,
        body: this.draftBody.map(block => block.type === 'image' ? {...block, url: urls.get(block.file_ref)} : block)}
    },
  },
  watch: {
    userID(next) {
      // A sign-in or logout in another tab changes who can read the in-memory timeline.
      this.listVersion++
      this.sessionVersion++
      this.clearDraft()
      this.posts = []; this.cursor = ''; this.canPublish = null; this.loading = false
      this.listError = ''; this.editorMessage = ''; this.visibilityError = ''; this.changingID = ''; this.publishing = false
      if (next) this.loadPage('')
    },
  },
  created() { this.loadPage('') },
  beforeUnmount() {
    this.listVersion++
    this.sessionVersion++
    for (const photo of this.photos) URL.revokeObjectURL(photo.url)
  },
  methods: {
    clearDraft() {
      for (const photo of this.photos) URL.revokeObjectURL(photo.url)
      this.title = ''; this.text = ''; this.photos = []; this.visibility = 'authenticated'
      this.proof = false; this.lastAttempt = null
    },
    async loadPage(cursor) {
      const version = ++this.listVersion
      this.loading = true
      this.listError = ''
      try {
        const page = await blogsApi.list(cursor)
        if (version !== this.listVersion) return
        this.canPublish = page.can_publish
        this.posts = cursor ? this.posts.concat(page.items) : page.items
        this.cursor = page.next_cursor
      } catch (error) {
        if (version !== this.listVersion) return
        this.listError = error.message
        this.retryCursor = cursor
      } finally {
        if (version === this.listVersion) this.loading = false
      }
    },
    async setProof(value) {
      this.proof = value
      await this.$nextTick()
      const bar = this.$refs.toolbar
      if (!bar) return
      const safeTop = document.querySelector('.app-header').getBoundingClientRect().bottom + 8
      if (bar.getBoundingClientRect().top < safeTop) window.scrollBy(0, bar.getBoundingClientRect().top - safeTop)
    },
    focusBody(event) {
      if (event.isComposing || event.keyCode === 229) return
      event.preventDefault()
      this.$refs.body.focus()
    },
    format(kind) {
      const field = this.$refs.body
      let start = field.selectionStart
      let end = field.selectionEnd
      if (kind === 'bold') {
        const lineStart = start === 0 ? 0 : field.value.lastIndexOf('\n', start - 1) + 1
        if (start === end && field.value.startsWith('> ', lineStart) && start < lineStart + 2) {
          start = lineStart + 2
          end = start
        }
        const value = field.value.slice(start, end) || '加粗文字'
        const firstPrefix = field.value.startsWith('> ', lineStart) ? Math.max(0, lineStart + 2 - start) : 0
        const marked = value.split('\n').map((line, i) => {
          const prefix = i === 0 ? firstPrefix : (line.startsWith('> ') ? 2 : 0)
          const content = line.slice(prefix)
          return content.trim() ? line.slice(0, prefix) + '**' + content + '**' : line
        }).join('\n')
        field.setRangeText(marked, start, end, 'select')
        if (start === end) field.setSelectionRange(start + 2, start + 2 + value.length)
      } else {
        start = start === 0 ? 0 : field.value.lastIndexOf('\n', start - 1) + 1
        field.setRangeText('> ', start, start, 'end')
      }
      this.text = field.value
      field.focus()
    },
    addPhotos(event) {
      const files = Array.from(event.target.files)
      event.target.value = ''
      // Browsers may omit or generalize a valid image's MIME type. The server decodes the bytes.
      const invalid = files.find(file => file.size > 8 * 1024 * 1024 || !file.size)
      const bytes = this.photos.reduce((total, photo) => total + photo.file.size, 0) + files.reduce((total, file) => total + file.size, 0)
      if (invalid || bytes >= 64 * 1024 * 1024) {
        this.editorError = true
        this.editorMessage = invalid ? '请使用非空的 JPG、PNG、GIF 或 WebP 图片，每张最多 8 MiB。' : '整篇上传最多 64 MiB，请减小配图后再添加。'
        return
      }
      for (const file of files) this.photos.push({file, ref: 'photo-' + requestID(), url: URL.createObjectURL(file)})
      this.editorMessage = ''
    },
    removePhoto(index) {
      URL.revokeObjectURL(this.photos[index].url)
      this.photos.splice(index, 1)
    },
    async publish() {
      if (this.publishing) return
      this.editorError = true
      if (!this.draftBody.length) { this.editorMessage = '请写下正文，或添加至少一张配图。'; return }
      if (Array.from(this.title.trim()).length > 255) { this.editorMessage = '标题最多 255 个字符。'; return }
      const payload = {title: this.title.trim(), body: this.draftBody, visibility: this.visibility}
      const signature = JSON.stringify(payload)
      // A timeout may follow a committed create. Replay the same key until the draft actually changes.
      if (this.lastAttempt?.signature !== signature) this.lastAttempt = {signature, id: requestID()}
      payload.client_request_id = this.lastAttempt.id
      const session = this.sessionVersion
      this.publishing = true
      this.editorMessage = ''
      try {
        await blogsApi.publish(payload, this.photos)
      } catch (error) {
        if (this.sessionVersion === session) this.editorMessage = error.status === 413 ? '这篇文章超出上传限制，请减少正文或配图后重试。' : error.message
        return
      } finally {
        if (this.sessionVersion === session) this.publishing = false
      }
      if (this.sessionVersion !== session) return
      this.clearDraft()
      this.editorError = false; this.editorMessage = '文章已发布。'
      await this.loadPage('')
    },
    async changeVisibility(post, visibility) {
      if (this.changingID) return
      const session = this.sessionVersion
      this.changingID = post.id
      this.visibilityError = ''
      try {
        await blogsApi.setVisibility(post.id, visibility)
        if (this.sessionVersion !== session) return
        const current = this.posts.find(item => item.id === post.id)
        if (current) current.visibility = visibility
      } catch (error) {
        if (this.sessionVersion === session) this.visibilityError = error.message
      } finally {
        if (this.sessionVersion === session) this.changingID = ''
      }
    },
  },
}
</script>

<style scoped>
.blog-page {
  --blog-paper: #fffefb; --blog-ink: #182735; --blog-muted: #50616e; --blog-blue: #244fc0; --blog-edge: #d5dce1;
  --blog-sans: "Instrument Sans", "PingFang SC", "Microsoft YaHei", system-ui, sans-serif;
  --blog-serif: "STIX Two Text", "Songti SC", STSong, Georgia, serif;
  container-type: inline-size; width: min(1040px, calc(100% - 48px)); margin: 34px auto 64px;
  color: var(--blog-ink); font: 15px/1.6 var(--blog-sans);
}
.blog-page h1 { margin: 0 0 18px; color: #192e44; font: 650 clamp(26px, 3.4vw, 38px)/1.3 var(--blog-serif); }
.studio, .timeline { background: var(--blog-paper); border: 1px solid #c8d3de; border-radius: 6px; }
.studio:empty { display: none; }
.blog-page button, .blog-page select { font: inherit; cursor: pointer; }
.blog-page button:disabled, .blog-page select:disabled { opacity: .55; cursor: wait; }
.blog-page :is(button, select, a):focus-visible { outline: 2px solid #315fde; outline-offset: 3px; }
.topbar { display: flex; align-items: center; justify-content: space-between; gap: 12px; padding: 12px clamp(15px, 3.4cqi, 32px); border-radius: 6px 6px 0 0; background: #edf2fb; border-bottom: 1px solid #ced9ea; }
.modes { display: inline-flex; padding: 3px; gap: 1px; border: 1px solid #cbd6e6; border-radius: 6px; background: #e4ebf7; }
.modes .mode { padding: 5px 12px; border: 0; border-radius: 3px; background: transparent; color: #52627a; font: 550 13px/1.45 var(--blog-sans); }
.mode[aria-pressed="true"] { background: #fff; color: #193e9b; box-shadow: 0 1px 3px #283c6728; }
.mode:hover:not([aria-pressed="true"]) { background: #d7e2f5; }
.commit { display: flex; align-items: center; gap: 10px; }
.commit select { max-width: 100%; padding: 5px 2px; border: 0; background: transparent; color: #34485f; font-size: 13px; }
.commit .publish { padding: 7px 13px; background: var(--blog-blue); border: 1px solid var(--blog-blue); border-radius: 5px; color: white; font: 650 13px/1.6 var(--blog-sans); }
.publish:hover { background: #193fa8; }
.write-spread { display: grid; grid-template-columns: minmax(0, 680px); justify-content: center; align-items: start; gap: clamp(22px, 4cqi, 42px); padding: clamp(26px, 4.3cqi, 45px) clamp(18px, 4.4cqi, 44px) clamp(23px, 4cqi, 40px); }
.write-spread.with-photos { grid-template-columns: minmax(0, 1.64fr) minmax(190px, 1fr); }
.manuscript, .contact { min-width: 0; }
.byline { display: flex; align-items: center; gap: 9px; margin: 0 0 19px; color: var(--blog-muted); font: 500 12px/1.4 var(--blog-sans); }
.byline > span:last-child { padding-left: 9px; border-left: 1px solid #c2cdd9; font-variant-numeric: tabular-nums; }
.title, .body { display: block; width: 100%; resize: vertical; border: 0; border-radius: 0; padding: 0; background: transparent; }
@supports (field-sizing: content) { .title, .body { field-sizing: content; overflow: hidden; resize: none; } }
.title { min-height: 1.25em; color: #14273b; font: 730 clamp(32px, 4.8cqi, 49px)/1.22 var(--blog-sans); letter-spacing: -.042em; }
.title::placeholder { color: #647387; }
.title:focus-visible, .body:focus-visible { outline: 0; box-shadow: inset 2px 0 #7d9bde; padding-left: 8px; }
.under-title { margin: 18px 0 15px; width: 34px; height: 3px; background: #3059c7; }
.body { min-height: 8.2em; color: #2e3b47; font: 400 clamp(16px, 1.98cqi, 19px)/1.85 var(--blog-sans); letter-spacing: .018em; }
.body::placeholder, .muted { color: var(--blog-muted); }
.tools { display: flex; align-items: center; gap: 5px; flex-wrap: wrap; margin-top: 13px; border-top: 1px solid var(--blog-edge); padding-top: 10px; }
.tools .tool { display: inline-flex; align-items: center; gap: 5px; padding: 5px 8px; border: 0; border-radius: 4px; background: transparent; color: #3c5062; font: 12px/1.5 var(--blog-sans); }
.tools .tool:hover { background: #e8edfa; color: var(--blog-blue); }
.tool b, .tool i { font: bold 16px/1 Georgia, serif; }
.tools .photo { margin-left: auto; color: #234aab; }
.contact { border-left: 1px solid #cdd6e1; padding-left: clamp(12px, 1.8cqi, 21px); }
.contact h2 { display: flex; align-items: center; gap: 9px; margin: 0 0 12px; color: #3e526d; font: 600 12px/1.5 var(--blog-sans); }
.contact h2::before { content: ''; width: 13px; height: 3px; background: #4169cf; }
.images { display: grid; gap: 9px; grid-template-columns: repeat(2, minmax(0, 1fr)); }
.images figure { position: relative; min-width: 0; margin: 0; }
.images figure:first-child { grid-column: 1 / -1; }
.images img { display: block; width: 100%; aspect-ratio: 4/3; object-fit: cover; background: #ebeff3; border-radius: 2px; }
.images figure:first-child img { aspect-ratio: 5/6; max-height: 350px; }
.images figcaption { margin-top: 6px; color: #526477; font: 12px/1.4 var(--blog-sans); overflow-wrap: anywhere; }
.images button { position: absolute; top: 6px; right: 6px; display: grid; place-items: center; width: 28px; height: 28px; padding: 0; border: 1px solid #ffffffb0; border-radius: 50%; background: #152b40ae; color: #fff; font: 19px/1 var(--blog-sans); }
.reader, .timeline { padding: clamp(20px, 3cqi, 32px) clamp(17px, 4.4cqi, 42px); }
.timeline { margin-top: 25px; }
.timeline h2 { max-width: 650px; margin: 0 auto; padding-bottom: 12px; border-bottom: 1px solid #bfcbd9; font: 600 19px/1.5 var(--blog-serif); }
.notice { margin: 0; padding: 9px clamp(16px, 3.4cqi, 32px); background: #f3f7ff; color: #21519a; font-size: 13px; }
.notice.error, .pagination .error { background: #fff4ed; color: #8c3728; }
.timeline > .muted, .reader > .muted, .pagination { max-width: 650px; margin: 16px auto; font-size: 14px; }
.pagination button { padding: 6px 14px; border-radius: 4px; border: 1px solid #aabbd6; color: #234aab; background: transparent; }
@container (max-width: 620px) {
  .write-spread, .write-spread.with-photos { display: flex; flex-direction: column; gap: 19px; padding: 22px 18px; }
  .manuscript, .contact { width: 100%; }
  .contact { border-left: 0; border-top: 1px solid var(--blog-edge); padding: 12px 0 0; }
  .images figure:first-child:not(:only-child) { grid-column: span 1; }
  .images figure:first-child img, .images img { aspect-ratio: 2.8/1; max-height: 150px; }
  .images figure:not(:only-child) img { aspect-ratio: 1.65; }
  .title { font-size: clamp(29px, 7.7cqi, 35px); }
  .body { min-height: 6.8em; }
  .topbar { padding: 9px 12px; }
  .byline { margin-bottom: 13px; }
  .under-title { margin: 13px 0 12px; }
}
@container (max-width: 390px) {
  .topbar { gap: 5px; padding: 8px; }
  .modes .mode { padding: 5px 8px; }
  .commit { gap: 3px; }
  .commit .publish { padding: 5px 9px; }
  .publish span { display: none; }
  .commit select { font-size: 12px; }
  .write-spread, .write-spread.with-photos { padding: 19px 14px; }
}
@media (max-width: 620px) { .blog-page { width: calc(100% - 24px); margin-top: 20px; } }
</style>
