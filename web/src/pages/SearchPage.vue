<script setup lang="ts">
import { computed, ref, onMounted, onUnmounted, watch } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import AppButton from '../components/AppButton.vue'
import BookCard from '../components/BookCard.vue'
import DownloadDialog from '../components/DownloadDialog.vue'
import TransferDialog from '../components/TransferDialog.vue'
import { toastError } from '../lib/toast'
import { saveAlts } from '../lib/bookAlts'
import { cacheBooks } from '../lib/bookStore'
import { canTransfer, platformOf, TRANSFERABLE } from '../utils/shareLink'
import {
  searchStream,
  createExportFromSource,
  downloadExport,
  fetchExport,
  type SearchBook,
  type SearchEvent,
  ApiError
} from '../api/client'

const route = useRoute()
const router = useRouter()
const q = ref('')
const status = ref<'idle' | 'loading' | 'done' | 'error'>('idle')
const books = ref<SearchBook[]>([])
const elapsed = ref(0)
const notice = ref('')
const error = ref('')
const answered = ref(0)
const failed = ref(0)
const totalSources = ref(0)
const stage = ref('')
const abort = ref<AbortController | null>(null)
/** 点「转存网盘」时记下这本书，弹窗里把目录预填成 BookSaver/书名 */
const transferFor = ref<SearchBook | null>(null)

/**
 * 结果区的二级 tab：一次 all 搜索已经把三条腿都查过（书源走网络、
 * 分享库是本地索引），所以切换 tab 只做过滤，不重新发请求 —— 切过去
 * 立刻有内容，比再等 12 秒书源超时体验好得多。
 */
const tabs = [
  { key: 'all', label: '全部源' },
  { key: 'legado', label: 'Legado 书源' },
  { key: 'share', label: '网盘资源' },
  { key: 'tg', label: '电报频道' }
] as const

type TabKey = (typeof tabs)[number]['key']
const tab = ref<TabKey>('all')

/** 有可读的书源（sourceId 是阅读入口要用的）才算 Legado 结果 */
function hasLegado(b: SearchBook) {
  return (b.sources ?? []).some((s) => s.sourceId > 0)
}

// 「网盘资源」按「有没有网盘链接」算，不区分链接是手工贴的、还是频道抓的；
// 「电报频道」按「从哪来的」算。两个 tab 是不同维度，频道抓到的书两边都会出现。
function hasShare(b: SearchBook) {
  return !!b.shareUrl
}

function fromTG(b: SearchBook) {
  return b.shareOrigin === 'tg'
}

function countOf(k: TabKey) {
  switch (k) {
    case 'legado':
      return books.value.filter(hasLegado).length
    case 'share':
      return books.value.filter(hasShare).length
    case 'tg':
      return books.value.filter(fromTG).length
    default:
      return books.value.length
  }
}

const visibleBooks = computed(() => {
  switch (tab.value) {
    case 'legado':
      return books.value.filter(hasLegado)
    case 'share':
      return books.value.filter(hasShare)
    case 'tg':
      return books.value.filter(fromTG)
    default:
      return books.value
  }
})

/** 某个 tab 空掉时，告诉用户「为什么空」而不是只留一片白 */
const tabEmptyText = computed(() => {
  switch (tab.value) {
    case 'legado':
      return '这本书只有网盘分享，没有能直接读的书源。'
    case 'share':
      return '这本书还没有网盘分享：书源能读，但没有可转存的夸克链接。'
    case 'tg':
      return '电报频道里还没有这本书的分享，频道里贴过的夸克链接会出现在这里。'
    default:
      return ''
  }
})

const hotWords = ['诡秘之主', '三体', '大奉打更人', '凡人修仙传', '道诡异仙', '剑来']

/* 搜索历史存 localStorage：一本书的槽位只值几十字节，但省下的重复输入很实在。
   同一个浏览器多账号会共享，这在这里是优点（换账号照样想搜同一本）。 */
const HISTORY_KEY = 'booksaver.searchHistory'
const HISTORY_MAX = 10
const historyWords = ref<string[]>([])
const downloadFor = ref<SearchBook | null>(null)

function loadHistory() {
  try {
    const arr = JSON.parse(localStorage.getItem(HISTORY_KEY) || '[]')
    historyWords.value = Array.isArray(arr)
      ? arr.filter((x) => typeof x === 'string' && x.trim()).slice(0, HISTORY_MAX)
      : []
  } catch {
    historyWords.value = []
  }
}

