<template>
  <MyHeader />
  <main class="page-container shell" :class="{ edit: editing, settings: sheet }">
    <div class="heading">
      <h1>PDF 转图片</h1>
      <button class="hist" :disabled="!!busy" @click="showHistory">
        <el-icon><Clock /></el-icon>最近导出
      </button>
    </div>
    <input ref="fileInput" type="file" accept=".pdf,application/pdf" multiple hidden @change="chooseInput" />
    <el-alert v-if="error" type="error" :title="error" show-icon @close="error = ''" />
    <section v-if="busy" class="progress-view" aria-live="polite">
      <el-icon :size="50"><Upload /></el-icon>
      <h2>{{ busy }}</h2>
      <el-progress :percentage="progress" />
      <p>请保持页面打开。上传中断后，重新选择同一文件可以续传。</p>
      <button class="light" @click="startNew">停止上传</button>
    </section>
    <section v-else-if="!current && !editing" class="emptyspace">
      <div class="droparea" @dragover.prevent @drop.prevent="choose($event.dataTransfer.files)">
        <div class="stack" aria-hidden="true">
          <div v-for="i in 3" :key="i">
            <svg class="paper" viewBox="0 0 120 168" xmlns="http://www.w3.org/2000/svg">
              <rect width="120" height="168" :fill="['#efc395', '#fffef3', '#f9e6c4'][i - 1]" />
              <text x="12" y="27" fill="#1f4943" font-weight="700" font-size="10" letter-spacing="2">
                {{ i === 3 ? '山野之间' : '旅行手记' }}
              </text>
              <path d="M12 38H84 M12 43H62" stroke="#558276" stroke-width="2" />
              <circle cx="80" cy="79" r="16" fill="#eca04b" />
              <path d="M0 100L28 73L43 90L61 60L120 110V168H0" fill="#98b1a7" />
              <path d="M0 118L36 91L58 105L89 81L120 117V168H0" fill="#457476" />
              <path d="M0 105L33 133L79 128L120 101V168H0" fill="#194945" />
              <path d="M24 140L94 136L57 154Z" fill="#93bdb2" />
            </svg>
          </div>
          <b
            ><el-icon :size="22"><Upload /></el-icon
          ></b>
        </div>
        <h2><span class="desk">拖入 PDF，或从设备选择</span><span class="mob">选择要转换的 PDF</span></h2>
        <p>逐页导出高清图片，也可以横向或纵向拼接。</p>
        <button class="primary" @click="fileInput.click()">
          <el-icon><Plus /></el-icon>选择 PDF
        </button>
        <small>每份最大 2 GiB · 支持多选，逐份处理</small>
      </div>
      <div class="keep">
        <div class="pin">
          <el-icon><Lock /></el-icon>
        </div>
        <div>
          <b>仅自己可见</b>
          <p>原件上传至家庭服务器，成图保留 24 小时。</p>
        </div>
        <label class="checkline"
          >原件保留
          <select v-model="retention" :disabled="removeAfter">
            <option :value="1800">30 分钟</option>
            <option :value="7200">2 小时</option>
            <option :value="86400">24 小时</option>
          </select>
        </label>
        <label class="checkline"><input type="checkbox" v-model="removeAfter" />转换后删除原件</label>
      </div>
      <button v-if="inputFiles.length" class="next-file" @click="nextFile">继续上传 {{ inputFiles[0].name }}</button>
    </section>
    <template v-if="editing">
      <section class="workroom">
        <div class="selection" :inert="sheet || undefined">
          <div class="file-row">
            <span class="pdf-file"
              ><el-icon :size="32"><Document /></el-icon
            ></span>
            <div class="filename">
              <b :title="source.name">{{ source.name }}</b
              ><span
                >{{ count }} 页 · {{ size(source.size_bytes) }} ·
                {{ source.retention === 'after_use' ? '用完删除' : time(source.expires_at) + ' 到期' }}</span
              >
            </div>
            <button class="change" @click="fileInput.click()">更换文件</button>
            <button aria-label="删除原件" @click="removeOriginal">
              <el-icon :size="17"><Delete /></el-icon>
            </button>
          </div>
          <div class="toolbar">
            <span class="pick"
              >选择页面 <em>{{ selected.length }} / {{ count }}</em></span
            >
            <div class="pickbtn">
              <button @click="selectSet(selected.length === count ? 'none' : 'all')">
                {{ selected.length === count ? '清空' : '全选' }}
              </button>
              <button @click="selectSet('reverse')">反选</button>
              <button @click="rangeOpen = true">
                <b
                  >页码范围 <el-icon><ArrowDown /></el-icon
                ></b>
              </button>
            </div>
          </div>
          <el-pagination
            v-if="count > perBlock"
            v-model:current-page="pageBlock"
            small
            layout="prev,pager,next,jumper"
            :pager-count="5"
            :page-size="perBlock"
            :total="count"
          />
          <div class="thumbs">
            <div v-for="n in pages" :key="n" class="tile" :class="{ chosen: picked.has(n) }">
              <button class="preview-box" :aria-label="'选择第 ' + n + ' 页'" :aria-pressed="picked.has(n)" @click="toggle(n)">
                <span class="tick"
                  ><el-icon v-if="picked.has(n)" :size="14"><Check /></el-icon
                ></span>
                <img class="paper" :src="thumb(n)" loading="lazy" :alt="'第 ' + n + ' 页'" :style="imgStyle(n)" />
              </button>
              <div class="caption">
                <span>第 {{ n }} 页</span>
                <div>
                  <button :aria-label="'放大第 ' + n + ' 页'" @click="showLarge(thumb(n), rotations[n])">
                    <el-icon><View /></el-icon>
                  </button>
                  <button :aria-label="'旋转第 ' + n + ' 页'" @click="rotations[n] = ((rotations[n] || 0) + 90) % 360">
                    <el-icon><RefreshRight /></el-icon>
                  </button>
                </div>
              </div>
            </div>
          </div>
          <button v-if="inputFiles.length" class="next-file" @click="nextFile">下一份 · {{ inputFiles[0].name }}</button>
        </div>
        <div v-if="sheet" class="veil" @click="closePanel"></div>
        <div class="params" :role="sheet ? 'dialog' : 'region'" aria-label="导出设置">
          <div class="handle"></div>
          <div class="setting-title">
            <h2>导出设置</h2>
            <span class="selected-count">已选 {{ selected.length }} 页</span>
            <button class="x" aria-label="收起" @click="closePanel">
              <el-icon><Close /></el-icon>
            </button>
          </div>
          <label>导出方式</label>
          <div class="modes">
            <button
              v-for="[id, label, icon] in modes"
              :key="id"
              :class="{ active: settings.mode === id }"
              :aria-pressed="settings.mode === id"
              @click="settings.mode = id"
            >
              <el-icon :size="21" :class="{ horizontal: id === 'horizontal' }"><component :is="icon" /></el-icon>{{ label }}
            </button>
          </div>
          <div v-if="selected.length" class="form-row">
            <label>{{ separate ? '导出' : '拼接' }}顺序</label
            ><button @click="orderOpen = true">
              调整顺序 <el-icon><Rank /></el-icon>
            </button>
          </div>
          <div v-if="selected.length" class="order">
            <div v-for="n in ordered" :key="n"><img class="paper" :src="thumb(n)" alt="" :style="imgStyle(n)" />第 {{ n }} 页</div>
            <span v-if="selected.length > 3">…</span>
          </div>
          <label>图片格式</label>
          <div class="formats">
            <button
              v-for="[id, label] in formats"
              :key="id"
              :class="{ current: settings.format === id }"
              :aria-pressed="settings.format === id"
              @click="settings.format = id"
            >
              {{ label }}
            </button>
          </div>
          <label v-if="settings.format !== 'png'" class="quality"
            >画质 {{ settings.quality }}<input aria-label="画质" type="range" v-model.number="settings.quality" min="1" max="100"
          /></label>
          <label for="resolution">分辨率</label>
          <select id="resolution" v-model="choice" class="res" @change="resolution">
            <option v-for="d in dpiList" :key="d" :value="String(d)">
              {{ d }} DPI {{ d === 200 ? '推荐' : d === 300 ? '超清' : d === 600 ? '印刷' : '' }}
            </option>
            <option value="custom">自定义 DPI</option>
            <option value="px">按{{ settings.mode === 'horizontal' ? '高度' : '宽度' }}指定像素</option>
          </select>
          <input
            v-if="choice === 'custom'"
            v-model.number="settings.dpi"
            type="number"
            min="36"
            max="1200"
            class="res"
            aria-label="自定义 DPI，36 至 1200"
          />
          <input
            v-if="choice === 'px'"
            v-model.number="settings.pixels"
            type="number"
            min="1"
            max="500000"
            class="res"
            aria-label="像素"
          />
          <button class="more" :aria-expanded="expanded" @click="expanded = !expanded">
            <span
              ><el-icon><Setting /></el-icon>更多设置</span
            >
            <small
              >{{ separate ? '逐页' : settings.align ? (settings.mode === 'vertical' ? '等宽' : '等高') : '原比例' }} ·
              {{
                settings.background === 'white'
                  ? '白底'
                  : settings.background === 'transparent' && settings.format === 'png'
                  ? '透明'
                  : '背景'
              }}
              <el-icon><ArrowDown /></el-icon
            ></small>
          </button>
          <div v-if="expanded" class="advanced">
            <label v-if="!separate"
              ><input type="checkbox" v-model="settings.align" />自动统一{{ settings.mode === 'vertical' ? '宽度' : '高度' }}</label
            >
            <label v-if="!separate">页间距（px）<input type="number" min="0" max="10000" v-model.number="settings.gap" /></label>
            <label
              >底色 <button @click="settings.background = 'white'">白色</button
              ><button v-if="settings.format === 'png'" @click="settings.background = 'transparent'">透明</button>
              <input
                type="color"
                aria-label="自定义底色"
                :value="settings.background.startsWith('#') ? settings.background : '#ffffff'"
                @input="settings.background = $event.target.value"
              />
            </label>
            <label><input type="checkbox" v-model="settings.zip" />多张图片同时生成 ZIP</label>
          </div>
          <div class="sum" aria-live="polite" v-if="amount">
            <div>
              <span>预计输出</span><b>{{ amount }} 张 {{ fmt }}</b>
            </div>
            <small>{{ amount > 1 ? '首张 ' : '' }}{{ dim(plan.sheets[0]) }}</small>
          </div>
          <p class="status-text" v-else>{{ previewError || (selected.length ? '正在计算尺寸…' : '请先选择页面') }}</p>
          <p class="status-text" v-if="!separate && amount > 1">
            当前格式需分成 {{ amount }} 张，{{
              plan.segments
                .slice(0, 4)
                .map((a) => '第 ' + a[0] + '–' + a[a.length - 1] + ' 页')
                .join('、')
            }}{{ amount > 4 ? '…' : '' }}
          </p>
          <p class="status-text" v-if="full">
            待处理 {{ pending }} / {{ limit }}，结束一个任务后可继续。<button @click="showHistory">查看最近导出</button>
          </p>
          <button class="primary" :disabled="submitting || !amount || full" @click="submit">
            <el-icon><Download /></el-icon
            >{{ submitting ? '提交中' : separate ? '导出图片' : amount > 1 ? '确认分段导出' : '导出长图' }}
          </button>
        </div>
      </section>
      <div v-if="!sheet" class="mobile-bar">
        <div>
          <b>已选 {{ selected.length }} 页</b><small>{{ modeName }} · {{ fmt }}</small>
        </div>
        <button class="primary" ref="panelButton" @click="sheet = true">
          导出设置 <el-icon><ArrowUp /></el-icon>
        </button>
      </div>
    </template>
    <template v-if="current">
      <div v-if="current.status !== 'completed'" class="progress-view" aria-live="polite">
        <div class="mini-stack" v-if="source && source.retention !== 'after_use' && current.client_request_id === lastRequest">
          <img class="paper" v-for="n in ordered" :key="n" :src="thumb(n)" alt="" :style="imgStyle(n)" />
        </div>
        <h2>{{ current.status === 'running' && current.done === current.total ? '正在编码和打包' : labels[current.status] }}</h2>
        <p>{{ current.name }}</p>
        <div v-if="running">
          <div class="progress-track"><i :style="{ width: Math.round((100 * current.done) / current.total) + '%' }"></i></div>
          <div class="progress-info">
            <span>已渲染 {{ current.done }} / {{ current.total }} 页</span
            ><b>{{ Math.round((100 * current.done) / current.total) }}%</b>
          </div>
          <div class="progress-tip">
            <el-icon><Clock /></el-icon>离开页面后，仍可在「最近导出」查看进度。
          </div>
        </div>
        <p v-else class="status-text">{{ current.message }}</p>
        <div class="progress-actions">
          <button class="light" v-if="running" @click="change(current, 'cancel')">取消导出</button>
          <button class="light" v-if="!running && source && source.retention !== 'after_use'" @click="returnToPages">
            返回选页
          </button>
          <button class="primary" @click="nextFile">{{ inputFiles.length ? '处理下一份' : '继续转换其他文件' }}</button>
        </div>
      </div>
      <div v-else class="result-grid">
        <div class="poster" :class="{ multiple: pictures.length > 1 }">
          <div v-for="pic in pictures" class="result-item" :key="pic.temp_file_id">
            <button @click="showLarge(api.content(pic.temp_file_id, true))">
              <img :src="resultURL(pic) + '?preview=thumb'" loading="lazy" :alt="pic.name" />
            </button>
            <a v-if="pictures.length > 1" :href="resultURL(pic)" :download="pic.name">{{ pic.name }} ↓</a>
          </div>
          <button class="full-image" v-if="pictures.length === 1" @click="showLarge(api.content(pictures[0].temp_file_id, true))">
            <el-icon><View /></el-icon>查看大图
          </button>
        </div>
        <div class="success">
          <span class="badge"
            ><el-icon :size="25"><Check /></el-icon
          ></span>
          <h2>{{ pictures.length === 1 && current.total > 1 ? '长图已生成' : pictures.length + ' 张图片已生成' }}</h2>
          <p>{{ current.name }}</p>
          <div class="result-meta">
            <div>
              <span>导出页面</span><b>{{ current.total }} 页</b>
            </div>
            <div>
              <span>{{ pictures.length > 1 ? '首张' : '图片' }}尺寸</span><b>{{ dim(pictures[0]) }}</b>
            </div>
            <div>
              <span>图片大小</span><b>{{ size(pictures.reduce((a, b) => a + b.size_bytes, 0)) }}</b>
            </div>
            <div>
              <span>保留到</span><b>{{ time(current.expires_at) }}</b>
            </div>
          </div>
          <div class="save-actions">
            <a
              v-if="hasZip || pictures.length === 1"
              class="primary"
              :href="resultURL(hasZip || pictures[0])"
              :download="(hasZip || pictures[0]).name"
              ><el-icon><Download /></el-icon
              >{{ hasZip ? '全部下载 ZIP' : '下载 ' + pictures[0].name.split('.').pop().toUpperCase() }}</a
            >
            <p v-else>点击各图片下方的文件名分别下载</p>
            <button v-if="canShare" class="light" @click="share">
              <el-icon><Share /></el-icon>分享
            </button>
          </div>
          <div class="redo">
            <button v-if="source && source.retention !== 'after_use'" @click="returnToPages">
              {{ current.client_request_id === lastRequest ? '重新调整' : '返回选页' }}
            </button>
            <button @click="nextFile">{{ inputFiles.length ? '处理下一份' : '转换其他文件' }}</button>
            <button @click="change(current, 'remove')">删除结果</button>
          </div>
        </div>
      </div>
    </template>
    <el-dialog v-model="rangeOpen" title="选择页面" width="min(420px,94vw)">
      <form class="page-range" @submit.prevent="selectRange">
        <div>
          <button type="button" @click="selectSet('odd')">奇数页</button
          ><button type="button" @click="selectSet('even')">偶数页</button
          ><button type="button" @click="selectSet('none')">清空</button>
        </div>
        <input v-model="range" placeholder="例如 7,2-4,1" aria-label="页码范围" /><small
          >按输入顺序排列，重复页只保留第一次。</small
        >
        <p role="alert">{{ rangeError }}</p>
        <button class="primary" type="submit">应用页码</button>
      </form>
    </el-dialog>
    <el-dialog v-model="orderOpen" title="调整顺序" width="min(460px,94vw)">
      <div class="order-list">
        <div
          v-for="(n, i) in selected"
          :key="n"
          draggable="true"
          @dragstart="drag = i"
          @dragover.prevent
          @drop.prevent="move(drag, i)"
        >
          <el-icon><Rank /></el-icon>第 {{ n }} 页
          <button @click="move(i, i - 1)" :disabled="!i">前移</button>
          <button @click="move(i, i + 1)" :disabled="i + 1 === selected.length">后移</button>
        </div>
      </div>
      <div class="order-buttons">
        <button @click="selected = [...selected].sort((a, b) => a - b)">恢复原序</button
        ><button class="primary" @click="orderOpen = false">完成</button>
      </div>
    </el-dialog>
    <el-dialog v-model="historyOpen" title="最近导出" width="min(600px,96vw)">
      <p v-if="!history.length">暂无导出记录</p>
      <div class="recent">
        <div v-for="item in history" :key="item.pdf_to_image_export_id">
          <button class="recent-link" @click="view(item).catch((e) => ElMessage.error(e.message))">
            <strong>{{ item.name }}</strong
            ><small>{{ time(item.created_at) }} · {{ labels[item.status] }} · {{ item.total }} 页</small>
          </button>
          <button v-if="['queued', 'running'].includes(item.status)" @click="change(item, 'cancel')">取消</button>
          <button v-else @click="change(item, 'remove')">删除</button>
        </div>
      </div>
      <button v-if="cursor" @click="refreshList(true).catch((e) => ElMessage.error(e.message))">更多记录</button>
    </el-dialog>
    <el-dialog :model-value="!!large" @close="large = ''" title="查看大图" width="min(1000px,96vw)" top="4vh" destroy-on-close>
      <div class="large-view"><img :src="large" alt="查看图片" :style="{ transform: 'rotate(' + turn + 'deg)' }" /></div>
    </el-dialog>
  </main>
