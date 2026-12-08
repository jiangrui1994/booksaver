<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, ref, watch } from 'vue'
import { useRouter } from 'vue-router'
import {
  createTransfer,
  fetchTransfer,
  listDriveDirs,
  listDrives,
  previewTransfer,
  type DriveAccount,
  type DriveDir,
  type ShareItem,
  type TransferJob
} from '../api/client'

const props = defineProps<{ title?: string; defaultDir?: string; shareUrl?: string; passcode?: string }>()
const emit = defineEmits<{ (e: 'close'): void }>()
const router = useRouter()

const drives = ref<DriveAccount[]>([])
const mock = ref(false)
const driveId = ref<number | null>(null)
const shareUrl = ref(props.shareUrl || '')
const passcode = ref(props.passcode || '')
const toDir = ref(props.defaultDir || 'BookSaver')
/** 链接来自搜索结果时只读：用户不该自己去找链接 */
const locked = computed(() => !!props.shareUrl)

const preview = ref<{ title: string; total: number; items: ShareItem[] } | null>(null)
const picked = ref<string[]>([])
const previewing = ref(false)

/* 目录选择：toDir 是最终要存到的地方，dirPath 是正在浏览的位置。
   浏览到哪就把 toDir 设成哪——「点进去」本身就是选择，不用再点一次确认。 */
const browseOpen = ref(false)
const browsing = ref(false)
const dirs = ref<DriveDir[]>([])
const dirPath = ref('')
const dirParent = ref('')
const dirExists = ref(true)
const dirErr = ref('')

const job = ref<TransferJob | null>(null)
const submitting = ref(false)
const errMsg = ref('')
let timer: number | undefined

const usable = computed(() => drives.value.filter((d) => d.status !== 'expired'))
const current = computed(() => drives.value.find((d) => d.id === driveId.value) || drives.value[0] || null)
const done = computed(() => job.value?.status === 'done')

function stopPolling() {
  if (timer) window.clearInterval(timer)
  timer = undefined
}

async function loadDrives() {
  try {
    const r = await listDrives()
    drives.value = r.items || []
    mock.value = !!r.mock
    if (!driveId.value && drives.value.length) driveId.value = drives.value[0].id
  } catch (e: any) {
    errMsg.value = e?.message || '读取网盘账号失败'
  }
}

