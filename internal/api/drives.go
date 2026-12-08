package api

// 网盘转存：绑定夸克账号（Cookie 加密存库）、解析分享、异步转存。
//
// 关于「可信度」的一条硬规矩：这里所有的成功都必须是夸克自己说的成功。
// Save 之后要等 task 跑完才算成功；失败一律带 Code 回给前端，
// 因为转存失败有八九种原因，糊成一句「失败」用户没法自救。

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/booksaver/booksaver/internal/drive"
	"github.com/booksaver/booksaver/internal/store"
)

type driveView struct {
	ID         int64  `json:"id"`
	Type       string `json:"type"`
	Nickname   string `json:"nickname"`
	QuotaUsed  int64  `json:"quotaUsed"`
	QuotaTotal int64  `json:"quotaTotal"`
	Status     string `json:"status"`
	CreatedAt  int64  `json:"createdAt,omitempty"`
	CheckedAt  int64  `json:"checkedAt,omitempty"`
}

func viewOf(d store.DriveRow) driveView {
	v := driveView{ID: d.ID, Type: d.Type, Nickname: d.Nickname,
		QuotaUsed: d.QuotaUsed, QuotaTotal: d.QuotaTotal, Status: d.Status}
	if !d.CreatedAt.IsZero() {
		v.CreatedAt = d.CreatedAt.Unix()
	}
	if !d.CheckedAt.IsZero() {
		v.CheckedAt = d.CheckedAt.Unix()
	}
	return v
}

func (s *Server) driveOpts() drive.Options {
	return drive.Options{Mock: s.cfg.DriveMock}
}

// handleDriveBind 绑定或重新绑定：先拿 cookie 真连一次，通了才落库。
// 「先验证再保存」能挡掉一半的支持成本——用户粘错 cookie 当场就知道。
func (s *Server) handleDriveBind(w http.ResponseWriter, r *http.Request) {
	claims := ClaimsFrom(r.Context())
	var in struct {
		Type   string `json:"type"`
		Cookie string `json:"cookie"`
	}
	if err := decodeJSON(r, &in); err != nil {
		writeErr(w, r, http.StatusBadRequest, "BAD_REQUEST", "请求体格式错误")
		return
	}
	in.Type = strings.ToLower(strings.TrimSpace(in.Type))
	if in.Type == "" {
		in.Type = "quark"
	}
	if in.Cookie == "" && !s.cfg.DriveMock {
		writeErr(w, r, http.StatusBadRequest, "NO_COOKIE", "请粘贴夸克网页版的 Cookie")
		return
	}

	p, err := drive.New(in.Type, in.Cookie, s.driveOpts())
	if err != nil {
		writeDriveErr(w, r, err)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 20*time.Second)
	defer cancel()
	info, err := p.Check(ctx)
	if err != nil {
		writeDriveErr(w, r, err)
		return
	}

	enc, err := drive.Seal(s.cfg.Secret, in.Cookie)
	if err != nil {
		writeErr(w, r, http.StatusInternalServerError, "SEAL_FAILED", "Cookie 加密失败")
		return
	}
	id, err := s.st.UpsertDrive(r.Context(), claims.UserID, in.Type, info.Nickname, enc, info.Used, info.Total)
	if err != nil {
		writeErr(w, r, http.StatusInternalServerError, "DB_ERROR", "保存网盘账号失败")
		return
	}
	slog.Info("网盘已绑定", "user", claims.UserID, "type", in.Type, "drive", id, "cookie", drive.CookieHash(in.Cookie))
	writeJSON(w, http.StatusOK, map[string]any{"id": id, "type": in.Type, "nickname": info.Nickname,
		"quotaUsed": info.Used, "quotaTotal": info.Total, "member": info.Member})
}