</template>

<script setup>
import { computed, nextTick, onBeforeUnmount, onMounted, reactive, ref, watch } from 'vue'
import { useStore } from 'vuex'
import { useRouter } from 'vue-router'
import { ElMessage, ElMessageBox } from 'element-plus'
import {
  ArrowDown,
  ArrowUp,
  Check,
  Clock,
  Close,
  Delete,
  Download,
  Document,
  Files,
  Lock,
  Plus,
  Rank,
  RefreshRight,
  Setting,
  Share,
  Sort,
  Upload,
  View
} from '@element-plus/icons-vue'
import MyHeader from '@/components/MyHeader.vue'
const api = require('@/api/pdf_to_image.cjs')
const { parsePages, options } = require('@/utils/pdf_to_image.cjs')
const store = useStore(),
  router = useRouter()
const uid = store.state.userInfo.id
const fileInput = ref(null),
  source = ref(null),
  busy = ref(''),
  error = ref(''),
  progress = ref(0)
const inputFiles = ref([]),
  removeAfter = ref(false),
  retention = ref(7200)
const count = ref(0),
  pageBlock = ref(1),
  selected = ref([]),
  rotations = ref({}),
  range = ref('')
const lastRequest = ref('')
const sheet = ref(false),
  expanded = ref(false),
  rangeOpen = ref(false),
  orderOpen = ref(false)
