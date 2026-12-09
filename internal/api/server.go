package api

import (
	"context"
	"encoding/json"
	"errors"
	"io/fs"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"github.com/booksaver/booksaver/internal/auth"
	"github.com/booksaver/booksaver/internal/config"
	"github.com/booksaver/booksaver/internal/netguard"
	"github.com/booksaver/booksaver/internal/source/legado"
	"github.com/booksaver/booksaver/internal/store"
)

type Server struct {
	cfg   *config.Config
	st    *store.Store
	webFS fs.FS
	// 封面代理专用：不跟随重定向到奇怪的地方，超时也短一点
	imgClient *http.Client
	// netGuard 拦住书源/远程导入去访问内网（SSRF）。
	// 书源是用户导入的，任何能导入源的人都能把源指到 127.0.0.1:8080。
	netGuard *netguard.Guard
	// tgCache 是「频道内关键词搜索」的进程内缓存：找书页每搜一次就会
	// 到已登记的频道里现搜一遍，同一关键词短时间内不该重复打 t.me。
	tgCache *tgCache
	// 登录/注册限流：这两个接口一次要跑一遍 Argon2id，不设限就是一个现成的 CPU/内存炸弹
	loginIP   *rateWindow
	loginUser *rateWindow
}

func New(cfg *config.Config, st *store.Store, webFS fs.FS) *Server {
	guard := netguard.New(cfg.AllowPrivateSources)
	s := &Server{
		cfg:      cfg,
		st:       st,
		webFS:    webFS,
		netGuard: guard,
		tgCache:  newTGCache(),
		// 同一 IP 每分钟最多 10 次、同一账号每分钟最多 6 次登录尝试
		loginIP:   newRateWindow(time.Minute, 10),
		loginUser: newRateWindow(time.Minute, 6),
		imgClient: &http.Client{
			Timeout: 10 * time.Second,
			// 封面代理有 host 预检，但预检与真正连接之间仍有 DNS rebinding 窗口，
			// 这里再加一道拨号级守卫，两个都过才算放行。
			Transport: guard.Transport(false, 16),
			CheckRedirect: func(req *http.Request, via []*http.Request) error {
				if len(via) >= 3 {
					return http.ErrUseLastResponse
				}
				return nil
			},
		},
	}
	// 导出件不能只进不出：一个 400 章的书就是十几 MB，导几本就把盘吃掉。
	// 后台慢慢清，规则写在 gc.go 里。
	s.startExportGC()
	return s
}

// engine 造一个带 SSRF 守卫的书源引擎。所有抓取都必须经过这里，
// 不要在图省事的地方直接 legado.NewEngine()——那样守卫就被绕过了。
func (s *Server) engine() *legado.Engine {
	return legado.NewEngineWithGuard(s.netGuard)
}

