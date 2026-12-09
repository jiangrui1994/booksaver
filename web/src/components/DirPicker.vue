<script setup lang="ts">
/* 网盘目录选择器：输入框 + 面包屑浏览。
   转存弹窗和任务中心的「存网盘」都用这一套——同一件事不该有两种长相，
   更不该在一个地方只能手打路径、另一个地方能点着选。 */
import { computed, ref, watch } from 'vue'
import { listDriveDirs, type DriveDir } from '../api/client'
import { cleanPath } from '../utils/drivePath'

const props = withDefaults(
  defineProps<{
    modelValue: string
    /** 目录属于哪个网盘账号：换账号要重新列 */
    driveId?: number
    placeholder?: string
    hint?: string
  }>(),
  {
    driveId: 0,
    placeholder: '网盘根目录（主目录）',
    hint: '留空就存到网盘主目录；也可以写成 BookSaver/书名，缺的层级自动创建。'
  }
)
const emit = defineEmits<{ (e: 'update:modelValue', v: string): void }>()

const browseOpen = ref(false)
const browsing = ref(false)
const dirs = ref<DriveDir[]>([])
const dirPath = ref('')
const dirParent = ref('')
const dirExists = ref(true)
const dirErr = ref('')

const crumbs = computed(() => {
  const parts = dirPath.value ? dirPath.value.split('/') : []
  const list = [{ name: '网盘根目录', path: '' }]
  let acc = ''
  for (const p of parts) {
    acc = acc ? acc + '/' + p : p
    list.push({ name: p, path: acc })
  }
  return list
})

const targetLabel = computed(() => props.modelValue || '网盘根目录')

/** 网盘里可能残留名字为 . / .. 的怪目录（早期版本建目录留下的），别摆给用户看 */
const visibleDirs = computed(() => dirs.value.filter((d) => d.name !== '.' && d.name !== '..'))

function setDir(p: string) {
  emit('update:modelValue', cleanPath(p))
}

function joinDir(parent: string, name: string) {
  return cleanPath(parent ? parent + '/' + name : name)
}

async function loadDirs() {
  if (!props.driveId) {
    dirs.value = []
    dirErr.value = '先选一个网盘账号，才能列出它的目录'
    return
  }
  browsing.value = true
  dirErr.value = ''
  try {
    const r = await listDriveDirs(props.driveId, dirPath.value)
    dirs.value = r.dirs || []
    dirParent.value = r.parent || ''
    dirExists.value = r.exists !== false
  } catch (e: any) {
    dirs.value = []
    dirExists.value = false
    dirErr.value = e?.message || '读取网盘目录失败'
  } finally {
    browsing.value = false
  }
}

async function toggleBrowse() {
  if (browseOpen.value) {
    browseOpen.value = false
    return
  }
  browseOpen.value = true
  // 从「当前选中的目录」开始浏览：默认根目录，打开就是网盘真实的第一层
  dirPath.value = cleanPath(props.modelValue)
  await loadDirs()
}

async function enterDir(name: string) {
  dirPath.value = joinDir(dirPath.value, name)
  setDir(dirPath.value)
  await loadDirs()
}

async function goUpDir() {
  dirPath.value = dirParent.value
  setDir(dirPath.value)
  await loadDirs()
}

async function jumpTo(path: string) {
  if (path === dirPath.value) return
  dirPath.value = path
  setDir(path)
  await loadDirs()
}

function useCurrentDir() {
  setDir(dirPath.value)
  browseOpen.value = false
}

// 换账号：那是另一块盘，旧路径在它里面没有意义（夸克的「我的资源」在百度上就不存在），
// 直接回到根目录重列。以前只重列不清路径，用户选完夸克目录再切百度就吃一个 502。
watch(
  () => props.driveId,
  (next, prev) => {
    if (next === prev) return
    dirPath.value = ''
    if (props.modelValue) setDir('')
    if (browseOpen.value) {
      void loadDirs()
    } else {
      dirs.value = []
      dirErr.value = ''
    }
  }
)
</script>

