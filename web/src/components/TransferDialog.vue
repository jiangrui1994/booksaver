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
/** 默认就是网盘根目录（主目录）。不替用户预置一个「BookSaver/书名」——
 * 他打开「选择目录」想看到的是自己的文件夹，不是一个待创建的空路径。 */
const toDir = ref(cleanPath(props.defaultDir || ''))
/** 链接来自搜索结果时只读：用户不该自己去找链接 */
const locked = computed(() => !!props.shareUrl)

const preview = ref<{ title: string; total: number; items: ShareItem[] } | null>(null)
const picked = ref<string[]>([])
const previewing = ref(false)

/* 目录选择：toDir 是最终要存到的地方，dirPath 是正在浏览的位置。
   翻到哪就把 toDir 设成哪——「点进去」本身就是选择，不用再点一次确认。 */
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

/** 面包屑：根目录 + 每一级，最后一段是当前位置（不可点） */
const crumbs = computed(() => {
  const parts = dirPath.value ? dirPath.value.split('/') : []
  const list = [{ name: '网盘根目录', path: '' }]
  let acc = ''
  for (const p of parts) {
    acc = acc ? acc + '/' + p : p
    list.push({ name: p, path: acc })
  }
  return list
})

/** 目录区是「当前要存到哪」，空值说人话 */
const targetLabel = computed(() => toDir.value || '网盘根目录')

/** 网盘里可能残留名字为 . / .. 的怪目录（早期版本建目录留下的），别摆给用户看 */
const visibleDirs = computed(() => dirs.value.filter((d) => d.name !== '.' && d.name !== '..'))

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

