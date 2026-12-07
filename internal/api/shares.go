package api

// 网盘分享库的导入接口。
//
// 为什么不直接去爬频道：Telegram 抓取需要 api_id/api_hash 和登录态，脏活应该
// 单独跑（后续做成 tg 抓取器把结果灌进同一张表）。这里只负责「把已经拿到的
// 链接变成可搜索的索引」，格式宽松一点：贴 JSON 数组也行，贴「标题 | 链接 | 码」
// 这种从频道里复制出来的行也行。

import (
	"encoding/json"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"

	"github.com/booksaver/booksaver/internal/store"
)

const shareImportMax = 5000

type shareIn struct {
	Title    string `json:"title"`
	Name     string `json:"name"`
	Author   string `json:"author"`
	URL      string `json:"url"`
	ShareURL string `json:"shareUrl"`
	Passcode string `json:"passcode"`
	Code     string `json:"code"`
	Size     string `json:"size"`
	Note     string `json:"note"`
}

type shareSkip struct {
	Line   int    `json:"line"`
	Reason string `json:"reason"`
	Raw    string `json:"raw"`
}

var quarkURLRe = regexp.MustCompile(`https?://pan\.quark\.cn/s/[A-Za-z0-9]+`)

// parseShareText 把各种贴法都啃下来，并且逐条给出「为什么没收」。
func parseShareText(text string) ([]store.ShareLink, []shareSkip) {
	text = strings.TrimSpace(text)
	if text == "" {
		return nil, nil
	}

	// 1) JSON：数组，或 {"items":[...]}
	if strings.HasPrefix(text, "[") || strings.HasPrefix(text, "{") {
		var raw []shareIn
		if strings.HasPrefix(text, "[") {
			if err := json.Unmarshal([]byte(text), &raw); err != nil {
				return nil, []shareSkip{{Line: 0, Reason: "JSON 解析失败：" + err.Error()}}
			}
		} else {
			var wrap struct {
				Items []shareIn `json:"items"`
			}
			if err := json.Unmarshal([]byte(text), &wrap); err != nil {
				return nil, []shareSkip{{Line: 0, Reason: "JSON 解析失败：" + err.Error()}}
			}
			raw = wrap.Items
		}
		out := make([]store.ShareLink, 0, len(raw))
		var skips []shareSkip
		for i, r := range raw {
			u := firstNonEmpty(r.URL, r.ShareURL)
			title := firstNonEmpty(r.Title, r.Name)
			if title == "" {
				title = titleFromShareURL(u)
			}
			sl, reason := makeShareLink(title, r.Author, u, firstNonEmpty(r.Passcode, r.Code), r.Size, r.Note)
			if reason != "" {
				skips = append(skips, shareSkip{Line: i + 1, Reason: reason, Raw: u})
				continue
			}
			out = append(out, sl)
		}
		return out, skips
	}

	// 2) 文本行：标题 | 链接 | 提取码
	var out []store.ShareLink
	var skips []shareSkip
	for i, line := range strings.Split(text, "\n") {
		line = strings.TrimSpace(strings.TrimSuffix(line, "\r"))
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		link := quarkURLRe.FindString(line)
		if link == "" {
			skips = append(skips, shareSkip{Line: i + 1, Reason: "这行里没有夸克分享链接", Raw: trimForErr(line)})
			continue
		}
		rest := strings.TrimSpace(strings.Replace(line, link, " ", 1))
		title, passcode := splitTitleCode(rest)
		if title == "" {
			title = titleFromShareURL(link)
		}
		sl, reason := makeShareLink(title, "", link, passcode, "", "")
		if reason != "" {
			skips = append(skips, shareSkip{Line: i + 1, Reason: reason, Raw: trimForErr(line)})
			continue
		}
		out = append(out, sl)
	}
	return out, skips
}

// splitTitleCode 从「书名 提取码 abcd」「书名 | abcd」这类残留里拆出标题和提取码。
func splitTitleCode(s string) (string, string) {
	s = strings.TrimSpace(s)
	if s == "" {
		return "", ""
	}
	// 先按分隔符切
	parts := strings.FieldsFunc(s, func(r rune) bool { return r == '|' || r == '\t' || r == '，' || r == ',' })
	clean := make([]string, 0, len(parts))
	for _, p := range parts {
		if p = strings.TrimSpace(p); p != "" {
			clean = append(clean, p)
		}
	}
	code := ""
	if n := len(clean); n > 1 {
		last := clean[n-1]
		if isPasscode(last) {
			code = last
			clean = clean[:n-1]
		}
	}
	// 「提取码 abcd」写在一起的情况
	title := strings.Join(clean, " ")
	if m := regexp.MustCompile(`(?:提取码|密码|提取碼)\s*[:：]?\s*([A-Za-z0-9]{4,8})`).FindStringSubmatch(title); m != nil {
		code = m[1]
		title = strings.TrimSpace(strings.Replace(title, m[0], "", 1))
	}
	return strings.TrimSpace(title), code
}

