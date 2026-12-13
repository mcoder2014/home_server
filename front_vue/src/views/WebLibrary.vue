<template>
  <div
    class="library"
    :class="{ resizing: drag }"
    :style="{ '--side': sidebarWidth + 'px', '--indent': Math.min(18, Math.max(5, (sidebarWidth - 178) / 8)) + 'px' }"
  >
    <MyHeader class="library-header">
      <div class="brand">
        <button class="icon" aria-label="切换文件夹导航" :aria-expanded="showSide" @click="toggleSide">
          <el-icon><Fold v-if="showSide" /><Expand v-else /></el-icon>
        </button>
        <router-link to="/" aria-label="Home Server 首页"
          ><img src="@/assets/web-library-logo.webp" alt="" width="36" height="36" /><b>Home Server</b></router-link
        >
        <router-link class="section" to="/web-share" @click="select('all')">网页托管</router-link>
      </div>
      <label class="search">
        <el-icon><Search /></el-icon>
        <input
          ref="searchBox"
          v-model="input"
          aria-label="搜索名称、网页标题或 URL"
          :placeholder="trash ? '搜索回收站中的网页' : '搜索名称、网页标题或 URL'"
          @keydown.esc="input = ''"
        />
        <button v-if="input" class="icon" aria-label="清空搜索" @click="input = ''">
          <el-icon><Close /></el-icon>
        </button>
        <kbd v-else>⌘ K</kbd>
      </label>
    </MyHeader>
    <div class="workspace">
      <button v-if="mobile && drawer" class="scrim" aria-label="关闭文件夹导航" @click="drawer = false"></button>
      <aside v-show="showSide" aria-label="网页目录">
        <div class="tree">
          <button
            v-for="tab in scopes"
            :key="tab.id"
            class="scope"
            :class="{ active: !searching && scope === tab.id }"
            @click="select(tab.id)"
          >
            <el-icon><component :is="tab.icon" /></el-icon>{{ tab.label }}<small>{{ counts[tab.id] }}</small>
          </button>
          <div class="heading">
            文件夹<button class="icon" title="在顶层新建文件夹" @click="edit('create', root)">
              <el-icon><Plus /></el-icon>
            </button>
          </div>
          <template v-for="entry in treeRows" :key="entry.id">
            <button v-if="entry.load" class="more-tree" :disabled="entry.loading" @click="loadChildren(entry.parent)">
              {{ entry.loading ? '加载中…' : entry.failed ? '重新加载文件夹' : '更多文件夹' }}
            </button>
            <div
              v-else
              class="branch"
              :class="{ active: !searching && folder.id === entry.id }"
              :style="{ '--level': entry.depth - 1 }"
            >
              <button
                class="expander"
                :aria-label="'展开或收起 ' + entry.name"
                :disabled="!entry.has_children"
                :aria-expanded="!!expanded[entry.id]"
                @click="toggle(entry)"
              >
                <el-icon v-if="entry.has_children"
                  ><ArrowDown v-if="expanded[entry.id]" /><ArrowRight v-else
                /></el-icon>
              </button>
              <button class="folder" :title="entry.name" @click="select('folder', entry)">
                <el-icon><FolderOpened v-if="expanded[entry.id]" /><Folder v-else /></el-icon
                ><span>{{ entry.name }}</span>
              </button>
              <el-dropdown trigger="click" @command="(cmd) => edit(cmd, entry)">
                <button class="icon dots" :aria-label="entry.name + ' 的文件夹操作'">
                  <el-icon><MoreFilled /></el-icon>
                </button>
                <template #dropdown
                  ><el-dropdown-menu>
                    <el-dropdown-item command="create" :disabled="entry.depth >= 10">新建子文件夹</el-dropdown-item>
                    <el-dropdown-item command="rename">重命名</el-dropdown-item>
                    <el-dropdown-item command="move">移动文件夹</el-dropdown-item>
                    <el-dropdown-item command="remove" divided>删除空文件夹</el-dropdown-item>
                  </el-dropdown-menu></template
                >
              </el-dropdown>
            </div>
          </template>
          <p v-if="!treeRows.length" class="hint">创建文件夹来整理网页</p>
        </div>
        <a href="/web-share?legacy=1" class="legacy"
          ><el-icon><Back /></el-icon>切换至旧版列表</a
        >
        <div
          v-if="!mobile"
          class="grip"
          role="separator"
          aria-label="调整文件夹宽度"
          tabindex="0"
          aria-orientation="vertical"
          aria-valuemin="200"
          :aria-valuemax="maxWidth"
          :aria-valuenow="sidebarWidth"
          title="拖动调整宽度，双击重置"
          @pointerdown="startDrag"
          @pointermove="moveDrag"
          @pointerup="finishDrag"
          @lostpointercapture="cancelDrag"
          @dblclick="saveWidth(272)"
          @keydown.left.prevent="saveWidth(sidebarWidth - 12)"
          @keydown.right.prevent="saveWidth(sidebarWidth + 12)"
        ></div>
      </aside>
      <main ref="main">
        <div class="content">
          <nav v-if="scope === 'folder' && !searching" class="crumbs" aria-label="文件夹路径">
            <button @click="select('all')">全部网页</button>
            <template v-for="part in folder.path.slice(0, -1)" :key="part.id">
              <el-icon><ArrowRight /></el-icon><button @click="select('folder', part)">{{ part.name }}</button>
            </template>
          </nav>
          <div class="title-row">
            <h1>
              {{ heading }} <small v-if="total != null">{{ total }}</small>
            </h1>
            <div class="actions" v-if="!trash && !searching">
              <button
                class="action"
                :disabled="folder.depth >= 10"
                aria-label="新建文件夹"
                :title="folder.depth >= 10 ? '文件夹最多 10 层' : '新建文件夹'"
                @click="edit('create', folder)"
              >
                <el-icon><FolderAdd /></el-icon><span>新建文件夹</span>
              </button>
              <router-link
                class="action primary"
                :to="{ path: '/web-share/new', query: scope === 'folder' ? { folder_id: folder.id } : {} }"
                ><el-icon><Plus /></el-icon>新建托管</router-link
              >
            </div>
            <button class="action" v-if="searching" @click="input = ''">退出搜索</button>
          </div>
          <div class="filters">
            <div v-if="!trash" class="tabs">
              <button
                v-for="(label, key) in states"
                :key="key"
                :class="{ chosen: filter === key }"
                @click="filter = key"
              >
                {{ label }}
              </button>
            </div>
            <span v-else class="trash-note">恢复后保持下线</span>
            <label class="sort"
              ><el-icon><Sort /></el-icon>
              <select v-model="sort" aria-label="按更新时间排序">
                <option value="updated_desc">最近更新</option>
                <option value="updated_asc">最早更新</option>
              </select>
            </label>
            <div class="switch">
              <button class="icon" title="卡片视图" :aria-pressed="!compact" @click="compact = false">
                <el-icon><Grid /></el-icon>
              </button>
              <button class="icon" title="列表视图" :aria-pressed="compact" @click="compact = true">
                <el-icon><List /></el-icon>
              </button>
            </div>
          </div>
          <div v-if="searching || (more && projects.length)" class="summary" aria-live="polite">
            {{ searching ? (trash ? '回收站' : '所有目录') + ' · ' : '' }}{{ more || loading ? '已加载' : '共' }}
            {{ projects.length }} 个网页
          </div>
          <div :class="['projects', { compact }]" :aria-busy="loading">
            <article v-for="p in projects" :key="p.id" class="page">
              <router-link :to="details(p)" :aria-label="'管理 ' + p.name" class="cover"
                ><LibraryCover :project="p"
              /></router-link>
              <div class="info">
                <div class="project-heading">
                  <router-link :to="details(p)" :title="p.name">{{ p.name }}</router-link>
                  <el-dropdown trigger="click" @command="(cmd) => edit(cmd, p)">
                    <button class="icon" :aria-label="p.name + ' 的网页操作'">
                      <el-icon><MoreFilled /></el-icon>
                    </button>
                    <template #dropdown
                      ><el-dropdown-menu>
                        <el-dropdown-item command="manage">管理网页</el-dropdown-item>
                        <template v-if="!blocked(p)">
                          <el-dropdown-item v-if="trash" command="restore">恢复为下线</el-dropdown-item>
                          <template v-else>
                            <el-dropdown-item command="rename">重命名</el-dropdown-item>
                            <el-dropdown-item command="move">移动到…</el-dropdown-item>
                            <el-dropdown-item v-if="p.status === 'enabled'" command="disable">下线</el-dropdown-item>
                            <el-dropdown-item command="delete" divided>移入回收站</el-dropdown-item>
                          </template>
                        </template>
                      </el-dropdown-menu></template
                    >
                  </el-dropdown>
                </div>
                <router-link
                  class="url"
                  v-if="p.status === 'enabled' && !blocked(p)"
                  :to="{ path: '/web-share/open', query: { target: p.url, project: p.id } }"
                  :title="p.url"
                  ><span>{{ p.url }}</span
                  ><el-icon><TopRight /></el-icon
                ></router-link>
                <span v-else class="url" :title="p.url">{{ p.url }}</span>
                <p v-if="blocked(p)" class="warning">
                  管理员已{{ p.moderation_status === 'deleted' ? '删除' : '下架' }} · {{ p.moderation_reason }}
                </p>
                <div v-if="searching" class="matches">
                  <span v-for="field in p.match_fields" :key="field">{{ matchNames[field] }}</span>
                  <p v-if="p.match_fields.includes('title')">{{ p.entry_title }}</p>
                  <div>{{ p.folder_path.map((part) => part.name).join(' / ') || '未归档' }}</div>
                </div>
              </div>
              <div class="meta">
                <span :class="p.status"><i class="status-dot"></i>{{ trash ? '已删除' : states[p.status] }}</span>
                <span
                  ><el-icon><component :is="access[p.access_mode].icon" /></el-icon
                  >{{ access[p.access_mode].label }}</span
                >
                <time :datetime="p.update_time" :title="new Date(p.update_time).toLocaleString()">{{
                  relative(p.update_time)
                }}</time>
              </div>
            </article>
          </div>
          <div class="end" aria-live="polite">
            <p v-if="error">{{ error }}</p>
            <button v-if="error" class="action" @click="reload">重新加载</button>
            <template v-else-if="loading"
              >{{ projects.length || scanning ? '仍在查找…' : '正在加载…' }}
              <button v-if="searching" @click="stop">停止</button></template
            >
            <button v-else-if="more" class="action" @click="load(false)">
              加载更多 <el-icon><ArrowDown /></el-icon>
            </button>
            <template v-else-if="!projects.length">{{
              searching ? '没有找到相关网页' : trash ? '回收站是空的' : '这里还没有网页'
            }}</template>
          </div>
        </div>
      </main>
    </div>
    <el-dialog
      v-model="open"
      :title="dialogTitle"
      width="min(420px, 92vw)"
      append-to-body
      :close-on-click-modal="false"
      :close-on-press-escape="!saving"
      :show-close="!saving"
    >
      <form class="library-form" @submit.prevent="submit">
        <template v-if="action === 'create' || action === 'rename'">
          <p v-if="action === 'create'">位置 · {{ subject.name }}</p>
          <el-input
            v-model="text"
            :maxlength="subject.slug ? 256 : 64"
            :placeholder="subject.slug ? '网页名称' : '文件夹名称'"
            autofocus
            clearable
          />
        </template>
        <div v-else-if="action === 'move'" class="picker">
          <p>将「{{ subject.name }}」移至</p>
          <div class="trail">
            <button type="button" @click="pick('0')">{{ subject.slug ? '未归档' : '顶层' }}</button>
            <template v-for="f in picker.breadcrumbs" :key="f.id">
              / <button type="button" @click="pick(f.id)">{{ f.name }}</button></template
            >
          </div>
          <div class="targets">
            <button
              v-for="f in picker.items"
              :key="f.id"
              type="button"
              :disabled="f.id === subject.id && !subject.slug"
              @click="pick(f.id)"
            >
              <el-icon><Folder /></el-icon>{{ f.name }}<el-icon><ArrowRight /></el-icon>
            </button>
            <button type="button" v-if="picker.has_more" @click="pick(target, picker.next_cursor)">加载更多</button>
            <p v-if="picking">正在加载…</p>
            <p v-else-if="!picker.items.length">没有下级文件夹</p>
          </div>
        </div>
        <p v-else>
          确定{{ dialogTitle }}「{{ subject.name }}」{{ action === 'delete' ? '？保留期内可恢复。' : '？' }}
        </p>
        <p class="warning" role="alert" v-if="formError">{{ formError }}</p>
        <div>
          <el-button :disabled="saving" @click="open = false">取消</el-button
          ><el-button
            type="primary"
            native-type="submit"
            :disabled="picking || (action === 'move' && !target)"
            :loading="saving"
            >{{ action === 'move' ? '移动到这里' : '确定' }}</el-button
          >
        </div>
      </form>
    </el-dialog>
  </div>