func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", s.handleHealth)
	mux.HandleFunc("POST /api/v1/setup", s.handleSetup)
	mux.HandleFunc("POST /api/v1/auth/login", s.handleLogin)
	mux.HandleFunc("POST /api/v1/auth/refresh", s.handleRefresh)
	mux.Handle("POST /api/v1/auth/logout", s.requireAuth(http.HandlerFunc(s.handleLogout)))
	mux.HandleFunc("POST /api/v1/auth/register", s.handleRegister)
	mux.HandleFunc("GET /api/v1/auth/register/mode", s.handleRegisterMode)
	mux.Handle("POST /api/v1/invites", s.requireAdmin(s.handleInviteCreate))
	mux.Handle("GET /api/v1/invites", s.requireAdmin(s.handleInviteList))
	mux.Handle("DELETE /api/v1/invites/{id}", s.requireAdmin(s.handleInviteDelete))
	mux.Handle("GET /api/v1/me", s.requireAuth(http.HandlerFunc(s.handleMe)))
	mux.Handle("GET /api/v1/search", s.requireAuth(http.HandlerFunc(s.handleSearch)))

	// 阅读链路：目录 / 正文 / 书架 / 进度
	mux.Handle("GET /api/v1/sources/{id}/toc", s.requireAuth(http.HandlerFunc(s.handleTOC)))
	mux.Handle("GET /api/v1/sources/{id}/chapters/{idx}", s.requireAuth(http.HandlerFunc(s.handleChapter)))
	mux.Handle("GET /api/v1/shelf", s.requireAuth(http.HandlerFunc(s.handleShelfList)))
	mux.Handle("POST /api/v1/shelf", s.requireAuth(http.HandlerFunc(s.handleShelfAdd)))
	mux.Handle("DELETE /api/v1/shelf/{bookId}", s.requireAuth(http.HandlerFunc(s.handleShelfRemove)))
	// 封面代理不吃 Bearer 头（<img> 带不了请求头），只做图片转发，内网地址在 handler 里挡住
	mux.HandleFunc("GET /api/v1/img", s.handleImageProxy)
	mux.Handle("GET /api/v1/progress/{bookId}", s.requireAuth(http.HandlerFunc(s.handleProgressGet)))
	mux.Handle("PUT /api/v1/progress/{bookId}", s.requireAuth(http.HandlerFunc(s.handleProgressPut)))
	mux.Handle("POST /api/v1/exports", s.requireAuth(http.HandlerFunc(s.handleExportCreate)))
	mux.Handle("POST /api/v1/exports/from-source", s.requireAuth(http.HandlerFunc(s.handleExportFromSource)))
	mux.Handle("GET /api/v1/exports/{id}", s.requireAuth(http.HandlerFunc(s.handleExportGet)))
	mux.Handle("GET /api/v1/exports/{id}/file", s.requireAuth(http.HandlerFunc(s.handleExportDownload)))
	mux.Handle("POST /api/v1/exports/{id}/upload", s.requireAuth(http.HandlerFunc(s.handleExportUpload)))
	mux.Handle("GET /api/v1/uploads/{id}", s.requireAuth(http.HandlerFunc(s.handleUploadGet)))
	mux.Handle("GET /api/v1/jobs", s.requireAuth(http.HandlerFunc(s.handleJobsList)))
	mux.Handle("DELETE /api/v1/jobs/{id}", s.requireAuth(http.HandlerFunc(s.handleJobDelete)))
	mux.Handle("POST /api/v1/jobs/{id}/retry", s.requireAuth(http.HandlerFunc(s.handleJobRetry)))

	// 网盘：绑定账号、体检、转存（转存是任务化的，查进度走 /transfers/{id}）
	mux.Handle("POST /api/v1/drives", s.requireAuth(http.HandlerFunc(s.handleDriveBind)))
	mux.Handle("GET /api/v1/drives", s.requireAuth(http.HandlerFunc(s.handleDriveList)))
	mux.Handle("POST /api/v1/drives/{id}/check", s.requireAuth(http.HandlerFunc(s.handleDriveCheck)))
	mux.Handle("GET /api/v1/drives/{id}/dirs", s.requireAuth(http.HandlerFunc(s.handleDriveDirs)))
	mux.Handle("DELETE /api/v1/drives/{id}", s.requireAuth(http.HandlerFunc(s.handleDriveDelete)))
	mux.Handle("POST /api/v1/transfers", s.requireAuth(http.HandlerFunc(s.handleTransferCreate)))
	mux.Handle("POST /api/v1/transfers/preview", s.requireAuth(http.HandlerFunc(s.handleTransferPreview)))
	mux.Handle("GET /api/v1/transfers/{id}", s.requireAuth(http.HandlerFunc(s.handleTransferGet)))

	// 网盘分享库：搜索时和书源并联，给结果补 shareUrl。写操作只给管理员。
	mux.Handle("POST /api/v1/shares/import", s.requireAdmin(s.handleShareImport))
	mux.Handle("GET /api/v1/shares", s.requireAdmin(s.handleShareList))
	mux.Handle("DELETE /api/v1/shares/{id}", s.requireAdmin(s.handleShareDelete))
	mux.Handle("PATCH /api/v1/shares/{id}", s.requireAdmin(s.handleShareUpdate))

	// 用户管理：邀请码和账号都在「设置」页里，两件事同一种权限，不再拆两个页面。
	mux.Handle("GET /api/v1/users", s.requireAdmin(s.handleUserList))
	mux.Handle("PATCH /api/v1/users/{id}", s.requireAdmin(s.handleUserUpdate))
	mux.Handle("POST /api/v1/users/{id}/password", s.requireAdmin(s.handleUserResetPassword))
	mux.Handle("DELETE /api/v1/users/{id}", s.requireAdmin(s.handleUserDelete))

	// Telegram 频道抓取：给分享库自动进料。同步是同步执行的（最多翻 5 页），
	// 失败要立刻告诉用户是网络不通还是频道不对。
	mux.Handle("GET /api/v1/tg/channels", s.requireAdmin(s.handleTGChannelList))
	mux.Handle("POST /api/v1/tg/channels", s.requireAdmin(s.handleTGChannelAdd))
	mux.Handle("DELETE /api/v1/tg/channels/{id}", s.requireAdmin(s.handleTGChannelDelete))
	mux.Handle("POST /api/v1/tg/channels/{id}/sync", s.requireAdmin(s.handleTGSync))
	mux.Handle("POST /api/v1/tg/sync", s.requireAdmin(s.handleTGSyncAll))
	// 频道内关键词搜索：找书页会自动走这条路，这个接口用来手动排查
	mux.Handle("GET /api/v1/tg/search", s.requireAdmin(s.handleTGSearch))

	// 书源管理：仅管理员。导入会主动访问外部地址，不能开放给普通用户。
	mux.Handle("POST /api/v1/sources/import", s.requireAdmin(s.handleSourceImport))
	mux.Handle("GET /api/v1/sources", s.requireAdmin(s.handleSourceList))
	mux.Handle("GET /api/v1/sources/stats", s.requireAdmin(s.handleSourceStats))
	mux.Handle("POST /api/v1/sources/probe", s.requireAdmin(s.handleSourceProbe))
	mux.Handle("POST /api/v1/sources/check", s.requireAdmin(s.handleSourceCheck))
	mux.Handle("GET /api/v1/sources/{id}/debug", s.requireAdmin(s.handleSourceDebug))
	mux.Handle("PATCH /api/v1/sources/{id}", s.requireAdmin(s.handleSourceUpdate))
	mux.Handle("DELETE /api/v1/sources/{id}", s.requireAdmin(s.handleSourceDelete))

	mux.Handle("/", s.spaHandler())
	return withRecover(withRequestID(withLogging(mux)))
}