func isPasscode(s string) bool {
	if len(s) < 4 || len(s) > 8 {
		return false
	}
	for _, r := range s {
		if !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9') {
			return false
		}
	}
	return true
}

func makeShareLink(title, author, rawURL, passcode, sizeText, note string) (store.ShareLink, string) {
	u := strings.TrimSpace(rawURL)
	if u == "" {
		return store.ShareLink{}, "缺少分享链接"
	}
	parsed, err := url.Parse(u)
	if err != nil || parsed.Host == "" {
		return store.ShareLink{}, "链接格式不对"
	}
	host := strings.ToLower(parsed.Host)
	drive := ""
	switch {
	case strings.Contains(host, "quark.cn"):
		drive = "quark"
	case strings.Contains(host, "baidu.com"):
		drive = "baidu"
	case strings.Contains(host, "aliyundrive.com"), strings.Contains(host, "alipan.com"):
		drive = "aliyun"
	case strings.Contains(host, "115.com"):
		drive = "115"
	default:
		return store.ShareLink{}, "暂不支持这个网盘：" + host
	}
	if title == "" {
		title = "未命名分享"
	}
	return store.ShareLink{
		Title:     trimForErr(title),
		Author:    trimForErr(author),
		URL:       u,
		Passcode:  strings.TrimSpace(passcode),
		DriveType: drive,
		SizeText:  trimForErr(sizeText),
		Note:      trimForErr(note),
	}, ""
}

func titleFromShareURL(u string) string {
	if m := quarkURLRe.FindStringSubmatch(u); m != nil {
		id := strings.TrimPrefix(m[0], "https://pan.quark.cn/s/")
		id = strings.TrimPrefix(id, "http://pan.quark.cn/s/")
		if id != "" {
			return "分享 " + id
		}
	}
	return "未命名分享"
}

func trimForErr(s string) string {
	s = strings.TrimSpace(s)
	if len([]rune(s)) > 120 {
		return string([]rune(s)[:120]) + "…"
	}
	return s
}

func (s *Server) handleShareImport(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Text  string    `json:"text"`
		Items []shareIn `json:"items"`
	}
	if err := decodeJSON(r, &in); err != nil {
		writeErr(w, r, http.StatusBadRequest, "BAD_REQUEST", "请求体格式错误")
		return
	}
	text := in.Text
	if len(in.Items) > 0 {
		b, _ := json.Marshal(in.Items)
		text = string(b)
	}
	items, skips := parseShareText(text)
	if len(items) == 0 && len(skips) == 0 {
		writeErr(w, r, http.StatusBadRequest, "EMPTY", "没有可导入的内容")
		return
	}
	if len(items) > shareImportMax {
		items = items[:shareImportMax]
	}
	n, err := s.st.UpsertShares(r.Context(), items)
	if err != nil {
		writeErr(w, r, http.StatusInternalServerError, "DB_ERROR", "写入分享库失败")
		return
	}
	total, _ := s.st.CountShares(r.Context())
	writeJSON(w, http.StatusOK, map[string]any{
		"imported": n,
		"skipped":  len(skips),
		"errors":   skips,
		"total":    total,
	})
}

func (s *Server) handleShareList(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query().Get("q")
	limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
	rows, err := s.st.ListShares(r.Context(), q, limit)
	if err != nil {
		writeErr(w, r, http.StatusInternalServerError, "DB_ERROR", "读取分享库失败")
		return
	}
	total, _ := s.st.CountShares(r.Context())
	out := make([]map[string]any, 0, len(rows))
	for _, it := range rows {
		out = append(out, map[string]any{
			"id": it.ID, "title": it.Title, "author": it.Author, "url": it.URL,
			"passcode": it.Passcode, "driveType": it.DriveType, "size": it.SizeText,
			"note": it.Note, "createdAt": it.CreatedAt.Unix(),
		})
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": out, "total": total})
}

func (s *Server) handleShareDelete(w http.ResponseWriter, r *http.Request) {
	id, _ := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err := s.st.DeleteShare(r.Context(), id); err != nil {
		writeErr(w, r, http.StatusNotFound, "NOT_FOUND", "这条分享不存在")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}
