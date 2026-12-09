<script setup lang="ts">
import { computed, ref } from 'vue'
import SourceBadge from './SourceBadge.vue'
import { imgUrl, type SearchBook } from '../api/client'
import { driveLabel, transferablePlatforms } from '../utils/shareLink'

const props = defineProps<{ book: SearchBook }>()

// 源站图片经常 403 / 防盗链，加载失败就退回文字封面，别留一个白框
const coverBroken = ref(false)

/** 支持哪些网盘转存：来源下面单独一行标出来，省得点进弹窗才发现没那个盘 */
const drives = computed(() => transferablePlatforms(props.book.offers, props.book.shareUrl))
</script>

<template>
  <article class="card">
    <div class="cover">
      <img
        v-if="book.cover && !coverBroken"
        :src="imgUrl(book.cover)"
        :alt="book.title"
        loading="lazy"
        @error="coverBroken = true"
      />
      <div v-else class="cover-fallback">
        <span>{{ book.title.slice(0, 4) }}</span>
      </div>
    </div>

    <div class="body">
      <h3 class="title">{{ book.title }}</h3>
      <p class="meta">
        <span v-if="book.author">{{ book.author }}</span>
        <span v-if="book.sources?.length" class="sources num">{{ book.sources.length }} 个来源</span>
      </p>
      <p class="intro">{{ book.intro || '暂无简介' }}</p>

      <div class="badges">
        <SourceBadge
          v-for="s in book.sources?.slice(0, 3)"
          :key="s.sourceName"
          :name="s.sourceName"
        />
      </div>

      <p v-if="drives.length" class="drives">
        <span class="drives-t">可转存</span>
        <span v-for="d in drives" :key="d" class="drive-t">{{ driveLabel(d) }}</span>
      </p>
    </div>

    <div class="actions">
      <slot name="actions" />
    </div>
  </article>
</template>

<style scoped>
.card {
  display: grid;
  grid-template-columns: 96px 1fr auto;
  gap: var(--sp-4);
  padding: var(--sp-4);
  background: var(--surface);
  border: 1px solid var(--line);
  border-radius: var(--r-8);
  transition: border-color 120ms ease;
}

.card:hover {
  border-color: var(--ink-3);
}

.cover {
  width: 96px;
  height: 132px;
  border-radius: var(--r-6);
  overflow: hidden;
  background: var(--surface-2);
  border: 1px solid var(--line-2);
}

.cover img {
  width: 100%;
  height: 100%;
  object-fit: cover;
  display: block;
}

.cover-fallback {
  width: 100%;
  height: 100%;
  display: flex;
  align-items: center;
  justify-content: center;
  font-family: var(--font-serif);
  font-size: var(--fz-body-s);
  color: var(--ink-3);
  letter-spacing: 0.1em;
  writing-mode: vertical-rl;
}

.body {
  min-width: 0;
}

.title {
  margin: 0 0 var(--sp-1);
  font-family: var(--font-serif);
  font-size: var(--fz-h3);
  font-weight: 600;
  letter-spacing: 0.02em;
  white-space: nowrap;
  overflow: hidden;
  text-overflow: ellipsis;
}

.meta {
  margin: 0 0 var(--sp-2);
  font-size: var(--fz-body-s);
  color: var(--ink-3);
  display: flex;
  gap: var(--sp-3);
}

.intro {
  margin: 0 0 var(--sp-3);
  font-size: var(--fz-body-s);
  color: var(--ink-2);
  line-height: 1.65;
  display: -webkit-box;
  -webkit-line-clamp: 2;
  -webkit-box-orient: vertical;
  overflow: hidden;
}

.badges {
  display: flex;
  gap: 6px;
  flex-wrap: wrap;
}

.drives {
  display: flex;
  align-items: center;
  gap: 6px;
  flex-wrap: wrap;
  margin: var(--sp-2) 0 0;
  font-size: var(--fz-caption);
}

.drives-t {
  color: var(--ink-3);
}

.drive-t {
  padding: 1px 6px;
  border: 1px solid var(--line);
  border-radius: var(--r-6);
  color: var(--ink-2);
  background: var(--surface-2);
  line-height: 1.6;
}

.actions {
  display: flex;
  flex-direction: column;
  gap: var(--sp-2);
  align-items: stretch;
  justify-content: center;
  min-width: 104px;
}
</style>