async function loadDirs() {
  const d = current.value
  if (!d) return
  browsing.value = true
  dirErr.value = ''
  try {
    const r = await listDriveDirs(d.id, dirPath.value)
    dirs.value = r.dirs || []
    dirParent.value = r.parent || ''
    dirExists.value = r.exists !== false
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
  // 从「当前选中的目录」开始浏览：默认是根目录，打开就是网盘真实的第一层，
  // 不需要用户先看一句「这个目录还没建」。
  dirPath.value = cleanPath(toDir.value)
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

/** 点面包屑的任意一级 = 直接跳到那一层并选中它 */
async function jumpTo(path: string) {
  if (path === dirPath.value) return
  dirPath.value = path
  toDir.value = path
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

      <div class="f">
        <span>存到目录</span>
        <div class="dirrow">
          <div class="dirbox">
            <span class="dirico">📁</span>
            <input v-model="toDir" type="text" placeholder="网盘根目录（主目录）" />
            <button
              v-if="toDir"
              class="clr"
              type="button"
              title="清空 = 存到网盘主目录"
              @click="toDir = ''"
            >
              ✕
            </button>
          </div>
          <button class="pick" type="button" :class="{ on: browseOpen }" @click="toggleBrowse">
            {{ browseOpen ? '收起' : '选择' }}
          </button>
        </div>
        <p class="hint">
          留空就存到网盘主目录；也可以写成 <code>BookSaver/书名</code>，缺的层级转存时自动建。
        </p>
      </div>

      <transition name="drop">
        <div v-if="browseOpen" class="browse">
          <div class="bbar">
            <button class="up" type="button" :disabled="!dirParent" title="上一级" @click="goUpDir">↑</button>
            <nav class="bcrumbs">
              <template v-for="(c, i) in crumbs" :key="c.path">
                <span v-if="i" class="bsep">/</span>
                <button
                  class="bcrumb"
                  type="button"
                  :class="{ on: i === crumbs.length - 1 }"
                  :disabled="i === crumbs.length - 1"
                  @click="jumpTo(c.path)"
                >
                  {{ c.name }}
                </button>
              </template>
            </nav>
          </div>

          <div class="dlist">
            <div v-if="browsing" class="dsk">
              <span v-for="i in 3" :key="i" class="dsk-row" />
            </div>
            <p v-else-if="dirErr" class="dstate err">{{ dirErr }}</p>
            <p v-else-if="!dirExists" class="dstate">
              这一层还没建，转存时会自动创建。回上一级能看到已有的文件夹。
            </p>
            <p v-else-if="!visibleDirs.length" class="dstate">这里没有子文件夹，可以直接存进来。</p>
            <template v-else>
              <button
                v-for="d in visibleDirs"
                :key="d.fid"
                class="drow"
                type="button"
                :title="joinDir(dirPath, d.name)"
                @click="enterDir(d.name)"
              >
                <span class="dico">📁</span>
                <span class="dname">{{ d.name }}</span>
                <span class="dgo">进入 →</span>
              </button>
            </template>
          </div>

          <div class="bfoot">
            <span class="btarget">存到：<b>{{ targetLabel }}</b></span>
            <button class="bok" type="button" @click="useCurrentDir">就放这里</button>
          </div>
        </div>
      </transition>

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

.f > input.locked {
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

/* 输入框换成「带文件夹图标的一整块」：看着像目录选择器，而不是一个裸输入框 */
.dirbox {
  flex: 1;
  min-width: 0;
  display: flex;
  align-items: center;
  gap: 7px;
  height: 34px;
  padding: 0 9px;
  background: var(--surface-2);
  border: 1px solid var(--line);
  border-radius: var(--r-6);
  transition: border-color 120ms ease;
}

.dirbox:focus-within {
  border-color: var(--accent);
}

.dirico {
  flex: 0 0 auto;
  font-size: 13px;
  opacity: 0.7;
}

.dirbox input {
  flex: 1;
  min-width: 0;
  height: 100%;
  padding: 0;
  border: 0;
  background: none;
  font-family: inherit;
  font-size: var(--fz-body-s);
  color: var(--ink);
}

.dirbox input:focus {
  outline: none;
}

.clr {
  flex: 0 0 auto;
  border: 0;
  background: none;
  padding: 2px;
  font-size: 11px;
  line-height: 1;
  color: var(--ink-3);
  cursor: pointer;
}

.clr:hover {
  color: var(--warn);
}

.pick {
  flex: 0 0 auto;
  height: 34px;
  padding: 0 12px;
  border: 1px solid var(--line);
  border-radius: var(--r-6);
  background: var(--surface-2);
  color: var(--ink-2);
  font-family: inherit;
  font-size: var(--fz-body-s);
  cursor: pointer;
  white-space: nowrap;
  transition: border-color 120ms ease, color 120ms ease, background 120ms ease;
}

.pick:hover {
  border-color: var(--accent);
  color: var(--accent);
}

.pick.on {
  border-color: var(--accent);
  background: var(--accent-soft);
  color: var(--accent);
}

.hint {
  margin: 6px 0 0;
  font-size: var(--fz-caption);
  color: var(--ink-3);
  line-height: 1.7;
}

.hint code {
  font-size: 11px;
  padding: 0 4px;
  border-radius: 3px;
  background: var(--surface-2);
}

.browse {
  margin: 0 0 var(--sp-3);
  border: 1px solid var(--line);
  border-radius: var(--r-6);
  background: var(--surface);
  overflow: hidden;
}

/* 面包屑：每一级都能点，当前那级不可点（点了也没意义） */
.bbar {
  display: flex;
  align-items: center;
  gap: 5px;
  padding: 6px 8px;
  border-bottom: 1px solid var(--line-2);
  background: var(--surface-2);
}

.up {
  flex: 0 0 auto;
  width: 22px;
  height: 22px;
  border: 1px solid var(--line);
  border-radius: var(--r-6);
  background: var(--surface);
  color: var(--ink-2);
  font-size: 12px;
  line-height: 1;
  cursor: pointer;
}

.up:disabled {
  opacity: 0.45;
  cursor: default;
}

.bcrumbs {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: 1px;
  min-width: 0;
}

.bcrumb {
  max-width: 150px;
  padding: 2px 5px;
  border: 0;
  border-radius: 4px;
  background: none;
  font-family: inherit;
  font-size: var(--fz-caption);
  color: var(--ink-2);
  cursor: pointer;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.bcrumb:hover:not(:disabled) {
  background: var(--accent-soft);
  color: var(--accent);
}

.bcrumb.on {
  color: var(--ink);
  font-weight: 600;
  cursor: default;
}

.bsep {
  color: var(--ink-3);
  font-size: 11px;
}

/* 固定高度 + 滚动：换目录时面板不会跟着长高变矮，视觉上就「不跳」 */
.dlist {
  max-height: 176px;
  overflow-y: auto;
  padding: 4px;
}

.drow {
  display: grid;
  grid-template-columns: auto 1fr auto;
  align-items: center;
  gap: 8px;
  width: 100%;
  padding: 7px 8px;
  border: 0;
  border-radius: var(--r-6);
  background: none;
  font-family: inherit;
  text-align: left;
  cursor: pointer;
  transition: background 120ms ease;
}

.drow:hover {
  background: var(--surface-2);
}

.dico {
  font-size: 14px;
}

.dname {
  min-width: 0;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
  font-size: var(--fz-body-s);
  color: var(--ink);
}

.dgo {
  font-size: var(--fz-caption);
  color: var(--ink-3);
  opacity: 0;
  transition: opacity 120ms ease, color 120ms ease;
}

.drow:hover .dgo {
  opacity: 1;
  color: var(--accent);
}

.dstate {
  margin: 0;
  padding: 12px 10px;
  font-size: var(--fz-caption);
  color: var(--ink-3);
  line-height: 1.7;
}

.dstate.err {
  color: var(--warn);
}

/* 加载用骨架行，而不是「正在读取…」四个字——高度一样，切换时不闪 */
.dsk {
  padding: 4px;
}

.dsk-row {
  display: block;
  height: 30px;
  margin-bottom: 2px;
  border-radius: var(--r-6);
  background: linear-gradient(90deg, var(--surface-2), var(--surface));
}

.bfoot {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: var(--sp-3);
  padding: 7px 10px;
  border-top: 1px solid var(--line-2);
  background: var(--surface-2);
}

.btarget {
  min-width: 0;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
  font-size: var(--fz-caption);
  color: var(--ink-3);
}

.btarget b {
  color: var(--ink-2);
  font-weight: 500;
}

.bok {
  flex: 0 0 auto;
  padding: 5px 11px;
  border: 1px solid var(--accent);
  border-radius: var(--r-6);
  background: var(--accent);
  color: #fff;
  font-family: inherit;
  font-size: var(--fz-caption);
  cursor: pointer;
}

.drop-enter-active,
.drop-leave-active {
  transition: opacity 160ms ease, transform 160ms ease;
}

.drop-enter-from,
.drop-leave-to {
  opacity: 0;
  transform: translateY(-4px);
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