</template>
<script setup>
import { computed, ref, watch, onMounted, onBeforeUnmount } from 'vue'
import { useRouter } from 'vue-router'
import { useStore } from 'vuex'
import { ElMessage } from 'element-plus'
import {
  ArrowDown,
  ArrowRight,
  Back,
  Box,
  Close,
  Delete,
  Expand,
  Fold,
  Folder,
  FolderAdd,
  FolderOpened,
  Grid,
  List,
  Lock,
  MoreFilled,
  Plus,
  Search,
  Sort,
  TopRight,
  User,
  Connection,
  UserFilled,
} from '@element-plus/icons-vue'
import MyHeader from '@/components/MyHeader.vue'
import LibraryCover from '@/components/LibraryCover.vue'

const { webShareApi: api } = require('@/api/web_projects.cjs')
const { widthFor, normalizeSearch } = require('@/utils/web_library.cjs')
const router = useRouter()
const account = useStore().state.userInfo
const storageKey = 'home-server:web-library:width:' + (account.user_id || account.id)
const scopes = [
  { id: 'all', label: '全部网页', icon: Grid },
  { id: 'unfiled', label: '未归档', icon: Box },
  { id: 'trash', label: '回收站', icon: Delete },
]
const states = { all: '全部', enabled: '已发布', draft: '草稿', disabled: '已下线' }
const matchNames = { name: '名称', title: '标题', url: 'URL' }
const access = {
  owner: { label: '仅自己', icon: Lock },
  members: { label: '指定用户', icon: User },
  authenticated: { label: '登录用户', icon: UserFilled },
  public: { label: '公开', icon: Connection },
}
const root = { id: '0', name: '顶层', path: [], depth: 0 }
const input = ref(''),
  searchBox = ref(null),
  main = ref(null),
  counts = ref({})
