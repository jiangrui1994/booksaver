# 书仓 · BookSaver

自托管的小说聚合搜索与阅读服务。一条搜索同时查 Legado 书源、电报频道和网盘分享，读完可以直接导出 EPUB / TXT，或转存到自己的网盘。

> 状态：M3 已落地。多源聚合搜索、在线阅读、TXT/EPUB 导出、夸克转存与上传、网盘分享库、Telegram 公开频道抓取都可用；L2（JS 规则书源）、更多网盘还在做。

## 为什么做这个

找小说的链路目前是断的：搜索靠一个地方，试读靠浏览器，拿走靠手动复制粘贴。已有的开源方案大多只覆盖其中一段 —— 聚合搜索工具不管阅读，阅读器不管来源，下载工具不管后续存储。

书仓把「找书 → 试读 → 带走」做成一条链路，并复用 Legado 书源生态：社区已经有上千条书源 JSON，没必要重新造一套规则格式。

## 能力边界

**会做**

- 多源并发搜索，同一本书的多个来源收拢成一张卡片
- Legado 书源 JSON 直接导入（L1：CSS / XPath / JSONPath / 正则；实测约 47% 的社区源不依赖 JS，其余需 L2 的 JS 规则支持）
- 内置阅读器：字号/行距/配色可调、进度同步（含章节内滚动位置）、单栏滚动
- 导出 EPUB / TXT，章节按需抓取
- 夸克网盘一键转存（后续扩 115、天翼、123）
- 多用户：邀请码注册、用户级隔离与配额

**不会做**

- 不内置、不分发任何书源清单或频道列表
- 不托管、不传播受版权保护的内容，只做用户自己配置来源的搬运工
- 不做 DRM 破解

## 快速开始

```bash
git clone https://github.com/jiyueji/booksaver.git
cd booksaver
```

### 本地开发

需要 Go 1.26+ 与 Node 20+。前端要先编出来，后端用 `go:embed` 打包，所以顺序是「先前端、后后端」。

```bash
# 1. 编前端（输出到 internal/web/dist）
cd web
npm ci
npm run build
cd ..

# 2. 编后端
cp .env.example .env          # 填 BOOKSAVER_SECRET 与管理员密码
go build -trimpath -o bin/booksaver ./cmd/booksaver
./bin/booksaver serve

# 或者开发模式：前端热更新（另开终端）
cd web && npm run dev         # http://localhost:5173，自动代理到 8080
```

首次启动会用 `BOOKSAVER_ADMIN_USER` / `BOOKSAVER_ADMIN_PASSWORD` 创建管理员；两个都留空时，可以打开页面走 `/api/v1/setup` 初始化。

### Windows 上日常启动（推荐）

```powershell
# 启动（用已经编好的 bin\booksaver.exe，约 5 秒）
.\scripts\run-local.ps1

# 改过代码后：先编前端 + 后端再启动
.\scripts\run-local.ps1 -Build

# 停止
.\scripts\stop-local.ps1

# 可选：登录自启 + 每 5 分钟守护（服务挂了自动拉起）
.\scripts\install-autostart.ps1
.\scripts\install-autostart.ps1 -Remove     # 取消
```

脚本会自己探测本机代理（7897 / 7890 / 10809 / 1080）给抓频道用，把 `SECRET` 落到 `data/.secret`，这样重启后已登录的会话不会全掉；服务已经在跑时直接返回，不会重复起。

日志在 `data/srv.out.log` 与 `data/srv.err.log`，PID 在 `data/booksaver.pid`。

**别随手换 `SECRET`**：网盘 Cookie 是用它加密存盘的，换了之后所有已绑定的网盘都会变成「cookie 解不开，请重新绑定」，登录令牌也会全部失效。脚本只在第一次生成密钥，之后一直用同一个。

**注意**：`bin/booksaver.exe` 会把前端 `internal/web/dist` 打包进去（`go:embed`），所以只改前端不重编后端，页面是不会变的 —— 用 `-Build`。

### 第一次用，书源从哪来

这个仓库**只发引擎，不发书源清单** —— 书源是用户自己配置的来源，分发它们等于分发别人的抓取规则与站点地址。你需要的是一份 Legado 书源 JSON，然后导进来：