function saveHistory(list: string[]) {
  historyWords.value = list.slice(0, HISTORY_MAX)
  try {
    localStorage.setItem(HISTORY_KEY, JSON.stringify(historyWords.value))
  } catch {
    // 隐私模式 / 配额满：记不住也不该影响搜索本身
  }
}

function rememberWord(kw: string) {
  const k = kw.trim()
  if (!k) return
  saveHistory([k, ...historyWords.value.filter((x) => x !== k)])
}

function forgetWord(k: string) {
  saveHistory(historyWords.value.filter((x) => x !== k))
}

function clearHistory() {
  saveHistory([])
}

/**
 * 能开读的来源：必须同时有 sourceId 与 bookUrl。
 * 少一个都开不了——书源规则大多拿 bookUrl 打不开详情页，空地址点进去只会白屏。
 */
function readableOf(b: SearchBook) {
  return (b.sources ?? []).find((s) => s.sourceId > 0 && !!s.bookUrl)
}

function canRead(b: SearchBook) {
  return !!readableOf(b)
}

/** 按钮为什么灰：把原因写在 title 上，用户鼠标一停就知道，而不是点了没反应 */
function readHint(b: SearchBook) {
  if (canRead(b)) return ''
  if (hasShare(b)) return '这条只有网盘分享，没有能在线阅读的书源'
  return '这条来源没返回书籍详情页地址，点开也是空白，先换个来源'
}

/** 聚合结果里挑第一个带详情页地址的来源开读；换源留到阅读页里做 */
function openBook(book: SearchBook) {
  const hit = readableOf(book)
  if (!hit) return
  router.push({
    name: 'reader',
    query: { source: String(hit.sourceId), url: hit.bookUrl, title: book.title }
  })
}

// 详情页读的是本地缓存的整本书（搜索响应里已经有了），所以带上 key 就够
function openDetail(book: SearchBook) {
  router.push({ name: 'book', params: { key: book.key } })
}

/* 搜索页直接下单导出：后台抓章节，抓完立刻把文件推给浏览器——
   用户点「下载」期待的是「文件出现在下载目录」，不是「去任务中心再点一次」。 */
const dlBusy = ref('')
const dlMsg = ref('')
const dlJobId = ref(0)
const dlPollingJob = ref(0)
let dlTimer: number | undefined

function stopDownloadPoll() {
  if (dlTimer) window.clearInterval(dlTimer)
  dlTimer = undefined
  dlPollingJob.value = 0
}

/** 轮询这一单导出：完成后直接触发浏览器保存 */
function pollDownload(jobId: number, title: string, format: 'txt' | 'epub') {
  stopDownloadPoll()
  dlPollingJob.value = jobId
  const startedAt = Date.now()
  const fmt = format.toUpperCase()
  dlTimer = window.setInterval(async () => {
    try {
      const j = await fetchExport(jobId)
      if (j.status === 'done') {
        stopDownloadPoll()
        dlMsg.value = `《${title}》${fmt} 导出完成，正在下载到本地…`
        try {
          await downloadExport(jobId, j.fileName || `${title}.${format}`)
          dlMsg.value = `《${title}》${fmt} 已下载到本地（${j.fileName || title + '.' + format}），去浏览器的下载目录就能看到。`
        } catch {
          dlMsg.value = `《${title}》导出完成，但自动下载被浏览器拦下了，去「任务」里点「下载到本机」。`
        }
        return
      }
      if (j.status === 'failed') {
        stopDownloadPoll()
        dlMsg.value = `《${title}》导出失败：${j.error || '未知原因'}`
        return
      }
      dlMsg.value = `《${title}》${fmt} 导出中 ${j.progress || 0}%（${j.written || 0}/${j.chapters || 0} 章），完成后自动下载，别关这个页面…`
      // 大书 20 分钟也够呛，兜底一句别让人对着「导出中」干等
      if (Date.now() - startedAt > 20 * 60 * 1000) {
        stopDownloadPoll()
        dlMsg.value = `《${title}》还在后台导出，可以去「任务」里看进度并手动下载。`
      }
    } catch {
      // 网络抖动不该打断下载：下一轮继续问
    }
  }, 2000)
}