const historyOpen = ref(false),
  history = ref([]),
  cursor = ref(''),
  current = ref(null),
  large = ref('')
const submitting = ref(false),
  plan = ref(null),
  previewError = ref(''),
  loaded = ref(false)
const full = ref(false),
  limit = ref(1000),
  pending = ref(0),
  panelButton = ref(null)
const labels = {
  queued: '已排队',
  running: '正在处理',
  completed: '已完成',
  cancelled: '已取消',
  interrupted: '已中断',
  failed: '导出失败'
}
const modes = [
  ['separate', '逐页导出', Files],
  ['vertical', '纵向拼接', Sort],
  ['horizontal', '横向拼接', Sort]
]
const formats = [
  ['png', 'PNG'],
  ['jpeg', 'JPG'],
  ['webp', 'WebP']
]
const dpiList = [96, 150, 200, 300, 600]
const settings = reactive({
  mode: 'separate',
  format: 'png',
  unit: 'dpi',
  dpi: 200,
  pixels: 2480,
  gap: 0,
  quality: 92,
  background: 'white',
  align: true,
  zip: true
})
const choice = ref('200')
const rangeError = ref(''),
  drag = ref(0),
  turn = ref(0)
const perBlock = 36
const editing = computed(() => !current.value && !!source.value && count.value > 0 && !busy.value)
const running = computed(() => ['queued', 'running'].includes(current.value?.status))
const pages = computed(() => {
  const start = (pageBlock.value - 1) * perBlock
  return Array.from({ length: Math.min(perBlock, count.value - start) }, (_, i) => i + start + 1)
})
const picked = computed(() => new Set(selected.value))
const ordered = computed(() => selected.value.slice(0, 3))
const separate = computed(() => settings.mode === 'separate')
const modeName = computed(() => modes.find((m) => m[0] === settings.mode)[1])
const fmt = computed(() => formats.find((m) => m[0] === settings.format)[1])
const params = computed(() => options(source.value?.temp_file_id, selected.value, rotations.value, settings))
const amount = computed(() => plan.value?.sheets.length || 0)
const hasZip = computed(() => current.value?.outputs?.find((f) => f.name.endsWith('.zip')))
const pictures = computed(() => current.value?.outputs?.filter((f) => !f.name.endsWith('.zip')) || [])
const canShare = computed(
  () => !!navigator.canShare && pictures.value.length === 1 && pictures.value[0].size_bytes < 64 * 1024 * 1024
)
const size = (n) => (n < 1048576 ? (n / 1024).toFixed(1) + ' KB' : (n / 1048576).toFixed(1) + ' MB')
const dim = (v) => v.width.toLocaleString('en-US') + ' × ' + v.height.toLocaleString('en-US') + ' px'
const time = (v) => new Date(v).toLocaleString('zh-CN', { month: 'numeric', day: 'numeric', hour: '2-digit', minute: '2-digit' })
const thumb = (n) => api.thumbnail(source.value.temp_file_id, n)
const resultURL = (f) => api.content(f.temp_file_id, false)
const imgStyle = (n) => ({ transform: 'rotate(' + (rotations.value[n] || 0) + 'deg)' })
const live = () => !disposed && store.state.userInfo?.id === uid
let disposed = false,
  timer,
  pollTimer,
  sequence = 0,
  controller,
  polling = false,
  requestId = '',
  signature = ''
