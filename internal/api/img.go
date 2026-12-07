package api

// 封面代理：源站图片基本都有 Referer 防盗链，直连浏览器只会拿到 403。
// 这里用「目标站自己的地址」当 Referer 取图，带一点内存缓存，避免每张卡都打一次源站。
//
// 安全边界：只允许 http/https，明确拒绝内网/回环地址（SSRF），并限制体积。

import (
	"context"
	"crypto/sha1"
	"encoding/hex"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"
)

const (
	imgMaxBytes  = 3 << 20
	imgTTL       = 6 * time.Hour
	imgCacheKeys = 400
)

type imgEntry struct {
	data    []byte
	ctype   string
	expires time.Time
}

var imgCache = struct {
	sync.Mutex
	items map[string]*imgEntry
}{items: make(map[string]*imgEntry)}

func (s *Server) handleImageProxy(w http.ResponseWriter, r *http.Request) {
	raw := strings.TrimSpace(r.URL.Query().Get("u"))
	if raw == "" {
		http.Error(w, "missing u", http.StatusBadRequest)
		return
	}
	target, err := url.Parse(raw)
	if err != nil || (target.Scheme != "http" && target.Scheme != "https") || target.Host == "" {
		http.Error(w, "bad url", http.StatusBadRequest)
		return
	}
	if isPrivateHost(target.Hostname()) {
		http.Error(w, "forbidden host", http.StatusForbidden)
		return
	}

	key := hex.EncodeToString(sumSHA1(raw))
	imgCache.Lock()
	if e, ok := imgCache.items[key]; ok && time.Now().Before(e.expires) {
		imgCache.Unlock()
		w.Header().Set("Content-Type", e.ctype)
		w.Header().Set("Cache-Control", "public, max-age=86400")
		_, _ = w.Write(e.data)
		return
	}
	imgCache.Unlock()

	ctx, cancel := context.WithTimeout(r.Context(), 8*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, target.String(), nil)
	if err != nil {
		http.Error(w, "bad request", http.StatusBadRequest)
		return
	}
	req.Header.Set("User-Agent", "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/126.0.0.0 Safari/537.36")
	req.Header.Set("Referer", target.Scheme+"://"+target.Host+"/")
	req.Header.Set("Accept", "image/avif,image/webp,image/*,*/*;q=0.8")

	resp, err := s.imgClient.Do(req)
	if err != nil {
		http.Error(w, "fetch failed", http.StatusBadGateway)
		return
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		http.Error(w, "upstream "+resp.Status, http.StatusBadGateway)
		return
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, imgMaxBytes))
	if err != nil || len(data) == 0 {
		http.Error(w, "empty image", http.StatusBadGateway)
		return
	}
	ctype := resp.Header.Get("Content-Type")
	if !strings.HasPrefix(ctype, "image/") {
		// 某些站会返回 text/html 的防盗链页，别把它当图片发出去
		http.Error(w, "not an image", http.StatusBadGateway)
		return
	}

	imgCache.Lock()
	if len(imgCache.items) >= imgCacheKeys {
		imgCache.items = make(map[string]*imgEntry, imgCacheKeys)
	}
	imgCache.items[key] = &imgEntry{data: data, ctype: ctype, expires: time.Now().Add(imgTTL)}
	imgCache.Unlock()

	w.Header().Set("Content-Type", ctype)
	w.Header().Set("Cache-Control", "public, max-age=86400")
	_, _ = w.Write(data)
}

func sumSHA1(s string) []byte {
	h := sha1.Sum([]byte(s))
	return h[:]
}

func isPrivateHost(host string) bool {
	if host == "" || host == "localhost" {
		return true
	}
	ips, err := net.LookupIP(host)
	if err != nil {
		return false // 解析不了就交给下游报错，不在这里拦
	}
	for _, ip := range ips {
		if ip.IsLoopback() || ip.IsPrivate() || ip.IsLinkLocalUnicast() || ip.IsUnspecified() {
			return true
		}
	}
	return false
}
