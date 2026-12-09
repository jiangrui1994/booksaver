import { toastError } from '../lib/toast'

export interface User {
  id: number
  username: string
  role: 'admin' | 'user'
  createdAt: number
}
export interface LoginResp {
  token: string
  refreshToken?: string
  user: User
}

const TOKEN_KEY = 'booksaver.token'
const REFRESH_KEY = 'booksaver.refresh'
const USER_KEY = 'booksaver.user'

export function getToken(): string {
  return localStorage.getItem(TOKEN_KEY) ?? ''
}

export function setToken(t: string) {
  if (t) localStorage.setItem(TOKEN_KEY, t)
  else localStorage.removeItem(TOKEN_KEY)
}

export function getRefreshToken(): string {
  return localStorage.getItem(REFRESH_KEY) ?? ''
}

export function setRefreshToken(t: string) {
  if (t) localStorage.setItem(REFRESH_KEY, t)
  else localStorage.removeItem(REFRESH_KEY)
}

export function clearAuth() {
  setToken('')
  setRefreshToken('')
  setUser(null)
}

// 401 时静默续期。并发请求同时 401 会一起打 refresh，
// 用同一个 Promise 收口，避免把一次过期放大成 N 次刷新。
let refreshing: Promise<boolean> | null = null

async function tryRefresh(): Promise<boolean> {
  const rt = getRefreshToken()
  if (!rt) return false
  if (refreshing) return refreshing
  refreshing = (async () => {
    try {
      const res = await fetch('/api/v1/auth/refresh', {
        method: 'POST',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify({ refreshToken: rt })
      })
      if (!res.ok) return false
      const data = (await res.json()) as LoginResp
      if (!data?.token) return false
      setToken(data.token)
      if (data.refreshToken) setRefreshToken(data.refreshToken)
      return true
    } catch {
      return false
    } finally {
      // 让下一轮过期还能再试一次
      setTimeout(() => (refreshing = null), 0)
    }
  })()
  return refreshing
}

/**
 * 不走 request() 的那几条路：SSE 搜索、FormData 导入书源、下载 blob 文件。
 * 它们以前各自裸 fetch，挂了 15 分钟以上的 token 一过期就是硬 401；
 * 这里统一走一遍「401 → 刷新一次 → 重试」，跟 request() 保持同一套行为。
 */
async function authedFetch(path: string, init: RequestInit = {}, retried = false): Promise<Response> {
  const headers = new Headers(init.headers)
  const token = getToken()
  if (token && !headers.has('Authorization')) headers.set('Authorization', `Bearer ${token}`)
  const res = await fetch(path, { ...init, headers })
  if (res.status === 401 && !retried && (await tryRefresh())) return authedFetch(path, init, true)
  return res
}

export function getUser(): User | null {
  const raw = localStorage.getItem(USER_KEY)
  if (!raw) return null
  try {
    return JSON.parse(raw) as User
  } catch {
    return null
  }
}

export function setUser(u: User | null) {
  if (u) localStorage.setItem(USER_KEY, JSON.stringify(u))
  else localStorage.removeItem(USER_KEY)
}

async function request<T>(path: string, init: RequestInit = {}, retried = false): Promise<T> {
  const headers = new Headers(init.headers)
  headers.set('Content-Type', 'application/json')
  const token = getToken()
  if (token) headers.set('Authorization', `Bearer ${token}`)

  let res: Response
  try {
    res = await fetch(path, { ...init, headers })
  } catch (err: any) {
    // 浏览器层面就失败了（服务没起来、断网、被代理拦）：原话是 Failed to fetch，翻成人话
    if (err?.name === 'AbortError') throw err
    const msg = '连不上服务：确认服务已启动、网络正常'
    toastError(msg)
    throw new ApiError(msg, 0, 'NETWORK')
  }

  const text = await res.text()
  // 服务端异常时可能不是 JSON（代理页、502 之类），不能让它变成 JSON.parse 的报错
  let body: any = null
  if (text) {
    try {
      body = JSON.parse(text)
    } catch {
      body = null
    }
  }
  if (!res.ok) {
    const msg =
      body?.error?.message || body?.message || `请求失败（${res.status}）`
    const code = body?.error?.code || body?.code
    const isAuth = path.startsWith('/api/v1/auth/') || path.startsWith('/api/v1/setup')

    // 令牌过期：先拿 refresh 静默续一次，续上了就重放这次请求；
    // 续不上（或被停用）才清状态、踢回登录页。
    if (res.status === 401 && !isAuth) {
      if (!retried && (await tryRefresh())) {
        return request<T>(path, init, true)
      }
      clearAuth()
      toastError('登录已过期，请重新登录')
      window.dispatchEvent(new CustomEvent('booksaver:unauthorized'))
      throw new ApiError('登录已过期，请重新登录', 401, code)
    }

    // 所有接口错误都弹出来。页面里想再写一遍内联提示也没关系，这里是兜底。
    toastError(msg)
    throw new ApiError(msg, res.status, code)
  }
  return body as T
}