const folder = ref(root),
  scope = ref('all'),
  sort = ref('updated_desc'),
  compact = ref(false)
const normalFilter = ref('all'),
  searchFilter = ref('all')
const trash = computed(() => scope.value === 'trash')
const term = computed(() => normalizeSearch(input.value))
const searching = computed(() => !!term.value)
const filter = computed({
  get: () => (searching.value ? searchFilter.value : normalFilter.value),
  set: (value) => {
    if (searching.value) searchFilter.value = value
    else normalFilter.value = value
  },
})
const heading = computed(() =>
  searching.value
    ? '搜索结果'
    : scope.value === 'folder'
    ? folder.value.name
    : scopes.find((t) => t.id === scope.value).label
)
const total = computed(() => (!searching.value && filter.value === 'all' ? counts.value[scope.value] : null))
const viewport = ref(window.innerWidth),
  collapsed = ref(false),
  drawer = ref(false)
const mobile = computed(() => viewport.value <= 920)
const showSide = computed(() => (mobile.value ? drawer.value : !collapsed.value))
const preferred = ref(272),
  drag = ref(null)
const maxWidth = computed(() => Math.min(520, viewport.value - 680))
const sidebarWidth = computed(() =>
  mobile.value ? Math.min(320, viewport.value - 56) : widthFor(drag.value?.width ?? preferred.value, viewport.value)
)
function toggleSide() {
  if (mobile.value) drawer.value = !drawer.value
  else collapsed.value = !collapsed.value
}
function restoreWidth() {
  if (mobile.value) return
  try {
    const value = Number(localStorage.getItem(storageKey))
    if (Number.isFinite(value) && value >= 200 && value <= 520) preferred.value = value
  } catch {
    ElMessage.warning('浏览器未允许读取文件夹宽度')
  }
}
function saveWidth(width) {
  if (mobile.value) return
  preferred.value = widthFor(width, viewport.value)
  try {
    localStorage.setItem(storageKey, String(preferred.value))
  } catch {
    ElMessage.warning('浏览器未允许保存文件夹宽度')
  }
}
function startDrag(event) {
  if (event.button !== 0 || mobile.value) return
  event.currentTarget.setPointerCapture(event.pointerId)
  drag.value = {
    id: event.pointerId,
    startX: event.clientX,
    offset: event.clientX - sidebarWidth.value,
    width: sidebarWidth.value,
  }
}
function moveDrag(event) {
  if (drag.value?.id === event.pointerId) {
    drag.value.width = event.clientX - drag.value.offset
  }
}
function finishDrag(event) {
  if (drag.value?.id !== event.pointerId) return
  if (event.clientX !== drag.value.startX) saveWidth(event.clientX - drag.value.offset)
  drag.value = null
}
function cancelDrag() {
  drag.value = null
}
function resize() {
  viewport.value = window.innerWidth
  cancelDrag()
  if (!mobile.value) drawer.value = false
}
function shortcut(e) {
  if (open.value) return
  if ((e.metaKey || e.ctrlKey) && e.key.toLowerCase() === 'k') {
    e.preventDefault()
    drawer.value = false
    searchBox.value?.focus()
    searchBox.value?.select()
  }
  if (e.key === 'Escape') drawer.value = false
}
watch(mobile, restoreWidth)

