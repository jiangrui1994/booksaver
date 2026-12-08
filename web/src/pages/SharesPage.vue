<script setup lang="ts">
import { computed, onMounted, ref } from 'vue'
import AppButton from '../components/AppButton.vue'
import {
  addTGChannel,
  deleteShare,
  deleteTGChannel,
  importShares,
  listShares,
  listTGChannels,
  syncAllTGChannels,
  syncTGChannel,
  updateShare,
  type ShareRow,
  type TGChannel
} from '../api/client'

const text = ref('')
const importing = ref(false)
const loading = ref(true)
const rows = ref<ShareRow[]>([])
const total = ref(0)
const q = ref('')
const error = ref('')
const notice = ref('')
const skipped = ref<{ line: number; reason: string; raw: string }[]>([])
const PAGE = 50

async function load() {
  loading.value = true
  try {
    const r = await listShares(q.value.trim(), PAGE, 0)
    rows.value = r.items || []
    total.value = r.total || 0
  } catch (e: any) {
    error.value = e?.message || '读取分享库失败'
  } finally {
    loading.value = false
  }
}

// 「加载更多」按 offset 递增：库大了以后一次拉 50 条就够，翻到底再要下一批
const moreLoading = ref(false)
async function loadMore() {
  moreLoading.value = true
  try {
    const r = await listShares(q.value.trim(), PAGE, rows.value.length)
    rows.value = [...rows.value, ...(r.items || [])]
    total.value = r.total || total.value
  } catch (e: any) {
    error.value = e?.message || '加载更多失败'
  } finally {
    moreLoading.value = false
  }
}

/* ---------- 编辑 ---------- */

const editId = ref(0)
const editForm = ref({ title: '', author: '', passcode: '', note: '' })
const saving = ref(false)

function startEdit(row: ShareRow) {
  editId.value = row.id
  editForm.value = {
    title: row.title,
    author: row.author || '',
    passcode: row.passcode || '',
    note: row.note || ''
  }
  error.value = ''
  notice.value = ''
}

async function saveEdit(row: ShareRow) {
  if (!editForm.value.title.trim()) {
    error.value = '标题不能是空的'
    return
  }
  saving.value = true
  try {
    await updateShare(row.id, {
      title: editForm.value.title.trim(),
      author: editForm.value.author.trim(),
      passcode: editForm.value.passcode.trim(),
      note: editForm.value.note.trim()
    })
    notice.value = '已保存'
    editId.value = 0
    await load()
  } catch (e: any) {
    error.value = e?.message || '保存失败'
  } finally {
    saving.value = false
  }
}

/* ---------- 批量删 ---------- */

const picked = ref<number[]>([])
const batchBusy = ref(false)

function togglePick(id: number) {
  picked.value = picked.value.includes(id)
    ? picked.value.filter((x) => x !== id)
    : [...picked.value, id]
}

function toggleAllPick() {
  const ids = rows.value.map((r) => r.id)
  picked.value = picked.value.length === ids.length ? [] : ids
}

async function removePicked() {
  if (!picked.value.length) return
  if (!window.confirm(`删掉选中的 ${picked.value.length} 条分享索引？这不是删网盘里的文件，只是把这份索引去掉。`)) return
  batchBusy.value = true
  error.value = ''
  notice.value = ''
  let ok = 0
  for (const id of picked.value) {
    try {
      await deleteShare(id)
      ok++
    } catch {
      /* 单条失败不打断整批，最后报总数 */
    }
  }
  batchBusy.value = false
  picked.value = []
  notice.value = `已删除 ${ok} 条`
  await load()
}

async function doImport() {
  if (!text.value.trim()) {
    error.value = '先把链接贴进来'
    return
  }
  importing.value = true
  error.value = ''
  notice.value = ''
  skipped.value = []
  try {
    const r = await importShares(text.value)
    notice.value = `导入 ${r.imported} 条${r.skipped ? `，跳过 ${r.skipped} 条` : ''}，库中共 ${r.total} 条`
    skipped.value = r.errors || []
    text.value = ''
    await load()
  } catch (e: any) {
    error.value = e?.message || '导入失败'
  } finally {
    importing.value = false
  }
}

