package tgsrc

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
)

// 这份 HTML 是照着 t.me/s/<channel> 的真实结构裁出来的最小样本：
// 外层 .tgme_widget_message_wrap、里层 data-post="频道/id"、正文 .tgme_widget_message_text。
// t.me 改版时这里会先红，比线上静默抽不到东西好。
const fixturePage = `<html><body>
<div class="tgme_channel_info_header_title"><span dir="auto">书虫频道</span></div>

<div class="tgme_widget_message_wrap js-widget_message_wrap">
  <div class="tgme_widget_message" data-post="bookworm/1024">
    <div class="tgme_widget_message_bubble">
      <div class="tgme_widget_message_text js-message_text" dir="auto">【今日更新】<br/>《诡秘之主》txt 全本+精校<br/>链接：https://pan.quark.cn/s/abc123def<br/>提取码：9x7b</div>
      <a class="tgme_widget_message_date" href="https://t.me/bookworm/1024"><time datetime="2026-12-01T10:00:00+00:00">Dec 1</time></a>
    </div>
  </div>
</div>

<div class="tgme_widget_message_wrap js-widget_message_wrap">
  <div class="tgme_widget_message" data-post="bookworm/1023">
    <div class="tgme_widget_message_bubble">
      <div class="tgme_widget_message_text js-message_text" dir="auto">两本一起：<br/>https://pan.quark.cn/s/aaa111?entry=share&amp;pwd=4k2m<br/>https://www.alipan.com/s/bbb222</div>
    </div>
  </div>
</div>

<div class="tgme_widget_message_wrap js-widget_message_wrap">
  <div class="tgme_widget_message" data-post="bookworm/1022">
    <div class="tgme_widget_message_bubble">
      <a class="tgme_widget_message_photo_wrap" href="https://t.me/bookworm/1022"></a>
    </div>
  </div>
</div>
</body></html>`

func TestParsePage(t *testing.T) {
	p, err := ParsePage("bookworm", strings.NewReader(fixturePage))
	if err != nil {
		t.Fatal(err)
	}
	if p.Title != "书虫频道" {
		t.Fatalf("频道名不对：%q", p.Title)
	}
	// 纯图片那条没有文字，应该被跳过
	if len(p.Posts) != 2 {
		t.Fatalf("应有 2 条有文字的帖子，实际 %d：%+v", len(p.Posts), p.Posts)
	}
	if p.Posts[0].ID != 1024 {
		t.Fatalf("id 解析不对：%d", p.Posts[0].ID)
	}
	if !strings.Contains(p.Posts[0].Text, "提取码") {
		t.Fatalf("正文没抽到：%q", p.Posts[0].Text)
	}
	// <br/> 必须变成换行，否则「链接」和「提取码」会粘成一行
	if !strings.Contains(p.Posts[0].Text, "\n") {
		t.Fatalf("<br/> 没转成换行：%q", p.Posts[0].Text)
	}
	if p.Posts[0].Date.IsZero() {
		t.Fatalf("时间没解析出来")
	}
}

func TestCollectWalksPages(t *testing.T) {
	// 第一页 3 条（id 1024..1022）；带 before 的请求返回更早的一页，然后到底
	var hits int
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits++
		if r.URL.Path != "/s/bookworm" {
			http.NotFound(w, r)
			return
		}
		before, _ := strconv.ParseInt(r.URL.Query().Get("before"), 10, 64)
		switch {
		case before == 0:
			_, _ = w.Write([]byte(fixturePage))
		case before > 1001 && before <= 1024:
			// 第二页：一条老帖子，带一条重复链接 + 一条新的
			_, _ = w.Write([]byte(`<html><body><div class="tgme_widget_message" data-post="bookworm/1001">
			<div class="tgme_widget_message_text">旧帖<br/>https://pan.quark.cn/s/abc123def<br/>https://pan.quark.cn/s/old999</div>
		</div></body></html>`))
		default:
			http.NotFound(w, r) // 到底了
		}
	}))
	defer srv.Close()

	c, err := Client("", 5e9)
	if err != nil {
		t.Fatal(err)
	}
	res, err := Collect(context.Background(), c, "@bookworm", Options{Base: srv.URL, Pages: 3})
	if err != nil {
		t.Fatal(err)
	}
	if res.Title != "书虫频道" {
		t.Fatalf("频道名不对：%q", res.Title)
	}
	if res.Pages != 2 {
		t.Fatalf("应翻 2 页，实际 %d", res.Pages)
	}
	// abc123def / aaa111 / bbb222 / old999，重复的那条要被吃掉
	if len(res.Links) != 4 {
		t.Fatalf("应有 4 条（跨页去重），实际 %d：%+v", len(res.Links), res.Links)
	}
	if res.MaxID != 1024 {
		t.Fatalf("MaxID 应为 1024，实际 %d", res.MaxID)
	}
	if res.Links[0].Note != "TG @bookworm #1024" {
		t.Fatalf("来源标记不对：%q", res.Links[0].Note)
	}
	if res.Links[0].Passcode != "9x7b" {
		t.Fatalf("提取码不对：%q", res.Links[0].Passcode)
	}
}

