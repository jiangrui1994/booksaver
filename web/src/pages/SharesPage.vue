<script setup lang="ts">
import { onMounted, ref } from 'vue'
import AppButton from '../components/AppButton.vue'
import { deleteShare, importShares, listShares, type ShareRow } from '../api/client'

const text = ref('')
const importing = ref(false)
const loading = ref(true)
const rows = ref<ShareRow[]>([])
const total = ref(0)
const q = ref('')
const error = ref('')
const notice = ref('')
const skipped = ref<{ line: number; reason: string; raw: string }[]>([])

async function load() {
  loading.value = true
  try {
    const r = await listShares(q.value.trim())
    rows.value = r.items || []
    total.value = r.total || 0
  } catch (e: any) {
    error.value = e?.message || '读取分享库失败'
  } finally {
    loading.value = false
  }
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

onMounted(load)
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
    <AppButton size="sm" :disabled="loading" @click="load">刷新</AppButton>
  </section>

  <p v-if="notice" class="notice">{{ notice }}</p>
  <p v-if="error" class="error">{{ error }}</p>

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
      <h2 class="col-h">库里的分享</h2>
      <div class="searchbar">
        <input v-model="q" type="search" placeholder="按书名 / 作者过滤" @keyup.enter="load" />
        <AppButton size="sm" @click="load">查</AppButton>
      </div>

      <div v-if="loading" class="sk" />
      <p v-else-if="!rows.length" class="empty">
        还没有分享。左边贴几条，或者等后面的 Telegram 抓取器往这张表里灌。
      </p>
      <ul v-else class="rows">
        <li v-for="r in rows" :key="r.id">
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
            <button class="link danger" type="button" @click="remove(r)">删除</button>
          </div>
        </li>
      </ul>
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