1. **拿 JSON**：Legado（开源阅读 App）生态里社区长期在维护书源合集，GitHub 上有若干公开仓库整理成单个 `.json` 文件（关键字 `legado 书源`）；也可以从别人分享的订阅链接、群里发的附件里拿。文件形态是「一组对象」或「单个对象」，本项目的导入器两种都吃。
2. **导入**：登录后进「来源」页，三种入口任选 —— 上传文件（≤64MB）、填远程 URL（≤96MB）、直接贴文本。导入时按规则自动评级成 `l1`（纯选择器，能跑）/ `needs_js`（含 JS 规则，暂时跑不了）/ `incomplete`（四段规则不全）。
3. **体检**：点「规则体检」，用真实关键词批量试源，看哪些源真能搜出书。这一步比「站点可达」有用得多 —— 站点活着但规则失配的源很多，体检之后只留能出结果的。
4. **补充来源**：网盘分享和电报频道是另外两条腿。「分享库」里粘贴夸克分享链接（每行 `书名 | 链接 | 提取码`）；「来源」页可以登记公开电报频道（`t.me/s/频道名`），点同步或跑 `booksaver tgsync` 把里面的分享链接灌进分享库。

经验值：一份 2000 多条源的主流合集里，纯选择器能跑的约占一半，其余依赖 JS 规则（L2，未实现）。所以别指望全绿，留 20–80 条健康的源就足够日常找书。

### Docker

```bash
cp .env.example .env          # 必填 BOOKSAVER_SECRET，至少 32 字节
docker compose up -d --build
```

默认映射 `8080`，数据落在 `./data`，书库挂 `./books`。

不想自己编也可以直接拉现成镜像（推 tag 时 GitHub Actions 自动构建 amd64 + arm64）：

```bash
docker run -d --name booksaver -p 8080:8080 \
  -e BOOKSAVER_SECRET="$(openssl rand -hex 32)" \
  -v "$PWD/data:/data" \
  ghcr.io/jiyueji/booksaver:latest
```

### 下载单文件版（不用 Docker）

