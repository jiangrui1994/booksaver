package api

// 导出目录（data/exports）的回收。
//
// 一份 TXT 导出就是整本书的正文（400 章 ≈ 14MB），EPUB 更大，而这些东西
// 用户通常下载一次就不再需要。之前只有「删任务」这一条路会删文件，结果就是
// 目录里堆着几十个没人管的大文件。这里按时间 + 总量两条线兜底：

//   - 超过 exportKeepFor 的文件直接删（默认 7 天）；
//   - 总量超过 exportKeepBytes 时，从最老的开始删，直到降到上限以下；
//   - 正在跑的任务产物不碰（按 mtime 新近程度避开，跑完会重新写 mtime）。

import (
	"log/slog"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

const (
	exportKeepFor   = 7 * 24 * time.Hour
	exportKeepBytes = int64(2) << 30 // 2GB
	exportGCEvery   = 6 * time.Hour
)

func (s *Server) startExportGC() {
	go func() {
		// 启动先等一会儿：别和应用初始化抢 IO，也别在用户刚启动时删他的文件
		time.Sleep(90 * time.Second)
		for {
			s.cleanExports()
			time.Sleep(exportGCEvery)
		}
	}()
}

type exportFile struct {
	path string
	size int64
	mod  time.Time
}

// cleanExports 返回删掉的文件数，方便测试直接断言。
func (s *Server) cleanExports() int {
	dir := s.exportDir()
	entries, err := os.ReadDir(dir)
	if err != nil {
		return 0
	}
	files := make([]exportFile, 0, len(entries))
	var total int64
	for _, e := range entries {
		if e.IsDir() || !strings.HasPrefix(e.Name(), "job_") {
			continue
		}
		info, err := e.Info()
		if err != nil {
			continue
		}
		files = append(files, exportFile{path: filepath.Join(dir, e.Name()), size: info.Size(), mod: info.ModTime()})
		total += info.Size()
	}
	if len(files) == 0 {
		return 0
	}

	now := time.Now()
	removed := 0
	// 1) 太老的，直接删
	for _, f := range files {
		if now.Sub(f.mod) > exportKeepFor {
			if err := os.Remove(f.path); err == nil {
				removed++
				total -= f.size
				slog.Info("清理过期导出件", "file", filepath.Base(f.path), "age", now.Sub(f.mod).Round(time.Hour).String())
			}
		}
	}
	if total <= exportKeepBytes {
		return removed
	}

	// 2) 还是超量：从最老的开始删，但半小时内刚写的算「可能正在生成」，跳过
	rest := make([]exportFile, 0, len(files))
	for _, f := range files {
		if _, err := os.Stat(f.path); err == nil {
			rest = append(rest, f)
		}
	}
	sort.Slice(rest, func(i, j int) bool { return rest[i].mod.Before(rest[j].mod) })
	for _, f := range rest {
		if total <= exportKeepBytes {
			break
		}
		if now.Sub(f.mod) < 30*time.Minute {
			continue
		}
		if err := os.Remove(f.path); err == nil {
			removed++
			total -= f.size
			slog.Info("按容量上限清理导出件", "file", filepath.Base(f.path), "sizeMB", f.size>>20)
		}
	}
	return removed
}