export class ApiError extends Error {
  constructor(
    message: string,
    readonly status: number,
    readonly code?: string
  ) {
    super(message)
  }
}

export function login(username: string, password: string) {
  return request<LoginResp>('/api/v1/auth/login', {
    method: 'POST',
    body: JSON.stringify({ username, password })
  })
}

export function me() {
  return request<User>('/api/v1/me')
}

// 登出：服务端只记一条日志（没有会话表），真正的清理在本地
export async function logout(): Promise<void> {
  try {
    await request<void>('/api/v1/auth/logout', { method: 'POST' })
  } catch {
    /* 令牌已经过期也算登出成功，本地照样清 */
  } finally {
    clearAuth()
  }
}

export function setup(username: string, password: string) {
  return request<LoginResp>('/api/v1/setup', {
    method: 'POST',
    body: JSON.stringify({ username, password })
  })
}

export interface RegisterMode {
  allowRegister: boolean
  needInvite: boolean
}

// 登录页要先知道「敞开注册」还是「必须有邀请码」，才知道画不画那个输入框。
export function registerMode() {
  return request<RegisterMode>('/api/v1/auth/register/mode')
}

export function register(username: string, password: string, invite: string) {
  return request<LoginResp>('/api/v1/auth/register', {
    method: 'POST',
    body: JSON.stringify({ username, password, invite })
  })
}

export interface InviteItem {
  id: number
  code: string
  createdAt: number
  expiresAt?: number
  usedBy?: number
}

export function listInvites() {
  return request<{ items: InviteItem[]; unused: number }>('/api/v1/invites')
}

export function createInvites(count: number, expiresHours: number) {
  return request<{ items: InviteItem[] }>('/api/v1/invites', {
    method: 'POST',
    body: JSON.stringify({ count, expiresHours })
  })
}

export function deleteInvite(id: number) {
  return request<{ ok: boolean }>(`/api/v1/invites/${id}`, { method: 'DELETE' })
}

export interface UserItem {
  id: number
  username: string
  role: 'admin' | 'user'
  status: 'active' | 'disabled'
  createdAt: number
  // 今日用量（导出/转存条数），配额打开时管理员靠它看谁用满了
  usage?: { exports: number; transfers: number }
}

export function listUsers() {
  return request<{ items: UserItem[]; limits?: { dailyExport: number; dailyTransfer: number } }>(
    '/api/v1/users'
  )
}

export function updateUser(id: number, patch: { role?: string; status?: string }) {
  return request<{ ok: boolean }>(`/api/v1/users/${id}`, {
    method: 'PATCH',
    body: JSON.stringify(patch)
  })
}

export function resetUserPassword(id: number, password: string) {
  return request<{ ok: boolean }>(`/api/v1/users/${id}/password`, {
    method: 'POST',
    body: JSON.stringify({ password })
  })
}

export function deleteUser(id: number) {
  return request<{ ok: boolean }>(`/api/v1/users/${id}`, { method: 'DELETE' })
}