在 [Releases](https://github.com/jiyueji/booksaver/releases) 里挑对应平台压缩包，解开只有一个可执行文件，双击或者在终端跑都行：

| 平台 | 文件 |
| --- | --- |
| Windows x64 | `booksaver-windows-amd64.zip` |
| Linux x64 / arm64 | `booksaver-linux-amd64.tar.gz` / `booksaver-linux-arm64.tar.gz` |
| macOS Intel / Apple 芯片 | `booksaver-darwin-amd64.tar.gz` / `booksaver-darwin-arm64.tar.gz` |

双击启动的效果等于 `booksaver serve`：监听 `:8080`，数据库在可执行文件旁边的 `data/`。**前端已经嵌进二进制**，不需要另外放 `web/dist`。

第一次启动会自动在 `data/.secret` 生成一个密钥并一直复用——这个文件别删、别改，删了等于所有网盘 Cookie 和已登录会话一起作废。想换端口就设 `BOOKSAVER_ADDR=:18231` 再启动。

发布流程（维护者）：打 tag 就自动跑 `.github/workflows/release.yml`

```bash
git tag v0.2.0 && git push origin v0.2.0
```

它做三件事：多架构镜像推 GHCR、五个平台二进制打包、按 tag 建 GitHub Release 并挂上产物。

## 配置

| 变量 | 默认值 | 说明 |
| --- | --- | --- |
| `BOOKSAVER_ADDR` | `:8080` | 监听地址 |
| `BOOKSAVER_DB` | `./data/booksaver.db` | SQLite 路径，首次启动自动建库 |
| `BOOKSAVER_SECRET` | 无（开发期有内置值 + 告警） | JWT 与凭据加密主密钥，≥32 字节 |
| `BOOKSAVER_ADMIN_USER` | `admin` | 初始管理员用户名 |
| `BOOKSAVER_ADMIN_PASSWORD` | 空 | 初始管理员密码，创建后可从环境变量移除 |
| `BOOKSAVER_ALLOW_REGISTER` | `false` | 是否开放公开注册；关闭时只能走邀请码 |
| `BOOKSAVER_TG_SYNC_INTERVAL` | 空（关闭） | 服务自己定时抓频道的间隔，如 `6h`、`30m`；不填就只手动同步 |
| `BOOKSAVER_LOG_LEVEL` | `info` | `debug` / `info` / `warn` / `error` |
| `BOOKSAVER_WEB_DIR` | 空 | 开发时指向 `web/dist` 用磁盘前端，生产走内嵌 |
| `BOOKSAVER_TG_BASE` | `https://t.me` | 频道预览页根地址；测试可指向本地假站 |
| `BOOKSAVER_TG_PROXY` | 空 | 抓 t.me 用的 HTTP 代理（如 `http://127.0.0.1:7890`）；墙内直连必超时 |
| `BOOKSAVER_ALLOW_PRIVATE_SOURCES` | `false` | 是否允许书源/远程导入访问内网地址。默认拦（防 SSRF）；只有在本机调试自建源时才设 `true` |
| `BOOKSAVER_DAILY_EXPORT_LIMIT` | `0`（不限） | 每账号每天能发起多少次导出。开给别人用时建议 20–30 |
| `BOOKSAVER_DAILY_TRANSFER_LIMIT` | `0`（不限） | 每账号每天能发起多少次网盘转存。转存会打你的网盘账号，建议 10–20 |
| `BOOKSAVER_DRIVE_MOCK` | `false` | 打开后网盘走本地假实现，不连夸克/百度/115，用于演示与自测 |

`BOOKSAVER_SECRET` 不设时不再随机生成：程序会读/写数据库同目录的 `.secret` 并复用，所以双击二进制重启也不会丢绑定。容器里请仍然显式传，卷丢了密钥也就丢了。

## 子命令

```bash
booksaver serve         # 启动服务（默认）
booksaver migrate       # 只跑迁移
booksaver healthcheck   # 探活，容器 HEALTHCHECK 用
booksaver version
```

### 开号给别人（邀请码）

注册默认是关的（`BOOKSAVER_ALLOW_REGISTER=false`），但**不是只能管理员手动建号**：发一个邀请码，对方在登录页选「有邀请码？用邀请码注册」即可。

```bash
booksaver invite                     # 生成 1 个永久码
booksaver invite --count 3 --expires 72h   # 3 个，72 小时内有效（支持 24h / 168h）
booksaver invite --list              # 看哪些码还在、谁用掉的
booksaver invite --revoke ABCD-EFGH  # 删掉一个没用过的码（用过的保留作记录）
```

码是 8 位、4-4 分组（如 `9SG4-AJZB`），字母表里没有 `0/1/I/O`——这码要被人手抄或转述，长得像的字符只会制造「明明是对的却说无效」。抄成小写、少个连字符、多个空格都能认出来。占码和建号在同一个事务里：用户名被占时码自动还回去，不会白烧。

### 用户管理（不用起 HTTP 服务）

忘记密码、或者容器里没有网页入口时，直接在跑服务的那台机器上改：

```bash
booksaver user list                          # 列出全部账号（含角色 / 状态 / 创建时间）
booksaver user add <用户名> --role admin      # 新建，密码交互式输入（不回显）
booksaver user passwd <用户名>                # 重置密码，交互式输入；改完旧 refresh token 全部吊销
booksaver user enable <用户名>                # 启用
booksaver user disable <用户名>               # 停用（已登录的会话下一次刷新即失效）
```

非交互用法（CI / 脚本）：

```bash
echo 'new-password' | booksaver user passwd admin --password-stdin
booksaver user add ops --password 'new-password' --role user
```

密码规则：8–128 字节；`passwd` 会在同一事务里把该用户的 refresh token 全部置为 revoked，避免旧会话继续续期。

## 设计与文档

- [产品文档](docs/产品文档.md) —— 定位、用户与场景、功能全景、M0–M5 路线图与验收口径
- [技术设计](docs/技术设计.md) —— 架构、数据模型、Legado 规则引擎、缓存与并发、网盘转存链路
- [UI 设计规范](docs/UI设计规范.md) —— 版式、色彩、组件与阅读器交互

docs 里是设计与决策记录，实现跑在文档前面时以代码为准。

## 目录结构

```
cmd/booksaver/         入口与子命令（serve / migrate / user / invite / tgsync / healthcheck）
internal/config/       环境变量装载与校验
internal/store/        SQLite 连接、迁移、用户/邀请码/书源/阅读数据仓储
internal/sched/        进程内定时器（现在只挂频道同步）
internal/auth/         argon2id 口令、JWT 签发校验
internal/api/          路由、中间件、统一响应、搜索编排、阅读接口、封面代理
internal/source/legado 书源解析、静态评级、规则引擎、四段抓取
internal/probe/        站点可达性探测
internal/web/          go:embed 前端产物
web/                   Vue 3 + Vite 前端
scripts/               开发期脚本：截图、书源统计
```

## 已实现的能力

- **书源导入**：支持单条对象或数组的 Legado 书源 JSON，三种入口（上传文件 / 填 URL / 直接贴文本），文件 ≤ 64MB、远程 ≤ 96MB。解析容错到字段级，单条坏数据不会拖垮整批。
- **静态评级**：导入时就把源分成 `l1`（纯选择器）/ `l2_js`（含 JS 规则，引擎会执行）/ `incomplete`（四段不全），不做无意义的网络请求。
- **可达性探测**：并发 12 探站点根地址，只取首字节，状态分为 ok / blocked / notfound / limited / http_error / timeout / unreachable。
- **规则引擎（L1）**：`@css` / `@xpath` / `@json` 三种前缀，`@text` `@href` `@src` `@html` 取值后缀，`||` 回退、`&&` 拼接、`##正则` 清洗（含第三段布尔 replaceFirst）、`!0`/`!-1` 下标；支持 POST 搜索、GBK 解码、相对地址补全、TLS 宽松与 https→http 降级。
- **JS 规则（L2）**：`@js:...`、`规则<js>...</js>`、`规则##{{表达式}}` 三种形态真跑，用 goja 每脚本一个独立 Runtime、3 秒硬中断；可用 `java.ajax/get/post`、`base64`、`md5`、`encodeURI`、`timeFormat`、`strToBytes`、`hex`、`log` 与 `result`/`key`/`page`/`baseUrl`/`book`/`src`/`cookie` 变量。脚本里的请求走引擎同一个 HTTP 客户端，**SSRF 守卫照样生效**。实测这套让原本标 `needs_js` 的一大批源（含靠脚本算签名、解混淆的站）真正可搜。
- **聚合搜索**：单次最多 24 条源、8 并发、单源 7s / 整体 12s，SSE 边出边推；跨源按「书名+作者」归一合并，前端按相关度重排。
- **规则体检**：用真实关键词（默认「诡秘之主」）批量试源，一次 8 条 / 8 并发 / 单源 8s，结果写回 `rule_status`（ok / empty / fail）与命中数；来源页因此能显示「真能搜出书」的源数，而不是只有「站点可达」。
- **单源调试**：`GET /api/v1/sources/{id}/debug?q=` 把一次搜索剖开——请求地址、HTTP 状态、响应字节数、原文预览（前 6000 字节）、`bookList` 命中节点数、解析出的书目，并用 `stage`（ok / parse_miss / empty / request_error）告诉你该改规则还是该换源。前端支持 `?debug=<id>` 深链，能把某条源的现场直接贴给别人看。
- **在线阅读**：搜索结果直接开读，目录与正文落 SQLite 缓存（实测 1454 章目录 762ms → 77ms、2358 字正文 833ms → 64ms）。阅读器是沉浸式全屏：字号 / 行距 / 纸白·米黄·夜间三套配色、常驻目录侧栏（可按章节名过滤）、上下章与 `←/→` 快捷键、切章与滚动自动记进度。
- **书架与进度**：按账号存书架与阅读进度，换台机器接着读；书架按最近阅读排序，直接「继续读」。
- **导出 TXT / EPUB**：阅读页点「导出」，任务化跑——立刻返回任务号、后台 6 并发抓章、进度每 900ms 落库，关掉弹窗也不影响。EPUB 带 EPUB3 nav + EPUB2 ncx 双目录（老阅读器也认），TXT 全角缩进适合直接丢网盘预览。实测 1454 章：首导 47s / 14.1MB，正文缓存后再导 EPUB 只要 1s。缺章会跳过并在结果里报「1452/1454 章」。
- **缺章缝合**：主源抓不下来的章，自动去同一本书的其他源按标题补——三级匹配（整串 / 去掉「第X章」前缀 / 前缀容忍推广后缀），只补进产物、不污染主源缓存。实测把一个源的 3 章改成坏链，另一源补齐 3 章，`remaining=0`。
- **目录/正文分页**：`nextTocUrl` / `nextContentUrl` 都支持，含 Legado 旧式定位前缀（`text.` / `class.` / `id.` / `tag.`）。库里 2302 条源中 517 条用目录分页、703 条用正文分页——不支持时只会抓第一页且不报错。实测笔趣阁8 的《诡秘之主》目录由 50 章变 1454 章。
- **坏章自动后跳**：首章是公告导致正文为空、或站点漏章 404 时，自动往后最多试 8 章，返回实际章节并在阅读器顶部提示；全失败时把每章原因列出来。
- **任务中心**：`/tasks` 一页看全部导出任务——分类筛选、实时进度、**共 1454 章 / 写入 1449 / 缝合 3 / 仍缺 2** 这样的明细、缺章标题可展开、下载、再导一次、删除（连文件一起清）。关页面不打断，有任务在跑才轮询。
- **Telegram 频道抓取**：登记公开频道名（`t.me/s/频道名`），点一下或 `booksaver tgsync` 就把最近的分享链接灌进分享库；只抓网页预览、不存任何凭据，私密频道/邀请链接抓不到（UI 上直说）。按 `last_post_id` 增量同步，重跑不会重复抽老帖；失败也落状态，页面能看到「上次为什么没成功」，并带上 t.me 的页面原文（「95 members, 2 online」「This channel can't be displayed…」）来区分是私有、被限制、还是名字写错。墙内需要 `BOOKSAVER_TG_PROXY`。设 `BOOKSAVER_TG_SYNC_INTERVAL=6h` 后服务自己定时抓，不必再配 crontab。
- **多用户与开号**：邀请码注册（`booksaver invite` 生成，登录页凭码注册）；邀请码一次性、可设有效期，占码和建号在一个事务里完成，用户名冲突会把码还回来。开放注册可用 `BOOKSAVER_ALLOW_REGISTER=true` 一把打开。
- **网盘分享库**：频道/群里转的夸克链接贴进「分享库」就变成了可搜索的源——搜索时和书源并联，书名对得上就合成一张卡：左边在线阅读，右边一键转存。导入支持每行 `书名 | 链接 | 提取码`、一行一个链接、或 JSON 数组，收不了的行会告诉你为什么。
- **网盘转存（夸克）**：绑定自己的夸克账号（Cookie AES-GCM 加密落库，接口只回昵称/容量，永不回传 Cookie），粘贴分享链接 + 提取码就能转存到指定目录（不存在自动建）。**转之前可以先预览分享里有什么，勾选要转的条目**，不再整包瞎转；分享列表会自动翻页（最多 500 条）。同账号请求串行 + 400–1100ms 抖动 + 日上限 20 次，宁可慢也不喂风控。`save` 之后会等夸克的任务真的跑完才报成功；失败按 Cookie 过期 / 需要提取码 / 分享失效 / 限流 / 空间不足 / 网络分别给不同提示。没有 Cookie 也能用 `BOOKSAVER_DRIVE_MOCK=1` 跑通整条链路（写 `data/mockdrive/`）。
- **导出件直接存网盘**：任务中心里导出完成的书，点「存网盘」选账号和目录就推到夸克，不经过「下载到桌面再拖进网页」。走的是和官方网页同一套分片上传（pre → hash → 每片现换 OSS 签名 → 合并 → finish），**内容已存在时命中秒传，一个字节都不传**。上传同样是任务，进度写进任务中心；同名文件的行为由夸克账号策略决定，目录不存在会自动建。
- **来源分流**：找书页结果按「全部源 / Legado 书源 / 网盘资源 / 电报频道」分成四个 tab，每个 tab 带条数、空的那类自动灰掉；切 tab 只做过滤不重新抓取，所以是瞬时的。某类没有结果时说清楚原因（比如「这本书只有书源，没有可转存的链接」），而不是留一片白。
- **按钮不给假希望**：来源只返回书名、没给书籍详情页地址时，「在线阅读」是灰的（鼠标停上去说明为什么灰）；同理只有网盘分享的卡也开不了读。搜索卡上只有一个「下载」按钮，点了先在弹窗里选 TXT / EPUB（顺带解释两者的差别：单文件纯文本 vs 带目录封面），确认就按 `(源, 书籍地址)` 直接建导出任务——不用先点进阅读页把目录跑一遍。
- **点了下载就真的到手**：选完格式后页面会盯着这一单：后台抓完章节，前端自动把文件推给浏览器，落到你的下载目录，回执写明「《诡秘之主》EPUB 已下载到本地」。中途显示「导出中 37%（512/1454 章），完成后自动下载」，不用自己守着任务中心再点一次；大书超过 20 分钟会提示转去任务中心。
- **重试有语义**：任务中心的「再导一次 / 再转存一次」不再由前端拼参数——`POST /jobs/{id}/retry` 让后端按原 payload 重建同类任务（导出重建抓章、转存重建分享转存）。早期版本对转存任务点了没反应，因为前端只认导出。上传任务不单独重试（文件名、大小、mime 都来自导出），从导出那一行点「存网盘」。
- **搜索有记忆**：首页「试试」上面多了一排「最近」——搜过的词记在浏览器本地（留最近 10 个，重复的自动提到最前），每个词带 ✕ 可单独删，也能一键清空。历史不落服务端，换浏览器就是新的一本账。
- **产物落在哪说的清**：导出任务完成后，那一行会明写文件名和它在服务器上的位置（`data/exports/诡秘之主.epub`）——「下载到本机」才把副本拉到你电脑的下载目录，不点就一直在服务器上。导出件按书名命名，不再出现 `job_22.epub` 这种内部编号；书源详情页规则失配留下的「未命名」会在下次从搜索页下单时被真实书名覆盖。
- **转存不会是「（分享已失效）」**：夸克对整包分享经常不回标题，任务行就改取转进去的第一个文件名，再不行用分享链接本身——成功的任务不该看起来像失败的。真失败由 `error` 字段说明原因。
- **「Cookie 失效」以账号接口为准，不由单次失败决定**：上传或转存被夸克拒一次，不再立刻把账号标成失效——后端先调一次账号接口复核，能读通说明 Cookie 还好（多半是会话抖动、风控或接口限制），任务行写真实原因（如 `SignatureDoesNotMatch`、`返回时间不一致异常`），账号状态保持正常；复核也读不通才算真失效。点「存网盘」时若账号被标着失效，也会现场复核一次，通过就放行并改回正常。修这条之前出现过「任务中心说失效、去网盘页体检又正常」的死循环：单次 401/403 被当成登录过期，连带 OSS 签名串的格式错误也被误报成 Cookie 过期。
- **存到目录可选（两处同一套）**：转存弹窗和任务中心的「存网盘」共用一个目录选择器：**默认空 = 网盘主目录**（不再替你预置一个还不存在的 `BookSaver/书名`），点「选择」直接列网盘真实结构（面包屑可点、进目录即选中、列表固定高度不跳）。路径支持多级（`BookSaver/诡秘之主/第一卷`），中间缺的层级转存时逐级创建——早期版本只认根目录下一层文件夹名，`BookSaver/书名` 会被当成一个名字里带斜杠的怪目录。
- **封面代理**：源站图片基本都有 Referer 防盗链，`/api/v1/img?u=` 用目标站自身作 Referer 取图，6h 内存缓存，挡掉内网地址（SSRF）。
- **三家网盘同一条链路**：夸克 / 百度 / 115 都实现了 `Check / Share / Save / ListDirs`（百度走 `bdstoken + sekey` 转存、115 走 `share/snap → share/receive`），同一个转存弹窗、同一套目录选择、同一套错误码。绑定时会把 Cookie 里该有的字段说清楚（百度要 `BDUSS`/`STOKEN`，115 要 `UID`/`CID`/`SEID`/`KID`），空 Cookie 的报错也按类型给。**百度/115 只用测试夹具验证过接口形状，还没在真实账号上跑通**；夸克是生产在用。上传（存网盘）目前只有夸克有，百度/115 会明说「暂不支持」。
- **搜索优先留能转的链接**：同一本书在频道里常同时挂「百度 | 夸克 | 阿里」，合并卡时按 `quark > baidu > 115 > 其他` 挑一条——以前是「夸克优先」，没有夸克时会留下一条阿里云盘链接，点转存只能撞墙。
- **书籍详情页**：`/book/:key` 把搜索那次的整本书摊开——封面、简介、全部来源（每个都能直接「读这本」）、网盘链接与提取码。数据存在浏览器本地（搜索结果本来就没有落库接口），换浏览器/清缓存会提示重新搜一次。
- **某章空了能换源读**：阅读器遇到正文为空或这一章抓不到时，多一个「换个源读这一章」——按书名找到同一本书的其它源，抓目录按章节名/章节序号对上同一章，原地切过去接着读，不用退回搜索页重新找。
- **目录倒序自动纠正**：有的站把最新章节排在最前，直接读会把「第 1 章」当成大结局。按章节名里的序号（`第12章` / `第十二节`）判断，整本递减就整体反转；`第3章 2002年的第一场雪` 这种标题不会被误判成 2002。
- **登出与静默续期**：access token 只有 15 分钟，另发 7 天 refresh；前端撞到 401 先拿 refresh 换新的再重放请求（并发 401 只刷一次），续不上才回登录页。导航栏「退出」会调 `/auth/logout` 并清掉本地三个 key。
- **电报附件也进搜索**：频道里直接挂 `epub/pdf/txt` 的帖子以前被当成空帖丢掉。现在会解析附件名（`诡秘之主 全集 精校.epub` → 书名），纯附件帖记成「频道附件」条目指回原帖；这类链接转存不了，卡片上的「转存网盘」按域名置灰，详情页给的是「打开频道原帖」。
- **PWA**：带 `manifest.webmanifest` + 极简 Service Worker，只缓存页面骨架和静态资源，`/api` 一律走网络（缓存带 token 的接口只会串数据）。可以「安装到桌面」，断网时能打开壳。
- **配额**：`BOOKSAVER_DAILY_EXPORT_LIMIT` / `BOOKSAVER_DAILY_TRANSFER_LIMIT` 按自然日限制每账号的导出、转存次数（0 = 不限），超了返回 429 并说明还剩多少；设置页账号列表直接显示每人今日用量与上限。


## 开发脚本

```bash
# 用本机 Chrome 的 CDP 截图（需先启动服务并拿到 token）
node scripts/shot.mjs http://127.0.0.1:8080 <token> ../ui/shots app-search.png app-reader.png app-shelf.png

# 统计一份书源 JSON 的规则构成（JS 占比、四段齐全率、重复站点数）
node scripts/analyze-sources.mjs ./testdata/legado-sample/b778fe6b.json
```

## 路线图

- **M0** 骨架：多用户登录、SQLite 迁移、搜索 SSE 通道、前端壳 ✅
- **M1** 书源引擎：导入与体检 ✅、L1 规则引擎 ✅、聚合搜索 ✅、规则体检与单源调试 ✅
- **M2** 阅读：目录/正文接口与缓存 ✅、沉浸式阅读器 v1 ✅、书架与进度 ✅、噪声规则库 ✅、PWA ✅
- **M3** 拿得走：TXT/EPUB 导出 ✅、缺章缝合 ✅、任务中心 ✅、夸克分享转存 ✅（含预览勾选、翻页、账号节流）、网盘分享库并入搜索 ✅、Telegram 频道抓取（公开预览页 + CLI + 增量游标 + 进程内定时）✅、邀请码注册 ✅、导出件直接存网盘（分片上传 + 秒传）✅
- **M4** 电报频道：频道索引 ✅、消息解析 ✅（公开预览页方案，见 `internal/tgsrc`）、频道内关键词搜索 ✅（`t.me/s/<channel>?q=`）、附件嗅探 ✅
- **M5** 兼容性扩展：Legado L2（JS 规则）✅、百度/115 网盘 ✅（待真实账号验证）、书籍详情页 ✅、refresh/logout ✅、配额 ✅、Docker 镜像与 Release 产物 ✅

## 免责声明

本项目只提供工具，不提供内容。使用者需要自行对自己配置的来源、抓取行为的合法性与版权合规负责。请遵守所在地法律与目标站点的服务条款。

## 许可

AGPL-3.0。修改后对外提供服务时，需要同样开放源代码。
