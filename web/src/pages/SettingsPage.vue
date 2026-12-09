<script setup lang="ts">
// 设置页：邀请码 + 账号管理。
//
// 以前邀请码只有 API（得拿 curl 调），改密码只有 CLI（得爬上服务器敲命令）。
// 家里几个人共用一台机器时，这两件事都该在网页上能做完，所以合成一个「设置」页：
// 同一个权限（管理员）、同一类操作（谁能进这个站）。
import { computed, onMounted, ref } from 'vue'
import AppButton from '../components/AppButton.vue'
import {
  createInvites,
  deleteInvite,
  deleteUser,
  getUser,
  listInvites,
  listUsers,
  resetUserPassword,
  updateUser,
  type InviteItem,
  type UserItem
} from '../api/client'

const isAdmin = computed(() => getUser()?.role === 'admin')
const tab = ref<'invite' | 'user'>('invite')
const error = ref('')
const notice = ref('')

/* ---------- 邀请码 ---------- */

const invites = ref<InviteItem[]>([])
const unused = ref(0)
const invLoading = ref(true)
const invCount = ref(3)
const invHours = ref(72)
const creating = ref(false)

async function loadInvites() {
  invLoading.value = true
  try {
    const r = await listInvites()
    invites.value = r.items || []
    unused.value = r.unused || 0
  } catch (e: any) {
    error.value = e?.message || '读取邀请码失败'
  } finally {
    invLoading.value = false
  }
}

async function makeInvites() {
  creating.value = true
  error.value = ''
  notice.value = ''
  try {
    const r = await createInvites(invCount.value, invHours.value)
    notice.value = `生成 ${r.items.length} 个邀请码，${invHours.value} 小时内有效`
    await loadInvites()
  } catch (e: any) {
    error.value = e?.message || '生成失败'
  } finally {
    creating.value = false
  }
}

async function dropInvite(it: InviteItem) {
  if (!window.confirm('作废这个邀请码？没被用掉的话会立刻失效。')) return
  try {
    await deleteInvite(it.id)
    notice.value = '已作废'
    await loadInvites()
  } catch (e: any) {
    error.value = e?.message || '作废失败'
  }
}

function copyCode(code: string) {
  void navigator.clipboard?.writeText(code)
  notice.value = '邀请码已复制'
}

function fmtTime(ts?: number) {
  if (!ts) return ''
  const d = new Date(ts * 1000)
  const p = (n: number) => String(n).padStart(2, '0')
  return `${p(d.getMonth() + 1)}-${p(d.getDate())} ${p(d.getHours())}:${p(d.getMinutes())}`
}

/* ---------- 账号 ---------- */

const users = ref<UserItem[]>([])
const userLoading = ref(true)
const busyId = ref(0)
const meId = computed(() => getUser()?.id || 0)
const resetFor = ref(0)
const resetPwd = ref('')
// 配额上限（0 = 不限），从用户接口一并带回来，不另开接口
const quotaLimits = ref<{ dailyExport: number; dailyTransfer: number }>({ dailyExport: 0, dailyTransfer: 0 })

function quotaNote(u: UserItem): string {
  const lim = quotaLimits.value
  if (!lim.dailyExport && !lim.dailyTransfer) return ''
  const ex = u.usage?.exports ?? 0
  const tr = u.usage?.transfers ?? 0
  const parts: string[] = []
  if (lim.dailyExport) parts.push(`导出 ${ex}/${lim.dailyExport}`)
  if (lim.dailyTransfer) parts.push(`转存 ${tr}/${lim.dailyTransfer}`)
  return `上限 ${parts.join('、')}`
}

async function loadUsers() {
  userLoading.value = true
  try {
    const r = await listUsers()
    users.value = r.items || []
    if (r.limits) quotaLimits.value = r.limits
  } catch (e: any) {
    error.value = e?.message || '读取账号失败'
  } finally {
    userLoading.value = false
  }
}

async function setRole(u: UserItem, role: string) {
  busyId.value = u.id
  error.value = ''
  notice.value = ''
  try {
    await updateUser(u.id, { role })
    notice.value = `${u.username} 的角色已改为 ${role === 'admin' ? '管理员' : '普通用户'}`
    await loadUsers()
  } catch (e: any) {
    error.value = e?.message || '修改失败'
    await loadUsers()
  } finally {
    busyId.value = 0
  }
}

async function toggleStatus(u: UserItem) {
  const next = u.status === 'active' ? 'disabled' : 'active'
  if (next === 'disabled' && !window.confirm(`停用 ${u.username}？他现在登录不了，书架和任务都还在。`)) return
  busyId.value = u.id
  error.value = ''
  notice.value = ''
  try {
    await updateUser(u.id, { status: next })
    notice.value = next === 'disabled' ? `已停用 ${u.username}` : `已恢复 ${u.username}`
    await loadUsers()
  } catch (e: any) {
    error.value = e?.message || '修改失败'
  } finally {
    busyId.value = 0
  }
}