async function download(b: SearchBook, format: 'txt' | 'epub') {
  const hit = readableOf(b)
  if (!hit) return
  dlBusy.value = b.key
  dlMsg.value = ''
  dlJobId.value = 0
  try {
    const job = await createExportFromSource({
      sourceId: hit.sourceId,
      bookUrl: hit.bookUrl || '',
      title: b.title,
      author: b.author,
      format
    })
    dlJobId.value = job.jobId
    dlMsg.value = `《${b.title}》${format.toUpperCase()} 已开始导出（任务 #${job.jobId}），完成后自动下载到本地…`
    pollDownload(job.jobId, b.title, format)
  } catch (e: any) {
    dlMsg.value = `《${b.title}》导出失败：${e?.message || '未知错误'}`
    toastError(dlMsg.value)
  } finally {
    dlBusy.value = ''
  }
}

/** 弹窗里选了格式就下单：弹窗先关，进度回执留在顶部提示条上 */
function pickFormat(format: 'txt' | 'epub') {
  const b = downloadFor.value
  downloadFor.value = null
  if (b) void download(b, format)
}

async function run(keyword?: string) {
  const kw = (keyword ?? q.value).trim()
  if (!kw) return
  q.value = kw
  rememberWord(kw)

  abort.value?.abort()
  const ac = new AbortController()
  abort.value = ac

  status.value = 'loading'
  books.value = []
  answered.value = 0
  failed.value = 0
  totalSources.value = 0
  stage.value = ''
  notice.value = ''
  error.value = ''

  try {
    await searchStream(
      kw,
      (name, data) => {
        if (name === 'partial') {
          if (data.stage === 'no_adapter') {
            notice.value =
              data.message || '还没有启用任何 L1 书源，先去「来源」里导入并启用。'
            return
          }
          if (data.stage === 'searching') {
            stage.value = 'searching'
            totalSources.value = data.sources ?? 0
            return
          }
          if (data.stage === 'error') {
            error.value = data.message ?? '搜索失败'
            status.value = 'error'
            return
          }
          if (data.books?.length) {
            books.value = mergeBooks(books.value, data.books, kw)
            // 详情页要按 key 取整本书：来源列表、简介、网盘链接都在这里写一份。
            // 传合并后的 books，光传这一批的话，同一本书在别的批次里的来源/网盘链接会被覆盖掉。
            cacheBooks(books.value)
            // 顺手记下每本书的候选源：阅读器某章抓不到时换源要用它
            for (const b of data.books) {
              if (b.sources?.length) saveAlts(b.title, b.sources)
            }
          }
        }
        if (name === 'source') {
          answered.value = data.answered ?? answered.value
        }
        if (name === 'done') {
          elapsed.value = data.elapsedMs ?? 0
          failed.value = data.failed ?? 0
          totalSources.value = data.sources ?? totalSources.value
          status.value = 'done'
        }
      },
      ac.signal
    )
    if (status.value === 'loading') status.value = 'done'
  } catch (e) {
    if ((e as Error).name === 'AbortError') return
    status.value = 'error'
    error.value = e instanceof ApiError ? e.message : '搜索失败，请检查服务状态'
    toastError(error.value)
  }
}

// 合并同一本书在多个源的命中，并按与关键词的相关度排序：
// 完全同名 > 以关键词开头 > 包含关键词 > 其它，同档里带封面的优先。
function mergeBooks(prev: SearchBook[], incoming: SearchBook[], keyword: string) {
  const map = new Map(prev.map((b) => [b.key, b]))
  for (const b of incoming) {
    const old = map.get(b.key)
    if (!old) {
      map.set(b.key, { ...b, sources: [...(b.sources ?? [])] })
      continue
    }
    const seen = new Set(old.sources.map((s) => `${s.sourceName}|${s.latestChapter ?? ''}`))
    for (const s of b.sources ?? []) {
      const k = `${s.sourceName}|${s.latestChapter ?? ''}`
      if (!seen.has(k)) {
        old.sources.push(s)
        seen.add(k)
      }
    }
    if (!old.cover && b.cover) old.cover = b.cover
    if (!old.author && b.author) old.author = b.author
    // 同一本书可能在好几批里各带一条网盘链接（电报、分享库、书源）。以前只认第一条非空的，
    // 后一批的百度/阿里链接就丢了；这里按平台优先级覆盖链接，并把各平台的链接都并进 offers。
    if (b.offers?.length) {
      const have = old.offers ?? (old.offers = [])
      for (const o of b.offers) {
        if (o?.driveType && o.url && !have.some((x) => x.driveType === o.driveType)) have.push(o)
      }
    }
    if (b.shareUrl && shareRank(b.shareUrl) > shareRank(old.shareUrl || '')) {
      old.shareUrl = b.shareUrl
      old.passcode = b.passcode
      old.shareOrigin = b.shareOrigin
    }
  }
  return [...map.values()].sort((a, b) => score(b, keyword) - score(a, keyword))
}

