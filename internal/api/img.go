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

	"github.com/booksaver/booksaver/internal/auth"
)

const (
	imgMaxBytes  = 3 << 20
	imgTTL       = 6 * time.Hour
	imgCacheKeys = 400
)

// 只放行真正的位图。以前是「image/ 前缀都过」，于是 image/svg+xml 也能从本站发出去：
// SVG 里可以带 <script>，等于同源下执行任意 JS、读得到 localStorage 里的 token。
var imgOKTypes = map[string]bool{
	"image/png":                true,
	"image/jpeg":               true,
	"image/jpg":                true,
	"image/gif":                true,
	"image/webp":               true,
	"image/bmp":                true,
	"image/avif":               true,
	"image/x-icon":             true,
	"image/vnd.microsoft.icon": true,
}

type imgEntry struct {
	data    []byte
	ctype   string
	expires time.Time
}

var imgCache = struct {
	sync.Mutex
	items map[string]*imgEntry
}{items: make(map[string]*imgEntry)}

// imgAuthorized 认两种凭证：Authorization 头，或 ?t= 里的 access token。
func (s *Server) imgAuthorized(r *http.Request) bool {
	raw := r.Header.Get("Authorization")
	if strings.HasPrefix(raw, "Bearer ") {
		if _, err := auth.ParseAccessToken(s.cfg.Secret, strings.TrimSpace(strings.TrimPrefix(raw, "Bearer "))); err == nil {
			return true
		}
	}
	if t := strings.TrimSpace(r.URL.Query().Get("t")); t != "" {
		if _, err := auth.ParseAccessToken(s.cfg.Secret, t); err == nil {
			return true
		}
	}
	return false
}

func (s *Server) handleImageProxy(w http.ResponseWriter, r *http.Request) {
	// 这个端口本来就只给已登录的人用，但代理功能一旦能被匿名调用，就是一个
	// 免费的公网图片代理（谁来都能借它刷别的站）。<img> 带不了 Bearer 头，
	// 所以额外接受 ?t=<access token>。
	if !s.imgAuthorized(r) {
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return
	}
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
	ctype := strings.ToLower(strings.TrimSpace(strings.Split(resp.Header.Get("Content-Type"), ";")[0]))
	if !imgOKTypes[ctype] {
		// 某些站会返回 text/html 的防盗链页，或者干脆回一个 SVG（可带脚本），都不当图片发出去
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
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Content-Disposition", `inline; filename="cover"`)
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