let media
const prefsKey = 'pdf_to_image.prefs.' + uid

function startNew() {
  lastRequest.value = ''
  controller?.abort()
  sequence++
  current.value = null
  source.value = null
  busy.value = ''
  count.value = 0
  error.value = ''
  selected.value = []
  rotations.value = {}
  pageBlock.value = 1
  sheet.value = false
  range.value = ''
  rangeError.value = ''
  plan.value = null
  requestId = ''
  progress.value = 0
  window.scrollTo(0, 0)
}
async function inspect(file) {
  let password = ''
  const version = sequence
  while (live() && sequence === version) {
    try {
      const doc = await api.inspect(file.temp_file_id, password)
      if (!live() || version !== sequence) return
      source.value = file
      count.value = doc.page_count
      selected.value = Array.from({ length: doc.page_count }, (_, i) => i + 1)
      return
    } catch (e) {
      if (e.status !== 422 || !e.message.includes('密码')) throw e
      const result = await ElMessageBox.prompt(password ? '密码不正确，请重新输入' : '请输入 PDF 打开密码', '加密 PDF', {
        inputType: 'password',
        confirmButtonText: '解锁',
        cancelButtonText: '取消',
        closeOnClickModal: false
      })
      password = result.value
    }
  }
}
function chooseInput(event) {
  const files = Array.from(event.target.files)
  event.target.value = ''
  return choose(files)
}
async function choose(list) {
  if (busy.value || submitting.value || !list?.length) return
  if (![...list].every((f) => /\.pdf$/i.test(f.name) && f.size > 0 && f.size <= 2147483648)) {
    error.value = '请选择大小不超过 2 GiB 的有效 PDF 文件'
    return
  }
  inputFiles.value = [...list]
  await nextFile()
}
async function nextFile() {
  if (!inputFiles.value.length) {
    startNew()
    return
  }
  startNew()
  const file = inputFiles.value[0],
    version = sequence
  controller = new AbortController()
  try {
    busy.value = '正在上传 ' + file.name
    const policy = removeAfter.value ? { retention: 'after_use' } : { retention: 'ttl', ttl_seconds: retention.value }
    const uploaded = await api.upload(file, policy, uid, controller.signal, (n) => {
      if (version === sequence) progress.value = Math.floor((n / file.size) * 100)
    })
    if (!live() || version !== sequence) return
    busy.value = '正在读取页面'
    await inspect(uploaded)
    if (version === sequence) inputFiles.value.shift()
  } catch (e) {
    if (live() && version === sequence) error.value = e.message || '已取消，重新选择文件即可继续'
  } finally {
    if (version === sequence) busy.value = ''
  }
}
function toggle(n) {
  selected.value = picked.value.has(n) ? selected.value.filter((i) => i !== n) : [...selected.value, n]
}
function selectSet(mode) {
  selected.value = Array.from({ length: count.value }, (_, i) => i + 1).filter(
    (i) =>
      mode === 'all' ||
      (mode === 'reverse' && !picked.value.has(i)) ||
      (mode === 'odd' && i % 2) ||
      (mode === 'even' && i % 2 === 0)
  )
  rangeOpen.value = false
}
function selectRange() {
  try {
    selected.value = parsePages(range.value, count.value)
    rangeOpen.value = false
    rangeError.value = ''
    pageBlock.value = Math.ceil(selected.value[0] / perBlock)
  } catch (e) {
    rangeError.value = e.message
  }
}
function move(from, to) {
  if (from === to || to < 0 || to >= selected.value.length) return
  const pages = [...selected.value]
  pages.splice(to, 0, pages.splice(from, 1)[0])
  selected.value = pages
}
function resolution() {
  settings.unit = choice.value === 'px' ? 'px' : 'dpi'
  if (dpiList.includes(Number(choice.value))) settings.dpi = Number(choice.value)
}
function closePanel() {
  sheet.value = false
  nextTick(() => panelButton.value?.focus())
}
function showLarge(url, rotation = 0) {
  large.value = url
  turn.value = rotation
}

