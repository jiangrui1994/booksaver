// Package tgsrc 抓 Telegram 公开频道里流转的网盘分享。
//
// 为什么不接 MTProto：那需要 api_id/api_hash 和登录态，还得多养一个长连接进程，
// 一掉线就得重登，跟「自托管、docker compose up 就能跑」的定位冲突。公开频道的
// 网页预览页（t.me/s/<channel>）本来就把最近的帖子明文渲染出来了，够用且零凭据。
//
// 代价说清楚：只能抓公开频道；单个频道只保留最近若干页；私密群/邀请链接频道抓不到。
package tgsrc

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/andybalholm/cascadia"
	"golang.org/x/net/html"

	"github.com/booksaver/booksaver/internal/sharelink"
)

// DefaultBase 是频道预览页的根地址；测试和墙内代理场景可以换掉。
const DefaultBase = "https://t.me"

const defaultUA = "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 " +
	"(KHTML, like Gecko) Chrome/126.0.0.0 Safari/537.36"

// 单个页面最多读这么多，防止对面返回个巨型页面把内存吃掉
const maxPageBytes = 4 << 20

var (
	ErrChannelNotFound = errors.New("频道不存在或没有公开预览页")
	ErrNoPreview       = errors.New("这个频道看不到公开预览页")
)

// NoPreviewError 表示 /s/ 页面能打开，但拿不到任何带文字的帖子。
//
// 这条错误以前一律说成「私密频道」，其实至少四种情况都会走到这里：
// 频道真是私有的、频道被 Telegram 限制展示、频道里只发图片视频、
// 或者名字写错了拿到的是通用提示页。Notice 存页面上的原文，
// 让用户能从提示里自己判断是哪一种，而不是猜。
type NoPreviewError struct {
	Channel string
	Notice  string
	// Bounced 表示 /s/<name> 被 t.me 302 到了频道主页 —— 这类频道压根没有
	// 网页预览，和「预览页能开但帖子里没文字」是两回事。
	Bounced bool
}

func (e *NoPreviewError) Error() string {
	var b strings.Builder
	b.WriteString("看不到公开预览页")
	if e.Bounced {
		b.WriteString("（/s/ 被跳到频道主页）")
	}
	if e.Notice != "" {
		b.WriteString("（页面提示：" + e.Notice + "）")
	}
	return b.String()
}

// Is 让 errors.Is(err, ErrNoPreview) 继续成立，老的调用方不用改。
func (e *NoPreviewError) Is(target error) bool { return target == ErrNoPreview }

// Post 是频道里的一条消息。
type Post struct {
	Channel string
	ID      int64
	Date    time.Time
	Text    string
}

// Page 是一页（约 20 条）消息。
type Page struct {
	Channel string
	Title   string
	// Notice 是页面上能看到的提示原文。抓不到帖子时它往往就是原因
	// （「This channel can't be displayed…」「If you have Telegram…」）。
	Notice string
	Posts  []Post
}

// Link 是从帖子里抽出来的一条分享（还没入库）。
type Link struct {
	Title     string
	URL       string
	Passcode  string
	DriveType string
	Note      string
}

// Client 造一个带超时、可选代理的 HTTP 客户端。
// 墙内直连 t.me 会超时，这种情况只能挂代理：BOOKSAVER_TG_PROXY=http://127.0.0.1:7890。
func Client(proxy string, timeout time.Duration) (*http.Client, error) {
	if timeout <= 0 {
		timeout = 20 * time.Second
	}
	tr := http.DefaultTransport.(*http.Transport).Clone()
	tr.ResponseHeaderTimeout = timeout
	tr.TLSHandshakeTimeout = 10 * time.Second
	if strings.TrimSpace(proxy) != "" {
		pu, err := url.Parse(strings.TrimSpace(proxy))
		if err != nil {
			return nil, fmt.Errorf("代理地址不对: %w", err)
		}
		tr.Proxy = http.ProxyURL(pu)
	}
	return &http.Client{Timeout: timeout, Transport: tr}, nil
}

