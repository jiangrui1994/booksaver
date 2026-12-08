package api

import (
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"github.com/booksaver/booksaver/internal/source/legado"
	"github.com/booksaver/booksaver/internal/store"
)

const (
	// 单次搜索最多并行跑多少条源。再多对结果增益很小，反而容易触发站点风控。
	searchMaxSources = 24
	searchWorkers    = 8
	searchPerSource  = 7 * time.Second
	searchBudget     = 12 * time.Second
)

// bookHit 是聚合后的一本书：同一本书在多个源出现时收拢成一条。
type bookHit struct {
	Key     string      `json:"key"`
	Title   string      `json:"title"`
	Author  string      `json:"author,omitempty"`
	Cover   string      `json:"cover,omitempty"`
	Intro   string      `json:"intro,omitempty"`
	Sources []sourceHit `json:"sources"`

	// 只有来自「网盘分享」类的源才带这两个字段：前端「转存网盘」按钮
	// 就是靠它决定能不能点。书源结果永远没有分享链接，所以按钮是灰的，
	// 而不是点开让用户自己去找链接。
	ShareURL string `json:"shareUrl,omitempty"`
	Passcode string `json:"passcode,omitempty"`
	// ShareOrigin 说明这条分享是手工贴的还是电报抓来的（tg / manual），
	// 找书页「网盘资源」和「电报频道」两个 tab 用它区分。
	ShareOrigin string `json:"shareOrigin,omitempty"`
}

type sourceHit struct {
	SourceID      int64  `json:"sourceId"` // 阅读入口需要它去取目录
	SourceName    string `json:"sourceName"`
	LatestChapter string `json:"latestChapter,omitempty"`
	BookURL       string `json:"bookUrl,omitempty"`
}

type sourceResult struct {
	id    int64
	name  string
	books []legado.BookItem
	err   error
}