func (s *Server) handleHealth(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{"status": "ok", "time": time.Now().Unix()})
}

type credentials struct {
	Username string `json:"username"`
	Password string `json:"password"`
}

type authResult struct {
	Token        string `json:"token"`
	RefreshToken string `json:"refreshToken"`
	ExpiresAt    int64  `json:"expiresAt"`
	User         struct {
		ID       int64  `json:"id"`
		Username string `json:"username"`
		Role     string `json:"role"`
	} `json:"user"`
}

// handleSetup 仅在系统还没有任何用户时可用，用于首次初始化管理员。
func (s *Server) handleSetup(w http.ResponseWriter, r *http.Request) {
	n, err := s.st.CountUsers(r.Context())
	if err != nil {
		writeErr(w, r, http.StatusInternalServerError, "DB_ERROR", "读取用户失败")
		return
	}
	if n > 0 {
		writeErr(w, r, http.StatusConflict, "ALREADY_INITIALIZED", "系统已完成初始化")
		return
	}
	var in credentials
	if err := decodeJSON(r, &in); err != nil {
		writeErr(w, r, http.StatusBadRequest, "BAD_REQUEST", "请求体格式错误")
		return
	}
	in.Username = strings.TrimSpace(in.Username)
	if len(in.Username) < 3 || len(in.Password) < 8 {
		writeErr(w, r, http.StatusBadRequest, "WEAK_INPUT", "用户名至少 3 位，密码至少 8 位")
		return
	}
	hash, err := auth.HashPassword(in.Password)
	if err != nil {
		writeErr(w, r, http.StatusInternalServerError, "HASH_FAILED", "密码处理失败")
		return
	}
	u, err := s.st.CreateUser(r.Context(), in.Username, hash, "admin")
	if err != nil {
		writeErr(w, r, http.StatusInternalServerError, "DB_ERROR", "创建管理员失败")
		return
	}
	s.issue(w, r, u.ID, u.Username, u.Role, u.TokenVer)
}