async function saveReset(u: UserItem) {
  if (resetPwd.value.length < 8) {
    error.value = '新密码至少 8 位'
    return
  }
  busyId.value = u.id
  error.value = ''
  notice.value = ''
  try {
    await resetUserPassword(u.id, resetPwd.value)
    notice.value = `已重置 ${u.username} 的密码，他需要重新登录`
    resetFor.value = 0
    resetPwd.value = ''
  } catch (e: any) {
    error.value = e?.message || '重置失败'
  } finally {
    busyId.value = 0
  }
}

async function removeUser(u: UserItem) {
  if (!window.confirm(`删掉账号 ${u.username}？删了就不能再登录，数据不会一起清。`)) return
  busyId.value = u.id
  error.value = ''
  notice.value = ''
  try {
    await deleteUser(u.id)
    notice.value = `已删除 ${u.username}`
    await loadUsers()
  } catch (e: any) {
    error.value = e?.message || '删除失败'
  } finally {
    busyId.value = 0
  }
}

onMounted(() => {
  if (!isAdmin.value) return
  void loadInvites()
  void loadUsers()
})
</script>

<template>
  <section class="head">
    <div>
      <h1>设置</h1>
      <p class="muted">邀请码和账号都在这儿管。改密、停用、删号不用再爬到服务器上敲命令。</p>
    </div>
  </section>

  <p v-if="!isAdmin" class="notice warn">这一页只有管理员能打开。</p>

  <template v-else>
    <p v-if="notice" class="notice">{{ notice }}</p>
    <p v-if="error" class="error">{{ error }}</p>

    <div class="tabs">
      <button :class="{ on: tab === 'invite' }" type="button" @click="tab = 'invite'">
        邀请码 <span class="num">{{ unused }}</span> 个未用
      </button>
      <button :class="{ on: tab === 'user' }" type="button" @click="tab = 'user'">
        账号 <span class="num">{{ users.length }}</span>
      </button>
    </div>

    <!-- 邀请码 -->
    <section v-if="tab === 'invite'" class="card">
      <h2 class="col-h">生成邀请码</h2>
      <p class="hint">
        注册页开着「需要邀请」时，别人得拿一个没被用过的码才能注册。每个码只能用一次。
      </p>
      <div class="gen">
        <label>数量 <input v-model.number="invCount" type="number" min="1" max="50" /></label>
        <label>有效期（小时） <input v-model.number="invHours" type="number" min="1" max="720" /></label>
        <AppButton variant="primary" size="sm" :disabled="creating" @click="makeInvites">
          {{ creating ? '生成中…' : '生成' }}
        </AppButton>
      </div>

      <div v-if="invLoading" class="sk" />
      <p v-else-if="!invites.length" class="empty">还没有邀请码。</p>
      <ul v-else class="rows">
        <li v-for="it in invites" :key="it.id">
          <div class="r-main">
            <p class="r-title code">{{ it.code }}</p>
            <p class="r-sub">
              <span v-if="it.usedBy" class="tag used">已被使用</span>
              <span v-else class="tag">未使用</span>
              <span v-if="it.expiresAt">到期 {{ fmtTime(it.expiresAt) }}</span>
              <span v-else>长期有效</span>
            </p>
          </div>
          <div class="r-acts">
            <button class="link" type="button" @click="copyCode(it.code)">复制</button>
            <button class="link danger" type="button" @click="dropInvite(it)">作废</button>
          </div>
        </li>
      </ul>
    </section>

    <!-- 账号 -->
    <section v-else class="card">
      <h2 class="col-h">账号</h2>
      <p class="hint">停用只是不让登录，书架、任务、网盘都留着。删号也不清数据，删掉的只是这个登录身份。</p>

      <div v-if="userLoading" class="sk" />
      <ul v-else class="rows">
        <li v-for="u in users" :key="u.id">
          <div class="r-main">
            <p class="r-title">
              {{ u.username }}
              <span v-if="u.id === meId" class="tag me">我</span>
              <span v-if="u.status === 'disabled'" class="tag off">已停用</span>
            </p>
            <p class="r-sub">
              <select
                class="role"
                :value="u.role"
                :disabled="busyId === u.id || u.id === meId"
                @change="setRole(u, ($event.target as HTMLSelectElement).value)"
              >
                <option value="admin">管理员</option>
                <option value="user">普通用户</option>
              </select>
              <span>创建于 {{ fmtTime(u.createdAt) }}</span>
              <span v-if="u.usage" class="num usage">
                今日 {{ u.usage.exports }} 导出 / {{ u.usage.transfers }} 转存
                <template v-if="quotaNote(u)"> · {{ quotaNote(u) }}</template>
              </span>
            </p>

            <div v-if="resetFor === u.id" class="reset">
              <input v-model="resetPwd" type="password" placeholder="新密码，至少 8 位" @keyup.enter="saveReset(u)" />
              <AppButton size="sm" :disabled="busyId === u.id" @click="saveReset(u)">保存</AppButton>
              <button class="link" type="button" @click="resetFor = 0">取消</button>
            </div>
          </div>

          <div class="r-acts">
            <button class="link" type="button" :disabled="busyId === u.id" @click="resetFor = u.id">改密</button>
            <button
              class="link"
              type="button"
              :disabled="busyId === u.id || u.id === meId"
              :title="u.id === meId ? '不能停用自己' : ''"
              @click="toggleStatus(u)"
            >
              {{ u.status === 'active' ? '停用' : '恢复' }}
            </button>
            <button
              class="link danger"
              type="button"
              :disabled="busyId === u.id || u.id === meId"
              :title="u.id === meId ? '不能删除自己' : ''"
              @click="removeUser(u)"
            >
              删除
            </button>
          </div>
        </li>
      </ul>
    </section>
  </template>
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

