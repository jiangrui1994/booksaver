<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, ref, watch } from 'vue'
import { useRouter } from 'vue-router'
import DirPicker from './DirPicker.vue'
import {
  createTransfer,
  fetchTransfer,
  listDrives,
  previewTransfer,
  type DriveAccount,
  type ShareItem,
  type TransferJob
} from '../api/client'
import { cleanPath } from '../utils/drivePath'
import { driveLabel, platformOf } from '../utils/shareLink'

const props = defineProps<{
  title?: string
  defaultDir?: string
  shareUrl?: string
  passcode?: string
  /** 同一本书在其它网盘的分享：换账号时用它自动换链接 */
  offers?: { driveType: string; url: string; passcode?: string }[]
}>()
const emit = defineEmits<{ (e: 'close'): void }>()
const router = useRouter()

const drives = ref<DriveAccount[]>([])
const mock = ref(false)
const driveId = ref<number | null>(null)
const shareUrl = ref(props.shareUrl || '')
const passcode = ref(props.passcode || '')
/** 默认就是网盘根目录（主目录）。不替用户预置一个「BookSaver/书名」——
 * 他打开「选择目录」想看到的是自己的文件夹，不是一个待创建的空路径。 */
const toDir = ref(cleanPath(props.defaultDir || ''))
/** 链接来自搜索结果时只读：用户不该自己去找链接 */
const locked = computed(() => !!props.shareUrl)

const preview = ref<{ title: string; total: number; items: ShareItem[] } | null>(null)
const picked = ref<string[]>([])
const previewing = ref(false)

const job = ref<TransferJob | null>(null)
const submitting = ref(false)
const errMsg = ref('')
let timer: number | undefined

const done = computed(() => job.value?.status === 'done')

/** 这本书在其它网盘的分享：换账号时按平台把链接一起换掉。
 * 以前换到百度账号、链接还是夸克那条，点转存必然失败——用户是对的，链接该自动跟账号走。 */
const offers = computed(() => props.offers || [])
const platform = computed(() => platformOf(shareUrl.value))
const platformLabel = computed(() => (platform.value ? driveLabel(platform.value) : ''))
/** 刚刚因为换账号而换了链接时给一句提示，免得用户以为链接被改错了 */
const swapped = ref('')

function offerFor(type: string) {
  return offers.value.find((o) => o.driveType === type && !!o.url)
}

/** 账号下拉只列「能存这条分享」的账号：和链接同平台，或者这本书有那个平台的链接
 * （选了会自动换链接）。其它平台的账号不给选——选了也是注定失败，别摆出来让人踩。 */
const usableDrives = computed(() => {
  if (!platform.value) return drives.value
  return drives.value.filter((d) => d.type === platform.value || !!offerFor(d.type))
})
const current = computed(
  () => usableDrives.value.find((d) => d.id === driveId.value) || usableDrives.value[0] || null
)

/** 下拉里一行账号怎么写：有昵称才带括号区分，昵称为空就只写平台，
 * 以前会写成「夸克（夸克）」，同一句话说了两遍。 */
function driveText(d: { nickname?: string; type: string }) {
  const label = driveLabel(d.type)
  const nick = (d.nickname || '').trim()
  return nick && nick !== label ? `${nick}（${label}）` : label
}

function syncLinkToDrive() {
  swapped.value = ''
  const d = current.value
  if (!d || platform.value === d.type) return
  const o = offerFor(d.type)
  if (!o) return
  shareUrl.value = o.url
  passcode.value = o.passcode || ''
  preview.value = null
  picked.value = []
  swapped.value = `已换成${driveLabel(d.type)}的分享链接`
}

/** 为什么现在不能提交：不管哪种原因都要说人话，并把按钮置灰 */
const blocked = computed(() => {
  const d = current.value
  if (!drives.value.length) return '还没有绑定任何网盘账号'
  if (!d) {
    // 有账号、但每一个都存不了这条分享（平台对不上）
    const mine = drives.value.map((x) => driveLabel(x.type)).join('、')
    return `这条是${platformLabel.value || '网盘'}的分享，你绑的账号（${mine}）都存不了它。去「网盘」页绑一个${platformLabel.value || '对应平台'}账号。`
  }
  if (!shareUrl.value.trim()) return '缺少分享链接'
  if (d.status === 'expired') {
    return `这个${driveLabel(d.type)}账号的 Cookie 已失效，先去「网盘」页重新绑定。`
  }
  return ''
})

/** 换账号或换链接后要重新挑一个能用的账号：优先和链接同平台的那个 */
function pickDrive() {
  const same = usableDrives.value.find((d) => d.type === platform.value && d.status !== 'expired')
  const any = usableDrives.value.find((d) => d.status !== 'expired') || usableDrives.value[0]
  driveId.value = (same || any || null)?.id ?? null
}