<template>
  <div class="dpick">
    <div class="dirrow">
      <div class="dirbox">
        <span class="dirico">📁</span>
        <input
          :value="modelValue"
          type="text"
          :placeholder="placeholder"
          @input="emit('update:modelValue', ($event.target as HTMLInputElement).value)"
        />
        <button v-if="modelValue" class="clr" type="button" title="清空 = 网盘主目录" @click="setDir('')">
          ✕
        </button>
      </div>
      <button class="pick" type="button" :class="{ on: browseOpen }" @click="toggleBrowse">
        {{ browseOpen ? '收起' : '选择' }}
      </button>
    </div>

    <p v-if="hint" class="hint">{{ hint }}</p>

    <transition name="drop">
      <div v-if="browseOpen" class="browse">
        <div class="bbar">
          <button class="up" type="button" :disabled="!dirParent" title="上一级" @click="goUpDir">↑</button>
          <nav class="bcrumbs">
            <template v-for="(c, i) in crumbs" :key="c.path">
              <span v-if="i" class="bsep">/</span>
              <button
                class="bcrumb"
                type="button"
                :class="{ on: i === crumbs.length - 1 }"
                :disabled="i === crumbs.length - 1"
                @click="jumpTo(c.path)"
              >
                {{ c.name }}
              </button>
            </template>
          </nav>
        </div>

        <div class="dlist">
          <div v-if="browsing" class="dsk">
            <span v-for="i in 3" :key="i" class="dsk-row" />
          </div>
          <p v-else-if="dirErr" class="dstate err">{{ dirErr }}</p>
          <p v-else-if="!dirExists" class="dstate">
            这一层还没建，会自动创建。回上一级能看到已有的文件夹。
          </p>
          <p v-else-if="!visibleDirs.length" class="dstate">这里没有子文件夹，可以直接存进来。</p>
          <template v-else>
            <button
              v-for="d in visibleDirs"
              :key="d.fid"
              class="drow"
              type="button"
              :title="joinDir(dirPath, d.name)"
              @click="enterDir(d.name)"
            >
              <span class="dico">📁</span>
              <span class="dname">{{ d.name }}</span>
              <span class="dgo">进入 →</span>
            </button>
          </template>
        </div>

        <div class="bfoot">
          <span class="btarget">存到：<b>{{ targetLabel }}</b></span>
          <button class="bok" type="button" @click="useCurrentDir">就放这里</button>
        </div>
      </div>
    </transition>
  </div>
</template>

<style scoped>
.dpick {
  width: 100%;
  min-width: 0;
}

.dirrow {
  display: flex;
  gap: var(--sp-2);
  align-items: center;
}

/* 输入框换成「带文件夹图标的一整块」：看着像目录选择器，而不是一个裸输入框 */
.dirbox {
  flex: 1;
  min-width: 0;
  display: flex;
  align-items: center;
  gap: 7px;
  height: 34px;
  box-sizing: border-box;
  padding: 0 9px;
  background: var(--surface-2);
  border: 1px solid var(--line);
  border-radius: var(--r-6);
  transition: border-color 120ms ease;
}

.dirbox:focus-within {
  border-color: var(--accent);
}

.dirico {
  flex: 0 0 auto;
  font-size: 13px;
  opacity: 0.7;
}

.dirbox input {
  flex: 1;
  min-width: 0;
  height: 100%;
  padding: 0;
  border: 0;
  background: none;
  font-family: inherit;
  font-size: var(--fz-body-s);
  color: var(--ink);
}

.dirbox input:focus {
  outline: none;
}

.clr {
  flex: 0 0 auto;
  border: 0;
  background: none;
  padding: 2px;
  font-size: 11px;
  line-height: 1;
  color: var(--ink-3);
  cursor: pointer;
}

.clr:hover {
  color: var(--warn);
}

.pick {
  flex: 0 0 auto;
  height: 34px;
  padding: 0 12px;
  border: 1px solid var(--line);
  border-radius: var(--r-6);
  background: var(--surface-2);
  color: var(--ink-2);
  font-family: inherit;
  font-size: var(--fz-body-s);
  cursor: pointer;
  white-space: nowrap;
  transition: border-color 120ms ease, color 120ms ease, background 120ms ease;
}

.pick:hover {
  border-color: var(--accent);
  color: var(--accent);
}