func (s *Server) handleDriveList(w http.ResponseWriter, r *http.Request) {
	claims := ClaimsFrom(r.Context())
	rows, err := s.st.ListDrives(r.Context(), claims.UserID)
	if err != nil {
		writeErr(w, r, http.StatusInternalServerError, "DB_ERROR", "读取网盘账号失败")
		return
	}
	out := make([]driveView, 0, len(rows))
	for _, d := range rows {
		out = append(out, viewOf(d))
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": out, "mock": s.cfg.DriveMock})
}

// handleDriveCheck 重新体检：扩容、降级、cookie 失效都靠它发现。
func (s *Server) handleDriveCheck(w http.ResponseWriter, r *http.Request) {
	claims := ClaimsFrom(r.Context())
	id, _ := strconv.ParseInt(r.PathValue("id"), 10, 64)
	d, err := s.st.GetDrive(r.Context(), claims.UserID, id)
	if errors.Is(err, store.ErrNotFound) {
		writeErr(w, r, http.StatusNotFound, "NOT_FOUND", "网盘账号不存在")
		return
	}
	if err != nil {
		writeErr(w, r, http.StatusInternalServerError, "DB_ERROR", "读取网盘账号失败")
		return
	}
	cookie, err := drive.Open(s.cfg.Secret, d.CookieEnc)
	if err != nil {
		writeErr(w, r, http.StatusConflict, "COOKIE_UNREADABLE", err.Error())
		return
	}
	p, err := drive.New(d.Type, cookie, s.driveOpts())
	if err != nil {
		writeDriveErr(w, r, err)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 20*time.Second)
	defer cancel()
	info, err := p.Check(ctx)
	if err != nil {
		_ = s.st.TouchDrive(r.Context(), id, d.Nickname, d.QuotaUsed, d.QuotaTotal, "expired")
		writeDriveErr(w, r, err)
		return
	}
	_ = s.st.TouchDrive(r.Context(), id, info.Nickname, info.Used, info.Total, "ok")
	d.Nickname, d.QuotaUsed, d.QuotaTotal, d.Status = info.Nickname, info.Used, info.Total, "ok"
	writeJSON(w, http.StatusOK, viewOf(d))
}

func (s *Server) handleDriveDelete(w http.ResponseWriter, r *http.Request) {
	claims := ClaimsFrom(r.Context())
	id, _ := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err := s.st.DeleteDrive(r.Context(), claims.UserID, id); err != nil {
		if errors.Is(err, store.ErrNotFound) {
			writeErr(w, r, http.StatusNotFound, "NOT_FOUND", "网盘账号不存在")
			return
		}
		writeErr(w, r, http.StatusInternalServerError, "DB_ERROR", "删除失败")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

// handleDriveDirs 列出某个网盘目录下的子目录，给转存弹窗的「选目录」用。
//
// 路径还没建时故意返回 200 + exists:false，而不是 4xx：对用户来说
// 「这个目录还没有」是准备转存时的正常状态（转存会自动建），不是错误。
func (s *Server) handleDriveDirs(w http.ResponseWriter, r *http.Request) {
	claims := ClaimsFrom(r.Context())
	id, _ := strconv.ParseInt(r.PathValue("id"), 10, 64)
	d, err := s.st.GetDrive(r.Context(), claims.UserID, id)
	if errors.Is(err, store.ErrNotFound) {
		writeErr(w, r, http.StatusNotFound, "NOT_FOUND", "网盘账号不存在")
		return
	}
	if err != nil {
		writeErr(w, r, http.StatusInternalServerError, "DB_ERROR", "读取网盘账号失败")
		return
	}
	cookie, err := drive.Open(s.cfg.Secret, d.CookieEnc)
	if err != nil {
		writeErr(w, r, http.StatusConflict, "COOKIE_UNREADABLE", err.Error())
		return
	}
	p, err := drive.New(d.Type, cookie, s.driveOpts())
	if err != nil {
		writeDriveErr(w, r, err)
		return
	}

	path := cleanDrivePath(r.URL.Query().Get("path"))
	ctx, cancel := context.WithTimeout(r.Context(), 20*time.Second)
	defer cancel()

	var dirs []drive.DirEntry
	err = drive.GuardFor(d.ID, 0).Do(ctx, func(c context.Context) error {
		var e error
		dirs, e = p.ListDirs(c, path)
		return e
	})
	if err != nil {
		if codeOf(err) == drive.CodeDirNotFound {
			writeJSON(w, http.StatusOK, map[string]any{
				"path": path, "parent": parentDir(path), "dirs": []drive.DirEntry{}, "exists": false,
			})
			return
		}
		writeDriveErr(w, r, err)
		return
	}
	if dirs == nil {
		dirs = []drive.DirEntry{}
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"path": path, "parent": parentDir(path), "dirs": dirs, "exists": true,
	})
}

// cleanDrivePath 去掉首尾斜杠、合并重复斜杠，顺手把 Windows 反斜杠当分隔符。
func cleanDrivePath(p string) string {
	p = strings.ReplaceAll(strings.TrimSpace(p), "\\", "/")
	segs := make([]string, 0, 8)
	for _, s := range strings.Split(p, "/") {
		s = strings.TrimSpace(s)
		if s == "" || s == "." || s == ".." {
			continue
		}
		segs = append(segs, s)
	}
	return strings.Join(segs, "/")
}

func parentDir(p string) string {
	if p == "" {
		return ""
	}
	if i := strings.LastIndex(p, "/"); i >= 0 {
		return p[:i]
	}
	return ""
}

// TransferPayload 是转存任务的入参。FIDs 为空代表「分享里有什么就转什么」。
type TransferPayload struct {
	DriveID  int64    `json:"driveId"`
	ShareURL string   `json:"shareUrl"`
	Passcode string   `json:"passcode"`
	ToDir    string   `json:"toDir"`
	FIDs     []string `json:"fids"`
}

// handleTransferPreview 先把分享解开给用户看：常在分享里塞一堆无关文件，
// 不给预览就只能整包转，转完还得自己删。
func (s *Server) handleTransferPreview(w http.ResponseWriter, r *http.Request) {
	claims := ClaimsFrom(r.Context())
	var in TransferPayload
	if err := decodeJSON(r, &in); err != nil {
		writeErr(w, r, http.StatusBadRequest, "BAD_REQUEST", "请求体格式错误")
		return
	}
	d, err := s.st.GetDrive(r.Context(), claims.UserID, in.DriveID)
	if err != nil {
		writeErr(w, r, http.StatusBadRequest, "NO_DRIVE", "先绑定一个网盘账号")
		return
	}
	cookie, err := drive.Open(s.cfg.Secret, d.CookieEnc)
	if err != nil {
		writeErr(w, r, http.StatusConflict, "COOKIE_UNREADABLE", err.Error())
		return
	}
	p, err := drive.New(d.Type, cookie, s.driveOpts())
	if err != nil {
		writeDriveErr(w, r, err)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 40*time.Second)
	defer cancel()

	var sh drive.Share
	err = drive.GuardFor(d.ID, 0).Do(ctx, func(c context.Context) error {
		var e error
		sh, e = p.Share(c, in.ShareURL, in.Passcode)
		return e
	})
	if err != nil {
		writeDriveErr(w, r, err)
		return
	}

	items := make([]map[string]any, 0, len(sh.Items))
	for _, it := range sh.Items {
		items = append(items, map[string]any{
			"fid": it.FID, "name": it.Name, "dir": it.Dir, "size": it.Size,
		})
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"title": sh.Title, "total": sh.Total, "items": items,
	})
}

// handleTransferCreate 建转存任务：立刻返回 jobId，真跑在后台。
func (s *Server) handleTransferCreate(w http.ResponseWriter, r *http.Request) {
	claims := ClaimsFrom(r.Context())
	var in TransferPayload
	if err := decodeJSON(r, &in); err != nil {
		writeErr(w, r, http.StatusBadRequest, "BAD_REQUEST", "请求体格式错误")
		return
	}
	if _, err := drive.PwdID(in.ShareURL); err != nil {
		writeDriveErr(w, r, err)
		return
	}
	d, err := s.st.GetDrive(r.Context(), claims.UserID, in.DriveID)
	if errors.Is(err, store.ErrNotFound) {
		writeErr(w, r, http.StatusBadRequest, "NO_DRIVE", "先绑定一个网盘账号")
		return
	}
	if err != nil {
		writeErr(w, r, http.StatusInternalServerError, "DB_ERROR", "读取网盘账号失败")
		return
	}
	if d.Status == "expired" {
		writeErr(w, r, http.StatusConflict, "COOKIE_EXPIRED", "这个网盘账号的 Cookie 已失效，请重新绑定")
		return
	}
	in.ToDir = cleanDrivePath(in.ToDir)
	// 空 = 网盘根目录。以前这里强制塞 BookSaver，用户「选根目录」的意图会被悄悄改掉。

	jobID, err := s.st.CreateJob(r.Context(), store.JobTypeTransfer, claims.UserID, in)
	if err != nil {
		writeErr(w, r, http.StatusInternalServerError, "DB_ERROR", "创建任务失败")
		return
	}
	go s.runTransfer(jobID, claims.UserID, in)
	writeJSON(w, http.StatusAccepted, map[string]any{"jobId": jobID, "status": "queued"})
}

// runTransfer 是转存任务的主体。
func (s *Server) runTransfer(jobID, userID int64, in TransferPayload) {
	ctx := context.Background()
	_ = s.st.UpdateJob(ctx, jobID, "running", 10, "", "")

	fail := func(code, msg string) {
		slog.Warn("转存失败", "job", jobID, "code", code, "msg", msg)
		_ = s.st.UpdateJob(ctx, jobID, "failed", 0, code, msg)
	}

	d, err := s.st.GetDrive(ctx, userID, in.DriveID)
	if err != nil {
		fail("NO_DRIVE", "网盘账号已不存在")
		return
	}
	cookie, err := drive.Open(s.cfg.Secret, d.CookieEnc)
	if err != nil {
		fail("COOKIE_UNREADABLE", err.Error())
		return
	}
	p, err := drive.New(d.Type, cookie, s.driveOpts())
	if err != nil {
		fail("BAD_DRIVE", err.Error())
		return
	}

	_ = s.st.UpdateJob(ctx, jobID, "running", 30, "", "")

	// 同一个账号的所有网络操作都排队过 Guard：串行 + 间隔抖动 + 日上限。
	guard := drive.GuardFor(d.ID, 0)
	var share drive.Share
	var saved int
	err = guard.Do(ctx, func(c context.Context) error {
		var e error
		share, e = p.Share(c, in.ShareURL, in.Passcode)
		if e != nil {
			return e
		}
		_ = s.st.UpdateJob(ctx, jobID, "running", 60, "", "")
		saved, e = p.Save(c, in.ShareURL, in.Passcode, in.ToDir, in.FIDs)
		return e
	})
	if err != nil {
		fail(codeOf(err), err.Error())
		return
	}

	// names 只报真的转进去的那些：整包转和勾选转混在一起时，
	// 报全量会让人以为「选 1 个怎么进去 2 本」。
	picked := make(map[string]bool, len(in.FIDs))
	for _, f := range in.FIDs {
		picked[f] = true
	}
	names := make([]string, 0, len(share.Items))
	for _, it := range share.Items {
		if len(picked) > 0 && !picked[it.FID] {
			continue
		}
		names = append(names, it.Name)
	}
	if saved > 0 && saved < len(names) {
		names = names[:saved]
	}
	// 夸克对「整包分享」经常不回 title，任务行就会没有名字。兜底用第一个文件名，
	// 再不行用分享链接本身——总之别让一条成功的任务看起来像失败的。
	title := share.Title
	if title == "" && len(names) > 0 {
		title = names[0]
	}
	if title == "" {
		title = in.ShareURL
	}
	result := fmt.Sprintf(`{"files":%d,"names":%s,"toDir":%s,"driveType":%s,"shareTitle":%s}`,
		saved, jsonList(names), jsonStrings(in.ToDir), jsonStrings(d.Type), jsonStrings(title))
	_ = s.st.UpdateJobResult(ctx, jobID, result)
	_ = s.st.UpdateJob(ctx, jobID, "done", 100, "", "")
	slog.Info("转存完成", "job", jobID, "drive", d.Type, "files", saved, "dir", in.ToDir)
}

func codeOf(err error) string {
	var de *drive.Error
	if errors.As(err, &de) {
		return de.Code
	}
	return drive.CodeUnknown
}

// writeDriveErr 把 drive.Error 翻成 HTTP：Cookie 过期给 409，让前端弹「重新绑定」，
// 而不是让用户对着一个 400 猜。
func writeDriveErr(w http.ResponseWriter, r *http.Request, err error) {
	code := codeOf(err)
	status := http.StatusBadGateway
	switch code {
	case drive.CodeCookieExpired:
		status = http.StatusConflict
	case drive.CodePasscodeNeeded, drive.CodeShareInvalid, drive.CodeNotSupported:
		status = http.StatusBadRequest
	case drive.CodeRateLimited:
		status = http.StatusTooManyRequests
	case drive.CodeNetwork:
		status = http.StatusGatewayTimeout
	}
	writeErr(w, r, status, code, err.Error())
}

// handleTransferGet 给转存任务一个和导出对齐的查询接口。
func (s *Server) handleTransferGet(w http.ResponseWriter, r *http.Request) {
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
		writeErr(w, r, http.StatusForbidden, "FORBIDDEN", "无权查看该任务")
		return
	}
	resp := map[string]any{
		"jobId": job.ID, "status": job.Status, "progress": job.Progress,
		"errorCode": job.ErrorCode, "error": job.ErrorMsg,
	}
	if job.Result != "" {
		var stat map[string]any
		if json.Unmarshal([]byte(job.Result), &stat) == nil {
			resp["result"] = stat
		}
	}
	writeJSON(w, http.StatusOK, resp)
}

func jsonStrings(v string) string {
	if v == "" {
		return `""`
	}
	b, err := json.Marshal(v)
	if err != nil {
		return `""`
	}
	return string(b)
}