// 同一个平台链接的优先顺序：夸克最省事，其次百度、115；认不出的给 -1（谁都不换）
function shareRank(url: string) {
  const p = platformOf(url)
  const i = TRANSFERABLE.indexOf(p)
  return i < 0 ? -1 : TRANSFERABLE.length - i
}

function score(b: SearchBook, keyword: string) {
  const t = (b.title ?? '').replace(/[《》\s]/g, '')
  const k = keyword.replace(/[《》\s]/g, '')
  let s = 0
  if (t === k) s = 100
  else if (t.startsWith(k)) s = 60
  else if (t.includes(k)) s = 30
  if (b.cover) s += 6
  if (b.author) s += 3
  s += Math.min(b.sources.length, 3)
  return s
}

// 支持 /?q=书名 深链：刷新、分享链接都能直接复现这次搜索
onMounted(() => {
  loadHistory()
  const preset = route.query.q
  if (typeof preset === 'string' && preset.trim()) run(preset)
})

// 这个页面被 keep-alive 缓存后，onMounted 不会再执行。所以「带着 ?q= 从别处
// 进来」这种情况要单独接住：关键词变了就重搜，没变（比如从书架切回来）就
// 保持现有结果不动 —— 那正是缓存的意义。
watch(
  () => route.query.q,
  (v) => {
    if (typeof v === 'string' && v.trim() && v !== q.value) run(v)
  }
)

// 页面真的被销毁时把轮询收掉；keep-alive 切走时留着，用户可能只是去别处逛一圈
onUnmounted(() => {
  abort.value?.abort()
  stopDownloadPoll()
})
</script>

