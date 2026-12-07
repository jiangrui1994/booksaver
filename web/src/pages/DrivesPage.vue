<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, ref } from 'vue'
import { useRouter } from 'vue-router'
import AppButton from '../components/AppButton.vue'
import {
  bindDrive,
  checkDrive,
  createTransfer,
  deleteDrive,
  fetchTransfer,
  listDrives,
  type DriveAccount,
  type TransferJob
} from '../api/client'

const router = useRouter()
const drives = ref<DriveAccount[]>([])
const mock = ref(false)
const loading = ref(true)
const error = ref('')
const notice = ref('')

const bindType = ref('quark')
const bindCookie = ref('')
const binding = ref(false)

const driveId = ref<number | null>(null)
const shareUrl = ref('')
const passcode = ref('')
const toDir = ref('BookSaver')
const transferring = ref(false)
const job = ref<TransferJob | null>(null)
let timer: number | undefined

const current = computed(() => drives.value.find((d) => d.id === driveId.value) || drives.value[0] || null)
const usable = computed(() => drives.value.filter((d) => d.status !== 'expired'))

function stopPolling() {
  if (timer) window.clearInterval(timer)
  timer = undefined
}

async function load() {
  loading.value = true
  try {
    const r = await listDrives()
    drives.value = r.items || []
    mock.value = !!r.mock
    if (!driveId.value && drives.value.length) driveId.value = drives.value[0].id
    error.value = ''
  } catch (e: any) {
    error.value = e?.message || '读取网盘账号失败'
  } finally {
    loading.value = false
  }
}

async function bind() {
  binding.value = true
  error.value = ''
  notice.value = ''
  try {
    const r = await bindDrive(bindType.value, bindCookie.value.trim())
    bindCookie.value = ''
    notice.value = `已绑定「${r.nickname || r.member || r.id}」，容量 ${size(r.quotaUsed)} / ${size(r.quotaTotal)}`
    await load()
  } catch (e: any) {
    error.value = e?.message || '绑定失败'
  } finally {
    binding.value = false
  }
}

async function recheck(d: DriveAccount) {
  error.value = ''
  notice.value = ''
  try {
    const r = await checkDrive(d.id)
    notice.value = `体检通过：${r.nickname || '已连接'}，已用 ${size(r.quotaUsed)} / ${size(r.quotaTotal)}`
    await load()
  } catch (e: any) {
    error.value = e?.message || '体检失败'
    await load()
  }
}

async function unbind(d: DriveAccount) {
  if (!window.confirm(`解绑「${d.nickname || d.type}」？本机保存的 Cookie 会被删掉。`)) return
  try {
    await deleteDrive(d.id)
    notice.value = '已解绑'
    driveId.value = null
    await load()
  } catch (e: any) {
    error.value = e?.message || '解绑失败'
  }
}