async function remove(row: ShareRow) {
  if (!window.confirm(`删掉「${row.title}」这条分享索引？`)) return
  try {
    await deleteShare(row.id)
    notice.value = '已删除'
    await load()
  } catch (e: any) {
    error.value = e?.message || '删除失败'
  }
}

function copy(url: string) {
  void navigator.clipboard?.writeText(url)
  notice.value = '链接已复制'
}

/* ---------- Telegram 频道抓取 ---------- */

const tgItems = ref<TGChannel[]>([])
const tgChannel = ref('')
const tgNote = ref('')
const tgLoading = ref(true)
// 0 = 空闲；'all' = 全部同步中；数字 = 正在同步的那个频道 id
const tgBusy = ref<number | 'all'>(0)
const tgNotice = ref('')
const tgError = ref('')
const tgProxy = ref(true)
// 只有抓的是真 t.me 时，代理才是必需项；把 base 指向镜像/本地假站时不该吓唬人
const tgBase = ref('')
const tgNeedsProxy = computed(() => !tgProxy.value && tgBase.value.includes('t.me'))

async function loadTG() {
  tgLoading.value = true
  try {
    const r = await listTGChannels()
    tgItems.value = r.items || []
    tgProxy.value = !!r.proxyConfigured
    tgBase.value = r.base || ''
  } catch (e: any) {
    tgError.value = e?.message || '读取频道列表失败'
  } finally {
    tgLoading.value = false
  }
}

async function addChannel() {
  if (!tgChannel.value.trim()) {
    tgError.value = '先填频道名'
    return
  }
  tgError.value = ''
  tgNotice.value = ''
  try {
    const c = await addTGChannel({ channel: tgChannel.value.trim(), note: tgNote.value.trim() })
    tgChannel.value = ''
    tgNote.value = ''
    tgNotice.value = `已登记 @${c.channel}`
    await loadTG()
  } catch (e: any) {
    tgError.value = e?.message || '登记失败'
  }
}

function report(r: { channel: string; pages: number; posts: number; found: number; imported: number }) {
  return `@${r.channel}：${r.pages} 页 / ${r.posts} 帖，发现 ${r.found} 条，入库 ${r.imported} 条`
}

async function syncOne(c: TGChannel, full = false) {
  tgBusy.value = c.id
  tgError.value = ''
  tgNotice.value = ''
  try {
    // 全量重抓固定翻 5 页：游标被老逻辑带偏过，要从最新往前多翻几页才捞得到
    const r = await syncTGChannel(c.id, full ? 5 : 2, full)
    tgNotice.value = (full ? '全量重抓：' : '') + report(r)
    await Promise.all([loadTG(), load()])
  } catch (e: any) {
    tgError.value = `@${c.channel} 同步失败：${e?.message || '未知错误'}`
    await loadTG()
  } finally {
    tgBusy.value = 0
  }
}

async function syncAll() {
  tgBusy.value = 'all'
  tgError.value = ''
  tgNotice.value = ''
  try {
    const r = await syncAllTGChannels()
    const bad = (r.items || []).filter((x) => x.errors?.length)
    tgNotice.value = `全部同步完成，共入库 ${r.imported} 条${bad.length ? `，${bad.length} 个频道有问题` : ''}`
    if (bad.length) tgError.value = bad.map((x) => `@${x.channel}：${x.errors?.[0]}`).join('；')
    await Promise.all([loadTG(), load()])
  } catch (e: any) {
    tgError.value = e?.message || '同步失败'
  } finally {
    tgBusy.value = 0
  }
}

async function removeChannel(c: TGChannel) {
  if (!window.confirm(`不再抓 @${c.channel}？（已入库的分享不会被删除）`)) return
  try {
    await deleteTGChannel(c.id)
    tgNotice.value = `已移除 @${c.channel}`
    await loadTG()
  } catch (e: any) {
    tgError.value = e?.message || '移除失败'
  }
}

function fmtTime(ts?: number) {
  if (!ts) return ''
  const d = new Date(ts * 1000)
  const p = (n: number) => String(n).padStart(2, '0')
  return `${p(d.getMonth() + 1)}-${p(d.getDate())} ${p(d.getHours())}:${p(d.getMinutes())}`
}