watch(
  [params, editing],
  ([value, edit], _, onCleanup) => {
    clearTimeout(timer)
    plan.value = null
    previewError.value = ''
    if (!edit || !value.pages.length) return
    let stale = false
    onCleanup(() => {
      stale = true
      clearTimeout(timer)
    })
    timer = setTimeout(async () => {
      try {
        const result = await api.preview(value)
        if (!stale) plan.value = result
      } catch (e) {
        if (!stale) previewError.value = e.message
      }
    }, 180)
  },
  { flush: 'sync' }
)

async function submit() {
  if (!plan.value || submitting.value || full.value) return
  const value = { ...params.value }
  if (!separate.value) value.segments = plan.value.segments
  const next = JSON.stringify(value)
  if (next !== signature || !requestId) requestId = crypto.randomUUID()
  signature = next
  submitting.value = true
  try {
    const result = await api.submit({ ...value, client_request_id: requestId })
    if (!live()) return
    current.value = result
    lastRequest.value = result.client_request_id
    error.value = ''
    sheet.value = false
    requestId = ''
    localStorage.setItem(prefsKey, JSON.stringify({ format: value.format, quality: settings.quality, dpi: settings.dpi }))
    window.scrollTo(0, 0)
  } catch (e) {
    if (e.status === 429) {
      full.value = true
      pending.value = limit.value
      loaded.value = false
    } else {
      ElMessage.error(e.message)
    }
  } finally {
    submitting.value = false
  }
}