<template>
  <section class="hero" :class="{ compact: status !== 'idle' }">
    <p class="eyebrow">多源聚合 · 在线阅读 · 一键转存</p>
    <h1>找一本书，然后把它带走。</h1>
    <p class="lead">书源、电报频道、网盘分享一次搜完。读到喜欢的章节可以导出 EPUB，也可以直接转存到自己的网盘。</p>

    <form class="searchbar" @submit.prevent="run()">
      <input
        v-model="q"
        type="search"
        placeholder="书名、作者，或一句你记得的台词"
        enterkeyhint="search"
        autocomplete="off"
      />
      <AppButton variant="primary" :disabled="status === 'loading'" @click="run()">
        {{ status === 'loading' ? '搜索中…' : '搜索' }}
      </AppButton>
    </form>

    <div v-if="historyWords.length" class="hot history">
      <span class="hot-label">最近</span>
      <span v-for="w in historyWords" :key="w" class="hist">
        <button class="hist-word" type="button" :title="`再搜一次「${w}」`" @click="run(w)">
          {{ w }}
        </button>
        <button class="hist-x" type="button" :title="`从历史里删掉「${w}」`" @click="forgetWord(w)">
          ✕
        </button>
      </span>
      <button class="hist-clear" type="button" @click="clearHistory">清空历史</button>
    </div>

    <div class="hot">
      <span class="hot-label">试试</span>
      <button v-for="w in hotWords" :key="w" class="chip" type="button" @click="run(w)">
        {{ w }}
      </button>
    </div>

    <ol v-if="status === 'idle'" class="steps">
      <li>
        <span class="step-no num">01</span>
        <p class="step-t">找书</p>
        <p class="step-d">书源、频道、网盘分享并发检索，同一本书的多个来源收拢成一张卡。</p>
      </li>
      <li>
        <span class="step-no num">02</span>
        <p class="step-t">试读</p>
        <p class="step-d">内置阅读器，字号行距配色可调，读到哪里自动记住。</p>
      </li>
      <li>
        <span class="step-no num">03</span>
        <p class="step-t">带走</p>
        <p class="step-d">导出 EPUB / TXT，或一键转存到自己的网盘。</p>
      </li>
    </ol>
  </section>

  <!-- 边收到就边渲染：只要有一本书就先出列表，骨架屏只在「一本都还没到」时撑场面 -->
  <section v-if="status === 'loading' && !books.length" class="state">
    <div class="skeleton" v-for="i in 3" :key="i" />
    <p class="muted">
      正在并发查询 {{ totalSources || '…' }} 个来源<template v-if="answered">，已响应 {{ answered }} 个</template>，结果会陆续出现。
    </p>
  </section>

  <section v-else-if="status === 'error' && !books.length" class="state error">
    <p>{{ error }}</p>
    <AppButton size="sm" @click="run()">重试</AppButton>
  </section>

  <section v-else-if="notice && !books.length" class="state empty">
    <h2>引擎就绪，还差来源</h2>
    <p>{{ notice }}</p>
    <p class="muted">来源页支持直接导入 Legado 书源 JSON，一份文件就能带进几百个站点。</p>
  </section>

  <section v-else-if="books.length">
    <div class="tabs" role="tablist" aria-label="按来源筛选">
      <button
        v-for="t in tabs"
        :key="t.key"
        type="button"
        role="tab"
        class="tab"
        :class="{ active: tab === t.key, 'is-empty': !countOf(t.key) }"
        :aria-selected="tab === t.key"
        @click="tab = t.key"
      >
        {{ t.label }}
        <span class="tab-n num">{{ countOf(t.key) }}</span>
      </button>
    </div>

    <p v-if="tab === 'tg' || tab === 'share'" class="tab-tip">
      网盘资源按「有没有网盘链接」算，电报频道按「从哪抓来的」算：频道里抓到的书本身就是网盘分享，所以两边都会出现。
    </p>

    <div class="result-head">
      <span class="num"
        >{{ visibleBooks.length }} 本<template v-if="tab !== 'all'"> / 共 {{ books.length }} 本</template></span
      >
      <span class="muted">
        {{ answered }} / {{ totalSources }} 个来源有结果 · {{ elapsed }}ms
        <template v-if="failed"> · {{ failed }} 个源无响应</template>
        <template v-if="status === 'loading'"> · 仍在查询，结果会陆续出现</template>
      </span>
    </div>

    <div v-if="!visibleBooks.length" class="tab-empty">
      <p>{{ tabEmptyText }}</p>
      <AppButton size="sm" @click="tab = 'all'">看全部 {{ books.length }} 本</AppButton>
    </div>

    <div v-if="dlMsg" class="dlmsg">
      <span>{{ dlMsg }}</span>
      <RouterLink v-if="dlJobId" to="/tasks" class="dlmsg-link">去任务中心查看</RouterLink>
      <button class="dlmsg-x" type="button" @click="dlMsg = ''">✕</button>
    </div>

    <div class="list">
      <BookCard v-for="b in visibleBooks" :key="b.key" :book="b">
        <template #actions>
          <AppButton
            variant="primary"
            size="sm"
            :disabled="!canRead(b)"
            :title="readHint(b)"
            @click="openBook(b)"
          >
            在线阅读
          </AppButton>
          <AppButton
            size="sm"
            :disabled="!canRead(b) || dlBusy === b.key"
            :title="canRead(b) ? '导出 TXT / EPUB 后下载' : readHint(b)"
            @click="downloadFor = b"
          >
            {{ dlBusy === b.key ? '提交中…' : '下载' }}
          </AppButton>
          <AppButton
            size="sm"
            :disabled="!canTransfer(b.shareUrl || '')"
            :title="
              !b.shareUrl
                ? '这本书来自书源，没有网盘分享可转存'
                : canTransfer(b.shareUrl)
                  ? '转存这条网盘分享'
                  : '这条是频道附件（t.me 帖子），只能去原帖下载，无法转存'
            "
            @click="canTransfer(b.shareUrl || '') && (transferFor = b)"
          >
            转存网盘
          </AppButton>
          <AppButton size="sm" title="看来源列表、网盘链接和简介" @click="openDetail(b)">
            详情
          </AppButton>
        </template>
      </BookCard>
    </div>
  </section>

  <section v-else-if="status === 'done'" class="state empty">
    <h2>没有找到</h2>
    <p v-if="totalSources && answered === 0 && failed >= totalSources">
      这批来源全部无响应（超时或被拦截），换个时间再试，或在「来源」里补几条新书源。
    </p>
    <p v-else>换个关键词，或者少写几个字再试。</p>
  </section>

  <DownloadDialog
    v-if="downloadFor"
    :title="downloadFor.title"
    @close="downloadFor = null"
    @pick="pickFormat"
  />

  <TransferDialog
    v-if="transferFor"
    :title="transferFor.title"
    :share-url="transferFor.shareUrl"
    :passcode="transferFor.passcode"
    :offers="transferFor.offers"
    @close="transferFor = null"
  />
