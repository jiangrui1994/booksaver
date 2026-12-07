// Package drive 是网盘转存的适配层。
//
// 目标很窄：把「一条分享链接」变成一个「自己账号里的目录」。
// 不做上传、不做列举（那两件事每家网盘差异太大，且夸克的上传协议一直在变），
// 只做 Check / Share / Save 三件事——正好覆盖「一键转存」。
package drive

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"net/url"
	"strings"
)

// Info 是账号体检结果：昵称、已用/总容量、会员类型。
type Info struct {
	Nickname string
	Used     int64
	Total    int64
	Member   string // NORMAL / SUPER_VIP / ...
}

// Item 是分享里的一个条目。
type Item struct {
	FID   string // 文件 fid
	Token string // share_fid_token，保存时必须一起带上
	Name  string
	Dir   bool
	Size  int64
}

// Share 是一次分享解析的结果。
type Share struct {
	PwdID string
	Title string
	Items []Item
	Total int
}

// Provider 是一个网盘账号的句柄。实现要保证：所有方法都可能返回带 Code 的 *Error。
type Provider interface {
	Type() string
	Check(ctx context.Context) (Info, error)
	Share(ctx context.Context, shareURL, passcode string) (Share, error)
	// Save 把 fids 保存到 toDir（空字符串代表网盘根目录），返回实际保存的条目数。
	Save(ctx context.Context, shareURL, passcode, toDir string, fids []string) (int, error)
}

// Error 带机器可读的 Code，前端据此给不同的引导文案，而不是一律「失败」。
type Error struct {
	Code string
	Msg  string
}

func (e *Error) Error() string { return e.Msg }

func errf(code, format string, args ...any) *Error {
	return &Error{Code: code, Msg: fmt.Sprintf(format, args...)}
}

// 常见错误码
const (
	CodeCookieExpired   = "COOKIE_EXPIRED"
	CodePasscodeNeeded  = "PASSCODE_REQUIRED"
	CodeShareInvalid    = "SHARE_INVALID"
	CodeRateLimited     = "RATE_LIMITED"
	CodeNetwork         = "NETWORK"
	CodeNotSupported    = "NOT_SUPPORTED"
	CodeQuotaExceeded   = "QUOTA_EXCEEDED"
	CodeUnknown         = "UNKNOWN"
)

// Options 是构造 provider 的开关。
type Options struct {
	// Mock 为 true 时用假网盘（本地跑通全链路、跑测试用），不会访问任何外网。
	Mock bool
}

// New 按网盘类型造一个 provider。cookie 是解密后的明文，只在内存里活这一次请求。
func New(driveType, cookie string, opts Options) (Provider, error) {
	switch strings.ToLower(strings.TrimSpace(driveType)) {
	case "quark":
		if opts.Mock {
			return newMock("quark"), nil
		}
		return newQuark(cookie), nil
	case "mock":
		return newMock("mock"), nil
	default:
		return nil, errf(CodeNotSupported, "暂不支持 %s，目前只有夸克", driveType)
	}
}

// PwdID 从分享链接里抠出夸克的 pwd_id：https://pan.quark.cn/s/1a2b3c → 1a2b3c
// 也接受直接粘 pwd_id 本身。别的网盘的链接要明确拒掉——否则会拿着百度链接
// 去请求夸克，报一个看不懂的错误。
func PwdID(shareURL string) (string, error) {
	u := strings.TrimSpace(shareURL)
	if u == "" {
		return "", errf(CodeShareInvalid, "分享链接为空")
	}
	if !strings.Contains(u, "://") {
		if isAlnum(u) {
			return u, nil
		}
		return "", errf(CodeShareInvalid, "看不懂这个 pwd_id")
	}
	parsed, err := url.Parse(u)
	if err != nil {
		return "", errf(CodeShareInvalid, "分享链接解析失败")
	}
	host := strings.ToLower(parsed.Hostname())
	if !strings.HasSuffix(host, "quark.cn") {
		return "", errf(CodeShareInvalid, "这不是夸克的链接（%s），目前只支持夸克", host)
	}
	if i := strings.Index(u, "/s/"); i >= 0 {
		rest := u[i+3:]
		for _, sep := range []string{"?", "#", "/"} {
			if j := strings.Index(rest, sep); j >= 0 {
				rest = rest[:j]
			}
		}
		if rest != "" && isAlnum(rest) {
			return rest, nil
		}
	}
	return "", errf(CodeShareInvalid, "看不懂这个分享链接，夸克的应该是 https://pan.quark.cn/s/xxxx")
}

func isAlnum(s string) bool {
	if s == "" {
		return false
	}
	for _, r := range s {
		if !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9') {
			return false
		}
	}
	return true
}

// CookieHash 只用于日志里区分「哪个 cookie 失效了」，别把 cookie 本身打到日志。
func CookieHash(cookie string) string {
	sum := sha256.Sum256([]byte(cookie))
	return hex.EncodeToString(sum[:6])
}