export interface SearchBook {
  key: string
  title: string
  author?: string
  cover?: string
  intro?: string
  sources: { sourceId: number; sourceName: string; latestChapter?: string; bookUrl?: string }[]
  /** 来自网盘分享类结果时才有：卡片上的「转存网盘」靠它决定是否可点 */
  shareUrl?: string
  passcode?: string
  /** 这条分享从哪来：tg（电报频道抓来）/ manual（手工贴的）。找书页二级 tab 靠它分流 */
  shareOrigin?: string
  /** 同一本书在其它网盘的分享（每个平台一条）：转存弹窗里换账号时按平台换链接 */
  offers?: { driveType: string; url: string; passcode?: string }[]
}

export interface SearchEvent {
  query: string
  stage?: string
  books?: SearchBook[]
  total?: number
  elapsedMs?: number
  message?: string
  sources?: number
  answered?: number
  failed?: number
}

/**
 * 搜索走 SSE，但用 fetch + ReadableStream 而非 EventSource：
 * EventSource 不能带 Authorization 头。
 */
export async function searchStream(
  q: string,
  onEvent: (event: string, data: SearchEvent) => void,
  signal?: AbortSignal
): Promise<void> {
  const headers: Record<string, string> = { Accept: 'text/event-stream' }
  const token = getToken()
  if (token) headers.Authorization = `Bearer ${token}`

  const res = await authedFetch(`/api/v1/search?q=${encodeURIComponent(q)}`, { headers, signal })
  if (!res.ok) throw new ApiError(`搜索失败（${res.status}）`, res.status)
  if (!res.body) throw new ApiError('浏览器不支持流式响应', 0)

  const reader = res.body.getReader()
  const decoder = new TextDecoder()
  let buf = ''

  for (;;) {
    const { done, value } = await reader.read()
    if (done) break
    buf += decoder.decode(value, { stream: true })

    let idx = buf.indexOf('\n\n')
    while (idx >= 0) {
      const frame = buf.slice(0, idx)
      buf = buf.slice(idx + 2)
      let name = 'message'
      let data = ''
      for (const line of frame.split('\n')) {
        if (line.startsWith('event:')) name = line.slice(6).trim()
        else if (line.startsWith('data:')) data += line.slice(5).trim()
      }
      if (data) {
        try {
          onEvent(name, JSON.parse(data) as SearchEvent)
        } catch {
          /* 忽略半包 */
        }
      }
      idx = buf.indexOf('\n\n')
    }
  }
}

// ---------- 书源管理 ----------

export interface SourceRow {
  id: number
  name: string
  url: string
  group: string
  tier: 'l1' | 'l2_js' | 'needs_js' | 'incomplete'
  enabled: boolean
  probeStatus: string
  probeLatencyMs?: number
  probeAt?: string
  /** '' | ok | empty | fail —— 规则体检结果 */
  ruleStatus: string
  ruleHits: number
  ruleError: string
  ruleKeyword: string
  ruleTestedAt?: string
  createdAt: string
}

export interface SourceStats {
  total: number
  enabled: number
  byTier: Record<string, number>
  byStatus: Record<string, number>
  byRule: Record<string, number>
  probed: number
  reachable: number
  /** 规则体检通过、能真正搜出书的源数 */
  usable: number
  /** 做过规则体检的源数 */
  ruleTested: number
}

export interface ImportResult {
  received: number
  inserted: number
  updated: number
  skipped: number
  invalid: { index: number; name?: string; reason: string }[]
  truncated: boolean
  elapsedMs: number
  stats: SourceStats
}

export function sourceStats() {
  return request<SourceStats>('/api/v1/sources/stats')
}

export function sourceList(params: { q?: string; tier?: string; page?: number; size?: number }) {
  const search = new URLSearchParams()
  if (params.q) search.set('q', params.q)
  if (params.tier && params.tier !== 'all') search.set('tier', params.tier)
  search.set('page', String(params.page ?? 1))
  search.set('size', String(params.size ?? 50))
  return request<{ items: SourceRow[]; total: number; page: number; size: number }>(
    `/api/v1/sources?${search.toString()}`
  )
}