.notice,
.error {
  margin: 0 0 var(--sp-3);
  font-size: var(--fz-body-s);
}

.notice.warn {
  color: var(--warn);
}

.tabs {
  display: flex;
  gap: var(--sp-2);
  margin-bottom: var(--sp-4);
}

.tabs button {
  padding: 6px 14px;
  border: 1px solid var(--line);
  border-radius: 999px;
  background: var(--surface);
  color: var(--ink-2);
  font-size: var(--fz-body-s);
  cursor: pointer;
}

.tabs button.on {
  border-color: var(--accent);
  color: var(--accent);
  background: var(--surface);
}

.card {
  background: var(--surface);
  border: 1px solid var(--line);
  border-radius: var(--r-8);
  padding: var(--sp-4) var(--sp-5);
}

.col-h {
  font-family: var(--font-serif);
  font-size: var(--fz-h3);
  margin: 0 0 var(--sp-2);
}

.hint {
  color: var(--ink-3);
  font-size: var(--fz-caption);
  line-height: 1.7;
  margin: 0 0 var(--sp-3);
}

.gen {
  display: flex;
  align-items: flex-end;
  gap: var(--sp-3);
  flex-wrap: wrap;
  margin-bottom: var(--sp-4);
}

.gen label {
  display: flex;
  flex-direction: column;
  gap: 4px;
  font-size: var(--fz-caption);
  color: var(--ink-3);
}

.gen input {
  width: 110px;
  height: 30px;
  padding: 0 var(--sp-2);
  border: 1px solid var(--line);
  border-radius: var(--r-6);
  background: var(--surface);
  color: var(--ink);
  font-size: var(--fz-body-s);
}

.rows {
  list-style: none;
  margin: 0;
  padding: 0;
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
}

.r-title.code {
  font-family: var(--font-mono, monospace);
  letter-spacing: 0.06em;
}

.r-sub {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: var(--sp-2);
  margin: 0;
  font-size: var(--fz-caption);
  color: var(--ink-3);
}

.tag {
  padding: 1px 6px;
  border-radius: var(--r-6);
  background: var(--surface-2);
  color: var(--ink-2);
  font-size: var(--fz-caption);
}

.tag.used,
.tag.off {
  color: var(--warn);
}

.tag.me {
  color: var(--accent);
}

.role {
  height: 26px;
  padding: 0 4px;
  border: 1px solid var(--line);
  border-radius: var(--r-6);
  background: var(--surface);
  color: var(--ink);
  font-size: var(--fz-caption);
}

.r-acts {
  display: flex;
  align-items: center;
  gap: var(--sp-3);
  flex: 0 0 auto;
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
  color: var(--accent);
}

.link.danger:hover {
  color: var(--warn);
}

.link:disabled {
  opacity: 0.4;
  cursor: not-allowed;
}

.reset {
  display: flex;
  align-items: center;
  gap: var(--sp-2);
  margin-top: var(--sp-2);
}

.reset input {
  flex: 1 1 180px;
  max-width: 240px;
  height: 30px;
  padding: 0 var(--sp-2);
  border: 1px solid var(--line);
  border-radius: var(--r-6);
  background: var(--surface);
  color: var(--ink);
  font-size: var(--fz-body-s);
}

.sk {
  height: 120px;
  border-radius: var(--r-6);
  background: var(--surface-2);
  border: 1px dashed var(--line);
}

.empty {
  color: var(--ink-3);
  font-size: var(--fz-body-s);
  margin: var(--sp-4) 0 0;
}
</style>