const children = ref({}),
  expanded = ref({})
let treeAbort = new AbortController()
const treeRows = computed(() => {
  const rows = []
  function append(parent) {
    const page = children.value[parent.id]
    if (!page) return
    for (const item of page.items) {
      const entry = { ...item, path: [...parent.path, item] }
      rows.push(entry)
      if (expanded.value[item.id]) append(entry)
    }
    if (page.has_more || page.loading || page.failed)
      rows.push({ load: true, id: 'more' + parent.id, parent, loading: page.loading, failed: page.failed })
  }
  append(root)
  return rows
})
async function loadChildren(parent) {
  const previous = children.value[parent.id]
  if (previous?.loading) return
  const { signal } = treeAbort
  const items = previous?.items || []
  children.value[parent.id] = { ...previous, items, loading: true }
  try {
    const page = await api.folders(parent.id, previous?.next_cursor || '', signal)
    if (!signal.aborted) children.value[parent.id] = { ...page, items: items.concat(page.items) }
  } catch (e) {
    if (!signal.aborted) {
      children.value[parent.id] = { ...previous, items, failed: true }
      ElMessage.error(e.message)
    }
  }
}
function toggle(entry) {
  expanded.value[entry.id] = !expanded.value[entry.id]
  if (expanded.value[entry.id] && !children.value[entry.id]) loadChildren(entry)
}
function select(next, entry = root) {
  scope.value = next
  folder.value = entry.path ? entry : { ...entry, path: folder.value.path.slice(0, entry.depth) }
  input.value = ''
  normalFilter.value = 'all'
  drawer.value = false
  if (entry.has_children && !expanded.value[entry.id]) toggle(entry)
}
async function refreshTree(path) {
  treeAbort.abort()
  treeAbort = new AbortController()
  expanded.value = {}
  children.value = {}
  await loadChildren(root)
  for (const node of path) {
    expanded.value[node.id] = true
    await loadChildren(node)
  }
}

const projects = ref([]),
  more = ref(false),
  loading = ref(false),
  scanning = ref(false),
  error = ref('')
let cursor = '',
  request = null,
  timer