function stopPolling() {
  if (timer) window.clearInterval(timer)
  timer = undefined
}

async function loadDrives() {
  try {
    const r = await listDrives()
    drives.value = r.items || []
    mock.value = !!r.mock
    pickDrive()
  } catch (e: any) {
    errMsg.value = e?.message || '读取网盘账号失败'
  }
}

// 链接换了平台（手输 / 从别处粘）→ 重新挑账号，别留着上一轮的夸克账号
watch(platform, () => {
  if (!job.value) {
    driveId.value = null
    pickDrive()
  }
})

// 换账号 → 链接跟着换成那个平台的同名分享（没有就保持原样，由 blocked 说明原因）
watch(driveId, () => {
  if (!job.value) syncLinkToDrive()
})

async function doPreview() {
  const d = current.value
  if (blocked.value || !d) {
    errMsg.value = blocked.value || '还没有绑定网盘账号'
    return
  }
  previewing.value = true
  errMsg.value = ''
  try {
    const r = await previewTransfer({
      driveId: d.id,
      shareUrl: shareUrl.value.trim(),
      passcode: passcode.value.trim()
    })
    preview.value = r
    picked.value = r.items.map((i) => i.fid)
  } catch (e: any) {
    preview.value = null
    errMsg.value = e?.message || '解析分享失败'
  } finally {
    previewing.value = false
  }
}

function togglePick(fid: string) {
  picked.value = picked.value.includes(fid)
    ? picked.value.filter((x) => x !== fid)
    : [...picked.value, fid]
}

function allPicked() {
  return !!preview.value && picked.value.length === preview.value.items.length
}

function toggleAll() {
  if (!preview.value) return
  picked.value = allPicked() ? [] : preview.value.items.map((i) => i.fid)
}

async function start() {
  const d = current.value
  if (blocked.value || !d) {
    errMsg.value = blocked.value || '还没有绑定网盘账号'
    return
  }
  if (preview.value && picked.value.length === 0) {
    errMsg.value = '至少要勾一个条目'
    return
  }
  submitting.value = true
  errMsg.value = ''
  try {
    const r = await createTransfer({
      driveId: d.id,
      shareUrl: shareUrl.value.trim(),
      passcode: passcode.value.trim(),
      toDir: cleanPath(toDir.value),
      fids: preview.value ? picked.value : []
    })
    job.value = { jobId: r.jobId, status: 'queued', progress: 0 }
    stopPolling()
    timer = window.setInterval(async () => {
      try {
        const j = await fetchTransfer(r.jobId)
        job.value = j
        if (j.status === 'done' || j.status === 'failed') stopPolling()
      } catch {
        stopPolling()
      }
    }, 1200)
  } catch (e: any) {
    errMsg.value = e?.message || '转存失败'
  } finally {
    submitting.value = false
  }
}

function goDrives() {
  emit('close')
  void router.push('/drives')
}

/* cleanPath 与后端同一套口径：去首尾斜杠、合并重复分隔符、反斜杠当分隔符 */

function gotoTasks() {
  emit('close')
  void router.push('/tasks')
}

function again() {
  stopPolling()
  job.value = null
  preview.value = null
  picked.value = []
  shareUrl.value = ''
  passcode.value = ''
}

onMounted(async () => {
  await loadDrives()
  // 链接是随结果带过来的，进来直接把里面有什么列出来，用户只需要勾
  if (props.shareUrl && current.value) await doPreview()
})
onBeforeUnmount(stopPolling)
</script>

