<script setup lang="ts">
import { ref, onMounted, onUnmounted } from 'vue'

type State = 'ok' | 'degraded' | 'down' | 'unknown'

const state = ref<State>('unknown')
const latency = ref(0)
let timer: number | undefined

async function probe() {
  const t0 = performance.now()
  try {
    const res = await fetch('/healthz', { cache: 'no-store' })
    const ms = Math.round(performance.now() - t0)
    latency.value = ms
    state.value = res.ok ? (ms > 500 ? 'degraded' : 'ok') : 'down'
  } catch {
    state.value = 'down'
  }
}

onMounted(() => {
  probe()
  timer = window.setInterval(probe, 30_000)
})
onUnmounted(() => window.clearInterval(timer))
</script>

<template>
  <div class="health" :class="state" :title="`服务状态：${state}`">
    <i class="dot" />
    <span class="num">{{ state === 'down' ? '离线' : latency + 'ms' }}</span>
  </div>
</template>

<style scoped>
.health {
  display: inline-flex;
  align-items: center;
  gap: 6px;
  font-size: var(--fz-caption);
  color: var(--ink-3);
  padding: 3px 8px;
  border: 1px solid var(--line-2);
  border-radius: 999px;
}

.dot {
  width: 6px;
  height: 6px;
  border-radius: 50%;
  background: var(--ink-3);
}

.ok .dot {
  background: var(--ok);
}

.degraded .dot {
  background: var(--warn);
}

.down .dot {
  background: var(--warn);
}
</style>
