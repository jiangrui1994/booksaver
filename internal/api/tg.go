package api

// Telegram 频道抓取的管理接口。定位：给「网盘分享库」提供自动进料口。
//
// 只登记公开频道名，抓的是 t.me/s/<channel> 预览页，不需要 api_id/api_hash。
// 私密频道抓不到——这一条必须明确告知，不能让用户以为是自己配错了。

import (
	"context"
	"errors"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/booksaver/booksaver/internal/store"
	"github.com/booksaver/booksaver/internal/tgsrc"
	"github.com/booksaver/booksaver/internal/tgsync"
)

var tgChannelRe = regexp.MustCompile(`^[A-Za-z0-9_]{3,64}$`)

// normalizeChannel 把用户贴进来的各种写法归一成频道名：
// https://t.me/s/xxx、t.me/xxx、@xxx、xxx/ 都认。
func normalizeChannel(raw string) (string, string) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return "", "频道名为空"
	}
	for _, p := range []string{"https://", "http://"} {
		s = strings.TrimPrefix(s, p)
	}
	for _, p := range []string{"t.me/", "telegram.me/", "telegram.dog/"} {
		if strings.HasPrefix(strings.ToLower(s), p) {
			s = s[len(p):]
			break
		}
	}
	if strings.HasPrefix(strings.ToLower(s), "s/") {
		s = s[2:]
	}
	s = strings.TrimPrefix(s, "@")
	s = strings.Trim(s, "/ ")
	if i := strings.IndexAny(s, "?#"); i >= 0 {
		s = s[:i]
	}
	if strings.HasPrefix(s, "+") || strings.Contains(strings.ToLower(s), "joinchat") {
		return "", "这是邀请链接：网页预览只对公开频道开放，私密群/频道抓不到"
	}
	if !tgChannelRe.MatchString(s) {
		return "", "频道名不对：只能填公开频道的用户名（字母、数字、下划线，3–64 位）"
	}
	return s, ""
}

func (s *Server) tgRunner() (*tgsync.Runner, error) {
	c, err := tgsrc.Client(s.cfg.TGProxy, 25*time.Second)
	if err != nil {
		return nil, err
	}
	return &tgsync.Runner{St: s.st, Client: c, Base: s.cfg.TGBase}, nil
}

func tgChannelJSON(c store.TGChannel) map[string]any {
	out := map[string]any{
		"id":         c.ID,
		"channel":    c.Channel,
		"note":       c.Note,
		"enabled":    c.Enabled,
		"lastPostId": c.LastPostID,
		"lastStatus": c.LastStatus,
		"lastFound":  c.LastFound,
		"createdAt":  c.CreatedAt.Unix(),
	}
	if !c.LastSyncAt.IsZero() {
		out["lastSyncAt"] = c.LastSyncAt.Unix()
	}
	return out
}

func (s *Server) handleTGChannelList(w http.ResponseWriter, r *http.Request) {
	rows, err := s.st.ListTGChannels(r.Context())
	if err != nil {
		writeErr(w, r, http.StatusInternalServerError, "DB_ERROR", "读取频道列表失败")
		return
	}
	items := make([]map[string]any, 0, len(rows))
	for _, c := range rows {
		items = append(items, tgChannelJSON(c))
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"items": items,
		// 让前端能提示「有没有配代理」，这是墙内失败最常见的原因
		"base":            s.cfg.TGBase,
		"proxyConfigured": strings.TrimSpace(s.cfg.TGProxy) != "",
	})
}

func (s *Server) handleTGChannelAdd(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Channel string `json:"channel"`
		Note    string `json:"note"`
	}
	if err := decodeJSON(r, &in); err != nil {
		writeErr(w, r, http.StatusBadRequest, "BAD_REQUEST", "请求体格式错误")
		return
	}
	name, reason := normalizeChannel(in.Channel)
	if name == "" {
		writeErr(w, r, http.StatusBadRequest, "BAD_CHANNEL", reason)
		return
	}
	c, err := s.st.UpsertTGChannel(r.Context(), name, in.Note)
	if err != nil {
		writeErr(w, r, http.StatusInternalServerError, "DB_ERROR", "保存频道失败")
		return
	}
	writeJSON(w, http.StatusOK, tgChannelJSON(c))
}

