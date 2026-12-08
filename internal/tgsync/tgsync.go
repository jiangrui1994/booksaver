// Package tgsync 把「抓频道」和「写进分享库」串起来。
//
// 单独成包的原因：网页抓取（tgsrc）、入库（store）、对外接口（api / CLI）
// 是三种东西，串起来的这段逻辑要被 HTTP 接口和 CLI 同时用，放在任何一边都别扭。
package tgsync

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"regexp"
	"strings"
	"time"

	"github.com/booksaver/booksaver/internal/store"
	"github.com/booksaver/booksaver/internal/tgsrc"
)

// Runner 是一次同步的执行器。Client 复用，别每次抓都新建连接池。
type Runner struct {
	St     *store.Store
	Client *http.Client
	Base   string
}

// Report 是一个频道的抓取结果，直接喂给前端和 CLI 打印。
type Report struct {
	Channel  string   `json:"channel"`
	Title    string   `json:"title"`
	Pages    int      `json:"pages"`
	Posts    int      `json:"posts"`
	Found    int      `json:"found"`
	Imported int      `json:"imported"`
	MaxID    int64    `json:"maxPostId"`
	Errors   []string `json:"errors,omitempty"`
}

// Channel 抓一个频道、写库、更新游标。
//
// full=true 表示忽略游标从头抓：游标是「抓到哪条了」的水位线，一旦某次
// 抽取逻辑出问题（比如链接藏在 <a href> 里、只抽纯文本抽到 0 条），水位线
// 却照样前进，后面的同步就会把这些帖子永久跳过。所以要留一条「重抓」的路。
//
// 失败也要落状态：页面上「上次同步：失败」比什么都不显示有用得多，
// 否则用户只会反复点按钮、看不出是网不通还是频道名错了。
func (r *Runner) Channel(ctx context.Context, ch store.TGChannel, pages int, full bool) (Report, error) {
	rep := Report{Channel: ch.Channel}
	since := ch.LastPostID
	if full {
		since = 0
	}
	res, err := tgsrc.Collect(ctx, r.Client, ch.Channel, tgsrc.Options{
		Base:    r.Base,
		Pages:   pages,
		SinceID: since,
	})
	rep.Title = res.Title
	rep.Pages = res.Pages
	rep.Posts = res.Posts
	rep.Found = len(res.Links)
	rep.MaxID = res.MaxID
	rep.Errors = res.Errors

	if err != nil {
		msg := Friendly(err)
		// 失败不动游标：这一页没抓成，帖子还没被处理过
		_ = r.St.MarkTGSync(ctx, ch.ID, ch.LastPostID, "error: "+msg, 0)
		return rep, fmt.Errorf("%s", msg)
	}

	if len(res.Links) > 0 {
		items := make([]store.ShareLink, 0, len(res.Links))
		for _, l := range res.Links {
			items = append(items, store.ShareLink{
				Title:     l.Title,
				URL:       l.URL,
				Passcode:  l.Passcode,
				DriveType: l.DriveType,
				Note:      l.Note,
				Origin:    store.OriginTG,
			})
		}
		n, err := r.St.UpsertShares(ctx, items)
		if err != nil {
			_ = r.St.MarkTGSync(ctx, ch.ID, ch.LastPostID, "error: 写入分享库失败", 0)
			return rep, fmt.Errorf("写入分享库失败：%w", err)
		}
		rep.Imported = n
	}

	status := "ok"
	if len(rep.Errors) > 0 {
		status = "ok: 部分页失败（" + rep.Errors[0] + "）"
	}
	// 抽到 0 条就别推进游标：宁可下次再抓一遍，也不能把这些帖子标成
	// 「已经处理过」。抽取规则修好之后，老帖子还能被捞回来。
	cursor := rep.MaxID
	if rep.Found == 0 && rep.Posts > 0 && !full {
		cursor = ch.LastPostID
	}
	if err := r.St.MarkTGSync(ctx, ch.ID, cursor, status, rep.Found); err != nil {
		return rep, err
	}
	return rep, nil
}

// SearchChannel 在一个频道里按关键词搜，命中的分享直接入库。
//
// 与 Channel 的区别：不读也不写 last_post_id。搜索是「临时查一次」，
// 不该把增量游标带偏；入库仍走 UpsertShares（按 URL 幂等），
// 所以搜过一次之后，本地分享库也能搜到这本书。
func (r *Runner) SearchChannel(ctx context.Context, ch store.TGChannel, query string, pages int) (Report, []store.ShareLink, error) {
	rep := Report{Channel: ch.Channel}
	res, err := tgsrc.Search(ctx, r.Client, r.Base, ch.Channel, query, pages)
	rep.Title = res.Title
	rep.Pages = res.Pages
	rep.Posts = res.Posts
	rep.Found = len(res.Links)
	rep.MaxID = res.MaxID
	rep.Errors = res.Errors
	if err != nil {
		return rep, nil, err
	}
	n, items, err := r.upsertLinks(ctx, res.Links)
	if err != nil {
		return rep, nil, err
	}
	rep.Imported = n
	return rep, items, nil
}

