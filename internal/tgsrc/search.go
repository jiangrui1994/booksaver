package tgsrc

// 频道内关键词搜索。
//
// t.me 的公开预览页自带搜索：`/s/<channel>?q=<关键词>` 由 Telegram 服务端过滤，
// 能命中几百条之前的老帖（实测 @BooksRealm 搜「亚特兰蒂斯」命中 4 条，
// 最早的一条是 id=1934，而频道最新 id 已经 9800+），并且支持 `?before=<id>`
// 继续往前翻。
//
// 这条能力决定了产品形态：不必把频道几万帖全抓下来再在本地搜，
// 用户在找书页搜索时，顺手在已登记的每个频道里搜一遍就够了。

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"

	"github.com/booksaver/booksaver/internal/sharelink"
)

// Search 在一个频道里按关键词搜索，抽出的链接结构与 Collect 一致。
//
// 与 Collect 的区别：这里「0 条结果」是正常结果（频道里确实没有这本书），
// 不返回 NoPreviewError；只有请求本身失败才算错误。
func Search(ctx context.Context, c *http.Client, base, channel, query string, pages int) (Result, error) {
	res := Result{Channel: strings.TrimPrefix(strings.TrimSpace(channel), "@")}
	query = strings.TrimSpace(query)
	if query == "" {
		return res, fmt.Errorf("搜索关键词为空")
	}
	if pages <= 0 {
		pages = 1
	}
	if pages > 5 {
		pages = 5
	}

	seen := make(map[string]bool, 32)
	before := int64(0)
	for page := 1; page <= pages; page++ {
		p, err := fetchSearchPage(ctx, c, base, res.Channel, query, before)
		if err != nil {
			if page == 1 {
				return res, err
			}
			res.Errors = append(res.Errors, fmt.Sprintf("第 %d 页失败：%v", page, err))
			break
		}
		if res.Title == "" {
			res.Title = p.Title
		}
		if len(p.Posts) == 0 {
			break // 没有命中，或搜索结果已经翻到底；这一页不算进 Pages
		}
		res.Pages++
		minID := int64(0)
		for _, post := range p.Posts {
			if post.ID > res.MaxID {
				res.MaxID = post.ID
			}
			if minID == 0 || post.ID < minID {
				minID = post.ID
			}
			res.Posts++
			note := fmt.Sprintf("TG @%s #%d", res.Channel, post.ID)
			textHits := sharelink.Extract(post.Text)
			titleHint := ""
			if len(textHits) > 0 {
				titleHint = textHits[0].Title
			}
			if titleHint == "" {
				titleHint = titleFromPostText(post.Text)
			}
			passHint := ""
			for _, f := range textHits {
				if passHint == "" {
					passHint = f.Passcode
				}
				addLink(&res, seen, f.URL, f.Passcode, f.Title, note)
			}
			for _, l := range post.URLs {
				code := l.Passcode
				if code == "" {
					code = passHint
				}
				addLink(&res, seen, l.URL, code, titleHint, note)
			}
		}
		if minID == 0 || minID == before {
			break
		}
		before = minID
	}
	return res, nil
}

// fetchSearchPage 拉一页搜索结果。before > 0 表示取比它更早的命中。
func fetchSearchPage(ctx context.Context, c *http.Client, base, channel, query string, before int64) (*Page, error) {
	if base == "" {
		base = DefaultBase
	}
	u := strings.TrimRight(base, "/") + "/s/" + url.PathEscape(channel) + "?q=" + url.QueryEscape(query)
	if before > 0 {
		u += "&before=" + strconv.FormatInt(before, 10)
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
		return nil, fmt.Errorf("频道搜索页返回 %d", resp.StatusCode)
	}
	return ParsePage(channel, io.LimitReader(resp.Body, maxPageBytes))
}