<template>
  <div class="scrim" @click="emit('close')" />
  <section class="panel" role="dialog">
    <header class="head">
      <h3>转存到网盘<template v-if="title">《{{ title }}》</template></h3>
      <button class="x" type="button" @click="emit('close')">✕</button>
    </header>

    <div v-if="!drives.length" class="body">
      <p class="tip">
        还没绑定网盘。转存需要一个网盘账号的 Cookie（只存在服务端、加密落库，接口不会回传）。
      </p>
      <button class="cta" type="button" @click="goDrives">去绑定网盘账号</button>
    </div>

    <div v-else-if="!job" class="body">
      <label class="f">
        <span>账号</span>
        <select v-if="usableDrives.length" v-model.number="driveId">
          <option v-for="d in usableDrives" :key="d.id" :value="d.id">
            {{ driveText(d) }}{{ d.status === 'expired' ? '（已失效）' : '' }}
          </option>
        </select>
        <div v-else class="noacc">
          没有能存这条分享的账号：它是{{ platformLabel || '未知网盘' }}的。
          <button class="link" type="button" @click="goDrives">去绑定{{ platformLabel || '对应平台' }}账号</button>
        </div>
      </label>

      <label class="f">
        <span>{{ platformLabel ? platformLabel + '分享链接' : '分享链接' }}</span>
        <input
          v-model="shareUrl"
          type="url"
          :readonly="locked"
          :class="{ locked }"
          :placeholder="platformLabel === '百度' ? 'https://pan.baidu.com/s/1xxxxxxxx' : 'https://pan.quark.cn/s/xxxxxxxx'"
        />
      </label>
      <p v-if="swapped" class="tip sm ok">{{ swapped }}</p>
      <p v-else-if="locked" class="tip sm">链接来自这条网盘分享，已自动填入；换账号时会自动换成那个平台的同名链接。</p>
      <p v-else-if="title" class="tip sm">
        没有现成的网盘分享可转；要转别人的分享，去「网盘」页粘贴链接。
      </p>

      <label class="f">
        <span>提取码</span>
        <input v-model="passcode" type="text" maxlength="8" placeholder="没有就留空" />
      </label>

      <div class="f">
        <span>存到目录</span>
        <DirPicker v-model="toDir" :drive-id="driveId || 0" />
      </div>

      <p v-if="mock" class="tip sm">模拟盘模式：不会真的连夸克，文件写到 <code>data/mockdrive/</code>。</p>
      <p v-if="blocked" class="err">{{ blocked }}</p>

      <div class="acts-row">
        <button class="mini" type="button" :disabled="previewing || !!blocked" @click="doPreview">
          {{ previewing ? '解析中…' : '先看里面有什么' }}
        </button>
        <button class="cta" type="button" :disabled="submitting || !!blocked" @click="start">
          {{ submitting ? '提交中…' : preview ? `转存选中（${picked.length}）` : '开始转存' }}
        </button>
      </div>

      <div v-if="preview" class="pv">
        <div class="pv-head">
          <button class="link" type="button" @click="toggleAll">
            {{ allPicked() ? '取消全选' : '全选' }}
          </button>
          <span class="pv-t">{{ preview.title || '未命名分享' }} · {{ preview.items.length }} 项</span>
        </div>
        <ul class="pv-list">
          <li v-for="it in preview.items" :key="it.fid">
            <label>
              <input type="checkbox" :checked="picked.includes(it.fid)" @change="togglePick(it.fid)" />
              <span class="pv-n">{{ it.name }}</span>
              <span class="pv-s">{{ it.dir ? '文件夹' : (it.size / 1024 / 1024).toFixed(0) + ' MB' }}</span>
            </label>
          </li>
        </ul>
      </div>

      <p v-if="errMsg" class="err">{{ errMsg }}</p>
      <p class="tip sm">同一个账号的请求会排队限速，慢一点是为了不被风控。</p>
    </div>

    <div v-else class="body">
      <div class="bar"><i :style="{ width: (job.progress || 0) + '%' }" /></div>
      <p class="status">
        <template v-if="job.status === 'queued'">排队中…</template>
        <template v-else-if="job.status === 'running'">正在转存 {{ job.progress || 0 }}%（可以关掉窗口）</template>
        <template v-else-if="done">
          已转存 {{ job.result?.files || 0 }} 个文件到「{{ job.result?.toDir || toDir || '网盘根目录' }}」
        </template>
        <template v-else>失败：{{ job.error }}</template>
      </p>

      <ul v-if="done && job.result?.names?.length" class="files">
        <li v-for="(n, i) in job.result.names" :key="i">{{ n }}</li>
      </ul>
      <p v-if="!done" class="err">{{ job.error }}</p>

      <div class="acts-row">
        <button v-if="done || job.status === 'failed'" class="mini" type="button" @click="gotoTasks">
          去任务中心
        </button>
        <button v-if="done || job.status === 'failed'" class="mini" type="button" @click="again">
          再转一条
        </button>
        <button v-else class="cta" type="button" @click="emit('close')">后台继续跑</button>
      </div>
    </div>
  </section>
</template>

<style scoped>
.scrim {
  position: fixed;
  inset: 0;
  background: rgba(20, 18, 15, 0.35);
  z-index: 60;
}

.panel {
  position: fixed;
  left: 50%;
  top: 14vh;
  transform: translateX(-50%);
  width: min(520px, calc(100vw - 32px));
  max-height: 76vh;
  overflow-y: auto;
  background: var(--surface);
  border: 1px solid var(--line);
  border-radius: var(--r-8);
  box-shadow: 0 24px 60px rgba(24, 22, 18, 0.18);
  z-index: 61;
}

.head {
  display: flex;
  align-items: center;
  justify-content: space-between;
  padding: var(--sp-4) var(--sp-5);
  border-bottom: 1px solid var(--line-2);
}

