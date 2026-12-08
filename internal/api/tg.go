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
