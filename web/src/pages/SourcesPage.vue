<script setup lang="ts">
import { computed, onMounted, ref } from 'vue'
import AppButton from '../components/AppButton.vue'
import {
  sourceDelete,
  sourceImport,
  sourceList,
  sourceProbe,
  sourceStats,
  sourceToggle,
  ApiError,
  type SourceRow,
  type SourceStats
} from '../api/client'

const rows = ref<SourceRow[]>([])
const stats = ref<SourceStats | null>(null)
const total = ref(0)
const page = ref(1)
const size = 50

const query = ref('')
const tier = ref<'all' | 'l1' | 'needs_js' | 'incomplete'>('all')
const loading = ref(false)
const probing = ref(false)
const busy = ref(false)

const fileInput = ref<HTMLInputElement | null>(null)
const urlInput = ref('')
const message = ref('')
const messageKind = ref<'ok' | 'warn' | 'err'>('ok')
const remaining = ref(0)

const tierLabel: Record<string, string> = {
  l1: 'L1 可跑',
  needs_js: '需 JS',
  incomplete: '缺规则',
  unknown: '未知'
}

const statusLabel: Record<string, string> = {
  unprobed: '未探测',
  ok: '可达',
  blocked: '被拦',
  notfound: '404',
  limited: '限流',
  http_error: '异常',
  timeout: '超时',
  unreachable: '不通'
}

const l1Count = computed(() => stats.value?.byTier?.l1 ?? 0)
const jsCount = computed(() => stats.value?.byTier?.needs_js ?? 0)
const incompleteCount = computed(() => stats.value?.byTier?.incomplete ?? 0)
const unreachableCount = computed(() => {
  const s = stats.value?.byStatus
  if (!s) return 0
  return (s.unreachable ?? 0) + (s.timeout ?? 0)
})

async function refresh() {
  loading.value = true
  try {
    const [list, st] = await Promise.all([
      sourceList({ q: query.value, tier: tier.value, page: page.value, size }),
      sourceStats()
    ])
    rows.value = list.items ?? []
    total.value = list.total
    stats.value = st
  } catch (e) {
    say(e instanceof ApiError ? e.message : '读取书源失败', 'err')
  } finally {
    loading.value = false
  }
}

function say(text: string, kind: 'ok' | 'warn' | 'err' = 'ok') {
  message.value = text
  messageKind.value = kind
}

async function runImport(payload: File | { url?: string; data?: string }) {
  busy.value = true
  say('正在解析并写入…')
  try {
    const r = await sourceImport(payload)
    const parts = [`解析 ${r.received} 条`, `新增 ${r.inserted}`, `更新 ${r.updated}`]
    if (r.skipped) parts.push(`跳过 ${r.skipped}（重名或字段缺失）`)
    if (r.invalid?.length) parts.push(`无效 ${r.invalid.length}${r.truncated ? '+' : ''}`)
    say(`${parts.join('，')}，用时 ${r.elapsedMs}ms`, r.skipped || r.invalid?.length ? 'warn' : 'ok')
    page.value = 1
    await refresh()
  } catch (e) {
    say(e instanceof ApiError ? e.message : '导入失败', 'err')
  } finally {
    busy.value = false
    if (fileInput.value) fileInput.value.value = ''
  }
}

function onFile(ev: Event) {
  const input = ev.target as HTMLInputElement
  const file = input.files?.[0]
  if (file) runImport(file)
}

function importUrl() {
  const v = urlInput.value.trim()
  if (!v) {
    say('先填一个 JSON 地址', 'warn')
    return
  }
  // 允许直接贴 JSON 文本，也允许贴地址
  if (v.startsWith('{') || v.startsWith('[')) runImport({ data: v })
  else runImport({ url: v })
}

async function probe() {
  probing.value = true
  say('正在探测站点可达性…')
  try {
    const r = await sourceProbe(200)
    remaining.value = r.remaining
    const ok = r.stats.byStatus?.ok ?? 0
    say(`本次探测 ${r.probed} 个站点，用时 ${(r.elapsedMs / 1000).toFixed(1)}s，累计可达 ${ok}`, 'ok')
    await refresh()
  } catch (e) {
    say(e instanceof ApiError ? e.message : '探测失败', 'err')
  } finally {
    probing.value = false
  }
}