onMounted(() => {
  void load()
  void loadTG()
})
</script>

<template>
  <section class="head">
    <div>
      <h1>网盘分享</h1>
      <p class="muted">
        这里是自己维护的分享索引：频道、群里转的夸克链接贴进来，搜书时它会和书源并联，
        同一本书合成一张卡——左边能读，右边能一键转存到你的网盘。
      </p>
    </div>
    <AppButton size="sm" :disabled="loading" @click="load" title="重新读取分享库列表（不会去抓频道）">重新读取</AppButton>
  </section>

  <p v-if="notice" class="notice">{{ notice }}</p>
  <p v-if="error" class="error">{{ error }}</p>

  <section class="card tg">
    <div class="tg-head">
      <div>
        <h2 class="col-h">Telegram 频道 <span class="sub">自动进料</span></h2>
        <p class="hint tight">
          只抓公开频道的网页预览（<code>t.me/s/频道名</code>），不存任何凭据；私密群和邀请链接抓不到，
          那种只能在左边手工导入。抓到的链接直接进分享库，搜书时就能看到。
        </p>
      </div>
      <div class="tg-acts">
        <AppButton size="sm" :disabled="tgBusy !== 0 || !tgItems.length" @click="syncAll">
          {{ tgBusy === 'all' ? '同步中…' : '全部同步' }}
        </AppButton>
        <AppButton size="sm" :disabled="tgLoading" @click="loadTG" title="只重新读取频道列表，不会去抓内容">重新读取</AppButton>
      </div>
    </div>

    <p v-if="tgNeedsProxy" class="warn-line">
      没配代理：本机访问不了 t.me 的话同步会全部超时。设
      <code>BOOKSAVER_TG_PROXY=http://127.0.0.1:7890</code> 后重启生效。
    </p>

    <div class="tg-add">
      <input
        v-model="tgChannel"
        placeholder="频道名：bookworm 或 https://t.me/s/bookworm"
        @keyup.enter="addChannel"
      />
      <input v-model="tgNote" class="note" placeholder="备注（可选）" @keyup.enter="addChannel" />
      <AppButton variant="primary" size="sm" :disabled="tgBusy !== 0" @click="addChannel">登记</AppButton>
    </div>

    <p v-if="tgNotice" class="notice">{{ tgNotice }}</p>
    <p v-if="tgError" class="error">{{ tgError }}</p>

    <p v-if="tgLoading" class="empty">读取中…</p>
    <p v-else-if="!tgItems.length" class="empty">
      还没登记频道。加一个、点「同步」，它就会把最近的分享链接灌进分享库。
    </p>
    <ul v-else class="rows tg-rows">
      <li v-for="c in tgItems" :key="c.id">
        <div class="r-main">
          <p class="r-title">
            @{{ c.channel }}
            <span v-if="c.note" class="r-note">{{ c.note }}</span>
          </p>
          <p class="r-sub">
            <span>{{ c.lastSyncAt ? '上次 ' + fmtTime(c.lastSyncAt) : '还没同步过' }}</span>
            <span v-if="c.lastFound">· 发现 {{ c.lastFound }} 条</span>
            <!-- 同步成功但一条没抽到，多半是这个频道本身没有网盘链接 -->
            <span v-else-if="c.lastStatus === 'ok'" class="st" title="同步成功了，但帖子里没有能识别的网盘链接">
              没抽到链接</span
            >
            <!-- 失败原因越长越该能看全：列表里只放一行，鼠标悬停给全文。 -->
            <span
              v-if="c.lastStatus"
              class="st"
              :class="{ bad: c.lastStatus.startsWith('error') }"
              :title="c.lastStatus"
            >
              {{ c.lastStatus }}</span
            >
          </p>
        </div>
        <div class="r-acts">
          <button class="link" type="button" :disabled="tgBusy !== 0" @click="syncOne(c)">
            {{ tgBusy === c.id ? '同步中…' : '同步' }}
          </button>
          <button
            class="link"
            type="button"
            :disabled="tgBusy !== 0"
            title="忽略上次抓到的位置，从最新往回抓 5 页。抽取规则改过或上次没抽到链接时用它补齐"
            @click="syncOne(c, true)"
          >
            {{ tgBusy === c.id ? '同步中…' : '全量重抓' }}
          </button>
          <button class="link danger" type="button" @click="removeChannel(c)">删除</button>
        </div>
      </li>
    </ul>
  </section>

  <div class="grid">
    <section class="card">
      <h2 class="col-h">导入</h2>
      <p class="hint">
        支持三种贴法：① 每行「书名 | 链接 | 提取码」；② 一行一个链接；③ JSON 数组
        <code>[{"title":"剑来","url":"https://pan.quark.cn/s/xxx","passcode":"1a2b"}]</code>。
        同一个链接重复导入只更新，不会重复计数。
      </p>
      <textarea
        v-model="text"
        rows="8"
        placeholder="诡秘之主 全本+番外 | https://pan.quark.cn/s/abc123 | 8f2k