const params = computed(() => {
  const range = searching.value && !trash.value ? 'all' : scope.value
  const query = { scope: range, sort: sort.value }
  if (range === 'folder') query.folder_id = folder.value.id
  if (term.value) query.q = term.value
  if (!trash.value && filter.value !== 'all') query.status = filter.value
  return query
})
function stop() {
  clearTimeout(timer)
  request?.abort()
  loading.value = scanning.value = false
  if (searching.value && !cursor && !projects.value.length) error.value = '搜索已停止'
}
function reload() {
  stop()
  projects.value = []
  error.value = ''
  more.value = false
  cursor = ''
  if (main.value) main.value.scrollTop = 0
  if (Array.from(input.value).length > 300) {
    error.value = '搜索内容最多 300 个字符'
    return
  }
  loading.value = true
  timer = setTimeout(() => load(true), searching.value ? 250 : 0)
}
async function load(first) {
  if (!first && loading.value) return
  request = new AbortController()
  const { signal } = request
  const base = projects.value.length
  loading.value = true
  try {
    do {
      const query = { ...params.value, limit: 20 - (projects.value.length - base) }
      if (cursor) query.cursor = cursor
      else if (!searching.value) query.include_counts = 1
      const page = await api.library(query, signal)
      if (signal.aborted) return
      projects.value.push(...page.items)
      if (page.counts) counts.value = page.counts
      cursor = page.next_cursor
      more.value = page.has_more
      scanning.value = page.continuation === 'scan' && more.value && projects.value.length - base < 20
    } while (scanning.value && !signal.aborted)
  } catch (e) {
    if (signal.aborted) return
    if ([401, 403].includes(e.status)) {
      projects.value = []
      counts.value = {}
      treeAbort.abort()
      children.value = {}
    }
    error.value = e.message || '网页列表加载失败'
  } finally {
    if (!signal.aborted) loading.value = scanning.value = false
  }
}
watch(searching, () => {
  searchFilter.value = 'all'
})
watch(params, reload)
const details = (p) => '/web-share/' + p.id
const blocked = (p) => p.moderation_status && p.moderation_status !== 'normal'
function relative(value) {
  const date = new Date(value)
  const minutes = Math.floor((Date.now() - date.getTime()) / 60000)
  if (minutes < 1) return '刚刚'
  if (minutes < 60) return minutes + ' 分钟前'
  if (minutes < 1440) return Math.floor(minutes / 60) + ' 小时前'
  if (minutes < 10080) return Math.floor(minutes / 1440) + ' 天前'
  return date.toLocaleDateString()
}

const open = ref(false),
  saving = ref(false),
  formError = ref(''),
  text = ref(''),
  subject = ref(root),
  action = ref('')
const picker = ref({ items: [], breadcrumbs: [] }),
  target = ref(''),
  picking = ref(false)
