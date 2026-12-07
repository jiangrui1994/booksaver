package api

import (
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"github.com/booksaver/booksaver/internal/source/legado"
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

	sources, err := s.st.SearchSources(r.Context(), searchMaxSources)
	if err != nil {
		writeEvent(w, "partial", map[string]any{"query": q, "stage": "error", "message": "读取书源失败"})
		writeEvent(w, "done", map[string]any{"query": q, "total": 0, "elapsedMs": time.Since(start).Milliseconds()})
		flusher.Flush()
		return
	}

	// 网盘分享库是本地索引，没有网络开销：先查出来，结果可以立刻推给用户。
	shares, _ := s.st.SearchShares(r.Context(), q, 20)
	if len(sources) == 0 && len(shares) == 0 {
		writeEvent(w, "partial", map[string]any{"query": q, "stage": "no_adapter", "books": []any{}})
		writeEvent(w, "done", map[string]any{"query": q, "total": 0, "elapsedMs": time.Since(start).Milliseconds()})
		flusher.Flush()
		return
	}

	writeEvent(w, "partial", map[string]any{
		"query":   q,
		"stage":   "searching",
		"message": "正在并发查询来源…",
		"sources": len(sources),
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
			}
			if hit.ShareURL == "" {
				hit.ShareURL, hit.Passcode = sl.URL, sl.Passcode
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