大奉打更人 https://pan.quark.cn/s/def456 提取码: ab12"
      />
      <div class="acts">
        <AppButton variant="primary" :disabled="importing" @click="doImport">
          {{ importing ? '导入中…' : '导入这些链接' }}
        </AppButton>
        <span class="muted num">库中共 {{ total }} 条</span>
      </div>

      <div v-if="skipped.length" class="skips">
        <p class="skips-h">这些行没收，看看为什么：</p>
        <ul>
          <li v-for="(s, i) in skipped" :key="i">
            <span class="num">第 {{ s.line || '?' }} 行</span> · {{ s.reason }}
            <code v-if="s.raw">{{ s.raw }}</code>
          </li>
        </ul>
      </div>
    </section>

    <section class="card">
      <div class="col-head">
        <h2 class="col-h">库里的分享</h2>
        <span class="muted small">共 {{ total }} 条，已显示 {{ rows.length }} 条</span>
      </div>

      <div class="searchbar">
        <input v-model="q" type="search" placeholder="按书名 / 作者过滤" @keyup.enter="load" />
        <AppButton size="sm" @click="load">查</AppButton>
      </div>

      <div v-if="rows.length" class="batch">
        <button class="link" type="button" @click="toggleAllPick">
          {{ picked.length === rows.length ? '取消全选' : '全选本页' }}
        </button>
        <span v-if="picked.length" class="muted small">已选 {{ picked.length }} 条</span>
        <AppButton
          v-if="picked.length"
          size="sm"
          :disabled="batchBusy"
          @click="removePicked"
        >
          {{ batchBusy ? '删除中…' : `删除选中 ${picked.length} 条` }}
        </AppButton>
      </div>

      <div v-if="loading" class="sk" />
      <p v-else-if="!rows.length" class="empty">
        还没有分享。左边贴几条，或者在上面抓一个 Telegram 频道。
      </p>
      <ul v-else class="rows">
        <li v-for="r in rows" :key="r.id">
          <input
            class="pick"
            type="checkbox"
            :checked="picked.includes(r.id)"
            @change="togglePick(r.id)"
          />

          <template v-if="editId === r.id">
            <div class="edit-wrap">
              <div class="edit">
                <label class="w2">标题<input v-model="editForm.title" type="text" /></label>
                <label>作者<input v-model="editForm.author" type="text" placeholder="可空" /></label>
                <label>提取码<input v-model="editForm.passcode" type="text" placeholder="可空" /></label>
                <label class="w2">备注<input v-model="editForm.note" type="text" placeholder="可空" /></label>
              </div>
              <div class="edit-acts">
                <AppButton size="sm" :disabled="saving" @click="saveEdit(r)">保存</AppButton>
                <button class="link" type="button" :disabled="saving" @click="editId = 0">取消</button>
              </div>
            </div>
          </template>

          <template v-else>
            <div class="r-main">
              <p class="r-title">{{ r.title }}</p>
              <p class="r-sub">
                <span v-if="r.author">{{ r.author }} ·</span>
                <span class="tag">{{ r.driveType }}</span>
                <span v-if="r.passcode" class="num">码 {{ r.passcode }}</span>
                <span v-if="r.size">{{ r.size }}</span>
              </p>
            </div>
            <div class="r-acts">
              <button class="link" type="button" @click="copy(r.url)">复制链接</button>
              <button class="link" type="button" @click="startEdit(r)">编辑</button>
              <button class="link danger" type="button" @click="remove(r)">删除</button>
            </div>
          </template>
        </li>
      </ul>

      <div v-if="rows.length < total" class="more">
        <AppButton size="sm" :disabled="moreLoading" @click="loadMore">
          {{ moreLoading ? '加载中…' : `加载更多（还有 ${total - rows.length} 条）` }}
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
  margin-bottom: var(--sp-5);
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
  grid-template-columns: 1fr 1fr;
  gap: var(--sp-4);
  align-items: start;
}