/** 导入：传 File 走 multipart，传字符串走 JSON（url 或 data） */
export async function sourceImport(input: File | { url?: string; data?: string }) {
  const headers: Record<string, string> = {}
  const token = getToken()
  if (token) headers.Authorization = `Bearer ${token}`

  let body: BodyInit
  if (input instanceof File) {
    const form = new FormData()
    form.append('file', input)
    body = form
  } else {
    headers['Content-Type'] = 'application/json'
    body = JSON.stringify(input)
  }

  const res = await authedFetch('/api/v1/sources/import', { method: 'POST', headers, body })
  const text = await res.text()
  const parsed = text ? JSON.parse(text) : null
  if (!res.ok) {
    throw new ApiError(parsed?.message || `导入失败（${res.status}）`, res.status, parsed?.code)
  }
  return parsed as ImportResult
}

export function sourceProbe(limit = 200, ids?: number[]) {
  return request<{ probed: number; remaining: number; elapsedMs: number; stats: SourceStats }>(
    '/api/v1/sources/probe',
    { method: 'POST', body: JSON.stringify({ limit, ids }) }
  )
}

export interface RuleCheckItem {
  id: number
  name: string
  state: 'ok' | 'empty' | 'fail'
  hits: number
  error?: string
  ms: number
  stage?: string
}

/** 规则体检：用真实关键词跑一批源，结果写库 */
export function sourceCheck(params: { keyword?: string; ids?: number[]; limit?: number } = {}) {
  return request<{
    keyword: string
    checked: number
    ok: number
    remaining: number
    elapsedMs: number
    items: RuleCheckItem[]
    stats: SourceStats
  }>('/api/v1/sources/check', { method: 'POST', body: JSON.stringify(params) })
}

export interface DebugTrace {
  name: string
  siteUrl: string
  requestUrl: string
  method: string
  status: number
  bodyBytes: number
  bodyPreview: string
  isJson: boolean
  itemCount: number
  books: { name: string; author?: string; bookUrl?: string; coverUrl?: string }[]
  stage: 'ok' | 'empty' | 'parse_miss' | 'http_error' | 'request_error' | 'parse_error'
  error?: string
  elapsedMs: number
  keyword: string
}

/** 单源调试：看请求、原文预览、解析结果 */
export function sourceDebug(id: number, q: string) {
  return request<DebugTrace>(`/api/v1/sources/${id}/debug?q=${encodeURIComponent(q)}`)
}

export interface SourceHit {
  sourceId: number
  sourceName: string
  latestChapter?: string
  bookUrl?: string
}

export interface TocChapter {
  idx: number
  title: string
  volume?: string
}

export interface TocResponse {
  bookSourceId: number
  bookId: number
  title: string
  author?: string
  cover?: string
  intro?: string
  latestChapter?: string
  chapters: TocChapter[]
  cached: boolean
  /** 目录不是刚抓的，而是「原地址失效后用历史记录兜底」 */
  stale?: boolean
  elapsedMs: number
}

export interface ChapterResponse {
  bookSourceId: number
  idx: number
  /** 请求的章节抓不到、服务端自动后跳时，这里是原始请求的序号 */
  requestedIdx?: number
  title: string
  content: string
  prev: number
  next: number
  total: number
  cached: boolean
  elapsedMs: number
  /** 被跳过的章节，以及各自失败的原因 */
  skipped?: { idx: number; title: string; reason: string }[]
  /** 服务端拼好的提示文案，直接展示 */
  notice?: string
}

/** 取目录（服务器会按需缓存到本地库，第二回就是秒开）。url 与 bsid 给一个即可 */
export function fetchToc(sourceId: number, opts: { url?: string; bsid?: number; refresh?: boolean; title?: string }) {
  const q = new URLSearchParams()
  if (opts.url) q.set('url', opts.url)
  if (opts.bsid) q.set('bsid', String(opts.bsid))
  if (opts.refresh) q.set('refresh', '1')
  // 书名兜底：源站详情页规则失配时后端会存下「未命名」，这里把搜索结果里的书名带过去
  if (opts.title) q.set('title', opts.title)
  return request<TocResponse>(`/api/v1/sources/${sourceId}/toc?${q.toString()}`)
}

