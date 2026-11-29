<template>
  <article class="entry">
    <header class="entry-author">
      <UserIdentity :user="post.author" :size="24" />
      <select v-if="post.is_owner && (canPublish || post.visibility === 'authenticated')"
              :aria-label="'更改文章可见范围：' + (post.title || post.id)"
              :value="post.visibility" :disabled="saving" @change="changeVisibility">
        <option value="authenticated" :disabled="!canPublish">登录用户可见</option>
        <option value="owner">仅自己可见</option>
      </select>
      <small v-else>{{ post.visibility === 'owner' ? '仅自己可见' : '登录用户可见' }}</small>
    </header>
    <h3 v-if="post.title">{{ post.title }}</h3>
    <template v-for="(block, index) in post.body" :key="index">
      <img v-if="block.type === 'image'" class="entry-image" :src="block.url" :alt="block.label || '文章配图'" loading="lazy" />
      <component v-else :is="block.type === 'quote' ? 'blockquote' : 'p'">
        <template v-for="(part, i) in inlineParts(block.text)" :key="i"><strong v-if="part.bold">{{ part.value }}</strong><template v-else>{{ part.value }}</template></template>
      </component>
    </template>
    <footer v-if="post.published_at">
      <time :datetime="post.published_at">{{ dateTime(post.published_at) }}</time>
      <a v-if="post.source_url" :href="post.source_url" target="_blank" rel="noopener noreferrer">查看原文 ↗</a>
    </footer>
  </article>
</template>

<script>
import UserIdentity from '@/components/UserIdentity.vue'
import {dateTime} from '@/utils/accounts_behavior.cjs'

export default {
  name: 'BlogArticle',
  components: {UserIdentity},
  props: {post: {type: Object, required: true}, canPublish: Boolean, saving: Boolean},
  emits: ['visibility'],
  methods: {
    dateTime,
    inlineParts(text) {
      return text.split(/(\*\*[^*]+\*\*)/g).map(part => {
        const bold = part.startsWith('**') && part.endsWith('**') && part.length > 4
        return {bold, value: bold ? part.slice(2, -2) : part}
      })
    },
    changeVisibility(event) {
      const next = event.target.value
      // Keep showing the last confirmed visibility until the server acknowledges the change.
      event.target.value = this.post.visibility
      this.$emit('visibility', next)
    },
  },
}
</script>

<style scoped>
.entry { min-width: 0; max-width: 650px; margin: 0 auto; padding: 22px 0 26px; overflow-wrap: anywhere; }
.entry + .entry { border-top: 1px solid var(--blog-edge); }
.entry-author { display: flex; align-items: center; gap: 11px; margin-bottom: 13px; color: #45596c; font: 12px/1.5 var(--blog-sans); }
.entry-author small, .entry-author select { padding-left: 10px; border: 0; border-left: 1px solid #bfcddd; background: transparent; color: inherit; font: inherit; }
.entry-author select { max-width: 46%; cursor: pointer; }
.entry h3 { margin: 0 0 18px; color: #192e44; font: 700 clamp(27px, 3.9cqi, 41px)/1.28 var(--blog-serif); letter-spacing: .015em; }
.entry p, .entry blockquote { margin: 11px 0; white-space: pre-wrap; font: 400 clamp(16px, 2cqi, 19px)/1.85 var(--blog-serif); }
.entry blockquote { padding: 7px 14px; border-left: 3px solid #5177ca; background: #f2f5fb; color: #3b4d65; }
.entry-image { display: block; max-width: 100%; max-height: 380px; object-fit: contain; margin: 16px auto; }
.entry footer { display: flex; align-items: center; gap: 12px; margin-top: 16px; color: #50627b; font: 12px/1.5 var(--blog-sans); }
.entry a { color: var(--blog-blue); }
</style>