@media (max-width: 900px) {
  .grid {
    grid-template-columns: 1fr;
  }
}

.card {
  border: 1px solid var(--line);
  border-radius: var(--r-8);
  background: var(--surface);
  padding: var(--sp-4);
}

.col-h {
  margin: 0 0 var(--sp-3);
  font-size: var(--fz-h3);
  font-family: var(--font-serif);
}

.hint {
  margin: 0 0 var(--sp-3);
  font-size: var(--fz-caption);
  color: var(--ink-3);
  line-height: 1.7;
}

.hint code {
  background: var(--surface-2);
  padding: 1px 4px;
  border-radius: 3px;
}

textarea {
  width: 100%;
  box-sizing: border-box;
  padding: 10px;
  font-family: var(--font-mono, monospace);
  font-size: var(--fz-caption);
  line-height: 1.7;
  color: var(--ink);
  background: var(--surface-2);
  border: 1px solid var(--line);
  border-radius: var(--r-6);
  resize: vertical;
}

textarea:focus {
  outline: none;
  border-color: var(--accent);
}

.acts {
  display: flex;
  align-items: center;
  gap: var(--sp-3);
  margin-top: var(--sp-3);
}

.skips {
  margin-top: var(--sp-3);
  border-top: 1px dashed var(--line-2);
  padding-top: var(--sp-2);
}

.skips-h {
  margin: 0 0 var(--sp-2);
  font-size: var(--fz-caption);
  color: var(--warn);
}

.skips ul {
  margin: 0;
  padding-left: 18px;
  font-size: var(--fz-caption);
  color: var(--ink-3);
  line-height: 1.9;
}

.skips code {
  margin-left: 6px;
  color: var(--ink-2);
}

.searchbar {
  display: flex;
  gap: var(--sp-2);
  margin-bottom: var(--sp-3);
}

.searchbar input {
  flex: 1;
  padding: 8px 10px;
  font-family: inherit;
  font-size: var(--fz-body-s);
  color: var(--ink);
  background: var(--surface-2);
  border: 1px solid var(--line);
  border-radius: var(--r-6);
}

.searchbar input:focus {
  outline: none;
  border-color: var(--accent);
}

.empty {
  margin: 0;
  padding: var(--sp-5) 0;
  text-align: center;
  color: var(--ink-3);
  font-size: var(--fz-body-s);
}

/* Telegram 频道卡片：整行宽，放在导入/列表上方，因为它是「数据从哪来」的入口 */
.tg {
  margin-bottom: var(--sp-4);
}

.tg-head {
  display: flex;
  align-items: flex-start;
  justify-content: space-between;
  gap: var(--sp-4);
  margin-bottom: var(--sp-3);
}

.tg-acts {
  display: flex;
  gap: var(--sp-2);
  flex: 0 0 auto;
}

.sub {
  margin-left: var(--sp-2);
  font-family: inherit;
  font-size: var(--fz-caption);
  color: var(--ink-3);
  border: 1px solid var(--line);
  border-radius: 4px;
  padding: 1px 6px;
  vertical-align: middle;
}

.hint.tight {
  margin-bottom: 0;
}

.warn-line {
  margin: 0 0 var(--sp-3);
  padding: 8px 10px;
  font-size: var(--fz-caption);
  line-height: 1.7;
  color: var(--warn);
  background: var(--surface-2);
  border-left: 2px solid var(--warn);
  border-radius: 0 var(--r-6) var(--r-6) 0;
}