.head h3 {
  margin: 0;
  font-family: var(--font-serif);
  font-size: var(--fz-h3);
}

.x {
  border: 0;
  background: none;
  color: var(--ink-3);
  font-size: 16px;
  cursor: pointer;
  padding: 4px 6px;
}

.body {
  padding: var(--sp-4) var(--sp-5) var(--sp-5);
}

.f {
  display: block;
  margin-bottom: var(--sp-3);
}

.f > span {
  display: block;
  font-size: var(--fz-caption);
  color: var(--ink-3);
  margin-bottom: 5px;
}

.f > input,
.f > select {
  width: 100%;
  box-sizing: border-box;
  padding: 8px 10px;
  font-family: inherit;
  font-size: var(--fz-body-s);
  color: var(--ink);
  background: var(--surface-2);
  border: 1px solid var(--line);
  border-radius: var(--r-6);
}

.f > input:focus,
.f > select:focus {
  outline: none;
  border-color: var(--accent);
}

.f > input.locked {  background: var(--surface);
  color: var(--ink-3);
  border-style: dashed;
}

.two {
  display: grid;
  grid-template-columns: 1fr 1fr;
  gap: var(--sp-3);
}

.noacc {
  padding: 8px 10px;
  font-size: var(--fz-body-s);
  line-height: 1.7;
  color: var(--ink-2);
  background: var(--surface-2);
  border: 1px dashed var(--line);
  border-radius: var(--r-6);
}

.acts-row {
  display: flex;
  gap: var(--sp-2);
  align-items: center;
  flex-wrap: wrap;
  margin-top: var(--sp-2);
}

.cta {
  flex: 1;
  min-width: 140px;
  padding: 9px 14px;
  border: 1px solid var(--accent);
  border-radius: var(--r-6);
  background: var(--accent);
  color: #fff;
  font-family: inherit;
  font-size: var(--fz-body-s);
  cursor: pointer;
}

.cta:disabled {
  opacity: 0.55;
  cursor: not-allowed;
}

.mini {
  padding: 8px 12px;
  border: 1px solid var(--line);
  border-radius: var(--r-6);
  background: var(--surface-2);
  color: var(--ink-2);
  font-family: inherit;
  font-size: var(--fz-body-s);
  cursor: pointer;
}

.mini:disabled {
  opacity: 0.5;
  cursor: not-allowed;
}

.tip {
  margin: 0 0 var(--sp-3);
  font-size: var(--fz-body-s);
  color: var(--ink-3);
  line-height: 1.7;
}

.tip.sm {
  margin-top: var(--sp-3);
  font-size: var(--fz-caption);
}

.tip.sm.ok {
  color: var(--accent);
}

.err {
  margin: var(--sp-2) 0 0;
  font-size: var(--fz-body-s);
  color: var(--warn);
  line-height: 1.6;
}

.pv {
  margin-top: var(--sp-3);
  border: 1px solid var(--line-2);
  border-radius: var(--r-6);
  overflow: hidden;
}

.pv-head {
  display: flex;
  gap: var(--sp-3);
  align-items: center;
  padding: 6px 10px;
  background: var(--surface-2);
  font-size: var(--fz-caption);
  color: var(--ink-3);
}

.pv-t {
  min-width: 0;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.link {
  border: 0;
  background: none;
  color: var(--accent);
  font-family: inherit;
  font-size: var(--fz-caption);
  cursor: pointer;
  padding: 0;
}

.pv-list {
  margin: 0;
  padding: 6px 10px 8px;
  list-style: none;
  max-height: 170px;
  overflow-y: auto;
}

.pv-list li label {
  display: flex;
  gap: var(--sp-2);
  align-items: center;
  padding: 3px 0;
  font-size: var(--fz-caption);
  color: var(--ink-2);
  cursor: pointer;
}

.pv-list input[type='checkbox'] {
  width: 14px;
  height: 14px;
  flex: 0 0 auto;
  margin: 0;
  accent-color: var(--accent);
}

.pv-n {
  flex: 1;
  min-width: 0;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.pv-s {
  color: var(--ink-3);
  white-space: nowrap;
}

.bar {
  height: 4px;
  background: var(--line-2);
  border-radius: 2px;
  overflow: hidden;
}

.bar i {
  display: block;
  height: 100%;
  background: var(--accent);
  transition: width 0.3s;
}

.status {
  margin: var(--sp-3) 0 0;
  font-size: var(--fz-body-s);
  color: var(--ink-2);
}

.files {
  margin: var(--sp-2) 0 0;
  padding-left: 18px;
  font-size: var(--fz-caption);
  color: var(--ink-3);
}
</style>
