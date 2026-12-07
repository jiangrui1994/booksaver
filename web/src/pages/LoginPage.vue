<script setup lang="ts">
import { ref } from 'vue'
import { useRouter } from 'vue-router'
import AppButton from '../components/AppButton.vue'
import { login, setup, setToken, setUser, ApiError } from '../api/client'

const router = useRouter()
const username = ref('')
const password = ref('')
const busy = ref(false)
const error = ref('')
const firstRun = ref(false)

async function submit() {
  if (busy.value) return
  error.value = ''
  busy.value = true
  try {
    const resp = firstRun.value
      ? await setup(username.value, password.value)
      : await login(username.value, password.value)
    setToken(resp.token)
    setUser(resp.user)
    router.push({ name: 'search' })
  } catch (e) {
    const msg = e instanceof ApiError ? e.message : '登录失败'
    if (msg.includes('setup') || msg.includes('初始化')) firstRun.value = true
    error.value = msg
  } finally {
    busy.value = false
  }
}
</script>

<template>
  <section class="wrap">
    <div class="panel">
      <div class="brand">
        <span class="mark">书</span>
        <div>
          <p class="name">书仓</p>
          <p class="sub">BOOKSAVER</p>
        </div>
      </div>

      <h1>{{ firstRun ? '创建管理员账号' : '登录' }}</h1>
      <p class="hint">
        {{ firstRun ? '这是系统的第一次启动。' : '自托管实例，账号由管理员发放。' }}
      </p>

      <form @submit.prevent="submit">
        <label>
          <span>用户名</span>
          <input v-model="username" autocomplete="username" required />
        </label>
        <label>
          <span>密码</span>
          <input v-model="password" type="password" autocomplete="current-password" required />
        </label>

        <p v-if="error" class="error">{{ error }}</p>

        <AppButton variant="primary" block :disabled="busy" @click="submit">
          {{ busy ? '处理中…' : firstRun ? '创建并进入' : '登录' }}
        </AppButton>
      </form>

      <button class="switch" type="button" @click="firstRun = !firstRun">
        {{ firstRun ? '已经有账号，去登录' : '首次部署？初始化管理员' }}
      </button>
    </div>
  </section>
</template>

<style scoped>
.wrap {
  display: flex;
  justify-content: center;
  padding-top: var(--sp-10);
}

.panel {
  width: 380px;
  background: var(--surface);
  border: 1px solid var(--line);
  border-radius: var(--r-12);
  padding: var(--sp-8);
}

.brand {
  display: flex;
  align-items: center;
  gap: var(--sp-3);
  margin-bottom: var(--sp-8);
}

.mark {
  width: 34px;
  height: 34px;
  border-radius: var(--r-6);
  background: var(--accent);
  color: var(--accent-ink);
  font-family: var(--font-serif);
  display: inline-flex;
  align-items: center;
  justify-content: center;
}

.name {
  margin: 0;
  font-family: var(--font-serif);
  font-size: var(--fz-h3);
  letter-spacing: 0.06em;
}

.sub {
  margin: 0;
  font-size: 10px;
  letter-spacing: 0.22em;
  color: var(--ink-3);
}

h1 {
  margin: 0 0 var(--sp-2);
  font-family: var(--font-serif);
  font-size: var(--fz-h2);
  font-weight: 600;
}

.hint {
  margin: 0 0 var(--sp-6);
  font-size: var(--fz-body-s);
  color: var(--ink-3);
}

label {
  display: block;
  margin-bottom: var(--sp-4);
}

label span {
  display: block;
  font-size: var(--fz-body-s);
  color: var(--ink-2);
  margin-bottom: 6px;
}

input {
  width: 100%;
  height: 40px;
  padding: 0 var(--sp-3);
  border: 1px solid var(--line);
  border-radius: var(--r-6);
  background: var(--surface-2);
  color: var(--ink);
  font-size: var(--fz-body);
}

input:focus {
  border-color: var(--accent);
  outline: none;
  background: var(--surface);
}

.error {
  margin: 0 0 var(--sp-3);
  font-size: var(--fz-body-s);
  color: var(--warn);
}

.switch {
  margin-top: var(--sp-4);
  width: 100%;
  background: none;
  border: 0;
  color: var(--ink-3);
  font-size: var(--fz-caption);
  cursor: pointer;
}

.switch:hover {
  color: var(--accent);
}
</style>