</template>

<style scoped>
.hero {
  padding-top: var(--sp-6);
  max-width: 720px;
}

/* 出结果后头部收紧，把首屏让给列表 */
.hero.compact h1 {
  font-size: var(--fz-h1);
}

.hero.compact .lead {
  display: none;
}

.hero.compact .hot {
  margin-bottom: var(--sp-4);
}

.eyebrow {
  margin: 0 0 var(--sp-4);
  font-size: var(--fz-caption);
  letter-spacing: 0.18em;
  color: var(--ink-3);
}

.hero h1 {
  margin: 0 0 var(--sp-3);
  font-family: var(--font-serif);
  font-size: var(--fz-display);
  font-weight: 600;
  letter-spacing: 0.02em;
  line-height: 1.25;
}

.lead {
  margin: 0 0 var(--sp-8);
  color: var(--ink-2);
  max-width: 560px;
}

.searchbar {
  display: flex;
  gap: var(--sp-2);
  margin-bottom: var(--sp-4);
}

.searchbar input {
  flex: 1;
  height: 46px;
  padding: 0 var(--sp-4);
  font-size: var(--fz-body);
  color: var(--ink);
  background: var(--surface);
  border: 1px solid var(--line);
  border-radius: var(--r-6);
  transition: border-color 120ms ease;
}

.searchbar input:focus {
  border-color: var(--accent);
  outline: none;
}

.searchbar input::placeholder {
  color: var(--ink-3);
}

.hot {
  display: flex;
  align-items: center;
  gap: var(--sp-2);
  flex-wrap: wrap;
  margin-bottom: var(--sp-10);
}

/* 历史记录紧跟在搜索框下面，视觉上属于输入区，所以不吃下面那一大块间距 */
.hot.history {
  margin-bottom: var(--sp-3);
}

.hist {
  display: inline-flex;
  align-items: center;
  border: 1px solid var(--line);
  border-radius: 999px;
  background: var(--surface);
  overflow: hidden;
}

