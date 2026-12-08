// Package probe 只回答一个问题：这个站现在还能不能连上。
// 它不判断「能不能搜到书」——那需要规则引擎跑一遍真实搜索，属于 /sources/{id}/debug 的活。
package probe

import (
	"context"
	"crypto/tls"
	"io"
	"net"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/booksaver/booksaver/internal/netguard"
)

// 探测结论
const (
	StatusOK          = "ok"          // 2xx/3xx
	StatusBlocked     = "blocked"     // 401/403，可能需要登录或 UA
	StatusNotFound    = "notfound"    // 404
	StatusLimited     = "limited"     // 429
	StatusHTTPError   = "http_error"  // 其他 4xx/5xx
	StatusTimeout     = "timeout"     // 超时
	StatusUnreachable = "unreachable" // DNS / 连接失败
)

// Target 是一个待探测的站点。
type Target struct {
	ID  int64
	URL string
}

// Result 是一次探测结论。
type Result struct {
	ID        int64
	Status    string
	LatencyMS int64
	Score     float64
	Detail    string
}

// DefaultTimeout 单站上限。站点慢是常态，3 秒会误判太多。
const DefaultTimeout = 8 * time.Second

// Run 并发探测，concurrency 上限 24，避免把出口带宽打满。
// guard 用来拦内网地址（书源是用户导入的，不能拿服务器当跳板）。
func Run(ctx context.Context, targets []Target, concurrency int, timeout time.Duration, guard *netguard.Guard) []Result {
	if concurrency <= 0 {
		concurrency = 12
	}
	if concurrency > 24 {
		concurrency = 24
	}
	if timeout <= 0 {
		timeout = DefaultTimeout
	}

	dialer := &net.Dialer{
		Timeout:   5 * time.Second,
		KeepAlive: 15 * time.Second,
	}
	if guard != nil {
		dialer.Control = guard.Control
	}

	client := &http.Client{
		Timeout: timeout,
		Transport: &http.Transport{
			Proxy:                 http.ProxyFromEnvironment,
			DialContext:           dialer.DialContext,
			TLSClientConfig:       &tls.Config{InsecureSkipVerify: true}, // 书源站点证书普遍不规范
			TLSHandshakeTimeout:   5 * time.Second,
			MaxIdleConns:          concurrency * 2,
			MaxIdleConnsPerHost:   2,
			ResponseHeaderTimeout: timeout,
		},
		// 关掉自动压缩，只发 Range 取首个字节
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) >= 5 {
				return http.ErrUseLastResponse
			}
			return nil
		},
	}

	results := make([]Result, 0, len(targets))
	var mu sync.Mutex
	sem := make(chan struct{}, concurrency)
	var wg sync.WaitGroup

	for _, t := range targets {
		select {
		case <-ctx.Done():
			wg.Wait()
			mu.Lock()
			defer mu.Unlock()
			return results
		default:
		}
		wg.Add(1)
		sem <- struct{}{}
		go func(t Target) {
			defer wg.Done()
			defer func() { <-sem }()
			r := one(ctx, client, t)
			mu.Lock()
			results = append(results, r)
			mu.Unlock()
		}(t)
	}
	wg.Wait()
	return results
}

func one(ctx context.Context, client *http.Client, t Target) Result {
	start := time.Now()
	res := Result{ID: t.ID}

	reqCtx, cancel := context.WithTimeout(ctx, client.Timeout)
	defer cancel()

	req, err := http.NewRequestWithContext(reqCtx, http.MethodGet, t.URL, nil)
	if err != nil {
		res.Status = StatusUnreachable
		res.Detail = "URL 非法"
		return res
	}
	req.Header.Set("User-Agent", "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/120.0 Safari/537.36")
	req.Header.Set("Accept", "text/html,application/xhtml+xml,*/*;q=0.8")
	req.Header.Set("Range", "bytes=0-1023")

	resp, err := client.Do(req)
	res.LatencyMS = time.Since(start).Milliseconds()

	if err != nil {
		switch {
		case isTimeout(err):
			res.Status = StatusTimeout
			res.Detail = "连接超时"
		default:
			res.Status = StatusUnreachable
			res.Detail = trimErr(err)
		}
		res.Score = 0
		return res
	}
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 2048))

	switch code := resp.StatusCode; {
	case code < 400:
		res.Status = StatusOK
		res.Score = 1.0
	case code == 401 || code == 403:
		res.Status = StatusBlocked
		res.Score = 0.4
		res.Detail = http.StatusText(code)
	case code == 404:
		res.Status = StatusNotFound
		res.Score = 0.2
		res.Detail = "首页 404"
	case code == 429:
		res.Status = StatusLimited
		res.Score = 0.3
		res.Detail = "被限流"
	default:
		res.Status = StatusHTTPError
		res.Score = 0.1
		res.Detail = http.StatusText(code)
	}
	return res
}

func isTimeout(err error) bool {
	if err == nil {
		return false
	}
	if ne, ok := err.(net.Error); ok && ne.Timeout() {
		return true
	}
	msg := strings.ToLower(err.Error())
	return strings.Contains(msg, "timeout") || strings.Contains(msg, "deadline exceeded")
}

func trimErr(err error) string {
	msg := strings.ReplaceAll(err.Error(), "\n", " ")
	if len(msg) > 120 {
		msg = msg[:120] + "…"
	}
	return msg
}