let selectionRequest
const dialogTitle = computed(
  () =>
    ({
      create: '新建文件夹',
      rename: '重命名',
      move: '移动',
      remove: '删除空文件夹',
      delete: '移入回收站',
      restore: '恢复网页',
      disable: '下线网页',
    }[action.value])
)
function edit(cmd, item) {
  if (cmd === 'manage') {
    router.push(details(item))
    return
  }
  subject.value = item
  action.value = cmd
  text.value = cmd === 'rename' ? item.name : ''
  formError.value = ''
  drawer.value = false
  picking.value = false
  open.value = true
  if (cmd === 'move') {
    picker.value = { items: [], breadcrumbs: [] }
    pick('0')
  }
}
async function pick(id, next = '') {
  selectionRequest?.abort()
  selectionRequest = new AbortController()
  const { signal } = selectionRequest
  target.value = ''
  picking.value = true
  formError.value = ''
  try {
    const page = await api.folders(id, next, signal)
    if (signal.aborted) return
    if (next) page.items = picker.value.items.concat(page.items)
    picker.value = page
    target.value = id
  } catch (e) {
    if (!signal.aborted) formError.value = e.message
  } finally {
    if (!signal.aborted) picking.value = false
  }
}
watch(open, (visible) => {
  if (!visible) selectionRequest?.abort()
})
async function submit() {
  if (saving.value || picking.value) return
  const item = subject.value,
    cmd = action.value,
    name = text.value.trim()
  if ((cmd === 'rename' || cmd === 'create') && !name) {
    formError.value = '请填写名称'
    return
  }
  saving.value = true
  formError.value = ''
  try {
    if (item.slug) {
      if (cmd === 'move') await api.moveProject(item, target.value)
      else if (cmd === 'rename') await api.updateProject(item.id, item.revision, { name })
      else if (cmd === 'delete') await api.deleteProject(item.id, item.revision)
      else if (cmd === 'restore') await api.restoreProject(item.id, item.revision)
      else if (cmd === 'disable') await api.disableProject(item.id, item.revision)
    } else {
      if (cmd === 'create') await api.createFolder(item.id, name)
      else if (cmd === 'remove') await api.deleteFolder(item)
      else if (cmd === 'rename') await api.updateFolder(item, { name })
      else await api.updateFolder(item, { parent_id: target.value })
      if (cmd !== 'create' && folder.value.path.some((f) => f.id === item.id)) select('all')
      await refreshTree(cmd === 'create' ? item.path : folder.value.path)
    }
    open.value = false
    ElMessage.success(dialogTitle.value + '成功')
    reload()
  } catch (e) {
    formError.value = e.message
    if (e.status === 409 || e.status === 404) {
      reload()
      await refreshTree(folder.value.path)
      if (e.status === 409 && e.message.includes('revision')) formError.value = '内容已更新，请关闭窗口后重新选择'
    }
  } finally {
    saving.value = false
  }
}
onMounted(() => {
  restoreWidth()
  loadChildren(root)
  reload()
  window.addEventListener('resize', resize)
  window.addEventListener('keydown', shortcut)
})
onBeforeUnmount(() => {
  stop()
  treeAbort.abort()
  selectionRequest?.abort()
  window.removeEventListener('resize', resize)
  window.removeEventListener('keydown', shortcut)
})
</script>
<style scoped>
.library {
  --teal: #116951;
  --line: #e0e9e6;
  --muted: #5d726d;
  --panel: #f6f9f8;
  display: flex;
  flex-direction: column;
  height: 100vh;
  height: 100dvh;
  background: white;
  color: #172e2a;
  font: 14px/1.5 -apple-system, BlinkMacSystemFont, 'Segoe UI', 'PingFang SC', 'Microsoft YaHei', sans-serif;
}
.library :is(a, button),
.library-form button:not(.el-button) {
  color: inherit;
  text-decoration: none;
  cursor: pointer;
}
.library button,
.library select,
.library input,
.library-form button:not(.el-button) {
  border: 0;
  background: none;
  padding: 0;
  font: inherit;
}
.library :is(button, select):disabled,
.library-form button:disabled {
  cursor: default;
  opacity: 0.42;
}
.library button:not(:disabled):hover,
.library a:hover,
.library-form button:not(.el-button):hover {
  color: var(--teal);
}
.library .icon,
.expander {
  display: inline-grid;
  place-items: center;
  width: 32px;
  height: 32px;
  flex-shrink: 0;
  border-radius: 8px;
  color: var(--muted);
  font-size: 17px;
}
.library .icon:hover {
  background: #e6efec;
}
.library .el-icon,
.library-form .el-icon {
  flex-shrink: 0;
}
.library .library-header {
  position: relative;
  flex: none;
  background: #fff;
  border-bottom: 1px solid var(--line);
}
.library :deep(.header-inner) {
  display: grid;
  grid-template-columns: 1fr minmax(260px, 34%) 1fr;
  gap: 16px;
  padding: 0 24px;
  max-width: none;
  height: 67px;
  min-height: 0;
}
.library :deep(.header-user) {
  justify-self: end;
}
.brand,
.brand a,
.search,
.project-heading,
.scope,
.heading,
.folder,
.branch,
.actions,
.action,
.title-row,
.meta,
.meta span,
.url,
.tabs,
.filters,
.sort,
.switch,
.crumbs,
.legacy {
  display: flex;
  align-items: center;
}
.brand {
  gap: 15px;
  white-space: nowrap;
}
.brand a {
  gap: 10px;
  font-size: 17px;
  letter-spacing: -0.6px;
}
.brand .section {
  font-size: 14px;
  font-weight: 600;
  border-left: 1px solid #d6e3df;
  padding-left: 16px;
  letter-spacing: 0;
}
.search {
  background: #f4f7f6;
  border: 1px solid var(--line);
  height: 40px;
  padding: 0 10px 0 13px;
  border-radius: 11px;
  gap: 10px;
  color: var(--muted);
}
.search:focus-within {
  border-color: #68a595;
  box-shadow: 0 0 0 3px #14755c13;
  background: #fff;
}
.search input {
  min-width: 0;
  flex: 1;
  outline: none;
  color: #1d3833;
}
.search input::placeholder {
  color: #778a85;
}
.search kbd {
  font-size: 12px;
  background: #fff;
  border: 1px solid var(--line);
  border-radius: 5px;
  padding: 1px 6px;
}
.workspace {
  display: flex;
  flex: 1;
  min-height: 0;
  position: relative;
}
aside {
  position: relative;
  display: flex;
  flex-direction: column;
  width: var(--side);
  flex: none;
  background: var(--panel);
  border-right: 1px solid var(--line);
}
.tree {
  overflow: auto;
  padding: 17px 14px;
  flex: 1;
  scrollbar-width: thin;
}
.library .scope {
  height: 42px;
  width: 100%;
  padding: 0 13px;
  gap: 12px;
  border-radius: 10px;
  color: #415855;
  margin-bottom: 4px;
}
.scope small {
  margin-left: auto;
  font-size: 12px;
}
.scope .el-icon {
  font-size: 16px;
}
.library .scope.active,
.branch.active {
  background: #e1f1eb;
  color: var(--teal);
  font-weight: 600;
}
.scope:hover,
.branch:hover {
  background: #ecf3f0;
}
.heading {
  border-top: 1px solid var(--line);
  padding: 14px 0 4px 6px;
  margin: 20px 8px 0;
  color: var(--muted);
  font-size: 12px;
  font-weight: 600;
  justify-content: space-between;
}
.branch {
  min-height: 40px;
  gap: 3px;
  color: #425854;
  padding-left: calc(var(--level) * var(--indent));
  border-radius: 8px;
}
.library .expander {
  width: 19px;
  font-size: 12px;
}
.library .folder {
  flex: 1;
  min-width: 0;
  gap: 9px;
  text-align: left;
  height: 36px;
}
.folder span,
.project-heading a,
.url span,
.url,
.meta span,
.crumbs button {
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}
.folder .el-icon,
.targets button .el-icon:first-child {
  color: #e8a42c;
  font-size: 18px;
}
.folder .el-icon :deep(path) {
  fill: #f5c46a;
}
.branch .dots {
  opacity: 0;
}
.branch:hover .dots,
.branch:focus-within .dots {
  opacity: 1;
}
.library .more-tree,
.hint,
.library .legacy {
  padding: 10px 14px;
  font-size: 13px;
  color: var(--muted);
}
.library .legacy {
  padding: 20px 28px;
  gap: 9px;
  border-top: 1px solid var(--line);
}
.library .grip {
  position: absolute;
  right: -6px;
  top: 0;
  bottom: 0;
  width: 12px;
  cursor: col-resize;
  touch-action: none;
  user-select: none;
  z-index: 1;
}
.grip:before,
.grip:after {
  content: '';
  position: absolute;
  left: 50%;
  top: 50%;
  transform: translate(-50%, -50%);
  border-radius: 3px;
  width: 4px;
  height: 36px;
  background: #becfc9;
}
.grip:after {
  opacity: 0;
  height: 100%;
  width: 2px;
}
.grip:hover:after,
.resizing .grip:after {
  opacity: 1;
  background: #63a18f;
}
.resizing {
  user-select: none;
  cursor: col-resize;
}
main {
  overflow: auto;
  flex: 1;
  min-width: 0;
  container-type: inline-size;
}
.content {
  max-width: 1656px;
  margin: auto;
  padding: 34px 44px 64px;
}
.title-row,
.project-heading {
  justify-content: space-between;
  gap: 16px;
}
h1 {
  font-size: 28px;
  line-height: 1.32;
  letter-spacing: -0.04em;
  margin: 0;
  overflow-wrap: anywhere;
}
h1 small {
  display: inline-block;
  padding: 3px 8px;
  border-radius: 8px;
  vertical-align: middle;
  font-size: 14px;
  color: #586d68;
  background: #eff4f2;
  letter-spacing: 0;
}
.actions {
  gap: 10px;
  flex-shrink: 0;
}
.library .action {
  font-size: 13px;
  font-weight: 600;
  border-radius: 10px;
  height: 40px;
  padding: 0 15px;
  gap: 8px;
  justify-content: center;
  color: #344b46;
  border: 1px solid #d7e1de;
  box-shadow: 0 2px 4px #14322806;
}
.action .el-icon {
  font-size: 16px;
}
.library .primary,
.library .primary:hover {
  background: var(--teal);
  border-color: var(--teal);
  color: white;
  box-shadow: 0 2px 5px #11695121;
}
.library .primary:hover {
  background: #08533f;
}
.crumbs {
  gap: 8px;
  font-size: 13px;
  color: var(--muted);
  flex-wrap: wrap;
  margin: 0 0 14px;
}
.crumbs button {
  max-width: 200px;
}
.filters {
  gap: 18px;
  margin: 13px 0 22px;
  border-bottom: 1px solid var(--line);
  min-height: 56px;
  color: var(--muted);
}
.tabs {
  gap: 28px;
}
.tabs button {
  position: relative;
  white-space: nowrap;
  height: 56px;
}
.tabs .chosen {
  color: var(--teal);
  font-weight: 600;
}
.chosen:after {
  content: '';
  position: absolute;
  bottom: -1px;
  left: 0;
  right: 0;
  height: 3px;
  border-radius: 3px;
  background: var(--teal);
}
.sort {
  gap: 5px;
  font-size: 13px;
  margin-left: auto;
}
.sort select {
  cursor: pointer;
  color: #39524b;
}
.switch {
  padding: 3px;
  background: #f2f6f4;
  border-radius: 9px;
}
.switch .icon {
  height: 28px;
  font-size: 15px;
}
.switch .icon[aria-pressed='true'] {
  background: white;
  color: #20463c;
  box-shadow: 0 1px 4px #0c261727;
}
.summary {
  margin: -6px 0 16px;
  font-size: 13px;
  color: var(--muted);
}
.projects {
  display: grid;
  grid-template-columns: repeat(auto-fit, minmax(min(100%, 290px), 1fr));
  gap: 20px;
}
.page {
  display: flex;
  flex-direction: column;
  min-width: 0;
  max-width: 400px;
  background: white;
  border: 1px solid var(--line);
  border-radius: 16px;
  overflow: hidden;
  box-shadow: 0 2px 5px #14352e06;
  transition: box-shadow 0.16s, border-color 0.16s;
}
.page:hover {
  box-shadow: 0 5px 16px #14352e0d;
  border-color: #c5d9d2;
}
.cover {
  display: block;
  overflow: hidden;
}
.info {
  min-width: 0;
  padding: 11px 16px 0;
}
.project-heading a {
  min-width: 0;
  font-weight: 600;
  font-size: 16px;
}
.library .url {
  gap: 6px;
  color: #70857f;
  font: 12px/20px ui-monospace, monospace;
}
.meta {
  font-size: 12px;
  margin-top: auto;
  padding: 17px 17px 16px;
  color: var(--muted);
  gap: 12px;
}
.meta span {
  gap: 5px;
}
.meta span + span {
  padding-left: 12px;
  border-left: 1px solid var(--line);
}
.meta .status-dot {
  width: 7px;
  height: 7px;
  border-radius: 50%;
  background: #93a5ad;
}
.meta .enabled {
  color: #117853;
}
.enabled .status-dot {
  background: #1bb381;
}
.meta .disabled,
.warning {
  color: #b36209;
}
.disabled .status-dot {
  background: #db932b;
}
.meta time {
  margin-left: auto;
  white-space: nowrap;
}
.matches,
.warning {
  font-size: 12px;
  overflow-wrap: anywhere;
  margin: 9px 0 0;
}
.matches {
  color: #5e746d;
}
.matches div {
  margin-top: 7px;
}
.matches span {
  display: inline-block;
  font-size: 11px;
  padding: 2px 6px;
  background: #e7f4ee;
  color: var(--teal);
  border-radius: 5px;
  margin-right: 5px;
}
.matches p {
  margin: 6px 0 0;
}
.compact {
  display: block;
}
.compact .page {
  flex-direction: row;
  align-items: center;
  border-width: 0 0 1px;
  border-radius: 0;
  max-width: none;
  gap: 20px;
  padding: 15px 0;
  box-shadow: none;
}
.compact .cover {
  width: 118px;
  border-radius: 8px;
}
.compact .info {
  padding: 0;
  flex: 1;
}
.compact .meta {
  margin: 0;
  min-width: 245px;
  padding: 0;
}
.end {
  display: flex;
  align-items: center;
  justify-content: center;
  flex-direction: column;
  color: var(--muted);
  padding: 32px 0;
  gap: 10px;
}
.library-form {
  word-break: break-word;
}
.library-form > div:last-child {
  text-align: right;
  margin-top: 24px;
}
.library-form .trail {
  padding: 10px 0;
  line-height: 2;
  color: var(--primary-color);
}
.targets {
  border: 1px solid var(--border-color);
  padding: 6px;
  border-radius: 9px;
  max-height: 32vh;
  overflow: auto;
}
.library-form .targets button {
  display: flex;
  align-items: center;
  width: 100%;
  padding: 10px;
  gap: 10px;
  text-align: left;
  overflow-wrap: anywhere;
}
.targets button:hover {
  background: #f0f6f3;
  border-radius: 6px;
}
.targets button :last-child {
  margin-left: auto;
}
.targets p {
  text-align: center;
  color: var(--text-secondary);
}
@container (max-width:1000px) {
  .content {
    padding: 28px 26px;
  }
  .projects {
    gap: 16px;
  }
}
@container (max-width:740px) {
  .compact .cover {
    display: none;
  }
  .compact .page {
    display: block;
  }
  .compact .meta {
    margin: 8px 0 0;
  }
  .content {
    padding: 24px 18px;
  }
  .title-row {
    gap: 8px;
  }
  h1 {
    font-size: 23px;
  }
  .tabs {
    gap: 18px;
  }
  .filters {
    gap: 10px;
  }
}
@container (max-width:540px) {
  .action span:not(.el-icon) {
    display: none;
  }
  .actions {
    gap: 6px;
  }
  .library .action {
    height: 36px;
    padding: 0 10px;
  }
  .filters {
    margin: 5px 0 15px;
    flex-wrap: wrap;
    gap: 8px;
    font-size: 13px;
  }
  .tabs {
    gap: 13px;
  }
  .sort {
    font-size: 12px;
  }
  .sort .el-icon {
    display: none;
  }
  .switch {
    padding: 2px;
  }
  .switch .icon {
    width: 27px;
    font-size: 13px;
  }
  .projects {
    grid-template-columns: 1fr;
  }
  .page {
    max-width: none;
  }
  .meta {
    font-size: 12px;
  }
  .info {
    padding-inline: 14px;
  }
  .branch .dots {
    opacity: 1;
  }
}
@media (max-width: 1100px) {
  .brand {
    gap: 8px;
  }
  .brand .section {
    padding-left: 10px;
  }
  .brand a {
    font-size: 15px;
  }
}
@media (max-width: 920px) {
  aside {
    position: absolute;
    left: 0;
    top: 0;
    bottom: 0;
    z-index: 6;
  }
  .library .scrim {
    position: absolute;
    inset: 0;
    background: #142e2940;
    z-index: 5;
  }
  .branch .dots {
    opacity: 1;
  }
  .brand .section {
    display: none;
  }
  .library :deep(.header-inner) {
    padding: 0 14px;
    gap: 10px;
  }
  .library :deep(.header-user .identity-text) {
    display: none;
  }
}
@media (max-width: 720px) {
  .library :deep(.header-inner) {
    grid-template-columns: 1fr auto;
    height: auto;
    gap: 9px 6px;
    padding: 10px 14px 12px;
  }
  .search {
    grid-row: 2;
    grid-column: 1/-1;
    height: 38px;
  }
  .search kbd {
    display: none;
  }
  .brand img {
    width: 30px;
    height: 30px;
  }
  .brand a {
    gap: 7px;
  }
}
@media (max-width: 355px) {
  .library :deep(.header-user .el-button) {
    display: none;
  }
  .brand a {
    font-size: 14px;
  }
}
@media (hover: none) {
  .branch .dots {
    opacity: 1;
  }
}
</style>