.hist-word {
  border: 0;
  background: none;
  padding: 6px 2px 6px 11px;
  font-family: inherit;
  font-size: var(--fz-body-s);
  color: var(--ink-2);
  cursor: pointer;
  max-width: 180px;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.hist-word:hover {
  color: var(--accent);
}

.hist-x {
  border: 0;
  background: none;
  padding: 6px 9px 6px 3px;
  font-size: 11px;
  line-height: 1;
  color: var(--ink-3);
  cursor: pointer;
}

.hist-x:hover {
  color: var(--warn);
}

.hist-clear {
  border: 0;
  background: none;
  padding: 0;
  font-family: inherit;
  font-size: var(--fz-caption);
  color: var(--ink-3);
  cursor: pointer;
  text-decoration: underline;
  text-underline-offset: 3px;
}

.hist-clear:hover {
  color: var(--ink-2);
}

.hot-label {
  font-size: var(--fz-caption);
  color: var(--ink-3);
  letter-spacing: 0.1em;
}

.steps {
  list-style: none;
  margin: 0;
  padding: var(--sp-6) 0 0;
  border-top: 1px solid var(--line);
  display: grid;
  grid-template-columns: repeat(3, 1fr);
  gap: var(--sp-8);
  max-width: 900px;
}

.step-no {
  display: block;
  font-size: var(--fz-caption);
  color: var(--accent);
  letter-spacing: 0.12em;
  margin-bottom: var(--sp-2);
}

.step-t {
  margin: 0 0 6px;
  font-family: var(--font-serif);
  font-size: var(--fz-h3);
}

.step-d {
  margin: 0;
  font-size: var(--fz-body-s);
  color: var(--ink-3);
  line-height: 1.7;
}

@media (max-width: 720px) {
  .steps {
    grid-template-columns: 1fr;
    gap: var(--sp-5);
  }
}

.chip {
  border: 1px solid var(--line);
  background: transparent;
  color: var(--ink-2);
  font-size: var(--fz-body-s);
  padding: 3px 10px;
  border-radius: 999px;
  cursor: pointer;
}

.chip:hover {
  border-color: var(--accent);
  color: var(--accent);
}

.state {
  padding: var(--sp-8) 0;
}

.state h2 {
  margin: 0 0 var(--sp-2);
  font-family: var(--font-serif);
  font-size: var(--fz-h2);
  font-weight: 600;
}

.state p {
  margin: 0 0 var(--sp-2);
  color: var(--ink-2);
  max-width: 560px;
}

.error {
  color: var(--warn);
}

.skeleton {
  height: 148px;
  border-radius: var(--r-8);
  margin-bottom: var(--sp-3);
  background: linear-gradient(90deg, var(--surface-2), var(--surface), var(--surface-2));
  background-size: 200% 100%;
  animation: shimmer 1.4s infinite linear;
  border: 1px solid var(--line-2);
}

@keyframes shimmer {
  from {
    background-position: 200% 0;
  }
  to {
    background-position: -200% 0;
  }
}

/* 二级 tab：下划线风格，右侧数字是这一类的结果条数 */
.tabs {
  display: flex;
  flex-wrap: wrap;
  gap: var(--sp-6);
  padding: var(--sp-4) 0 0;
  border-bottom: 1px solid var(--line);
}

.tab {
  display: inline-flex;
  align-items: baseline;
  gap: 6px;
  padding: 0 0 10px;
  background: none;
  border: 0;
  border-bottom: 2px solid transparent;
  margin-bottom: -1px;
  color: var(--ink-3);
  font-size: var(--fz-body-s);
  cursor: pointer;
  transition: color 120ms ease, border-color 120ms ease;
}

.tab:hover {
  color: var(--ink);
}

.tab.active {
  color: var(--ink);
  border-bottom-color: var(--accent);
}

.tab.is-empty:not(.active) {
  opacity: 0.55;
}

.tab-n {
  font-size: var(--fz-caption);
  color: var(--ink-3);
}

.tab.active .tab-n {
  color: var(--accent);
}

.tab-empty {
  display: flex;
  flex-direction: column;
  align-items: flex-start;
  gap: var(--sp-3);
  padding: var(--sp-8) 0 var(--sp-6);
}

.tab-empty p {
  margin: 0;
  color: var(--ink-2);
  max-width: 520px;
}

.tab-tip {
  display: flex;
  align-items: flex-start;
  gap: 6px;
  margin: var(--sp-3) 0 0;
  font-size: 12px;
  line-height: 1.7;
  color: var(--ink-3);
}

.tab-tip::before {
  content: 'i';
  flex: 0 0 auto;
  width: 14px;
  height: 14px;
  margin-top: 3px;
  border-radius: 50%;
  border: 1px solid var(--line);
  background: var(--surface-2);
  color: var(--ink-3);
  font-family: var(--font-serif);
  font-size: 10px;
  font-style: italic;
  line-height: 12px;
  text-align: center;
}

.result-head {
  display: flex;
  align-items: baseline;
  gap: var(--sp-3);
  padding: var(--sp-3) 0;
  margin: 0 0 var(--sp-2);
  font-size: var(--fz-body-s);
}

.list {
  display: flex;
  flex-direction: column;
  gap: var(--sp-3);
}

.dlmsg {
  display: flex;
  align-items: center;
  gap: var(--sp-3);
  margin: 0 0 var(--sp-3);
  padding: 9px var(--sp-3);
  background: var(--surface-2);
  border: 1px solid var(--line-2);
  border-radius: var(--r-6);
  font-size: var(--fz-body-s);
  color: var(--ink-2);
}

.dlmsg span {
  flex: 1;
  min-width: 0;
}

.dlmsg-link {
  color: var(--accent);
  white-space: nowrap;
}

.dlmsg-x {
  border: 0;
  background: none;
  color: var(--ink-3);
  cursor: pointer;
  font-size: 13px;
  padding: 0 2px;
}
</style>