export function fetchChapter(sourceId: number, bookSourceId: number, idx: number, refresh = false) {
  const q = new URLSearchParams({ bsid: String(bookSourceId) })
  if (refresh) q.set('refresh', '1')
  return request<ChapterResponse>(`/api/v1/sources/${sourceId}/chapters/${idx}?${q.toString()}`)
}

export function addToShelf(bookSourceId: number) {
  return request<{ bookId: number; title: string }>('/api/v1/shelf', {
    method: 'POST',
    body: JSON.stringify({ bookSourceId })
  })
}

export interface ShelfItem {
  bookSourceId: number
  bookId: number
  sourceId: number
  bookUrl?: string
  title: string
  author?: string
  cover?: string
  intro?: string
  latestChapter?: string
  chapterCount: number
  chapterIdx: number
  scrollPct: number
  sourceName: string
  addedAt: string
  lastReadAt?: string
}

export function fetchShelf() {
  return request<{ items: ShelfItem[]; total: number }>('/api/v1/shelf')
}

export function removeFromShelf(bookId: number) {
  return request<void>(`/api/v1/shelf/${bookId}`, { method: 'DELETE' })
}

export function getProgress(bookId: number) {
  return request<{ bookSourceId: number; chapterIdx: number; scrollPct: number }>(
    `/api/v1/progress/${bookId}`
  )
}

export function saveProgress(bookId: number, body: { bookSourceId: number; chapterIdx: number; scrollPct: number }) {
  return request<{ ok: boolean }>(`/api/v1/progress/${bookId}`, {
    method: 'PUT',
    body: JSON.stringify(body)
  })
}

/** 导出任务：进度、缺章、缝合来源都在这一份里 */
export interface ExportJob {
  jobId: number
  status: 'queued' | 'running' | 'done' | 'failed'
  progress: number
  format: 'txt' | 'epub'
  title?: string
  chapters?: number
  written?: number
  failed?: number
  stitched?: number
  remaining?: number
  mixSources?: string[]
  failedTitles?: string[]
  fileName?: string
  fileSize?: number
  serverPath?: string
  error?: string
  elapsedMs?: number
  downloadUrl?: string
}

/** 任务中心一行 */
export interface JobRow {
  jobId: number
  type: string
  status: 'queued' | 'running' | 'done' | 'failed'
  progress: number
  format: 'txt' | 'epub' | ''
  bookSourceId: number
  title: string
  chapters: number
  written: number
  failed: number
  stitched: number
  remaining: number
  failedTitles?: string[]
  files?: number
  names?: string[]
  toDir?: string
  driveType?: string
  shareTitle?: string
  quick?: boolean
  fileName?: string
  fileSize?: number
  /** 文件在服务器上的位置（如 data/exports/诡秘之主.epub）——「下载」只是浏览器拉一份副本 */
  serverPath?: string
  downloadUrl?: string
  error?: string
  createdAt: number
  finishedAt?: number
  elapsedMs?: number
}

/** 发起导出（TXT / EPUB），立刻返回任务号，抓章在服务端后台跑 */
export function createExport(bookSourceId: number, format: 'txt' | 'epub') {
  return request<ExportJob>('/api/v1/exports', {
    method: 'POST',
    body: JSON.stringify({ bookSourceId, format })
  })
}

export function fetchExport(jobId: number) {
  return request<ExportJob>(`/api/v1/exports/${jobId}`)
}

/** 搜索卡片直接下单：只给来源 + 书籍地址，目录由服务端自己抓 */
export function createExportFromSource(body: {
  sourceId: number
  bookUrl: string
  title?: string
  author?: string
  format: 'txt' | 'epub'
}) {
  return request<ExportJob>('/api/v1/exports/from-source', {
    method: 'POST',
    body: JSON.stringify(body)
  })
}

/** 下载要走鉴权头，所以先用 fetch 拿 blob 再手动触发保存 */
export async function downloadExport(jobId: number, fileName: string) {
  const res = await authedFetch(`/api/v1/exports/${jobId}/file`)
  if (!res.ok) throw new Error('下载失败，文件可能已被清理')
  const blob = await res.blob()
  const url = URL.createObjectURL(blob)
  const a = document.createElement('a')
  a.href = url
  a.download = fileName
  document.body.appendChild(a)
  a.click()
  a.remove()
  setTimeout(() => URL.revokeObjectURL(url), 4000)
}