func (s *Server) handleLogin(w http.ResponseWriter, r *http.Request) {
	var in credentials
	if err := decodeJSON(r, &in); err != nil {
		writeErr(w, r, http.StatusBadRequest, "BAD_REQUEST", "请求体格式错误")
		return
	}
	// 每次登录都要跑一遍 Argon2id，先按 IP 和账号各限一次频，别让人用登录接口当 CPU 炸弹
	ip := clientIP(r.RemoteAddr, r.Header.Get("X-Forwarded-For"))
	userKey := strings.ToLower(strings.TrimSpace(in.Username))
	now := time.Now()
	if !s.loginIP.allow("ip:"+ip, now) || !s.loginUser.allow("user:"+userKey, now) {
		writeErr(w, r, http.StatusTooManyRequests, "TOO_MANY_ATTEMPTS", "登录尝试太频繁，等一分钟再试")
		return
	}
	u, err := s.st.UserByUsername(r.Context(), strings.TrimSpace(in.Username))
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			writeErr(w, r, http.StatusUnauthorized, "BAD_CREDENTIALS", "用户名或密码错误")
			return
		}
		writeErr(w, r, http.StatusInternalServerError, "DB_ERROR", "读取用户失败")
		return
	}
	if u.Status != "active" || !auth.VerifyPassword(in.Password, u.PasswordHash) {
		writeErr(w, r, http.StatusUnauthorized, "BAD_CREDENTIALS", "用户名或密码错误")
		return
	}
	s.st.TouchLogin(r.Context(), u.ID)
	s.issue(w, r, u.ID, u.Username, u.Role, u.TokenVer)
}

func (s *Server) issue(w http.ResponseWriter, r *http.Request, uid int64, username, role string, ver int64) {
	token, exp, err := auth.IssueAccessToken(s.cfg.Secret, uid, username, role, ver)
	if err != nil {
		writeErr(w, r, http.StatusInternalServerError, "TOKEN_FAILED", "签发令牌失败")
		return
	}
	refresh, _, err := auth.IssueRefreshToken(s.cfg.Secret, uid, username, role, ver)
	if err != nil {
		writeErr(w, r, http.StatusInternalServerError, "TOKEN_FAILED", "签发令牌失败")
		return
	}
	var out authResult
	out.Token = token
	out.RefreshToken = refresh
	out.ExpiresAt = exp.Unix()
	out.User.ID = uid
	out.User.Username = username
	out.User.Role = role
	writeJSON(w, http.StatusOK, out)
}

// handleRefresh 用 refresh 换新的 access：前端 401 时静默续期，用户读着书不会被弹回登录页。
func (s *Server) handleRefresh(w http.ResponseWriter, r *http.Request) {
	var in struct {
		RefreshToken string `json:"refreshToken"`
	}
	if err := decodeJSON(r, &in); err != nil {
		writeErr(w, r, http.StatusBadRequest, "BAD_REQUEST", "请求体格式错误")
		return
	}
	claims, err := auth.ParseRefreshToken(s.cfg.Secret, strings.TrimSpace(in.RefreshToken))
	if err != nil {
		writeErr(w, r, http.StatusUnauthorized, "UNAUTHORIZED", "登录已过期，请重新登录")
		return
	}
	// 用户可能已被停用或删号，续期时必须复查，不能只信令牌
	u, err := s.st.UserByID(r.Context(), claims.UserID)
	if err != nil || u.Status != "active" {
		writeErr(w, r, http.StatusUnauthorized, "UNAUTHORIZED", "账号不可用，请重新登录")
		return
	}
	// 改密 / 停用 / 登出都会把版本号 +1：手上这张旧 refresh 不能再换出新 access
	if claims.Ver != u.TokenVer {
		writeErr(w, r, http.StatusUnauthorized, "UNAUTHORIZED", "登录已失效（密码或账号状态有变更），请重新登录")
		return
	}
	s.issue(w, r, u.ID, u.Username, u.Role, u.TokenVer)
}

