import { createApp } from 'vue'
import { createPinia } from 'pinia'
import { createRouter, createWebHistory } from 'vue-router'
import App from './App.vue'
import './styles/base.css'
import { getToken } from './api/client'
import { toastError } from './lib/toast'

// 最后一道兜底：页面里忘了 catch 的 Promise 和同步异常，也要让用户看见
window.addEventListener('unhandledrejection', (e) => {
  const reason: any = e.reason
  if (reason?.name === 'AbortError') return
  toastError(reason?.message || reason?.toString?.() || '操作失败')
})

window.addEventListener('error', (e) => {
  // 资源加载失败没有 message，不值得弹；脚本报错才弹
  if (e.message) toastError(e.message)
})

const router = createRouter({
  history: createWebHistory(),
  routes: [
    { path: '/', name: 'search', component: () => import('./pages/SearchPage.vue') },
    { path: '/shelf', name: 'shelf', component: () => import('./pages/ShelfPage.vue') },
    { path: '/read', name: 'reader', component: () => import('./pages/ReaderPage.vue') },
    { path: '/sources', name: 'sources', component: () => import('./pages/SourcesPage.vue') },
    { path: '/tasks', name: 'tasks', component: () => import('./pages/TasksPage.vue') },
    { path: '/drives', name: 'drives', component: () => import('./pages/DrivesPage.vue') },
    { path: '/shares', name: 'shares', component: () => import('./pages/SharesPage.vue') },
    { path: '/settings', name: 'settings', component: () => import('./pages/SettingsPage.vue') },
    { path: '/login', name: 'login', component: () => import('./pages/LoginPage.vue') },
    { path: '/:pathMatch(.*)*', redirect: '/' }
  ]
})

router.beforeEach((to) => {
  if (to.name !== 'login' && !getToken()) return { name: 'login' }
  if (to.name === 'login' && getToken()) return { name: 'search' }
  return true
})

createApp(App).use(createPinia()).use(router).mount('#app')