.pick.on {
  border-color: var(--accent);
  background: var(--accent-soft);
  color: var(--accent);
}

.hint {
  margin: 6px 0 0;
  font-size: var(--fz-caption);
  color: var(--ink-3);
  line-height: 1.7;
}

.browse {
  margin: 8px 0 0;
  border: 1px solid var(--line);
  border-radius: var(--r-6);
  background: var(--surface);
  overflow: hidden;
}

/* 面包屑：每一级都能点，当前那级不可点（点了没意义） */
.bbar {
  display: flex;
  align-items: center;
  gap: 5px;
  padding: 6px 8px;
  border-bottom: 1px solid var(--line-2);
  background: var(--surface-2);
}

.up {
  flex: 0 0 auto;
  width: 22px;
  height: 22px;
  border: 1px solid var(--line);
  border-radius: var(--r-6);
  background: var(--surface);
  color: var(--ink-2);
  font-size: 12px;
  line-height: 1;
  cursor: pointer;
}

.up:disabled {
  opacity: 0.45;
  cursor: default;
}

.bcrumbs {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: 1px;
  min-width: 0;
}

.bcrumb {
  max-width: 150px;
  padding: 2px 5px;
  border: 0;
  border-radius: 4px;
  background: none;
  font-family: inherit;
  font-size: var(--fz-caption);
  color: var(--ink-2);
  cursor: pointer;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.bcrumb:hover:not(:disabled) {
  background: var(--accent-soft);
  color: var(--accent);
}

.bcrumb.on {
  color: var(--ink);
  font-weight: 600;
  cursor: default;
}

.bsep {
  color: var(--ink-3);
  font-size: 11px;
}

/* 固定高度 + 滚动：换目录时面板不会跟着长高变矮，视觉上就「不跳」 */
.dlist {
  max-height: 176px;
  overflow-y: auto;
  padding: 4px;
}

.drow {
  display: grid;
  grid-template-columns: auto 1fr auto;
  align-items: center;
  gap: 8px;
  width: 100%;
  padding: 7px 8px;
  border: 0;
  border-radius: var(--r-6);
  background: none;
  font-family: inherit;
  text-align: left;
  cursor: pointer;
  transition: background 120ms ease;
}

.drow:hover {
  background: var(--surface-2);
}

.dico {
  font-size: 14px;
}

.dname {
  min-width: 0;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
  font-size: var(--fz-body-s);
  color: var(--ink);
}

.dgo {
  font-size: var(--fz-caption);
  color: var(--ink-3);
  opacity: 0;
  transition: opacity 120ms ease, color 120ms ease;
}

.drow:hover .dgo {
  opacity: 1;
  color: var(--accent);
}

.dstate {
  margin: 0;
  padding: 12px 10px;
  font-size: var(--fz-caption);
  color: var(--ink-3);
  line-height: 1.7;
}

.dstate.err {
  color: var(--warn);
}

/* 加载用骨架行，而不是「正在读取…」四个字——高度一样，切换时不闪 */
.dsk {
  padding: 4px;
}

.dsk-row {
  display: block;
  height: 30px;
  margin-bottom: 2px;
  border-radius: var(--r-6);
  background: linear-gradient(90deg, var(--surface-2), var(--surface));
}

.bfoot {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: var(--sp-3);
  padding: 7px 10px;
  border-top: 1px solid var(--line-2);
  background: var(--surface-2);
}

.btarget {
  min-width: 0;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
  font-size: var(--fz-caption);
  color: var(--ink-3);
}

.btarget b {
  color: var(--ink-2);
  font-weight: 500;
}

.bok {
  flex: 0 0 auto;
  padding: 5px 11px;
  border: 1px solid var(--accent);
  border-radius: var(--r-6);
  background: var(--accent);
  color: #fff;
  font-family: inherit;
  font-size: var(--fz-caption);
  cursor: pointer;
}

.drop-enter-active,
.drop-leave-active {
  transition: opacity 160ms ease, transform 160ms ease;
}

.drop-enter-from,
.drop-leave-to {
  opacity: 0;
  transform: translateY(-4px);
}

@media (max-width: 640px) {
  .dirrow {
    flex-wrap: wrap;
  }
  .pick {
    width: 100%;
  }
}
</style>
