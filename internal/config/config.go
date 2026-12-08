package config

import (
	"fmt"
	"log/slog"
	"os"
	"strconv"
	"strings"
	"time"
)

// Config 全部来自环境变量，容器里无需配置文件。
type Config struct {
	Addr          string
	DBPath        string
	Secret        string
	AdminUser     string
	AdminPassword string
	AllowRegister bool
	LogLevel      string
	WebDir        string // 开发时从磁盘读前端；为空则用内嵌资源
	// DriveMock 打开后网盘转存走本地假实现：不连夸克、写文件到 data/mockdrive。
	// 用于跑通链路和演示，生产别开。
	DriveMock bool
	// TGBase 是 Telegram 频道预览页的根地址，默认 https://t.me。
	// 测试可以指向本地假站；镜像站也可以换。
	TGBase string
	// TGProxy 是抓 t.me 用的 HTTP 代理（如 http://127.0.0.1:7890）。
	// 墙内直连必然超时，这不是可选项，是地域前提。
	TGProxy string
	// TGInterval > 0 时服务进程自己定时抓频道（替代外部 crontab）。
	// 0 表示只在页面/CLI 手动触发。
	TGInterval time.Duration
	// AllowPrivateSources 允许书源/远程导入访问内网地址。
	// 默认 false：书源是用户导入的，别人可以往里塞 http://127.0.0.1:8080/admin 这类地址，
	// 服务端去抓就等于把内网暴露给任何能导入源的人。只有自托管抓自己局域网书源时才该打开。
	AllowPrivateSources bool
}

const devSecret = "dev-insecure-secret-change-me-32bytes!"

func Load() (*Config, error) {
	c := &Config{
		Addr:                env("BOOKSAVER_ADDR", ":8080"),
		DBPath:              env("BOOKSAVER_DB", "./data/booksaver.db"),
		Secret:              os.Getenv("BOOKSAVER_SECRET"),
		AdminUser:           env("BOOKSAVER_ADMIN_USER", "admin"),
		AdminPassword:       os.Getenv("BOOKSAVER_ADMIN_PASSWORD"),
		AllowRegister:       envBool("BOOKSAVER_ALLOW_REGISTER", false),
		LogLevel:            env("BOOKSAVER_LOG_LEVEL", "info"),
		WebDir:              os.Getenv("BOOKSAVER_WEB_DIR"),
		DriveMock:           envBool("BOOKSAVER_DRIVE_MOCK", false),
		TGBase:              env("BOOKSAVER_TG_BASE", "https://t.me"),
		TGProxy:             os.Getenv("BOOKSAVER_TG_PROXY"),
		TGInterval:          envDuration("BOOKSAVER_TG_SYNC_INTERVAL", 0),
		AllowPrivateSources: envBool("BOOKSAVER_ALLOW_PRIVATE_SOURCES", false),
	}
	if c.Secret == "" {
		c.Secret = devSecret
		slog.Warn("BOOKSAVER_SECRET 未设置，正在使用开发密钥；请勿用于生产环境")
	}
	if len(c.Secret) < 32 {
		return nil, fmt.Errorf("BOOKSAVER_SECRET 至少需要 32 字节，当前 %d", len(c.Secret))
	}
	return c, nil
}

func env(k, def string) string {
	if v := strings.TrimSpace(os.Getenv(k)); v != "" {
		return v
	}
	return def
}

func envBool(k string, def bool) bool {
	v := strings.TrimSpace(os.Getenv(k))
	if v == "" {
		return def
	}
	b, err := strconv.ParseBool(v)
	if err != nil {
		return def
	}
	return b
}

// envDuration 读时长配置，写成 30m / 6h / 1h30m 都行。
// 写错不当致命错误：日志提醒一句、按默认（通常是关闭）处理，服务照常起。
func envDuration(k string, def time.Duration) time.Duration {
	v := strings.TrimSpace(os.Getenv(k))
	if v == "" {
		return def
	}
	d, err := time.ParseDuration(v)
	if err != nil || d < 0 {
		slog.Warn("时长配置看不懂，已按默认处理", "key", k, "value", v)
		return def
	}
	return d
}