.warn-line code {
  background: var(--surface);
  padding: 1px 4px;
  border-radius: 3px;
}

.tg-add {
  display: grid;
  grid-template-columns: 1.6fr 0.8fr auto;
  gap: var(--sp-2);
  margin-bottom: var(--sp-3);
}

.tg-add input {
  padding: 8px 10px;
  font-family: inherit;
  font-size: var(--fz-body-s);
  color: var(--ink);
  background: var(--surface-2);
  border: 1px solid var(--line);
  border-radius: var(--r-6);
}

.tg-add input:focus {
  outline: none;
  border-color: var(--accent);
}

.tg-rows li {
  padding: var(--sp-2) 0;
}

.r-note {
  margin-left: var(--sp-2);
  font-size: var(--fz-caption);
  color: var(--ink-3);
}

.st {
  padding: 0 6px;
  border-radius: 4px;
  background: var(--surface-2);
  max-width: 46ch;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.st.bad {
  color: var(--warn);
}

@media (max-width: 720px) {
  .tg-add {
    grid-template-columns: 1fr;
  }
}

.rows {
  margin: 0;
  padding: 0;
  list-style: none;
}

.rows li {
  display: flex;
  align-items: flex-start;
  justify-content: space-between;
  gap: var(--sp-3);
  padding: var(--sp-3) 0;
  border-bottom: 1px dashed var(--line-2);
}

.rows li:last-child {
  border-bottom: 0;
}

.col-head {
  display: flex;
  align-items: baseline;
  justify-content: space-between;
  gap: var(--sp-3);
  margin-bottom: var(--sp-2);
}

.small {
  font-size: var(--fz-caption);
}

.batch {
  display: flex;
  align-items: center;
  gap: var(--sp-3);
  padding: var(--sp-2) 0 var(--sp-3);
  margin-bottom: var(--sp-2);
  border-bottom: 1px solid var(--line-2);
}

.pick {
  margin-top: 3px;
  accent-color: var(--accent);
  flex: 0 0 auto;
}

.edit-wrap {
  flex: 1 1 auto;
  display: flex;
  flex-direction: column;
  gap: var(--sp-2);
  min-width: 0;
}

.edit {
  display: grid;
  grid-template-columns: 1fr 1fr;
  gap: var(--sp-2) var(--sp-4);
  min-width: 0;
}

.edit label {
  display: block;
  min-width: 0;
  font-size: var(--fz-caption);
  color: var(--ink-3);
}

.edit label.w2 {
  grid-column: 1 / -1;
}

.edit input {
  display: block;
  width: 100%;
  height: 32px;
  margin-top: 4px;
  padding: 0 var(--sp-2);
  box-sizing: border-box;
  border: 1px solid var(--line);
  border-radius: var(--r-6);
  background: var(--surface);
  color: var(--ink);
  font-size: var(--fz-body-s);
}

.edit-acts {
  display: flex;
  justify-content: flex-end;
  align-items: center;
  gap: var(--sp-3);
}

.more {
  display: flex;
  justify-content: center;
  padding-top: var(--sp-4);
}

.r-main {
  min-width: 0;
}

.r-title {
  margin: 0 0 3px;
  font-size: var(--fz-body-s);
  color: var(--ink);
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.r-sub {
  margin: 0;
  display: flex;
  gap: var(--sp-2);
  align-items: center;
  font-size: var(--fz-caption);
  color: var(--ink-3);
  flex-wrap: wrap;
}

.tag {
  padding: 0 6px;
  border: 1px solid var(--line);
  border-radius: 4px;
  color: var(--ink-3);
}

.r-acts {
  display: flex;
  gap: var(--sp-2);
  flex: 0 0 auto;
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

.link.danger {
  color: var(--warn);
}

.sk {
  height: 120px;
  border-radius: var(--r-6);
  background: linear-gradient(90deg, var(--surface-2), var(--line-2), var(--surface-2));
  background-size: 200% 100%;
  animation: shine 1.2s infinite;
}

@keyframes shine {
  to {
    background-position: -200% 0;
  }
}
</style>
