package config

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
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
	// DailyExportLimit / DailyTransferLimit 是每账号每天能发起的导出、转存次数上限。
	// 0 表示不限（单机自用场景没必要设）；开给别人用（多用户/邀请注册）时
	// 三五个号一起导 10 万章的书，机器和源站都扛不住。
	DailyExportLimit   int
	DailyTransferLimit int
}

const devSecret = "dev-insecure-secret-change-me-32bytes!" // 恰好 36 字节，过长度校验

// loadOrCreateSecret 读写 <数据库目录>/.secret：有就沿用，没有就生成一个 32 字节的。
// 一条密钥要同时喂给 JWT 和网盘 Cookie 加密，丢了等于所有绑定作废。
func loadOrCreateSecret(dbPath string) (string, string, error) {
	dir := filepath.Dir(dbPath)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", "", err
	}
	path := filepath.Join(dir, ".secret")
	if b, err := os.ReadFile(path); err == nil {
		if s := strings.TrimSpace(string(b)); len(s) >= 32 {
			return s, path, nil
		}
		// 文件存在但太短（人手工写过），重新生成会废掉旧 Cookie，这里直接报错更安全
		return "", path, fmt.Errorf("%s 里的密钥不足 32 字节，请补足或删掉让程序重新生成", path)
	} else if !errors.Is(err, fs.ErrNotExist) {
		return "", path, err
	}
	buf := make([]byte, 32)
	if _, err := rand.Read(buf); err != nil {
		return "", path, err
	}
	s := hex.EncodeToString(buf)
	if err := os.WriteFile(path, []byte(s+"\n"), 0o600); err != nil {
		return "", path, err
	}
	return s, path, nil
}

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
		DailyExportLimit:    envInt("BOOKSAVER_DAILY_EXPORT_LIMIT", 0),
		DailyTransferLimit:  envInt("BOOKSAVER_DAILY_TRANSFER_LIMIT", 0),
	}
	if c.Secret == "" {
		// 没设环境变量时，把密钥落在数据库同目录的 .secret 里，而不是每次随机生成：
		// 随机生成意味着进程一重启，所有网盘 Cookie 都解不开、所有 token 全失效。
		// 直接双击二进制跑的用户最容易踩这个坑。
		if s, path, err := loadOrCreateSecret(c.DBPath); err == nil {
			c.Secret = s
			slog.Info("BOOKSAVER_SECRET 未设置，已复用数据目录下的密钥文件", "path", path)
		} else {
			c.Secret = devSecret
			slog.Warn("BOOKSAVER_SECRET 未设置且密钥文件不可写，正在使用开发密钥；请勿用于生产环境", "err", err)
		}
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

// envInt 读整数配置（次数上限用）。写错按 0 处理（0 = 不限），不阻塞启动。
func envInt(k string, def int) int {
	v := strings.TrimSpace(os.Getenv(k))
	if v == "" {
		return def
	}
	n, err := strconv.Atoi(v)
	if err != nil || n < 0 {
		slog.Warn("整数配置看不懂，已按默认处理", "key", k, "value", v)
		return def
	}
	return n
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
