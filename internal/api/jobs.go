package api

// 任务中心：列出当前用户的导出任务、删除记录、清理文件。
// 重试不做专门接口——前端拿原任务的 bookSourceId + format 重新 POST /exports 即可，
// 多一条路由就多一份状态要维护。

import (
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"strconv"
	"strings"

	"github.com/booksaver/booksaver/internal/store"
)

type jobItem struct {
	JobID        int64    `json:"jobId"`
	Type         string   `json:"type"`
	Status       string   `json:"status"`
	Progress     int      `json:"progress"`
	Format       string   `json:"format"`
	BookSourceID int64    `json:"bookSourceId"`
	Title        string   `json:"title"`
	Chapters     int      `json:"chapters"`
	Written      int      `json:"written"`
	Failed       int      `json:"failed"`
	Stitched     int      `json:"stitched"`
	Remaining    int      `json:"remaining"`
	FailedTitles []string `json:"failedTitles,omitempty"`
	// 转存任务用这几个字段
	Files      int      `json:"files,omitempty"`
	Names      []string `json:"names,omitempty"`
	ToDir      string   `json:"toDir,omitempty"`
	DriveType  string   `json:"driveType,omitempty"`
	ShareTitle string   `json:"shareTitle,omitempty"`
	Quick      bool     `json:"quick,omitempty"`
	FileName   string   `json:"fileName,omitempty"`
	FileSize   int64    `json:"fileSize,omitempty"`
	// ServerPath 是文件在服务器上的位置（相对启动目录），因为「下载」是浏览器拉一份，
	// 服务器上的原件还在原地；用户问「下载到哪了」得能回答出来。
	ServerPath string `json:"serverPath,omitempty"`
	Download   string `json:"downloadUrl,omitempty"`
	Error      string `json:"error,omitempty"`
	CreatedAt  int64  `json:"createdAt"`
	FinishedAt int64  `json:"finishedAt,omitempty"`
	ElapsedMS  int64  `json:"elapsedMs,omitempty"`
}

func (s *Server) handleJobsList(w http.ResponseWriter, r *http.Request) {
	claims := ClaimsFrom(r.Context())
	limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
	rows, err := s.st.ListJobs(r.Context(), claims.UserID, limit)
	if err != nil {
		writeErr(w, r, http.StatusInternalServerError, "DB_ERROR", "读取任务列表失败")
		return
	}

	items := make([]jobItem, 0, len(rows))
	for _, j := range rows {
		var payload store.ExportPayload
		_ = json.Unmarshal([]byte(j.Payload), &payload)
		it := jobItem{
			JobID: j.ID, Type: j.Type, Status: j.Status, Progress: j.Progress,
			Format: payload.Format, BookSourceID: payload.BookSourceID,
			Error: j.ErrorMsg, CreatedAt: j.CreatedAt.Unix(),
		}
		if !j.FinishedAt.IsZero() {
			it.FinishedAt = j.FinishedAt.Unix()
			it.ElapsedMS = j.FinishedAt.Sub(j.CreatedAt).Milliseconds()
		}
		if j.Result != "" {
			var stat struct {
				Chapters     int      `json:"chapters"`
				Written      int      `json:"written"`
				Failed       int      `json:"failed"`
				Stitched     int      `json:"stitched"`
				Remaining    int      `json:"remaining"`
				Sources      []string `json:"sources"`
				FailedTitles []string `json:"failedTitles"`
				Files        int      `json:"files"`
				Names        []string `json:"names"`
				ToDir        string   `json:"toDir"`
				DriveType    string   `json:"driveType"`
				ShareTitle   string   `json:"shareTitle"`
				Title        string   `json:"title"`
				Quick        bool     `json:"quick"`
				FileSize     int64    `json:"fileSize"`
			}
			if json.Unmarshal([]byte(j.Result), &stat) == nil {
				it.Chapters, it.Written, it.Failed = stat.Chapters, stat.Written, stat.Failed
				it.Stitched, it.Remaining = stat.Stitched, stat.Remaining
				it.FailedTitles = stat.FailedTitles
				it.Files, it.Names = stat.Files, stat.Names
				it.ToDir, it.DriveType, it.ShareTitle = stat.ToDir, stat.DriveType, stat.ShareTitle
				it.Quick = stat.Quick
				if stat.FileSize > 0 {
					it.FileSize = stat.FileSize
				}
				if stat.Title != "" {
					it.Title = stat.Title
				}
			}
		}
		if j.Type == store.JobTypeUpload {
			// 上传任务的标题记在自己结果里：payload 只有任务号，反查一次导出任务
			// 只为拿书名并不难，但没必要在列表里为每条记录多查一次库。
			if len(it.Names) > 0 {
				it.FileName = it.Names[0]
			}
			items = append(items, it)
			continue
		}
		if j.Type == store.JobTypeTransfer {
			it.Title = it.ShareTitle
			items = append(items, it)
			continue
		}
		if ref, err := s.st.GetBookSourceRef(r.Context(), payload.BookSourceID); err == nil {
			it.Title = ref.Title
			if it.Chapters == 0 {
				it.Chapters = ref.ChapterCount
			}
		}
		// 导出件的展示名跟下载接口保持一致：按书名给，别让人在列表里看到 job_22.epub
		if j.Status == "done" {
			path := s.exportPath(j.ID, payload.Format)
			if st, err := os.Stat(path); err == nil {
				it.FileName = s.exportDisplayName(it.Title, payload.Format, j.ID)
				it.FileSize = st.Size()
				it.ServerPath = s.exportRelPath(baseName(path))
				it.Download = "/api/v1/exports/" + strconv.FormatInt(j.ID, 10) + "/file"
			}
		}
		items = append(items, it)
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": items, "total": len(items)})
}

func (s *Server) handleJobDelete(w http.ResponseWriter, r *http.Request) {
	claims := ClaimsFrom(r.Context())
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || id <= 0 {
		writeErr(w, r, http.StatusBadRequest, "BAD_REQUEST", "任务号不合法")
		return
	}
	job, err := s.st.GetJob(r.Context(), id)
	if errors.Is(err, store.ErrNotFound) {
		writeErr(w, r, http.StatusNotFound, "NOT_FOUND", "任务不存在")
		return
	}
	if err != nil {
		writeErr(w, r, http.StatusInternalServerError, "DB_ERROR", "读取任务失败")
		return
	}
	if job.UserID != claims.UserID && claims.Role != "admin" {
		writeErr(w, r, http.StatusForbidden, "FORBIDDEN", "无权删除该任务")
		return
	}
	if job.Status == "running" || job.Status == "queued" {
		writeErr(w, r, http.StatusConflict, "RUNNING", "任务还在跑，等它结束再删")
		return
	}
	var payload store.ExportPayload
	_ = json.Unmarshal([]byte(job.Payload), &payload)
	if payload.Format != "" {
		_ = os.Remove(s.exportPath(id, payload.Format))
	}
	if err := s.st.DeleteJob(r.Context(), id); err != nil {
		writeErr(w, r, http.StatusInternalServerError, "DB_ERROR", "删除任务失败")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

// baseName 只取路径最后一段，避免把服务器目录结构回给前端。
func baseName(p string) string {
	if i := strings.LastIndexAny(p, `/\`); i >= 0 {
		return p[i+1:]
	}
	return p
}