async function returnToPages() {
  const original = source.value
  const item = current.value
  try {
    const updated = await api.source(original.temp_file_id)
    if (!live() || source.value !== original || current.value !== item) return
    source.value = updated
    current.value = null
  } catch (e) {
    if (e.status === 404 && source.value === original) source.value = null
    ElMessage.error(e.status === 404 ? '原件已到期，请重新上传' : e.message)
  }
}

let listing = 0
async function refreshList(more = false, pollingList = false) {
  const version = ++listing
  const result = await api.list({ cursor: more ? cursor.value : '', limit: 20 })
  if (!live() || version !== listing) return
  if (pollingList && historyOpen.value && history.value.length > 20) {
    const newest = new Map(result.items.map((item) => [item.pdf_to_image_export_id, item]))
    history.value = history.value.map((item) => newest.get(item.pdf_to_image_export_id) || item)
  } else {
    history.value = more ? [...history.value, ...result.items] : result.items
    cursor.value = result.next_cursor
  }
  pending.value = result.pending_count
  limit.value = result.pending_limit
  full.value = result.pending_count >= result.pending_limit
  loaded.value = true
}
async function showHistory() {
  try {
    await refreshList()
    historyOpen.value = true
  } catch (e) {
    ElMessage.error(e.message)
  }
}
async function view(item) {
  const data = await api.get(item.pdf_to_image_export_id)
  if (!live()) return
  current.value = data
  sheet.value = false
  historyOpen.value = false
  error.value = ''
  window.scrollTo(0, 0)
}
async function change(item, action) {
  const id = item.pdf_to_image_export_id
  try {
    await ElMessageBox.confirm(
      action === 'cancel' ? '确定取消这次导出？' : '将删除本次导出的图片和压缩包，确定继续？',
      '最近导出',
      { confirmButtonText: '确定', cancelButtonText: '返回' }
    )
    const result = await api[action](id)
    if (current.value?.pdf_to_image_export_id === id) {
      if (action === 'remove') {
        if (source.value?.retention === 'ttl') await returnToPages()
        if (current.value) startNew()
      } else current.value = result
    }
    await refreshList()
  } catch (e) {
    if (e instanceof Error) ElMessage.error(e.message)
  }
}
async function poll() {
  if (!live() || polling || document.hidden) return
  polling = true
  try {
    if (running.value) {
      const item = current.value
      const result = await api.get(item.pdf_to_image_export_id)
      if (live() && current.value === item) current.value = result
    }
    if (full.value || !loaded.value || historyOpen.value) await refreshList(false, true)
  } catch (e) {
    error.value = e.message
  } finally {
    polling = false
  }
}
async function removeOriginal() {
  try {
    await ElMessageBox.confirm('删除上传的 PDF 和预览后，已导出的图片仍可下载。', '删除原件', {
      confirmButtonText: '删除',
      cancelButtonText: '返回'
    })
    await api.removeSource(source.value.temp_file_id)
    startNew()
  } catch (e) {
    if (e instanceof Error) ElMessage.error(e.message)
  }
}
async function share() {
  try {
    const item = pictures.value[0]
    const response = await fetch(resultURL(item), { credentials: 'same-origin' })
    if (!response.ok) throw new Error('文件无法下载')
    const blob = await response.blob(),
      file = new File([blob], item.name, { type: blob.type })
    if (!navigator.canShare({ files: [file] })) throw new Error('此设备不支持分享该图片，请直接下载')
    await navigator.share({ files: [file] })
  } catch (e) {
    if (e.name !== 'AbortError') ElMessage.error(e.message)
  }
}
function resized() {
  if (media.matches) sheet.value = false
}
function keydown(e) {
  if (e.key === 'Escape' && sheet.value && !orderOpen.value && !rangeOpen.value && !large.value) closePanel()
}
function leaving(e) {
  if (busy.value) {
    e.preventDefault()
    e.returnValue = ''
  }
}
watch(
  () => store.state.userInfo?.id,
  (id) => {
    if (id !== uid) {
      startNew()
      history.value = []
      large.value = ''
      inputFiles.value = []
      router.replace('/')
    }
  }
)
onMounted(() => {
  media = window.matchMedia('(min-width:760px)')
  media.addEventListener('change', resized)
  window.addEventListener('beforeunload', leaving)
  document.addEventListener('keydown', keydown)
  document.addEventListener('visibilitychange', poll)
  pollTimer = setInterval(poll, 2000)
  poll()
  const prefs = localStorage.getItem(prefsKey)
  if (prefs) {
    const value = JSON.parse(prefs)
    if (formats.some((pair) => pair[0] === value.format)) settings.format = value.format
    if (value.quality >= 1 && value.quality <= 100) settings.quality = value.quality
    if (value.dpi >= 36 && value.dpi <= 1200) {
      settings.dpi = value.dpi
      choice.value = dpiList.includes(value.dpi) ? String(value.dpi) : 'custom'
    }
  }
})
onBeforeUnmount(() => {
  disposed = true
  controller?.abort()
  clearTimeout(timer)
  clearInterval(pollTimer)
  media.removeEventListener('change', resized)
  window.removeEventListener('beforeunload', leaving)
  document.removeEventListener('keydown', keydown)
  document.removeEventListener('visibilitychange', poll)
})
</script>

<style scoped src="../assets/pdf-to-image.css"></style>