async function transfer() {
  const d = current.value
  if (!d) {
    error.value = '先绑定一个网盘账号'
    return
  }
  if (!shareUrl.value.trim()) {
    error.value = '粘贴一条夸克分享链接'
    return
  }
  transferring.value = true
  error.value = ''
  notice.value = ''
  job.value = null
  try {
    const r = await createTransfer({
      driveId: d.id,
      shareUrl: shareUrl.value.trim(),
      passcode: passcode.value.trim(),
      toDir: toDir.value.trim() || 'BookSaver'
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
    error.value = e?.message || '转存失败'
  } finally {
    transferring.value = false
  }
}

function size(n?: number) {
  if (!n) return '—'
  if (n < 1 << 30) return `${(n / (1 << 20)).toFixed(0)} MB`
  return `${(n / (1 << 30)).toFixed(1)} GB`
}

function usedPct(d: DriveAccount) {
  if (!d.quotaTotal) return 0
  return Math.min(100, Math.round((d.quotaUsed / d.quotaTotal) * 100))
}

function ago(ts?: number) {
  if (!ts) return '未校验'
  const diff = Math.floor(Date.now() / 1000) - ts
  if (diff < 60) return '刚刚'
  if (diff < 3600) return `${Math.floor(diff / 60)} 分钟前`
  if (diff < 86400) return `${Math.floor(diff / 3600)} 小时前`
  return `${Math.floor(diff / 86400)} 天前`
}

onMounted(() => void load())
onBeforeUnmount(stopPolling)
</script>

<template>
  <section class="head">
    <div>
      <h1>网盘</h1>
      <p class="muted">
        把夸克分享直接转存到自己账号里。Cookie 加密存在本地库，只在服务端发请求时用，接口永远不会把它回给浏览器。
      </p>
    </div>
    <AppButton size="sm" :disabled="loading" @click="load">刷新</AppButton>
  </section>

  <p v-if="mock" class="banner">
    当前是<strong>模拟盘模式</strong>（BOOKSAVER_DRIVE_MOCK=1）：不会真的连夸克，文件写到
    <code>data/mockdrive/</code>，用来验证整条链路。
  </p>

  <p v-if="notice" class="notice">{{ notice }}</p>
  <p v-if="error" class="error">{{ error }}</p>

  <div class="grid">
    <section class="col">
      <h2 class="col-h">已绑定</h2>

      <div v-if="loading" class="card sk" />

      <div v-else-if="!drives.length" class="empty">
        <p>还没有绑定网盘。右侧粘一个夸克 Cookie 就能开始。</p>
      </div>

      <article v-for="d in drives" v-else :key="d.id" class="card" :class="{ on: current?.id === d.id }">
        <header class="d-head">
          <div>
            <h3 class="d-name">{{ d.nickname || '夸克账号' }}</h3>
            <p class="d-sub">
              <span class="tag">{{ d.type }}</span>
              <span :class="['dot', d.status]">{{ d.status === 'ok' ? '正常' : '已失效' }}</span>
              <span class="ago">{{ ago(d.checkedAt) }}</span>
            </p>
          </div>
          <button class="pick" type="button" @click="driveId = d.id">
            {{ current?.id === d.id ? '当前使用' : '用这个' }}
          </button>
        </header>

        <div class="quota">
          <div class="q-bar"><i :style="{ width: usedPct(d) + '%' }" /></div>
          <p class="q-text">{{ size(d.quotaUsed) }} / {{ size(d.quotaTotal) }}</p>
        </div>

        <div class="d-acts">
          <AppButton size="sm" @click="recheck(d)">重新体检</AppButton>
          <button class="link danger" type="button" @click="unbind(d)">解绑</button>
        </div>
      </article>
    </section>

    <section class="col">
      <h2 class="col-h">转存一条分享</h2>

      <div class="card">
        <label class="field">
          <span class="lbl">分享链接</span>
          <input v-model="shareUrl" type="text" placeholder="https://pan.quark.cn/s/xxxxxxxx" />
        </label>

        <div class="row2">
          <label class="field">
            <span class="lbl">提取码（没有就留空）</span>
            <input v-model="passcode" type="text" placeholder="4 位提取码" maxlength="8" />
          </label>
          <label class="field">
            <span class="lbl">存到哪个目录</span>
            <input v-model="toDir" type="text" placeholder="BookSaver" />
          </label>
        </div>

        <p class="hint">
          目录不存在会自动建。当前使用：<b>{{ current?.nickname || '未选择' }}</b>
          <template v-if="!usable.length">（先绑定一个可用的账号）</template>
        </p>

        <AppButton variant="primary" :disabled="transferring || !usable.length" @click="transfer">
          {{ transferring ? '提交中…' : '开始转存' }}
        </AppButton>

        <div v-if="job" class="job">
          <div class="j-bar"><i :style="{ width: Math.max(6, job.progress) + '%' }" /></div>
          <p class="j-status">
            <template v-if="job.status === 'queued'">排队中…</template>
            <template v-else-if="job.status === 'running'">正在转存 {{ job.progress }}%</template>
            <template v-else-if="job.status === 'done'">
              转存完成：{{ job.result?.files || 0 }} 个文件 → {{ job.result?.toDir || toDir }}
            </template>
            <template v-else>失败：{{ job.error }}</template>
          </p>
          <ul v-if="job.status === 'done' && job.result?.names?.length" class="j-files">
            <li v-for="(n, i) in job.result.names" :key="i">{{ n }}</li>
          </ul>
          <button v-if="job.status === 'done' || job.status === 'failed'" class="link" type="button" @click="router.push('/tasks')">
            去任务中心看记录
          </button>
        </div>
      </div>

      <h2 class="col-h">绑定新账号</h2>
      <div class="card">
        <div class="row2">
          <label class="field">
            <span class="lbl">类型</span>
            <select v-model="bindType">
              <option value="quark">夸克网盘</option>
              <option v-if="mock" value="mock">模拟盘（本地）</option>
            </select>
          </label>
        </div>
        <label class="field">
          <span class="lbl">Cookie</span>
          <textarea
            v-model="bindCookie"
            rows="4"
            placeholder="从浏览器 F12 → Network → 任意请求的 Cookie 头里整段复制"
          />
        </label>
        <details class="how">
          <summary>怎么拿到夸克 Cookie</summary>
          <ol>
            <li>电脑浏览器打开 <code>pan.quark.cn</code> 并登录</li>
            <li>F12 打开开发者工具 → Network，随便点一个请求</li>
            <li>右侧 Request Headers 里找 <code>Cookie</code>，整行复制</li>
            <li>粘到上面，点「验证并绑定」——会先真连一次夸克，通了才保存</li>
          </ol>
        </details>
        <AppButton :disabled="binding || (!bindCookie && !mock)" @click="bind">
          {{ binding ? '验证中…' : '验证并绑定' }}
        </AppButton>
      </div>
    </section>
  </div>
</template>

<style scoped>
.head {
  display: flex;
  align-items: flex-end;
  justify-content: space-between;
  gap: var(--sp-4);
  margin-bottom: var(--sp-6);
}

h1 {
  font-family: var(--font-serif);
  font-size: var(--fz-h1);
  margin: 0 0 var(--sp-2);
}

.muted {
  color: var(--ink-3);
  font-size: var(--fz-body-s);
  margin: 0;
  max-width: 66ch;
  line-height: 1.7;
}

.banner {
  margin: 0 0 var(--sp-4);
  padding: var(--sp-3);
  background: var(--accent-soft);
  border: 1px solid var(--accent);
  border-radius: var(--r-6);
  font-size: var(--fz-body-s);
  color: var(--ink-2);
}

.banner code,
.how code {
  font-family: var(--font-mono, monospace);
  font-size: 12px;
  background: var(--surface-2);
  padding: 1px 4px;
  border-radius: 3px;
}

.notice {
  margin: 0 0 var(--sp-3);
  font-size: var(--fz-body-s);
  color: var(--accent);
}

.error {
  margin: 0 0 var(--sp-3);
  font-size: var(--fz-body-s);
  color: var(--warn);
}

.grid {
  display: grid;
  grid-template-columns: minmax(0, 1fr) minmax(0, 1.15fr);
  gap: var(--sp-6);
  align-items: start;
}

@media (max-width: 900px) {
  .grid {
    grid-template-columns: 1fr;
  }
}

.col-h {
  font-family: var(--font-serif);
  font-size: var(--fz-h3);
  margin: 0 0 var(--sp-3);
}

.col {
  min-width: 0;
}

.card {
  padding: var(--sp-4);
  background: var(--surface);
  border: 1px solid var(--line);
  border-radius: var(--r-8);
  margin-bottom: var(--sp-3);
}

.card.on {
  border-color: var(--accent);
}

.card.sk {
  height: 120px;
  background: var(--surface-2);
  border-style: dashed;
}

.empty {
  padding: var(--sp-6);
  border: 1px dashed var(--line-2);
  border-radius: var(--r-8);
  color: var(--ink-3);
  font-size: var(--fz-body-s);
}

.empty p {
  margin: 0;
}

.d-head {
  display: flex;
  align-items: flex-start;
  justify-content: space-between;
  gap: var(--sp-3);
}

.d-name {
  font-family: var(--font-serif);
  font-size: var(--fz-h3);
  margin: 0 0 4px;
}

.d-sub {
  display: flex;
  align-items: center;
  gap: var(--sp-2);
  margin: 0;
  font-size: var(--fz-caption);
  color: var(--ink-3);
}

.tag {
  border: 1px solid var(--line-2);
  border-radius: 3px;
  padding: 0 4px;
  letter-spacing: 0.04em;
}

.dot.ok {
  color: var(--accent);
}

.dot.expired {
  color: var(--warn);
}

.pick {
  border: 1px solid var(--line);
  background: var(--surface-2);
  color: var(--ink-2);
  font-size: var(--fz-caption);
  padding: 3px 8px;
  border-radius: var(--r-6);
  cursor: pointer;
  white-space: nowrap;
}

.quota {
  margin: var(--sp-3) 0 var(--sp-2);
}

.q-bar {
  height: 4px;
  background: var(--line-2);
  border-radius: 2px;
  overflow: hidden;
}

.q-bar i {
  display: block;
  height: 100%;
  background: var(--accent);
}

.q-text {
  margin: 4px 0 0;
  font-size: var(--fz-caption);
  color: var(--ink-3);
}

.d-acts {
  display: flex;
  align-items: center;
  gap: var(--sp-3);
  margin-top: var(--sp-2);
}

.field {
  display: block;
  margin-bottom: var(--sp-3);
}

.lbl {
  display: block;
  font-size: var(--fz-caption);
  color: var(--ink-3);
  margin-bottom: 4px;
}

input,
textarea,
select {
  width: 100%;
  box-sizing: border-box;
  background: var(--surface-2);
  border: 1px solid var(--line);
  border-radius: var(--r-6);
  color: var(--ink);
  font-size: var(--fz-body-s);
  padding: 8px 10px;
  font-family: inherit;
}

input:focus,
textarea:focus,
select:focus {
  outline: none;
  border-color: var(--accent);
}

textarea {
  resize: vertical;
  line-height: 1.6;
}

.row2 {
  display: grid;
  grid-template-columns: 1fr 1fr;
  gap: var(--sp-3);
}

.hint {
  font-size: var(--fz-caption);
  color: var(--ink-3);
  margin: 0 0 var(--sp-3);
}

.job {
  margin-top: var(--sp-4);
  padding-top: var(--sp-3);
  border-top: 1px dashed var(--line-2);
}

.j-bar {
  height: 4px;
  background: var(--line-2);
  border-radius: 2px;
  overflow: hidden;
}

.j-bar i {
  display: block;
  height: 100%;
  background: var(--accent);
  transition: width 300ms ease;
}

.j-status {
  font-size: var(--fz-body-s);
  color: var(--ink-2);
  margin: var(--sp-2) 0 0;
  line-height: 1.7;
}

.j-files {
  margin: var(--sp-2) 0 0;
  padding-left: var(--sp-4);
  font-size: var(--fz-caption);
  color: var(--ink-3);
  line-height: 1.9;
}

.how {
  margin: 0 0 var(--sp-3);
  font-size: var(--fz-caption);
  color: var(--ink-3);
}

.how summary {
  cursor: pointer;
}

.how ol {
  margin: var(--sp-2) 0 0;
  padding-left: var(--sp-4);
  line-height: 1.9;
}

.link {
  border: 0;
  background: transparent;
  color: var(--ink-3);
  font-size: var(--fz-caption);
  cursor: pointer;
  padding: 0;
}

.link:hover {
  color: var(--ink);
}

.link.danger:hover {
  color: var(--warn);
}
</style>
