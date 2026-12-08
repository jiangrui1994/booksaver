// Package tgsync 把「抓频道」和「写进分享库」串起来。
//
// 单独成包的原因：网页抓取（tgsrc）、入库（store）、对外接口（api / CLI）
// 是三种东西，串起来的这段逻辑要被 HTTP 接口和 CLI 同时用，放在任何一边都别扭。
package tgsync

import (
	"context"
	"fmt"
	"net/http"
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
// 失败也要落状态：页面上「上次同步：失败」比什么都不显示有用得多，
// 否则用户只会反复点按钮、看不出是网不通还是频道名错了。
func (r *Runner) Channel(ctx context.Context, ch store.TGChannel, pages int) (Report, error) {
	rep := Report{Channel: ch.Channel}
	res, err := tgsrc.Collect(ctx, r.Client, ch.Channel, tgsrc.Options{
		Base:    r.Base,
		Pages:   pages,
		SinceID: ch.LastPostID,
	})
	rep.Title = res.Title
	rep.Pages = res.Pages
	rep.Posts = res.Posts
	rep.Found = len(res.Links)
	rep.MaxID = res.MaxID
	rep.Errors = res.Errors

	if err != nil {
		msg := Friendly(err)
		_ = r.St.MarkTGSync(ctx, ch.ID, res.MaxID, "error: "+msg, 0)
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
			_ = r.St.MarkTGSync(ctx, ch.ID, res.MaxID, "error: 写入分享库失败", 0)
			return rep, fmt.Errorf("写入分享库失败：%w", err)
		}
		rep.Imported = n
	}

	status := "ok"
	if len(rep.Errors) > 0 {
		status = "ok: 部分页失败（" + rep.Errors[0] + "）"
	}
	if err := r.St.MarkTGSync(ctx, ch.ID, rep.MaxID, status, rep.Found); err != nil {
		return rep, err
	}
	return rep, nil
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
		rep, err := r.Channel(ctx, ch, pages)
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
	case strings.Contains(s, "频道不存在"):
		return "频道不存在或没有公开预览页：确认名字拼对了，且它是公开频道"
	case strings.Contains(s, "看不到公开预览页"):
		return "这个频道没有公开预览页：私密频道/邀请链接频道抓不到，只能在分享库里手工导入"
	}
	return s
}