func TestCollectIncrementalStopsAtSeenID(t *testing.T) {
	var requests int
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests++
		_, _ = w.Write([]byte(fixturePage))
	}))
	defer srv.Close()

	c, _ := Client("", 5e9)
	// 上次同步到 1024，这一页最大也是 1024，没有新东西，只该请求一次
	res, err := Collect(context.Background(), c, "bookworm", Options{Base: srv.URL, Pages: 5, SinceID: 1024})
	if err != nil {
		t.Fatal(err)
	}
	if requests != 1 {
		t.Fatalf("没有新帖时不该继续翻页，实际请求 %d 次", requests)
	}
	if res.Posts != 0 || len(res.Links) != 0 {
		t.Fatalf("增量同步不该重复抽旧链接：%+v", res)
	}
}

func TestFetchPageChannelMissing(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.NotFound(w, r)
	}))
	defer srv.Close()
	c, _ := Client("", 5e9)
	if _, err := FetchPage(context.Background(), c, srv.URL, "nope", 0); err == nil {
		t.Fatal("404 应该报错")
	}
}

// t.me 对受限频道会返回 200，但页面上没有任何消息节点，只有一段说明文字。
// 这种情况以前一律报「私密频道」，用户没法判断到底是哪一类 —— 这里要求
// 错误把页面原文带出来。
const fixtureRestricted = `<html><head><title>Telegram: Contact @restricted</title></head><body>
<div class="tgme_page_description">This channel can&#39;t be displayed because it was used to spread pornographic content.</div>
</body></html>`

func TestParsePageKeepsNoticeWhenNoPosts(t *testing.T) {
	p, err := ParsePage("restricted", strings.NewReader(fixtureRestricted))
	if err != nil {
		t.Fatal(err)
	}
	if len(p.Posts) != 0 {
		t.Fatalf("受限页面不该解析出帖子：%+v", p.Posts)
	}
	if !strings.Contains(p.Notice, "can't be displayed") {
		t.Fatalf("页面提示没抽出来：%q", p.Notice)
	}
}

func TestFetchPageNoPreviewCarriesNotice(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(fixtureRestricted))
	}))
	defer srv.Close()
	c, _ := Client("", 5e9)
	_, err := FetchPage(context.Background(), c, srv.URL, "restricted", 0)
	if err == nil {
		t.Fatal("抓不到帖子时应该报错")
	}
	if !errors.Is(err, ErrNoPreview) {
		t.Fatalf("应该是 ErrNoPreview，实际 %v", err)
	}
	var ne *NoPreviewError
	if !errors.As(err, &ne) {
		t.Fatalf("应该是 *NoPreviewError，实际 %T", err)
	}
	if ne.Channel != "restricted" || !strings.Contains(ne.Notice, "can't be displayed") {
		t.Fatalf("错误里没带上频道或页面提示：%+v", ne)
	}
}

// t.me 对没有网页预览的频道会 302 到频道主页；client 跟随重定向后，
// 只有最终地址还能证明「这不是预览页」。真实环境里的私密频道就走这条。
func TestFetchPageBouncedToChannelPage(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("/s/bounced", func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "/bounced", http.StatusFound)
	})
	mux.HandleFunc("/bounced", func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`<html><head><title>Telegram: Contact @bounced</title></head><body></body></html>`))
	})
	srv := httptest.NewServer(mux)
	defer srv.Close()

	c, _ := Client("", 5e9)
	_, err := FetchPage(context.Background(), c, srv.URL, "bounced", 0)
	var ne *NoPreviewError
	if !errors.As(err, &ne) {
		t.Fatalf("应该是 *NoPreviewError，实际 %v", err)
	}
	if !ne.Bounced {
		t.Fatalf("被 302 到频道主页时应标记 Bounced：%+v", ne)
	}
	if ne.Notice != "Telegram: Contact @bounced" {
		t.Fatalf("没有从 <title> 兜底取提示：%q", ne.Notice)
	}
}