func (s *Server) handleTGChannelDelete(w http.ResponseWriter, r *http.Request) {
	id, _ := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err := s.st.DeleteTGChannel(r.Context(), id); err != nil {
		writeErr(w, r, http.StatusNotFound, "NOT_FOUND", "这个频道不在列表里")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) handleTGSync(w http.ResponseWriter, r *http.Request) {
	id, _ := strconv.ParseInt(r.PathValue("id"), 10, 64)
	ch, err := s.st.TGChannelByID(r.Context(), id)
	if err != nil {
		writeErr(w, r, http.StatusNotFound, "NOT_FOUND", "这个频道不在列表里")
		return
	}
	pages, _ := strconv.Atoi(r.URL.Query().Get("pages"))
	if pages <= 0 {
		pages = 2
	}
	if pages > 5 {
		pages = 5
	}
	// full=1 忽略游标从头抓：抽取规则修好之后要靠它把老帖子捞回来
	full := r.URL.Query().Get("full") == "1" || r.URL.Query().Get("full") == "true"

	runner, err := s.tgRunner()
	if err != nil {
		writeErr(w, r, http.StatusBadRequest, "PROXY_INVALID", err.Error())
		return
	}
	// 抓外部站点，必须有上限：不能让一个卡住的请求把浏览器挂在那里
	ctx, cancel := context.WithTimeout(r.Context(), 60*time.Second)
	defer cancel()

	rep, err := runner.Channel(ctx, ch, pages, full)
	if err != nil {
		status, code := tgErrToHTTP(err)
		writeJSON(w, status, map[string]any{
			"error": map[string]any{"code": code, "message": err.Error()},
			"data":  rep,
		})
		return
	}
	writeJSON(w, http.StatusOK, rep)
}

func (s *Server) handleTGSyncAll(w http.ResponseWriter, r *http.Request) {
	pages, _ := strconv.Atoi(r.URL.Query().Get("pages"))
	if pages <= 0 {
		pages = 1
	}
	if pages > 3 {
		pages = 3
	}
	runner, err := s.tgRunner()
	if err != nil {
		writeErr(w, r, http.StatusBadRequest, "PROXY_INVALID", err.Error())
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 120*time.Second)
	defer cancel()

	reports := runner.All(ctx, pages)
	total := 0
	for _, rep := range reports {
		total += rep.Imported
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": reports, "imported": total})
}

// ---- 频道内关键词搜索（找书页每次搜索都会走这里）----

const (
	// 同一个「频道+关键词」在 TTL 内复用结果：用户连着敲字搜索时，
	// 不该把 t.me 打成限流。
	tgSearchCacheTTL   = 5 * time.Minute
	tgSearchPerChannel = 7 * time.Second
	tgSearchWorkers    = 4
)

type tgCacheItem struct {
	links []store.ShareLink
	at    time.Time
}

// tgCache 是进程内的搜索结果缓存。不落库：它只是「刚搜过这个关键词」的备忘录。
type tgCache struct {
	mu    sync.Mutex
	items map[string]tgCacheItem
}

func newTGCache() *tgCache {
	return &tgCache{items: make(map[string]tgCacheItem, 64)}
}

func (c *tgCache) get(k string) ([]store.ShareLink, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	it, ok := c.items[k]
	if !ok {
		return nil, false
	}
	if time.Since(it.at) > tgSearchCacheTTL {
		delete(c.items, k)
		return nil, false
	}
	return it.links, true
}

func (c *tgCache) put(k string, ls []store.ShareLink) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if len(c.items) > 512 { // 没有清理任务，超了就整表丢掉重建，简单
		c.items = make(map[string]tgCacheItem, 64)
	}
	c.items[k] = tgCacheItem{links: ls, at: time.Now()}
}

func tgSearchKey(channel, query string) string {
	return channel + "\x00" + strings.ToLower(strings.TrimSpace(query))
}

// tgSearchShares 在所有已启用频道里按关键词搜一遍，命中的分享入库后返回。
//
// 这是「在频道里搜书」的核心：t.me 的 ?q= 是服务端全文搜索，能命中很久以前的
// 老帖，所以不用先把整个频道抓下来。并发 4 个频道、单个频道 7s 超时，
// 任何一个频道失败都不影响其它频道。
func (s *Server) tgSearchShares(ctx context.Context, query string) []store.ShareLink {
	if s.tgCache == nil || strings.TrimSpace(query) == "" {
		return nil
	}
	runner, err := s.tgRunner()
	if err != nil {
		return nil
	}
	chans, err := s.st.EnabledTGChannels(ctx)
	if err != nil || len(chans) == 0 {
		return nil
	}

	var (
		mu   sync.Mutex
		seen = make(map[string]bool, 32)
		out  = make([]store.ShareLink, 0, 32)
		wg   sync.WaitGroup
	)
	add := func(ls []store.ShareLink) {
		mu.Lock()
		defer mu.Unlock()
		for _, l := range ls {
			if seen[l.URL] {
				continue
			}
			seen[l.URL] = true
			out = append(out, l)
		}
	}
	sem := make(chan struct{}, tgSearchWorkers)
	for _, ch := range chans {
		ch := ch
		if ls, ok := s.tgCache.get(tgSearchKey(ch.Channel, query)); ok {
			add(ls)
			continue
		}
		wg.Add(1)
		go func() {
			defer wg.Done()
			select {
			case sem <- struct{}{}:
			case <-ctx.Done():
				return
			}
			defer func() { <-sem }()
			sctx, cancel := context.WithTimeout(ctx, tgSearchPerChannel)
			defer cancel()
			_, links, err := runner.SearchChannel(sctx, ch, query, 1)
			if err != nil || len(links) == 0 {
				return
			}
			s.tgCache.put(tgSearchKey(ch.Channel, query), links)
			add(links)
		}()
	}
	wg.Wait()
	return out
}

// handleTGSearch 手动在频道里搜一次，返回逐频道结果 + 命中链接。
// 找书页自动走 tgSearchShares，这个接口主要用于排查「那个频道到底有没有这本书」。
func (s *Server) handleTGSearch(w http.ResponseWriter, r *http.Request) {
	q := strings.TrimSpace(r.URL.Query().Get("q"))
	if q == "" {
		writeErr(w, r, http.StatusBadRequest, "BAD_REQUEST", "缺少搜索关键词")
		return
	}
	if len([]rune(q)) > 60 {
		q = string([]rune(q)[:60])
	}
	pages, _ := strconv.Atoi(r.URL.Query().Get("pages"))
	if pages <= 0 {
		pages = 2
	}
	if pages > 5 {
		pages = 5
	}
	runner, err := s.tgRunner()
	if err != nil {
		writeErr(w, r, http.StatusBadRequest, "PROXY_INVALID", err.Error())
		return
	}
	chans, err := s.st.EnabledTGChannels(r.Context())
	if err != nil {
		writeErr(w, r, http.StatusInternalServerError, "DB_ERROR", "读取频道列表失败")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 30*time.Second)
	defer cancel()

	var (
		mu      sync.Mutex
		wg      sync.WaitGroup
		reports = make([]tgsync.Report, 0, len(chans))
		links   = make([]store.ShareLink, 0, 32)
		seen    = make(map[string]bool, 32)
	)
	sem := make(chan struct{}, tgSearchWorkers)
	for _, ch := range chans {
		ch := ch
		wg.Add(1)
		go func() {
			defer wg.Done()
			sem <- struct{}{}
			defer func() { <-sem }()
			rep, got, err := runner.SearchChannel(ctx, ch, q, pages)
			if err != nil {
				rep.Errors = append(rep.Errors, tgsync.Friendly(err))
			}
			mu.Lock()
			defer mu.Unlock()
			reports = append(reports, rep)
			for _, l := range got {
				if seen[l.URL] {
					continue
				}
				seen[l.URL] = true
				links = append(links, l)
			}
		}()
	}
	wg.Wait()
	writeJSON(w, http.StatusOK, map[string]any{
		"query": q,
		"items": reports,
		"links": links,
		"found": len(links),
	})
}

// tgErrToHTTP 把「用户能自救」和「得去改配置」的错误分开。
func tgErrToHTTP(err error) (int, string) {
	s := err.Error()
	switch {
	case errors.Is(err, tgsrc.ErrChannelNotFound):
		return http.StatusNotFound, "CHANNEL_UNAVAILABLE"
	case errors.Is(err, tgsrc.ErrNoPreview):
		return http.StatusBadRequest, "NO_PREVIEW"
	case strings.Contains(s, "连不上"), strings.Contains(s, "timeout"), strings.Contains(s, "proxyconnect"):
		return http.StatusBadGateway, "TG_UNREACHABLE"
	}
	return http.StatusInternalServerError, "SYNC_FAILED"
}