async function doPreview() {
  const d = current.value
  if (!d) {
    errMsg.value = '还没有绑定网盘账号'
    return
  }
  if (!shareUrl.value.trim()) {
    errMsg.value = '先粘贴一条夸克分享链接'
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
  if (!d) {
    errMsg.value = '还没有绑定网盘账号'
    return
  }
  if (!shareUrl.value.trim()) {
    errMsg.value = '先粘贴一条夸克分享链接'
    return
  }
  if (preview.value && picked.value.length === 0) {
    errMsg.value = '至少要勾一个条目'
    return
  }
  if (d.status === 'expired') {
    errMsg.value = '这个账号的 Cookie 已失效，先去「网盘」页重新绑定'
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
function cleanPath(p: string) {
  return (p || '')
    .replace(/\\/g, '/')
    .split('/')
    .map((s) => s.trim())
    .filter((s) => s && s !== '.' && s !== '..')
    .join('/')
}

function parentPath(p: string) {
  const i = p.lastIndexOf('/')
  return i >= 0 ? p.slice(0, i) : ''
}

async function loadDirs() {
  const d = current.value
  if (!d) return
  browsing.value = true
  dirErr.value = ''
  try {
    // 目标路径还没建（新用户的 BookSaver 就是这种情况）时自动退到最近的已存在
    // 上级：否则第一眼只有一句「还没建」，等于没给他看网盘里有什么。
    for (let i = 0; i < 8; i++) {
      const r = await listDriveDirs(d.id, dirPath.value)
      dirs.value = r.dirs || []
      dirParent.value = r.parent || ''
      dirExists.value = r.exists !== false
      if (dirExists.value || !dirPath.value) break
      dirPath.value = r.parent || ''
    }
  } catch (e: any) {
    dirs.value = []
    dirExists.value = false
    dirErr.value = e?.message || '读取网盘目录失败'
  } finally {
    browsing.value = false
  }
}

function joinDir(parent: string, name: string) {
  return cleanPath(parent ? parent + '/' + name : name)
}

async function toggleBrowse() {
  if (browseOpen.value) {
    browseOpen.value = false
    return
  }
  browseOpen.value = true
  // 从「目标目录的父级」开始浏览：默认值是 BookSaver/书名，书名那层通常还没建，
  // 直接停在它上面只会看到一句「还没建」，反而看不到网盘里真实有什么。
  dirPath.value = parentPath(cleanPath(toDir.value))
  await loadDirs()
}

async function enterDir(name: string) {
  dirPath.value = joinDir(dirPath.value, name)
  toDir.value = dirPath.value
  await loadDirs()
}

async function goUpDir() {
  dirPath.value = dirParent.value
  toDir.value = dirPath.value
  await loadDirs()
}

function useCurrentDir() {
  toDir.value = dirPath.value
  browseOpen.value = false
}

watch(driveId, () => {
  if (browseOpen.value) void loadDirs()
})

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
        还没绑定网盘。转存需要一个夸克账号的 Cookie（只存在服务端、加密落库，接口不会回传）。
      </p>
      <button class="cta" type="button" @click="goDrives">去绑定夸克账号</button>
    </div>

    <div v-else-if="!job" class="body">
      <label class="f">
        <span>账号</span>
        <select v-model.number="driveId">
          <option v-for="d in drives" :key="d.id" :value="d.id">
            {{ d.nickname || d.type }}{{ d.status === 'expired' ? '（已失效）' : '' }}
          </option>
        </select>
      </label>

      <label class="f">
        <span>夸克分享链接</span>
        <input
          v-model="shareUrl"
          type="url"
          :readonly="locked"
          :class="{ locked }"
          placeholder="https://pan.quark.cn/s/xxxxxxxx"
        />
      </label>
      <p v-if="locked" class="tip sm">链接来自这条网盘分享，已自动填入。</p>
      <p v-else-if="title" class="tip sm">
        没有现成的网盘分享可转；要转别人的分享，去「网盘」页粘贴链接。
      </p>

      <label class="f">
        <span>提取码</span>
        <input v-model="passcode" type="text" maxlength="8" placeholder="没有就留空" />
      </label>

      <label class="f">
        <span>存到目录</span>
        <div class="dirrow">
          <input v-model="toDir" type="text" placeholder="留空就是网盘根目录" />
          <button class="pick" type="button" @click="toggleBrowse">
            {{ browseOpen ? '收起' : '选择目录' }}
          </button>
        </div>
      </label>
      <p class="tip sm">留空 = 网盘根目录；写成 <code>BookSaver/书名</code> 也可以，缺的层级转存时会自动建。</p>

      <div v-if="browseOpen" class="browse">
        <div class="browse-head">
          <button class="link" type="button" :disabled="!dirParent" @click="goUpDir">↑ 上一级</button>
          <span class="crumb">{{ dirPath || '根目录' }}</span>
        </div>
        <p v-if="browsing" class="tip sm">正在读取网盘目录…</p>
        <p v-else-if="dirErr" class="err">{{ dirErr }}</p>
        <p v-else-if="!dirExists" class="tip sm">这个目录还没建，转存时会自动创建。</p>
        <p v-else-if="!dirs.length" class="tip sm">这个目录下还没有子文件夹。</p>
        <div v-else class="chips">
          <button
            v-for="d in dirs"
            :key="d.fid"
            class="chip"
            type="button"
            :title="joinDir(dirPath, d.name)"
            @click="enterDir(d.name)"
          >
            📁 {{ d.name }}
          </button>
        </div>
        <div class="acts-row">
          <button class="mini" type="button" @click="useCurrentDir">用当前目录</button>
        </div>
      </div>

      <p v-if="!usable.length" class="err">当前账号 Cookie 已失效，先去「网盘」页重新绑定。</p>
      <p v-if="mock" class="tip sm">模拟盘模式：不会真的连夸克，文件写到 <code>data/mockdrive/</code>。</p>

      <div class="acts-row">
        <button class="mini" type="button" :disabled="previewing" @click="doPreview">
          {{ previewing ? '解析中…' : '先看里面有什么' }}
        </button>
        <button class="cta" type="button" :disabled="submitting" @click="start">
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

.f input,
.f select {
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

.f input:focus,
.f select:focus {
  outline: none;
  border-color: var(--accent);
}

.f input.locked {
  background: var(--surface);
  color: var(--ink-3);
  border-style: dashed;
}

.two {
  display: grid;
  grid-template-columns: 1fr 1fr;
  gap: var(--sp-3);
}

.dirrow {
  display: flex;
  gap: var(--sp-2);
  align-items: center;
}

.dirrow input {
  flex: 1;
  min-width: 0;
}

.pick {
  flex: 0 0 auto;
  padding: 8px 10px;
  border: 1px solid var(--line);
  border-radius: var(--r-6);
  background: var(--surface-2);
  color: var(--ink-2);
  font-family: inherit;
  font-size: var(--fz-caption);
  cursor: pointer;
  white-space: nowrap;
}

.browse {
  margin: 0 0 var(--sp-3);
  padding: var(--sp-2) var(--sp-3) var(--sp-3);
  border: 1px solid var(--line-2);
  border-radius: var(--r-6);
  background: var(--surface-2);
}

.browse-head {
  display: flex;
  gap: var(--sp-3);
  align-items: center;
  margin-bottom: var(--sp-2);
}

.crumb {
  min-width: 0;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
  font-size: var(--fz-caption);
  color: var(--ink-3);
}

.chips {
  display: flex;
  flex-wrap: wrap;
  gap: 6px;
  max-height: 150px;
  overflow-y: auto;
}

.chip {
  max-width: 100%;
  padding: 5px 9px;
  border: 1px solid var(--line);
  border-radius: 999px;
  background: var(--surface);
  color: var(--ink-2);
  font-family: inherit;
  font-size: var(--fz-caption);
  cursor: pointer;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.chip:hover {
  border-color: var(--accent);
  color: var(--accent);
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