// FetchPage 拉一页帖子。before > 0 表示「取比这个 id 更早的」，用于往下翻。
func FetchPage(ctx context.Context, c *http.Client, base, channel string, before int64) (*Page, error) {
	channel = strings.TrimPrefix(strings.TrimSpace(channel), "@")
	if channel == "" {
		return nil, errors.New("频道名为空")
	}
	if base == "" {
		base = DefaultBase
	}
	u := strings.TrimRight(base, "/") + "/s/" + url.PathEscape(channel)
	if before > 0 {
		u += "?before=" + strconv.FormatInt(before, 10)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", defaultUA)
	req.Header.Set("Accept", "text/html,application/xhtml+xml")
	req.Header.Set("Accept-Language", "zh-CN,zh;q=0.9,en;q=0.8")

	resp, err := c.Do(req)
	if err != nil {
		return nil, fmt.Errorf("连不上 %s：%w", base, err)
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusNotFound {
		return nil, ErrChannelNotFound
	}
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("频道页返回 %d", resp.StatusCode)
	}
	p, err := ParsePage(channel, io.LimitReader(resp.Body, maxPageBytes))
	if err != nil {
		return nil, err
	}
	// t.me 对没有网页预览的频道会把 /s/<name> 302 到频道主页 /<name>，
	// http.Client 默认跟随重定向，最终地址是唯一还留着证据的地方。
	bounced := false
	if resp.Request != nil && resp.Request.URL != nil {
		final := strings.TrimRight(resp.Request.URL.Path, "/")
		preview := "/s/" + channel
		bounced = final != preview && !strings.HasPrefix(final, "/s/")
	}
	if len(p.Posts) == 0 {
		return p, &NoPreviewError{Channel: channel, Notice: p.Notice, Bounced: bounced}
	}
	return p, nil
}

var (
	selMessage   = cascadia.MustCompile(`.tgme_widget_message`)
	selText      = cascadia.MustCompile(`.tgme_widget_message_text`)
	selTitle     = cascadia.MustCompile(`.tgme_channel_info_header_title`)
	selNotice    = cascadia.MustCompile(`.tgme_page_description, .tgme_page_extra`)
	selTitleTag  = cascadia.MustCompile(`title`)
	selTime      = cascadia.MustCompile(`time`)
	selTimeBlock = cascadia.MustCompile(`.tgme_widget_message_date`)
)

// ParsePage 拆预览页的 HTML。只认结构，不认样式：t.me 改版最多把选择器换掉，
// 测试里带了一份真实结构的最小样本，改版时这里会先红。
func ParsePage(channel string, r io.Reader) (*Page, error) {
	doc, err := html.Parse(r)
	if err != nil {
		return nil, fmt.Errorf("频道页解析失败: %w", err)
	}
	p := &Page{Channel: channel}
	if n := cascadia.Query(doc, selTitle); n != nil {
		p.Title = strings.TrimSpace(textOf(n))
	}
	// 页面提示：受限/不存在时 t.me 会把原因写在 .tgme_page_description，
	// 再兜一层 <title>（「Telegram: Contact @xxx」），保证诊断信息不为空。
	if n := cascadia.Query(doc, selNotice); n != nil {
		p.Notice = truncate(strings.TrimSpace(textOf(n)), 140)
	}
	if p.Notice == "" {
		if n := cascadia.Query(doc, selTitleTag); n != nil {
			p.Notice = truncate(strings.TrimSpace(textOf(n)), 140)
		}
	}
	for _, m := range cascadia.QueryAll(doc, selMessage) {
		post := Post{Channel: channel}
		// data-post="channel/12345"
		if dp := attr(m, "data-post"); dp != "" {
			if i := strings.LastIndex(dp, "/"); i >= 0 {
				post.ID, _ = strconv.ParseInt(dp[i+1:], 10, 64)
			}
		}
		if n := cascadia.Query(m, selText); n != nil {
			post.Text = strings.TrimSpace(textOf(n))
		}
		if n := cascadia.Query(m, selTime); n != nil {
			if dt := attr(n, "datetime"); dt != "" {
				post.Date, _ = time.Parse(time.RFC3339, dt)
			}
		}
		// 服务号消息、纯图片帖没有文字，直接跳过
		if post.ID == 0 || post.Text == "" {
			continue
		}
		p.Posts = append(p.Posts, post)
	}
	return p, nil
}

// Options 控制抓取范围。
type Options struct {
	Base    string
	Pages   int   // 页数上限，默认 2
	SinceID int64 // 只取 id 更大的帖子（增量同步）
}

// Result 是一次抓取的结果。
type Result struct {
	Channel string
	Title   string
	Pages   int
	Posts   int
	Links   []Link
	MaxID   int64
	Errors  []string
}

// Collect 边翻页边抽链接。
//
// 翻页策略：t.me 支持 ?before=<id> 往更早翻，一页约 20 条。首屏就是最新，
// 所以增量同步只需要判断「这一页最小 id 已经 <= 上次同步到的 id 就停」。
func Collect(ctx context.Context, c *http.Client, channel string, opt Options) (Result, error) {
	res := Result{Channel: strings.TrimPrefix(strings.TrimSpace(channel), "@")}
	if opt.Pages <= 0 {
		opt.Pages = 2
	}
	if opt.Pages > 10 {
		opt.Pages = 10
	}
	seen := make(map[string]bool, 32)
	before := int64(0)
	lastMin := int64(0)

	for page := 1; page <= opt.Pages; page++ {
		p, err := FetchPage(ctx, c, opt.Base, res.Channel, before)
		if err != nil {
			// 第一页就失败说明频道根本抓不到，必须让调用方知道；
			// 往后翻到底（没有更早的帖子）是正常结束，不算错误
			if page == 1 {
				return res, err
			}
			if !errors.Is(err, ErrNoPreview) && !errors.Is(err, ErrChannelNotFound) {
				res.Errors = append(res.Errors, fmt.Sprintf("第 %d 页失败：%v", page, err))
			}
			break
		}
		res.Pages++
		if res.Title == "" {
			res.Title = p.Title
		}
		minID := int64(0)
		for _, post := range p.Posts {
			if post.ID > res.MaxID {
				res.MaxID = post.ID
			}
			if minID == 0 || post.ID < minID {
				minID = post.ID
			}
			if opt.SinceID > 0 && post.ID <= opt.SinceID {
				continue
			}
			res.Posts++
			for _, f := range sharelink.Extract(post.Text) {
				if seen[f.URL] {
					continue
				}
				seen[f.URL] = true
				title := f.Title
				if title == "" {
					title = sharelink.TitleFromURL(f.URL)
				}
				res.Links = append(res.Links, Link{
					Title:     title,
					URL:       f.URL,
					Passcode:  f.Passcode,
					DriveType: f.DriveType,
					Note:      fmt.Sprintf("TG @%s #%d", res.Channel, post.ID),
				})
			}
		}
		if minID == 0 {
			break
		}
		if opt.SinceID > 0 && minID <= opt.SinceID {
			break
		}
		// 对面没给更早的帖子（还是这一页），再翻就是死循环
		if minID == lastMin {
			break
		}
		lastMin = minID
		before = minID
	}
	return res, nil
}

// truncate 按字符截断，别把多字节的汉字切一半。
func truncate(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return strings.TrimSpace(string(r[:n])) + "…"
}

// textOf 把一段 HTML 的正文抽成纯文本，<br> 转成换行。
// 频道的排版几乎全靠 <br>，不转的话「链接」和「提取码」会粘成一行。
func textOf(n *html.Node) string {
	var b strings.Builder
	var walk func(*html.Node)
	walk = func(x *html.Node) {
		switch x.Type {
		case html.TextNode:
			b.WriteString(x.Data)
			return
		case html.ElementNode:
			switch x.Data {
			case "br":
				b.WriteString("\n")
				return
			case "script", "style":
				return
			}
		}
		for c := x.FirstChild; c != nil; c = c.NextSibling {
			walk(c)
		}
	}
	for c := n.FirstChild; c != nil; c = c.NextSibling {
		walk(c)
	}
	return b.String()
}

func attr(n *html.Node, key string) string {
	for _, a := range n.Attr {
		if a.Key == key {
			return a.Val
		}
	}
	return ""
}