// handleLogout 除了让前端清本地令牌，还要在服务端把版本号 +1：
// 不然"登出"只是本地删了 token，手里那张 refresh 还能续出新的 access。
func (s *Server) handleLogout(w http.ResponseWriter, r *http.Request) {
	claims := ClaimsFrom(r.Context())
	if claims != nil {
		if err := s.st.RevokeTokens(r.Context(), claims.UserID); err != nil {
			slog.Warn("撤销 refresh token 失败", "user", claims.UserID, "err", err)
		}
		slog.Info("用户已登出", "user", claims.UserID)
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) handleMe(w http.ResponseWriter, r *http.Request) {
	claims := ClaimsFrom(r.Context())
	if claims == nil {
		writeErr(w, r, http.StatusUnauthorized, "UNAUTHORIZED", "未登录")
		return
	}
	u, err := s.st.UserByID(r.Context(), claims.UserID)
	if err != nil {
		writeErr(w, r, http.StatusUnauthorized, "UNAUTHORIZED", "用户不存在")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"id":        u.ID,
		"username":  u.Username,
		"role":      u.Role,
		"createdAt": u.CreatedAt.Unix(),
	})
}

func writeEvent(w http.ResponseWriter, event string, payload any) {
	raw, err := json.Marshal(payload)
	if err != nil {
		return
	}
	_, _ = w.Write([]byte("event: " + event + "\n"))
	_, _ = w.Write([]byte("data: " + string(raw) + "\n\n"))
}

type ctxClaims string

const claimsKey ctxClaims = "claims"

func ClaimsFrom(ctx context.Context) *auth.Claims {
	if v, ok := ctx.Value(claimsKey).(*auth.Claims); ok {
		return v
	}
	return nil
}

func (s *Server) requireAdmin(next http.HandlerFunc) http.Handler {
	return s.requireAuth(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		claims := ClaimsFrom(r.Context())
		if claims == nil || claims.Role != "admin" {
			writeErr(w, r, http.StatusForbidden, "FORBIDDEN", "需要管理员权限")
			return
		}
		next(w, r)
	}))
}

func (s *Server) requireAuth(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw := r.Header.Get("Authorization")
		if !strings.HasPrefix(raw, "Bearer ") {
			writeErr(w, r, http.StatusUnauthorized, "UNAUTHORIZED", "缺少令牌")
			return
		}
		claims, err := auth.ParseAccessToken(s.cfg.Secret, strings.TrimSpace(strings.TrimPrefix(raw, "Bearer ")))
		if err != nil {
			writeErr(w, r, http.StatusUnauthorized, "TOKEN_INVALID", "令牌无效或已过期")
			return
		}
		next.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), claimsKey, claims)))
	})
}

func (s *Server) spaHandler() http.Handler {
	fileServer := http.FileServer(http.FS(s.webFS))
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		p := strings.TrimPrefix(r.URL.Path, "/")
		if p == "" {
			p = "index.html"
		}
		if _, err := fs.Stat(s.webFS, p); err != nil {
			// API 前缀永远不交给前端：否则前端 request() 拿到一整页 html（200），
			// JSON.parse 失败，报出来的错误跟真实原因完全不搭。
			if strings.HasPrefix(r.URL.Path, "/api/") {
				writeErr(w, r, http.StatusNotFound, "NOT_FOUND", "接口不存在")
				return
			}
			// 带扩展名的静态资源（图片/脚本/字体）找不到就真 404。
			// 回退成 index.html 会让浏览器拿到 text/html 200，加载失败的现场更难查。
			if name := p[strings.LastIndex(p, "/")+1:]; strings.Contains(name, ".") {
				http.NotFound(w, r)
				return
			}
			r.URL.Path = "/"
		} else {
			switch {
			case strings.HasSuffix(p, ".webmanifest"):
				// Go 内置 mime 表里没有 webmanifest，不显式给会变成 octet-stream，
				// 浏览器就不认这个 PWA 了
				w.Header().Set("Content-Type", "application/manifest+json")
			case p == "sw.js":
				// Service Worker 自己不能被长缓存，否则更新永远发不出去
				w.Header().Set("Cache-Control", "no-cache")
			}
		}
		fileServer.ServeHTTP(w, r)
	})
}