/** 任务中心：列出当前账号的导出任务（管理员的还能看到别人的） */
export function fetchJobs(limit = 20) {
  return request<{ items: JobRow[]; total: number }>(`/api/v1/jobs?limit=${limit}`)
}

export function deleteJob(jobId: number) {
  return request<{ ok: boolean }>(`/api/v1/jobs/${jobId}`, { method: 'DELETE' })
}

/** 按原任务 payload 重建一条同类任务（导出/转存可重试），返回新任务号 */
export function retryJob(jobId: number) {
  return request<{ jobId: number; status: string }>(`/api/v1/jobs/${jobId}/retry`, { method: 'POST' })
}

/** 把导出产物推到自己的网盘（不经过浏览器下载再上传）；dir 留空 = 网盘主目录 */
export function uploadExport(exportJobId: number, driveId: number, dir = '') {
  return request<{ jobId: number; status: string; fileName: string; fileSize: number; dir: string }>(
    `/api/v1/exports/${exportJobId}/upload`,
    { method: 'POST', body: JSON.stringify({ driveId, dir }) }
  )
}

export interface UploadJob {
  jobId: number
  status: 'queued' | 'running' | 'done' | 'failed'
  progress: number
  errorCode?: string
  error?: string
  result?: {
    files?: number
    names?: string[]
    toDir?: string
    driveType?: string
    fileSize?: number
    title?: string
    quick?: boolean
    fid?: string
  }
}

export function fetchUpload(jobId: number) {
  return request<UploadJob>(`/api/v1/uploads/${jobId}`)
}

/** 网盘账号（cookie 永不返回，只有体检结果） */
export interface DriveAccount {
  id: number
  type: string
  nickname: string
  quotaUsed: number
  quotaTotal: number
  status: 'ok' | 'expired' | 'unknown'
  createdAt?: number
  checkedAt?: number
}

export function listDrives() {
  return request<{ items: DriveAccount[]; mock: boolean }>('/api/v1/drives')
}

export function bindDrive(type: string, cookie: string) {
  return request<{ id: number; nickname: string; quotaUsed: number; quotaTotal: number; member: string }>(
    '/api/v1/drives',
    { method: 'POST', body: JSON.stringify({ type, cookie }) }
  )
}

export function checkDrive(id: number) {
  return request<DriveAccount>(`/api/v1/drives/${id}/check`, { method: 'POST' })
}

export function deleteDrive(id: number) {
  return request<{ ok: boolean }>(`/api/v1/drives/${id}`, { method: 'DELETE' })
}

export interface DriveDir {
  name: string
  fid: string
}

/** 列网盘目录：path 为空就是根目录；exists=false 表示这个目录还没建（转存会自动建） */
export function listDriveDirs(id: number, path = '') {
  const qs = new URLSearchParams()
  if (path) qs.set('path', path)
  return request<{ path: string; parent: string; dirs: DriveDir[]; exists: boolean }>(
    `/api/v1/drives/${id}/dirs` + (qs.toString() ? '?' + qs.toString() : '')
  )
}

export interface TransferJob {
  jobId: number
  status: 'queued' | 'running' | 'done' | 'failed'
  progress: number
  errorCode?: string
  error?: string
  result?: { files?: number; names?: string[]; toDir?: string; shareTitle?: string }
}

export interface ShareRow {
  id: number
  title: string
  author: string
  url: string
  passcode: string
  driveType: string
  size: string
  note: string
  createdAt: number
}

export interface ShareImportResult {
  imported: number
  skipped: number
  errors: { line: number; reason: string; raw: string }[]
  total: number
}

/** 导入网盘分享：贴 JSON 或「标题 | 链接 | 码」的行都行 */
export function importShares(text: string) {
  return request<ShareImportResult>('/api/v1/shares/import', {
    method: 'POST',
    body: JSON.stringify({ text })
  })
}