// upsertLinks 把抽到的链接写进分享库，返回「新插入条数」和完整条目。
// 完整条目要回给调用方：搜索结果卡片直接用它们，不必再查一遍库。
func (r *Runner) upsertLinks(ctx context.Context, links []tgsrc.Link) (int, []store.ShareLink, error) {
	if len(links) == 0 {
		return 0, nil, nil
	}
	items := make([]store.ShareLink, 0, len(links))
	for _, l := range links {
		items = append(items, store.ShareLink{
			Title:     l.Title,
			URL:       l.URL,
			Passcode:  l.Passcode,
			DriveType: l.DriveType,
			Note:      l.Note,
			Origin:    store.OriginTG,
		})
	}
	n, err := r.St.UpsertShares(ctx, items)
	if err != nil {
		return 0, nil, err
	}
	return n, items, nil
}

// All 按顺序跑所有启用的频道。刻意串行：这些请求都是打到同一个站点的，
// 并发只会更容易被限流，而同步晚几分钟没人介意。
func (r *Runner) All(ctx context.Context, pages int) []Report {
	chans, err := r.St.EnabledTGChannels(ctx)
	if err != nil {
		return []Report{{Channel: "-", Errors: []string{"读取频道列表失败：" + err.Error()}}}
	}
	out := make([]Report, 0, len(chans))
	for _, ch := range chans {
		rep, err := r.Channel(ctx, ch, pages, false)
		if err != nil {
			rep.Errors = append(rep.Errors, err.Error())
		}
		out = append(out, rep)
		select {
		case <-ctx.Done():
			return out
		case <-time.After(500 * time.Millisecond):
		}
	}
	return out
}

// Friendly 把底层错误翻成用户能动手的话，CLI 的 dry-run 也用它。
// 「dial tcp ...: i/o timeout」这种原文贴到页面上，用户只会以为程序坏了。
func Friendly(err error) string {
	s := err.Error()
	switch {
	case strings.Contains(s, "连不上"):
		return s + "（如果本机访问不了 t.me，请设置 BOOKSAVER_TG_PROXY 指向可用代理后重启）"
	case errors.Is(err, tgsrc.ErrNoPreview):
		return explainNoPreview(err)
	case strings.Contains(s, "频道不存在"):
		return "频道不存在或没有公开预览页：确认名字拼对了，且它是公开频道"
	}
	return s
}

// explainNoPreview 把「页面打不开或抓不到帖」这团模糊情况分开说：
// 受限频道、没有网页预览、只有图片视频，处理方式完全不同。
func explainNoPreview(err error) string {
	var ne *tgsrc.NoPreviewError
	if !errors.As(err, &ne) || (ne.Notice == "" && !ne.Bounced) {
		return "这个频道没有公开预览页：私密频道/邀请链接频道抓不到，只能在分享库里手工导入"
	}
	low := strings.ToLower(ne.Notice)
	if strings.Contains(low, "can't be displayed") || strings.Contains(low, "cannot be displayed") {
		return "频道被 Telegram 限制了网页展示（页面提示：" + ne.Notice + "）。这类频道网页端看不到内容，抓不了，只能把里面的分享链接手工贴进「分享库」。"
	}
	// 「If you have Telegram, you can contact @x right away」是 t.me 对
	// 不存在的用户名给的标准提示，和「频道存在但没开预览」要分开说。
	if strings.Contains(low, "if you have telegram") {
		return "t.me 上找不到这个频道（页面只有标准的「用 Telegram 联系」提示）：名字多半写错了，检查拼写，去掉 @ 和 https://t.me/ 前缀再试。"
	}
	// 落地页写着「95 members, 2 online」说明频道确实存在，只是没开放预览。
	if membersNotice.MatchString(ne.Notice) {
		return "频道是存在的（页面显示「" + ne.Notice + "」），但它没有开启公开网页预览，所以抓不到帖子：多半是私有群/频道，或管理员关掉了公开链接。这类只能把分享链接手工贴进「分享库」。"
	}
	if ne.Bounced {
		return "t.me 把 /s/" + ne.Channel + " 跳转到了频道主页，说明这个频道没有开启网页预览（" + bounceHint(ne.Notice) + "）。常见原因：私有频道或邀请链接、被封禁/限制展示、名字写错。私有频道只能把分享链接手工贴进「分享库」。"
	}
	return "这个频道抓不到带文字的帖子（页面提示：" + dash(ne.Notice) + "）。可能是频道里只有图片和视频，或最近这些帖子确实没有文字。"
}

// membersNotice 匹配 t.me 频道主页上那句「95 members, 2 online」。
var membersNotice = regexp.MustCompile(`^\d[\d,]*\s(member|subscriber)`)

// bounceHint 给被跳转的频道补一句人话：落地页往往只有一个 @handle，
// 直接当「页面提示」念出来（页面提示：@xxx）显得莫名其妙。
func bounceHint(notice string) string {
	if notice == "" {
		return "落地页没有任何内容"
	}
	if strings.HasPrefix(notice, "@") && !strings.Contains(notice, " ") {
		return "落地页只显示它自己 " + notice
	}
	return "页面提示：" + notice
}

func dash(s string) string {
	if s == "" {
		return "无"
	}
	return s
}
