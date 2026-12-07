<script setup lang="ts">
import { computed, onMounted, ref } from 'vue'
import { useRouter } from 'vue-router'
import AppButton from '../components/AppButton.vue'
import { fetchShelf, imgUrl, removeFromShelf, type ShelfItem } from '../api/client'

const router = useRouter()
const items = ref<ShelfItem[]>([])
const loading = ref(true)
const error = ref('')
const busyId = ref<number | null>(null)

const reading = computed(() => items.value.filter((b) => b.chapterIdx > 0))

async function load() {
  loading.value = true
  error.value = ''
  try {
    const r = await fetchShelf()
    items.value = r.items || []
  } catch (e: any) {
    error.value = e?.message || '书架读取失败'
  } finally {
    loading.value = false
  }
}

function open(b: ShelfItem) {
  router.push({
    name: 'reader',
    query: {
      source: String(b.sourceId || ''),
      bsid: String(b.bookSourceId || ''),
      url: b.bookUrl || '',
      title: b.title
    }
  })
}

async function drop(b: ShelfItem) {
  busyId.value = b.bookId
  try {
    await removeFromShelf(b.bookId)
    items.value = items.value.filter((x) => x.bookId !== b.bookId)
  } catch (e: any) {
    error.value = e?.message || '移出书架失败'
  } finally {
    busyId.value = null
  }
}

function pct(b: ShelfItem) {
  if (!b.chapterCount) return 0
  return Math.min(100, Math.round(((b.chapterIdx + 1) / b.chapterCount) * 100))
}

onMounted(() => void load())
</script>

<template>
  <section class="head">
    <div>
      <h1>书架</h1>
      <p class="muted">
        共 <span class="num">{{ items.length }}</span> 本，在读 <span class="num">{{ reading.length }}</span> 本。
        进度按账号存，换台机器接着读。
      </p>
    </div>
    <AppButton size="sm" :disabled="loading" @click="load">刷新</AppButton>
  </section>

  <section v-if="error" class="state">
    <p>{{ error }}</p>
    <AppButton size="sm" @click="load">重试</AppButton>
  </section>

  <section v-else-if="loading" class="grid">
    <div v-for="i in 4" :key="i" class="card sk" />
  </section>

  <section v-else-if="!items.length" class="state empty">
    <h2>书架还是空的</h2>
    <p>搜到书之后点「在线阅读」，在阅读页点「加入书架」，就会出现在这里。</p>
  </section>

  <section v-else class="grid">
    <article v-for="b in items" :key="b.bookId" class="card">
      <div class="cover" @click="open(b)">
        <img
          v-if="b.cover"
          :src="imgUrl(b.cover)"
          :alt="b.title"
          loading="lazy"
          @error="($event.target as HTMLImageElement).style.display = 'none'"
        />
        <span class="cover-word">{{ b.title.slice(0, 4) }}</span>
      </div>

      <div class="meta">
        <h3 class="title" @click="open(b)">{{ b.title }}</h3>
        <p class="byline">
          <span v-if="b.author">{{ b.author }}</span>
          <span class="src">{{ b.sourceName }}</span>
        </p>
        <p class="progress">
          <span class="num">{{ b.chapterIdx + 1 }} / {{ b.chapterCount || '?' }} 章</span>
          <span v-if="b.latestChapter" class="latest">最新：{{ b.latestChapter }}</span>
        </p>
        <div class="bar"><i :style="{ width: pct(b) + '%' }" /></div>
        <div class="acts">
          <AppButton variant="primary" size="sm" @click="open(b)">继续读</AppButton>
          <button class="link" type="button" :disabled="busyId === b.bookId" @click="drop(b)">
            {{ busyId === b.bookId ? '移除中…' : '移出' }}
          </button>
        </div>
      </div>
    </article>
  </section>
</template>

<style scoped>
.head {
  display: flex;
  align-items: flex-end;
  justify-content: space-between;
  gap: var(--sp-4);
  margin-bottom: var(--sp-8);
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
}

.grid {
  display: grid;
  grid-template-columns: repeat(auto-fill, minmax(320px, 1fr));
  gap: var(--sp-4);
}

.card {
  display: grid;
  grid-template-columns: 76px 1fr;
  gap: var(--sp-4);
  padding: var(--sp-4);
  background: var(--surface);
  border: 1px solid var(--line);
  border-radius: var(--r-8);
}

.card.sk {
  height: 150px;
  background: var(--surface-2);
  border-style: dashed;
}

.cover {
  width: 76px;
  height: 106px;
  border-radius: var(--r-6);
  overflow: hidden;
  background: var(--surface-2);
  border: 1px solid var(--line-2);
  position: relative;
  cursor: pointer;
}

.cover img {
  width: 100%;
  height: 100%;
  object-fit: cover;
  display: block;
}

.cover-word {
  position: absolute;
  inset: 0;
  display: flex;
  align-items: center;
  justify-content: center;
  font-family: var(--font-serif);
  font-size: var(--fz-body-s);
  color: var(--ink-3);
  text-align: center;
  padding: 4px;
}

.meta {
  min-width: 0;
}

.title {
  font-family: var(--font-serif);
  font-size: var(--fz-h3);
  margin: 0 0 var(--sp-1);
  cursor: pointer;
  white-space: nowrap;
  overflow: hidden;
  text-overflow: ellipsis;
}

.byline {
  display: flex;
  gap: var(--sp-2);
  margin: 0 0 var(--sp-2);
  font-size: var(--fz-caption);
  color: var(--ink-3);
}

.src {
  color: var(--accent);
}

.progress {
  display: flex;
  flex-wrap: wrap;
  gap: var(--sp-2);
  margin: 0 0 var(--sp-2);
  font-size: var(--fz-caption);
  color: var(--ink-2);
}

.latest {
  color: var(--ink-3);
  white-space: nowrap;
  overflow: hidden;
  text-overflow: ellipsis;
}

.bar {
  height: 3px;
  background: var(--line-2);
  border-radius: 2px;
  overflow: hidden;
  margin-bottom: var(--sp-3);
}

.bar i {
  display: block;
  height: 100%;
  background: var(--accent);
}

.acts {
  display: flex;
  align-items: center;
  gap: var(--sp-3);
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
  color: var(--warn);
}

.state {
  padding: var(--sp-10) 0;
  color: var(--ink-2);
}

.state h2 {
  font-family: var(--font-serif);
  color: var(--ink);
  font-size: var(--fz-h2);
  margin: 0 0 var(--sp-2);
}

.state p {
  font-size: var(--fz-body-s);
  margin: 0 0 var(--sp-3);
}
</style>