// handleSearch 并发查询多个 L1 书源，边出边推：每有一个源返回就推一次 partial。
// 客户端断开或总预算耗尽都会立刻收尾，不会让请求挂死。
func (s *Server) handleSearch(w http.ResponseWriter, r *http.Request) {
	q := strings.TrimSpace(r.URL.Query().Get("q"))
	if q == "" {
		writeErr(w, r, http.StatusBadRequest, "BAD_REQUEST", "缺少搜索关键词")
		return
	}
	if len([]rune(q)) > 60 {
		q = string([]rune(q)[:60])
	}

	// t 决定这次搜哪条腿：all（默认，书源+分享）、legado（只跑书源）、
	// share（只查网盘分享库，本地索引秒回）、tg（只看电报抓来的分享）。
	// 前端二级 tab 直接用这个参数，避免「只想看网盘」还要等 24 个书源超时。
	mode := strings.ToLower(strings.TrimSpace(r.URL.Query().Get("t")))
	if mode == "" {
		mode = "all"
	}
	switch mode {
	case "all", "legado", "share", "tg":
	default:
		writeErr(w, r, http.StatusBadRequest, "BAD_REQUEST", "t 只能是 all / legado / share / tg")
		return
	}

	flusher, ok := w.(http.Flusher)
	if !ok {
		writeErr(w, r, http.StatusInternalServerError, "NO_STREAM", "当前连接不支持流式响应")
		return
	}

	h := w.Header()
	h.Set("Content-Type", "text/event-stream; charset=utf-8")
	h.Set("Cache-Control", "no-cache")
	h.Set("Connection", "keep-alive")
	h.Set("X-Accel-Buffering", "no")

	start := time.Now()
	ctx, cancel := context.WithTimeout(r.Context(), searchBudget)
	defer cancel()

	var sources []store.SearchSource
	if mode == "all" || mode == "legado" {
		var err error
		sources, err = s.st.SearchSources(r.Context(), searchMaxSources)
		if err != nil {
			writeEvent(w, "partial", map[string]any{"query": q, "stage": "error", "message": "读取书源失败"})
			writeEvent(w, "done", map[string]any{"query": q, "total": 0, "elapsedMs": time.Since(start).Milliseconds()})
			flusher.Flush()
			return
		}
	}

	// 网盘分享库是本地索引，没有网络开销：先查出来，结果可以立刻推给用户。
	var shares []store.ShareLink
	if mode == "all" || mode == "share" || mode == "tg" {
		shares, _ = s.st.SearchShares(r.Context(), q, 20)
		if mode == "tg" {
			kept := shares[:0]
			for _, sl := range shares {
				if sl.Origin == store.OriginTG {
					kept = append(kept, sl)
				}
			}
			shares = kept
		}
	}

	if len(sources) == 0 && len(shares) == 0 {
		hint := "还没有启用任何 L1 书源，先去「来源」里导入并启用。"
		if mode == "share" || mode == "tg" {
			hint = "分享库还是空的：去「分享库」页导入夸克链接，或在「来源」页登记公开电报频道后同步。"
		}
		writeEvent(w, "partial", map[string]any{"query": q, "stage": "no_adapter", "message": hint, "books": []any{}})
		writeEvent(w, "done", map[string]any{"query": q, "total": 0, "elapsedMs": time.Since(start).Milliseconds()})
		flusher.Flush()
		return
	}

	writeEvent(w, "partial", map[string]any{
		"query":   q,
		"stage":   "searching",
		"message": "正在并发查询来源…",
		"sources": len(sources),
		"shares":  len(shares),
		"mode":    mode,
	})
	flusher.Flush()

	engine := legado.NewEngine()
	results := make(chan sourceResult, len(sources))
	sem := make(chan struct{}, searchWorkers)

	for _, src := range sources {
		src := src
		go func() {
			sem <- struct{}{}
			defer func() { <-sem }()

			parsed, err := legado.ParseEntry(json.RawMessage(src.Config))
			if err != nil {
				results <- sourceResult{id: src.ID, name: src.Name, err: err}
				return
			}
			sctx, scancel := context.WithTimeout(ctx, searchPerSource)
			defer scancel()

			books, err := engine.Search(sctx, &parsed, q, 1)
			results <- sourceResult{id: src.ID, name: src.Name, books: books, err: err}
		}()
	}

	agg := make(map[string]*bookHit, 64)
	order := make([]string, 0, 64)
	// 同一本书在不同源，常出现「一个带作者、一个不填作者」（小站不抓作者字段），
	// 按 title|author 会拆成两张卡。这里按标题记一份卡索引，只有该标题下
	// 确实只有一张卡时才允许「空作者」并进去，避免把同名的不同书混在一起。
	titleKeys := make(map[string][]string, 64)
	answered := 0
	failed := 0
	logged := 0

	// 分享库命中的书先立成卡：这部分是本地索引，不用等书源。
	// 同一个 key 的书源结果稍后落到同一张卡上，就成了「又能读、又能转」。
	shareByTitle := make(map[string]string, len(shares))
	if len(shares) > 0 {
		seed := make([]*bookHit, 0, len(shares))
		for _, sl := range shares {
			key := normalizeName(sl.Title) + "|" + normalizeName(sl.Author)
			hit, ok := agg[key]
			if !ok {
				hit = &bookHit{Key: key, Title: sl.Title, Author: sl.Author}
				agg[key] = hit
				order = append(order, key)
				name := normalizeName(sl.Title)
				titleKeys[name] = append(titleKeys[name], key)
			}
			if hit.ShareURL == "" {
				hit.ShareURL, hit.Passcode = sl.URL, sl.Passcode
				hit.ShareOrigin = sl.Origin
			} else if hit.ShareOrigin != "tg" && sl.Origin == "tg" {
				// 同一本书有多个分享时优先用电报抓的那条：通常是较新的一批
				hit.ShareOrigin = "tg"
			}
			// 分享的标题通常带「全本+番外」这类后缀，作者也常空着。
			// 记一份「书名 → key」，书源结果按书名并进来，避免同一本书出两张卡。
			if t := normalizeName(sl.Title); t != "" {
				if _, dup := shareByTitle[t]; !dup {
					shareByTitle[t] = key
				}
			}
			dup := false
			for _, ex := range hit.Sources {
				if ex.SourceName == "网盘分享" {
					dup = true
					break
				}
			}
			if !dup {
				hit.Sources = append(hit.Sources, sourceHit{SourceName: "网盘分享"})
			}
			seed = append(seed, hit)
		}
		writeEvent(w, "partial", map[string]any{"query": q, "books": seed})
		flusher.Flush()
	}

	collect := func(res sourceResult) []*bookHit {
		if res.err != nil {
			failed++
			// 失败原因只记前几条，避免刷爆日志
			if logged < 5 {
				logged++
				slog.Debug("书源搜索失败", "source", res.name, "err", res.err)
			}
			return nil
		}
		if len(res.books) == 0 {
			return nil
		}
		answered++
		changed := make([]*bookHit, 0, len(res.books))
		for _, b := range res.books {
			key := bookKey(b)
			// 同名的卡如果只有几张，先试着按「作者相同 / 一方没作者」并进去：
			// 小站经常不填作者，会让同一本书拆成两张标题一样的卡。
			// 只有作者都明确且不同时，才各留一张。
			title := normalizeName(b.Name)
			if ks := titleKeys[title]; len(ks) > 0 {
				na := normalizeName(b.Author)
				for _, k := range ks {
					ex := agg[k]
					if ex == nil {
						continue
					}
					ea := normalizeName(ex.Author)
					if ea == "" || na == "" || ea == na {
						key = k
						break
					}
				}
			}
			// 书名能对上分享卡时，并进那张卡：左能读、右能转，一张卡说清楚。
			if sk, ok := shareByTitle[normalizeName(b.Name)]; ok {
				key = sk
			}
			hit, ok := agg[key]
			if !ok {
				hit = &bookHit{
					Key:    key,
					Title:  b.Name,
					Author: b.Author,
					Cover:  b.CoverURL,
					Intro:  b.Intro,
				}
				agg[key] = hit
				order = append(order, key)
				name := normalizeName(b.Name)
				titleKeys[name] = append(titleKeys[name], key)
			}
			if hit.Author == "" {
				hit.Author = b.Author
			}
			if hit.Cover == "" {
				hit.Cover = b.CoverURL
			}
			if hit.Intro == "" {
				hit.Intro = b.Intro
			}
			// 同一源重复出现（同名不同书）只记一次
			dup := false
			for _, ex := range hit.Sources {
				if ex.SourceName == res.name && ex.BookURL == b.BookURL {
					dup = true
					break
				}
			}
			if !dup {
				hit.Sources = append(hit.Sources, sourceHit{
					SourceID:      res.id,
					SourceName:    res.name,
					LatestChapter: b.LatestChapter,
					BookURL:       b.BookURL,
				})
			}
			changed = append(changed, hit)
		}
		return changed
	}

	flushBooks := func(books []*bookHit) {
		if len(books) == 0 {
			return
		}
		writeEvent(w, "partial", map[string]any{"query": q, "books": books})
		writeEvent(w, "source", map[string]any{"query": q, "stage": "answered", "answered": answered, "queue": len(sources)})
		flusher.Flush()
	}

	ticker := time.NewTicker(150 * time.Millisecond)
	defer ticker.Stop()

	var pending []*bookHit
	remaining := len(sources)
	for remaining > 0 {
		select {
		case <-ctx.Done():
			remaining = 0
		case res := <-results:
			remaining--
			pending = append(pending, collect(res)...)
		case <-ticker.C:
			flushBooks(pending)
			pending = nil
		}
	}
	flushBooks(pending)

	writeEvent(w, "done", map[string]any{
		"query":     q,
		"total":     len(order),
		"answered":  answered,
		"failed":    failed,
		"sources":   len(sources),
		"mode":      mode,
		"elapsedMs": time.Since(start).Milliseconds(),
	})
	flusher.Flush()
}

// bookKey 归一化书名 + 作者，用来跨源合并同一本书。
func bookKey(b legado.BookItem) string {
	title := normalizeName(b.Name)
	author := normalizeName(b.Author)
	return title + "|" + author
}

var nameReplacer = strings.NewReplacer(
	"《", "", "》", "", "「", "", "」", "", "【", "", "】", "",
	"（", "", "）", "", "(", "", ")", "", " ", "", "　", "",
	"·", "", "•", "", "-", "", "—", "", "_", "",
)

func normalizeName(s string) string {
	s = strings.TrimSpace(strings.ToLower(s))
	return nameReplacer.Replace(s)
}