async function toggle(row: SourceRow) {
  try {
    const r = await sourceToggle(row.id, !row.enabled)
    row.enabled = r.enabled
    stats.value = await sourceStats()
  } catch (e) {
    say(e instanceof ApiError ? e.message : '更新失败', 'err')
  }
}

async function remove(row: SourceRow) {
  if (!window.confirm(`删除书源「${row.name}」？`)) return
  try {
    await sourceDelete(row.id)
    rows.value = rows.value.filter((r) => r.id !== row.id)
    total.value = Math.max(0, total.value - 1)
    stats.value = await sourceStats()
  } catch (e) {
    say(e instanceof ApiError ? e.message : '删除失败', 'err')
  }
}

function setTier(t: typeof tier.value) {
  tier.value = t
  page.value = 1
  refresh()
}

function search() {
  page.value = 1
  refresh()
}

const pageCount = computed(() => Math.max(1, Math.ceil(total.value / size)))

function go(delta: number) {
  const next = page.value + delta
  if (next < 1 || next > pageCount.value) return
  page.value = next
  refresh()
}

onMounted(refresh)
</script>

<template>
  <section class="page">
    <header class="head">
      <div>
        <p class="eyebrow">SOURCES</p>
        <h1>来源</h1>
      </div>
      <p class="lead">
        书源只存在于你自己的实例里。仓库不内置、也不分发任何清单——导入的是你自己信任的 JSON。
      </p>
    </header>

    <div class="import">
      <div class="import-row">
        <input ref="fileInput" type="file" accept=".json,application/json" hidden @change="onFile" />
        <AppButton :disabled="busy" @click="fileInput?.click()">选择 JSON 文件</AppButton>
        <span class="or">或</span>
        <input
          v-model="urlInput"
          class="url"
          type="text"
          placeholder="https://example.com/sources.json，也可以直接粘贴 JSON 文本"
          @keyup.enter="importUrl"
        />
        <AppButton variant="primary" :disabled="busy" @click="importUrl">导入</AppButton>
      </div>
      <p class="hint">
        支持 Legado 书源 JSON（单条或数组），上限 64MB。导入只做静态评级，不会立刻访问站点。
      </p>
      <p v-if="message" class="msg" :class="messageKind">{{ message }}</p>
    </div>

    <div class="stats" v-if="stats">
      <div class="cell">
        <span class="k">书源总数</span>
        <span class="v num">{{ stats.total }}</span>
        <span class="s">启用 {{ stats.enabled }}</span>
      </div>
      <div class="cell">
        <span class="k">L1 可跑</span>
        <span class="v num">{{ l1Count }}</span>
        <span class="s">纯选择器，本期支持</span>
      </div>
      <div class="cell">
        <span class="k">需 JS 规则</span>
        <span class="v num">{{ jsCount }}</span>
        <span class="s">等 L2 引擎</span>
      </div>
      <div class="cell">
        <span class="k">缺规则</span>
        <span class="v num">{{ incompleteCount }}</span>
        <span class="s">四段不齐</span>
      </div>
      <div class="cell">
        <span class="k">不可达</span>
        <span class="v num">{{ unreachableCount }}</span>
        <span class="s">已探测 {{ stats.probed }}</span>
      </div>
    </div>

    <div class="toolbar">
      <input
        v-model="query"
        class="search"
        type="search"
        placeholder="搜书名、站点名或域名"
        @keyup.enter="search"
      />
      <div class="tabs">
        <button :class="{ on: tier === 'all' }" @click="setTier('all')">全部</button>
        <button :class="{ on: tier === 'l1' }" @click="setTier('l1')">L1 可跑</button>
        <button :class="{ on: tier === 'needs_js' }" @click="setTier('needs_js')">需 JS</button>
        <button :class="{ on: tier === 'incomplete' }" @click="setTier('incomplete')">缺规则</button>
      </div>
      <AppButton size="sm" :disabled="probing" @click="probe">
        {{ probing ? '探测中…' : remaining ? `继续探测（剩 ${remaining}）` : '探测站点可达性' }}
      </AppButton>
    </div>

    <div v-if="loading && !rows.length" class="empty">读取中…</div>

    <div v-else-if="!rows.length" class="empty">
      <h2>还没有书源</h2>
      <p>导入一份 Legado 书源 JSON 就能开始。导入后每条源会被标成「L1 可跑 / 需 JS / 缺规则」。</p>
    </div>

    <table v-else class="table">
      <thead>
        <tr>
          <th class="c-name">名称</th>
          <th class="c-host">站点</th>
          <th class="c-tier">等级</th>
          <th class="c-probe">可达</th>
          <th class="c-switch">启用</th>
          <th class="c-act"></th>
        </tr>
      </thead>
      <tbody>
        <tr v-for="row in rows" :key="row.id">
          <td class="c-name">
            <span class="name">{{ row.name }}</span>
            <span v-if="row.group" class="group">{{ row.group }}</span>
          </td>
          <td class="c-host">
            <span class="host">{{ row.url.replace(/^https?:\/\//, '').replace(/\/$/, '') }}</span>
          </td>
          <td class="c-tier">
            <span class="tag" :class="row.tier">{{ tierLabel[row.tier] || row.tier }}</span>
          </td>
          <td class="c-probe">
            <span class="probe" :class="row.probeStatus">
              {{ statusLabel[row.probeStatus] || row.probeStatus }}
              <em v-if="row.probeLatencyMs" class="num">{{ row.probeLatencyMs }}ms</em>
            </span>
          </td>
          <td class="c-switch">
            <button class="switch" :class="{ on: row.enabled }" role="switch" :aria-checked="row.enabled" @click="toggle(row)">
              <i />
            </button>
          </td>
          <td class="c-act">
            <button class="del" title="删除" @click="remove(row)">删除</button>
          </td>
        </tr>
      </tbody>
    </table>

    <div v-if="pageCount > 1" class="pager">
      <AppButton size="sm" :disabled="page <= 1" @click="go(-1)">上一页</AppButton>
      <span class="num">{{ page }} / {{ pageCount }}</span>
      <AppButton size="sm" :disabled="page >= pageCount" @click="go(1)">下一页</AppButton>
    </div>
  </section>
</template>

<style scoped>
.head {
  display: flex;
  align-items: flex-end;
  justify-content: space-between;
  gap: var(--sp-8);
  padding-bottom: var(--sp-5);
  border-bottom: 1px solid var(--line);
}

.eyebrow {
  margin: 0 0 var(--sp-1);
  font-size: 11px;
  letter-spacing: 0.2em;
  color: var(--ink-3);
}

h1 {
  margin: 0;
  font-family: var(--font-serif);
  font-size: var(--fz-h1);
  font-weight: 600;
}

.lead {
  margin: 0;
  max-width: 460px;
  font-size: var(--fz-body-s);
  color: var(--ink-3);
  line-height: 1.7;
  text-align: right;
}

.import {
  margin-top: var(--sp-6);
  padding: var(--sp-5);
  background: var(--surface);
  border: 1px solid var(--line);
  border-radius: var(--r-8);
}

.import-row {
  display: flex;
  align-items: center;
  gap: var(--sp-3);
}

.or {
  font-size: var(--fz-caption);
  color: var(--ink-3);
}

.url {
  flex: 1;
  height: 36px;
  padding: 0 var(--sp-3);
  border: 1px solid var(--line);
  border-radius: var(--r-6);
  background: var(--surface-2);
  font-size: var(--fz-body-s);
  color: var(--ink);
}

.url:focus {
  border-color: var(--accent);
  outline: none;
  background: var(--surface);
}

.hint {
  margin: var(--sp-3) 0 0;
  font-size: var(--fz-caption);
  color: var(--ink-3);
}

.msg {
  margin: var(--sp-2) 0 0;
  font-size: var(--fz-body-s);
}

.msg.ok {
  color: var(--ok);
}

.msg.warn {
  color: var(--warn);
}

.msg.err {
  color: var(--warn);
}

.stats {
  display: grid;
  grid-template-columns: repeat(5, 1fr);
  gap: 1px;
  margin-top: var(--sp-5);
  background: var(--line);
  border: 1px solid var(--line);
  border-radius: var(--r-8);
  overflow: hidden;
}

.cell {
  background: var(--surface);
  padding: var(--sp-4);
  display: flex;
  flex-direction: column;
  gap: 2px;
}

.k {
  font-size: var(--fz-caption);
  color: var(--ink-3);
}

.v {
  font-family: var(--font-serif);
  font-size: 26px;
  line-height: 1.2;
}

.s {
  font-size: 11px;
  color: var(--ink-3);
}

.toolbar {
  display: flex;
  align-items: center;
  gap: var(--sp-3);
  margin: var(--sp-6) 0 var(--sp-3);
}

.search {
  width: 260px;
  height: 34px;
  padding: 0 var(--sp-3);
  border: 1px solid var(--line);
  border-radius: var(--r-6);
  background: var(--surface);
  font-size: var(--fz-body-s);
}

.search:focus {
  border-color: var(--accent);
  outline: none;
}

.tabs {
  display: flex;
  gap: var(--sp-1);
  margin-right: auto;
}

.tabs button {
  border: 1px solid transparent;
  background: transparent;
  color: var(--ink-3);
  font-size: var(--fz-body-s);
  padding: 5px 10px;
  border-radius: var(--r-6);
  cursor: pointer;
}

.tabs button:hover {
  color: var(--ink);
}

.tabs button.on {
  background: var(--accent-soft);
  color: var(--accent);
}

.table {
  width: 100%;
  border-collapse: collapse;
  table-layout: fixed;
  background: var(--surface);
  border: 1px solid var(--line);
  border-radius: var(--r-8);
  overflow: hidden;
}

.table th {
  text-align: left;
  font-weight: 400;
  font-size: var(--fz-caption);
  color: var(--ink-3);
  letter-spacing: 0.06em;
  padding: var(--sp-3) var(--sp-4);
  border-bottom: 1px solid var(--line);
  background: var(--surface-2);
}

.table td {
  padding: var(--sp-3) var(--sp-4);
  border-bottom: 1px solid var(--line-2);
  font-size: var(--fz-body-s);
  vertical-align: middle;
}

.table tr:last-child td {
  border-bottom: 0;
}

.c-name {
  width: 32%;
}

.c-host {
  width: 27%;
}

.c-tier {
  width: 104px;
}

.c-probe {
  width: 108px;
}

.c-switch {
  width: 74px;
}

.c-act {
  width: 64px;
  text-align: right;
}

.name {
  display: block;
  color: var(--ink);
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.group {
  display: block;
  font-size: 11px;
  color: var(--ink-3);
  margin-top: 2px;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.host {
  color: var(--ink-2);
  font-family: var(--font-sans);
  display: block;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.tag {
  display: inline-block;
  padding: 1px 7px;
  border-radius: 3px;
  font-size: 11.5px;
  background: var(--surface-2);
  border: 1px solid var(--line);
  color: var(--ink-2);
}

.tag.l1 {
  background: var(--accent-soft);
  border-color: transparent;
  color: var(--accent);
}

.tag.needs_js {
  background: var(--warn-soft);
  border-color: transparent;
  color: var(--warn);
}

.probe {
  color: var(--ink-3);
}

.probe.ok {
  color: var(--ok);
}

.probe.timeout,
.probe.unreachable,
.probe.blocked {
  color: var(--warn);
}

.probe em {
  font-style: normal;
  margin-left: 6px;
  color: var(--ink-3);
  font-size: 11px;
}

.switch {
  width: 34px;
  height: 19px;
  border-radius: 999px;
  border: 1px solid var(--line);
  background: var(--surface-2);
  position: relative;
  cursor: pointer;
  padding: 0;
}

.switch i {
  position: absolute;
  top: 2px;
  left: 2px;
  width: 13px;
  height: 13px;
  border-radius: 50%;
  background: var(--ink-3);
  transition: transform 120ms ease, background 120ms ease;
}

.switch.on {
  background: var(--accent-soft);
  border-color: var(--accent);
}

.switch.on i {
  transform: translateX(15px);
  background: var(--accent);
}

.del {
  border: 0;
  background: none;
  color: var(--ink-3);
  font-size: var(--fz-caption);
  cursor: pointer;
  padding: 2px 4px;
}

.del:hover {
  color: var(--warn);
}

.empty {
  padding: var(--sp-10) var(--sp-6);
  text-align: center;
  border: 1px dashed var(--line);
  border-radius: var(--r-8);
  color: var(--ink-3);
}

.empty h2 {
  margin: 0 0 var(--sp-2);
  font-family: var(--font-serif);
  font-size: var(--fz-h2);
  color: var(--ink);
  font-weight: 600;
}

.empty p {
  margin: 0;
  font-size: var(--fz-body-s);
}

.pager {
  display: flex;
  align-items: center;
  justify-content: center;
  gap: var(--sp-4);
  margin-top: var(--sp-5);
  font-size: var(--fz-body-s);
  color: var(--ink-3);
}
</style>
