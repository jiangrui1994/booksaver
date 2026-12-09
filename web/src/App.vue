<script setup lang="ts">
import { computed, onMounted, onUnmounted } from 'vue'
import { KeepAlive } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import HealthBar from './components/HealthBar.vue'
import AppToast from './components/AppToast.vue'
import { clearAuth, getToken, getUser, logout as apiLogout } from './api/client'

const router = useRouter()
const route = useRoute()
// 阅读页要沉浸式：藏掉全站导航，把整屏留给正文
const isReader = computed(() => route.name === 'reader')
const isAdmin = computed(() => getUser()?.role === 'admin')
// 登录页不该带导航和「退出」：上一版在未登录时也照常显示，
// 点哪个都会被打回登录页，看起来像坏了。
const loggedIn = computed(() => {
  void route.fullPath // 跟着路由重算，登录/退出都会换路由
  return !!getToken()
})

async function logout() {
  // 服务端只是确认一下（没有会话表），本地三个 key 必须清干净，
  // 否则下次进来会带着过期令牌被判 401
  await apiLogout()
  router.push({ name: 'login' })
}

// 令牌过期时由 api/client 发出事件，这里统一踢回登录页
function onUnauthorized() {
  clearAuth()
  if (route.name !== 'login') router.push({ name: 'login' })
}

onMounted(() => window.addEventListener('booksaver:unauthorized', onUnauthorized))
onUnmounted(() => window.removeEventListener('booksaver:unauthorized', onUnauthorized))
</script>

<template>
  <div class="shell">
    <header v-if="!isReader && loggedIn" class="nav">
      <div class="nav-inner">
        <RouterLink class="brand" to="/">
          <span class="brand-mark">书</span>
          <span class="brand-name">书仓</span>
          <span class="brand-sub">BookSaver</span>
        </RouterLink>

        <nav class="nav-links">
          <RouterLink to="/">找书</RouterLink>
          <RouterLink to="/shelf">书架</RouterLink>
          <RouterLink to="/tasks">任务</RouterLink>
          <RouterLink to="/drives">网盘</RouterLink>
          <RouterLink v-if="isAdmin" to="/shares">分享库</RouterLink>
          <RouterLink v-if="isAdmin" to="/sources">来源</RouterLink>
          <RouterLink v-if="isAdmin" to="/settings">设置</RouterLink>
        </nav>

        <div class="nav-right">
          <HealthBar />
          <button class="ghost" type="button" @click="logout">退出</button>
        </div>
      </div>
    </header>

    <main class="main" :class="{ bare: isReader }">
      <RouterView v-slot="{ Component }">
        <!--
          找书页缓存起来：搜完一次切去书架/任务/网盘再回来，结果还在原地。
          不加这层的话，路由一离开组件就销毁，回来等于空白页，得重新抓 12 秒。
        -->
        <KeepAlive :include="['SearchPage']">
          <component :is="Component" />
        </KeepAlive>
      </RouterView>
    </main>

    <AppToast />
  </div>
</template>

<style scoped>
.shell {
  min-height: 100vh;
  display: flex;
  flex-direction: column;
}

.nav {
  height: var(--nav-h);
  background: var(--surface);
  border-bottom: 1px solid var(--line);
  position: sticky;
  top: 0;
  z-index: 20;
}

.nav-inner {
  max-width: var(--content-max);
  height: 100%;
  margin: 0 auto;
  padding: 0 var(--sp-6);
  display: flex;
  align-items: center;
  gap: var(--sp-8);
}

.brand {
  display: flex;
  align-items: baseline;
  gap: var(--sp-2);
}

.brand-mark {
  width: 26px;
  height: 26px;
  border-radius: var(--r-6);
  background: var(--accent);
  color: var(--accent-ink);
  font-family: var(--font-serif);
  font-size: 15px;
  display: inline-flex;
  align-items: center;
  justify-content: center;
}

.brand-name {
  font-family: var(--font-serif);
  font-size: var(--fz-h3);
  letter-spacing: 0.04em;
}

.brand-sub {
  font-size: var(--fz-caption);
  color: var(--ink-3);
  letter-spacing: 0.08em;
}

.nav-links {
  display: flex;
  gap: var(--sp-6);
  font-size: var(--fz-body);
}

.nav-links a {
  color: var(--ink-2);
  padding: var(--sp-1) 0;
  border-bottom: 1px solid transparent;
}

.nav-links a.router-link-active {
  color: var(--ink);
  border-bottom-color: var(--accent);
}

.nav-links a.disabled {
  color: var(--ink-3);
  cursor: not-allowed;
}

.nav-right {
  margin-left: auto;
  display: flex;
  align-items: center;
  gap: var(--sp-3);
}

.ghost {
  border: 1px solid var(--line);
  background: transparent;
  color: var(--ink-2);
  font-size: var(--fz-body-s);
  padding: 5px 12px;
  border-radius: var(--r-6);
  cursor: pointer;
}

.ghost:hover {
  border-color: var(--ink-3);
  color: var(--ink);
}

.main {
  flex: 1;
  max-width: var(--content-max);
  width: 100%;
  margin: 0 auto;
  padding: var(--sp-10) var(--sp-6) var(--sp-14);
}

/* 阅读页：外层不再留白，整屏交给 ReaderPage */
.main.bare {
  max-width: none;
  padding: 0;
}
</style>
