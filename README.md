# 书仓 · BookSaver

**一个自己托管的小说搜索 + 阅读工具。** 把「Legado 书源」「网盘分享」「电报频道」三条来源合成一次搜索，搜到就能在线读，读完能导出 TXT / EPUB，或者一键转存到你自己的网盘。

![license](https://img.shields.io/badge/license-AGPL--3.0-blue)
![go](https://img.shields.io/badge/Go-1.26-00ADD8?logo=go&logoColor=white)
![vue](https://img.shields.io/badge/Vue-3-42b883?logo=vue.js&logoColor=white)
![release](https://img.shields.io/github/v/release/jiyueji/booksaver?color=green)

![找书页面](docs/screenshots/01-search.png)

---

## 目录

- [它能干什么](#它能干什么)
- [三分钟跑起来](#三分钟跑起来)
- [第一次进来，先做这四件事](#第一次进来先做这四件事)
- [界面速览](#界面速览)
- [配置项](#配置项)
- [常用命令](#常用命令)
- [数据在哪，怎么备份](#数据在哪怎么备份)
- [常见问题](#常见问题)
- [它不做什么](#它不做什么)
- [技术栈与目录结构](#技术栈与目录结构)
- [自己动手改](#自己动手改)
- [免责声明](#免责声明)
- [许可](#许可)

---

## 它能干什么

一次搜索，三个来源一起查，结果按「哪个来源有这本」摊开在同一张卡片上：

| 来源 | 是什么 | 怎么用 |
| --- | --- | --- |
| **Legado 书源** | 开源阅读 App 那套抓取规则 | 自己导入一份 JSON，在线直接读 |
| **网盘分享** | 别人分享在网盘上的电子书 | 粘分享链接进「分享库」，能预览、能转存 |
| **电报频道** | 公开频道里发的书籍分享 | 登记频道地址，点同步就自动抓链接 |

拿到一本书以后你能：

- **在线阅读** —— 字号、行距、纸张色可调，退出再进还在原来那一章、那个位置
- **下载** —— TXT 或 EPUB，直接落到浏览器下载目录
- **转存网盘** —— 绑定自己的夸克 / 百度 / 115 账号，选目录，一键存进去
- **多用户** —— 生成邀请码给朋友用，书架和阅读进度各自独立
- **PWA** —— 手机上「添加到主屏幕」，当个 App 用

---

## 三分钟跑起来

挑一种就行，三种方式效果一样。

### 方式一：Docker（推荐给服务器 / NAS）

已经装了 Docker 的话，两条命令：

```bash
docker run -d --name booksaver -p 8080:8080 \
  -v booksaver-data:/data \
  ghcr.io/jiyueji/booksaver:latest
```

然后浏览器打开 `http://localhost:8080`（在 NAS 上就换成那台机器的 IP）。

想用 compose 管，就把仓库里的 `docker-compose.yml` 和 `.env.example` 放到一个空目录，然后：

```bash
cp .env.example .env      # 不填也行，密钥会自动生成
docker compose up -d
```

> 数据放在 `booksaver-data` 这个卷里。用命名卷而不是 `./data` 目录，是因为容器里跑的是非 root 用户，直接挂本地目录在 Linux 上会写不进去（想改成 `./data`，先 `sudo chown -R 65532:65532 data`）。

### 方式二：Windows，下载就能跑

1. 去 [Releases](https://github.com/jiyueji/booksaver/releases) 下 `booksaver-windows-amd64.zip`
2. 解压到任意目录（别放 C 盘根目录，放 `D:\booksaver` 这种地方）
3. **双击 `booksaver.exe`**，会弹出黑色窗口，看到「书仓已启动」就别关它
4. 浏览器打开 `http://127.0.0.1:8080`

前端是嵌在 exe 里的，不需要另外装 Node、也不需要放 `web/dist`。数据库和密钥都在 exe 旁边的 `data` 文件夹。

想换端口：命令行里先 `set BOOKSAVER_ADDR=:9000`，再启动。

### 方式三：Linux / macOS

```bash
tar -xzf booksaver-linux-amd64.tar.gz     # macOS 换成 darwin-arm64 / darwin-amd64
chmod +x booksaver
./booksaver
```

然后打开 `http://127.0.0.1:8080`。ARM 设备（群晖、树莓派、Oracle 小机）下 `linux-arm64` 那个包。

想让它常驻，用 systemd：

```ini
[Unit]
Description=BookSaver
After=network.target

[Service]
WorkingDirectory=/opt/booksaver
ExecStart=/opt/booksaver/booksaver serve
Restart=always
User=booksaver

[Install]
WantedBy=multi-user.target
```

### 方式四：从源码跑（开发者）

```bash
git clone https://github.com/jiyueji/booksaver && cd booksaver
cd web && npm ci && npm run build && cd ..     # 前端产物会写到 internal/web/dist
go build -o bin/booksaver ./cmd/booksaver
./bin/booksaver serve
```

需要 Go 1.26+ 和 Node 22+。

---

## 第一次进来，先做这四件事

**第 1 步：设置管理员。** 首次打开页面会让你设账号密码，设完自动登录。也可以用环境变量 `BOOKSAVER_ADMIN_PASSWORD` 让程序启动时自动建好。

**第 2 步：导入书源。** 进「来源」页，三种方式任选：选一个 JSON 文件、填一个远程地址、或者直接把 JSON 文本贴进去。

> 这个仓库**只发引擎，不带书源清单** —— 书源是抓取规则和站点地址，分发它们等于替别人背书。你需要自己准备一份 Legado 书源 JSON（社区里有很多公开整理的合集，搜「legado 书源」就能找到）。
>
> 导入后按能力自动分级：纯选择器能跑的、含 JS 规则的、规则不完整的。点「规则体检」用真实关键词试一遍，只留能搜出书的那些——2000 多条源里挑出几十条健康的，日常就够用了。

**第 3 步：搜一本书。** 回「找书」页，输入书名。结果里会标出这本书有哪些来源、能转存到哪些网盘。

**第 4 步（可选）：绑网盘。** 想用「转存网盘」，去「网盘」页复制你自己账号的 Cookie 填进去（页面里有说明该复制哪几个字段）。只想读书的话这步可以跳过。

---

## 界面速览

**阅读器** —— 目录搜索、字号行距、纸张配色、章节内位置都会记住：

![阅读器](docs/screenshots/02-reader.png)

**来源管理** —— 导入、分级、体检、启用/禁用都在一页：

![来源管理](docs/screenshots/03-sources.png)

---

## 配置项

全部走环境变量，不写配置文件。常用的这几个：

| 变量 | 默认 | 说明 |
| --- | --- | --- |
| `BOOKSAVER_ADDR` | `:8080` | 监听地址，如 `:9000` 或 `127.0.0.1:8080` |
| `BOOKSAVER_DB` | `./data/booksaver.db` | SQLite 文件位置，首次启动自动建 |
| `BOOKSAVER_SECRET` | 空 | 签名与加密的主密钥，≥32 字节。**留空会自动生成到数据目录的 `.secret` 并复用** |
| `BOOKSAVER_ADMIN_USER` | `admin` | 初始管理员用户名 |
| `BOOKSAVER_ADMIN_PASSWORD` | 空 | 初始管理员密码，建好之后可以从环境里删掉 |
| `BOOKSAVER_ALLOW_REGISTER` | `false` | 是否允许公开注册；关掉时只能凭邀请码注册 |
| `BOOKSAVER_TG_PROXY` | 空 | 抓电报频道用的 HTTP 代理，如 `http://127.0.0.1:7890` |
| `BOOKSAVER_TG_SYNC_INTERVAL` | 空 | 自动同步频道的间隔，如 `6h`；不填只能手动点同步 |
| `BOOKSAVER_DAILY_EXPORT_LIMIT` | `0` | 每人每天能导出几次，`0` 为不限。开给别人用建议 20–30 |
| `BOOKSAVER_DAILY_TRANSFER_LIMIT` | `0` | 每人每天能转存几次，`0` 为不限。建议 10–20 |
| `BOOKSAVER_LOG_LEVEL` | `info` | `debug` / `info` / `warn` / `error` |
| `BOOKSAVER_WEB_DIR` | 空 | 想用磁盘上的前端（开发热更新）时指向 `web/dist`，生产走内嵌 |
| `BOOKSAVER_ALLOW_PRIVATE_SOURCES` | `false` | 允许书源访问内网地址。默认拦，防 SSRF，只在本机调试自建源时开 |

---

## 常用命令

```bash
booksaver serve          # 默认命令，直接跑就等这个
booksaver version        # 看版本
booksaver healthcheck    # 健康检查，返回码 0 表示正常
booksaver migrate        # 只跑数据库迁移
booksaver user           # 命令行管理账号（重置密码、改角色、停用）
booksaver invite         # 生成邀请码
booksaver tgsync         # 手动同步一次电报频道
```

给别人开号：设置页点「生成邀请码」，把地址和邀请码发过去就行。也可以命令行 `booksaver invite --days 7`。

---

## 数据在哪，怎么备份

| 内容 | 位置 |
| --- | --- |
| 数据库 | `data/booksaver.db`（Docker 里是 `/data/booksaver.db`） |
| 密钥 | `data/.secret` |
| 封面缓存、导出文件 | `data/` 下面 |

**备份就复制整个 `data` 目录。** 注意 `.secret` 千万别删：删了等于所有网盘 Cookie 解不开、所有人登录态失效。

---

## 常见问题

**打不开页面？** 先看那个黑色窗口/容器还活着没：`docker compose logs -f`。再确认 8080 没被别的程序占了。

**搜索很慢或者搜不出来？** 「找书」页右上角有个毫秒数，那是本机响应，不代表书源能抓。慢多半是源站本身慢或墙了，去「来源」页体检一下，把失效的关掉。

**转存提示 Cookie 已失效？** 重新登录网盘网页版，把新的 Cookie 复制进去。Cookie 有效期不长，过期是正常的。

**忘了管理员密码？** `booksaver user --help` 里有重置命令；实在不行就删掉 `data` 目录重来（数据会一起没）。

**导入书源提示不安全？** 默认不许书源访问内网地址（防 SSRF）。自建源在本机调试时设 `BOOKSAVER_ALLOW_PRIVATE_SOURCES=true`。

**手机能用吗？** 能。同一局域网下访问 `http://<电脑IP>:8080`，Safari/Chrome 里「添加到主屏幕」，就是个 App。

---

## 它不做什么

- **不带书源、不带书、不带分享链接。** 所有来源都是你自己配置的，仓库里一条都没有。
- **不绕过任何付费墙。** 只能抓公开可访问的内容。
- **不做同步网盘登录态到服务器。** Cookie 加密存在你自己的库里。
- **不是下载站的替代品。** 版权内容请支持正版。

---

## 技术栈与目录结构

Go 1.26 + Vue 3 + SQLite（纯 Go 驱动，无 CGO），前端 `embed` 进二进制，交付形态就是一个文件。

```
booksaver/
├── cmd/booksaver/        入口：serve / migrate / user / invite / tgsync
├── internal/
│   ├── api/              HTTP 接口（搜索 SSE、书架、任务、网盘、分享库）
│   ├── source/legado/    Legado 规则引擎（选择器 + JS 规则 + 分页）
│   ├── drive/            网盘驱动：夸克 / 百度 / 115
│   ├── sharelink/        从各种分享链接里认出平台和提取码
│   ├── tgsrc/ tgsync/    电报频道抓取与同步
│   ├── export/           TXT / EPUB 导出
│   ├── store/            数据访问 + 迁移
│   └── web/              内嵌前端产物
├── web/                  Vue 3 前端（Vite）
├── docs/                 产品文档、技术设计、UI 规范、快速开始
└── scripts/              本地启停、开机自启、冒烟测试
```

---

## 自己动手改

```bash
# 前端热更新（另开一个终端）
cd web && npm run dev

# 后端（把前端目录指给磁盘版）
BOOKSAVER_WEB_DIR=web/dist go run ./cmd/booksaver serve

# 全量测试
go test ./...

# 前端类型检查
cd web && npx vue-tsc --noEmit

# 冒烟（需要服务在跑）
node scripts/smoke.mjs
```

Windows 上有现成脚本：`scripts/run-local.ps1 -Build` 一键编前端 + 编后端 + 起服务，`scripts/stop-local.ps1` 停，`scripts/install-autostart.ps1` 装开机自启。

架构和取舍写在 [`docs/技术设计.md`](docs/技术设计.md)，产品视角在 [`docs/产品文档.md`](docs/产品文档.md)。

---

## 免责声明

本项目仅用于学习和技术研究。书源、网盘分享、电报频道里的内容均来自第三方，版权归各自作者所有，请支持正版。使用者需自行承担因使用本项目产生的任何责任。

---

## 许可

[AGPL-3.0](LICENSE)。修改后如果对外提供服务，需要开源你的修改。