export function listShares(q = '', limit = 50, offset = 0) {
  const qs = new URLSearchParams()
  if (q) qs.set('q', q)
  qs.set('limit', String(limit))
  if (offset > 0) qs.set('offset', String(offset))
  return request<{ items: ShareRow[]; total: number; offset: number }>('/api/v1/shares?' + qs.toString())
}

/** 只改传进来的字段，其余保持原值（后端按现值兜底） */
export function updateShare(id: number, patch: { title?: string; author?: string; passcode?: string; note?: string }) {
  return request<{ ok: boolean; id: number }>(`/api/v1/shares/${id}`, {
    method: 'PATCH',
    body: JSON.stringify(patch)
  })
}

export function deleteShare(id: number) {
  return request<{ ok: boolean }>(`/api/v1/shares/${id}`, { method: 'DELETE' })
}

export interface ShareItem {
  fid: string
  name: string
  dir: boolean
  size: number
}

/** 先把分享解开看内容，避免整包转一堆无关文件 */
export function previewTransfer(body: { driveId: number; shareUrl: string; passcode: string }) {
  return request<{ title: string; total: number; items: ShareItem[] }>('/api/v1/transfers/preview', {
    method: 'POST',
    body: JSON.stringify(body)
  })
}

export function createTransfer(body: {
  driveId: number
  shareUrl: string
  passcode: string
  toDir: string
  fids?: string[]
}) {
  return request<{ jobId: number; status: string }>('/api/v1/transfers', {
    method: 'POST',
    body: JSON.stringify(body)
  })
}

export function fetchTransfer(jobId: number) {
  return request<TransferJob>(`/api/v1/transfers/${jobId}`)
}

/** 源站封面基本都有防盗链，走服务端代理取图 */
export function imgUrl(url?: string) {
  if (!url) return ''
  if (url.startsWith('data:') || url.startsWith('/api/')) return url
  // <img> 带不了 Authorization 头，把 access token 挂到 query 上；
  // 服务端只认 token，不再是一个谁都能借用的公网图片代理。
  const t = getToken()
  return `/api/v1/img?u=${encodeURIComponent(url)}${t ? `&t=${encodeURIComponent(t)}` : ''}`
}

export function sourceToggle(id: number, enabled: boolean) {
  return request<{ id: number; enabled: boolean }>(`/api/v1/sources/${id}`, {
    method: 'PATCH',
    body: JSON.stringify({ enabled })
  })
}

export function sourceDelete(id: number) {
  return request<void>(`/api/v1/sources/${id}`, { method: 'DELETE' })
}

/** ---------- Telegram 频道抓取 ---------- */

export interface TGChannel {
  id: number
  channel: string
  note: string
  enabled: boolean
  lastPostId: number
  lastSyncAt?: number
  lastStatus: string
  lastFound: number
}

export interface TGSyncReport {
  channel: string
  title: string
  pages: number
  posts: number
  found: number
  imported: number
  maxPostId: number
  errors?: string[]
}

export function listTGChannels() {
  return request<{ items: TGChannel[]; base: string; proxyConfigured: boolean }>('/api/v1/tg/channels')
}

export function addTGChannel(body: { channel: string; note?: string }) {
  return request<TGChannel>('/api/v1/tg/channels', { method: 'POST', body: JSON.stringify(body) })
}

export function deleteTGChannel(id: number) {
  return request<void>(`/api/v1/tg/channels/${id}`, { method: 'DELETE' })
}

/** 同步一个频道。最多翻 5 页，超时由服务端 60s 兜底；full=true 忽略游标从头抓 */
export function syncTGChannel(id: number, pages = 2, full = false) {
  const q = `pages=${pages}${full ? '&full=1' : ''}`
  return request<TGSyncReport>(`/api/v1/tg/channels/${id}/sync?${q}`, { method: 'POST' })
}

export function syncAllTGChannels(pages = 1) {
  return request<{ items: TGSyncReport[]; imported: number }>(`/api/v1/tg/sync?pages=${pages}`, {
    method: 'POST'
  })
}