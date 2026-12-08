package store

// 网盘分享库（share_links）。定位很明确：这不是抓取器，而是**索引**——
// 频道/群里流转的夸克分享链接先被人（或后续的 TG 抓取器）灌进来，
// 搜索时它和书源并联，同一本书合并成一张卡：能读的读，能转的转。

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"time"
)

// ShareLink 是一条网盘分享。
type ShareLink struct {
	ID        int64
	Title     string
	Author    string
	URL       string
	Passcode  string
	DriveType string
	SizeText  string
	Note      string
	// Origin 记录这条分享从哪来：manual（人手工贴进来）/ tg（电报频道抓来）。
	// 找书页的「网盘资源」「电报频道」两个 tab 靠它区分。
	Origin    string
	CreatedAt time.Time
}

// OriginManual / OriginTG 是 share_links.origin 的两个取值。
const (
	OriginManual = "manual"
	OriginTG     = "tg"
)

// UpsertShares 幂等写入：同一个 url 重复导入只更新标题/提取码，不重复计数。
func (s *Store) UpsertShares(ctx context.Context, items []ShareLink) (int, error) {
	if len(items) == 0 {
		return 0, nil
	}
	now := time.Now().Unix()
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return 0, err
	}
	defer func() { _ = tx.Rollback() }()

	stmt, err := tx.PrepareContext(ctx, `
		INSERT INTO share_links (title, author, url, passcode, drive_type, size_text, note, origin, created_at, updated_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(url) DO UPDATE SET
			title = excluded.title,
			author = CASE WHEN excluded.author <> '' THEN excluded.author ELSE share_links.author END,
			passcode = CASE WHEN excluded.passcode <> '' THEN excluded.passcode ELSE share_links.passcode END,
			size_text = CASE WHEN excluded.size_text <> '' THEN excluded.size_text ELSE share_links.size_text END,
			origin = CASE WHEN excluded.origin <> '' THEN excluded.origin ELSE share_links.origin END,
			updated_at = excluded.updated_at`)
	if err != nil {
		return 0, err
	}
	defer stmt.Close()

	n := 0
	for _, it := range items {
		dt := it.DriveType
		if dt == "" {
			dt = "quark"
		}
		origin := it.Origin
		if origin == "" {
			origin = OriginManual
		}
		if _, err := stmt.ExecContext(ctx, it.Title, it.Author, it.URL, it.Passcode, dt, it.SizeText, it.Note, origin, now, now); err != nil {
			return n, err
		}
		n++
	}
	if err := tx.Commit(); err != nil {
		return n, err
	}
	return n, nil
}

// SearchShares 按书名/作者做子串匹配。几百到几万条的规模，LIKE 足够；
// 真到十万级再换 FTS5，不提前上复杂度。
func (s *Store) SearchShares(ctx context.Context, q string, limit, offset int) ([]ShareLink, error) {
	if limit <= 0 || limit > 50 {
		limit = 20
	}
	if offset < 0 {
		offset = 0
	}
	q = strings.TrimSpace(q)
	if q == "" {
		return nil, nil
	}
	like := "%" + escapeLike(q) + "%"
	rows, err := s.db.QueryContext(ctx, `
		SELECT id, title, COALESCE(author,''), url, COALESCE(passcode,''), drive_type,
		       COALESCE(size_text,''), COALESCE(note,''), COALESCE(origin,'manual'), COALESCE(created_at,0)
		FROM share_links
		WHERE title LIKE ? ESCAPE '\' OR author LIKE ? ESCAPE '\'
		ORDER BY id DESC LIMIT ? OFFSET ?`, like, like, limit, offset)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	return scanShares(rows)
}

// ListShares 给管理页用：不传 q 就是最近导入的一批。offset 用于「加载更多」。
func (s *Store) ListShares(ctx context.Context, q string, limit, offset int) ([]ShareLink, error) {
	if limit <= 0 || limit > 200 {
		limit = 50
	}
	if offset < 0 {
		offset = 0
	}
	q = strings.TrimSpace(q)
	if q == "" {
		rows, err := s.db.QueryContext(ctx, `
			SELECT id, title, COALESCE(author,''), url, COALESCE(passcode,''), drive_type,
			       COALESCE(size_text,''), COALESCE(note,''), COALESCE(origin,'manual'), COALESCE(created_at,0)
			FROM share_links ORDER BY id DESC LIMIT ? OFFSET ?`, limit, offset)
		if err != nil {
			return nil, err
		}
		defer rows.Close()
		return scanShares(rows)
	}
	return s.SearchShares(ctx, q, limit, offset)
}

// UpdateShareFields 只改用户能改的四个字段：标题、作者、提取码、备注。
// 链接和来源盘不动 —— 改了链接就不是同一条分享了，该删了重导。
func (s *Store) UpdateShareFields(ctx context.Context, id int64, title, author, passcode, note string) error {
	res, err := s.db.ExecContext(ctx, `
		UPDATE share_links SET title = ?, author = ?, passcode = ?, note = ?
		WHERE id = ?`, strings.TrimSpace(title), strings.TrimSpace(author), strings.TrimSpace(passcode), strings.TrimSpace(note), id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

// CountSharesByQuery 让「带搜索词」的总数也准，前端才能判断还有没有下一页。
func (s *Store) CountSharesByQuery(ctx context.Context, q string) (int, error) {
	q = strings.TrimSpace(q)
	if q == "" {
		return s.CountShares(ctx)
	}
	like := "%" + escapeLike(q) + "%"
	var n int
	err := s.db.QueryRowContext(ctx, `
		SELECT COUNT(*) FROM share_links
		WHERE title LIKE ? ESCAPE '\' OR author LIKE ? ESCAPE '\'`, like, like).Scan(&n)
	return n, err
}

func (s *Store) DeleteShare(ctx context.Context, id int64) error {
	res, err := s.db.ExecContext(ctx, `DELETE FROM share_links WHERE id = ?`, id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

// GetShare 取一条，给「编辑」用：PATCH 只传改动的字段，其余从现值兜底。
func (s *Store) GetShare(ctx context.Context, id int64) (ShareLink, bool, error) {
	row := s.db.QueryRowContext(ctx, `
		SELECT id, title, COALESCE(author,''), url, COALESCE(passcode,''), drive_type,
		       COALESCE(size_text,''), COALESCE(note,''), COALESCE(origin,'manual'), COALESCE(created_at,0)
		FROM share_links WHERE id = ?`, id)
	var it ShareLink
	var ts int64
	err := row.Scan(&it.ID, &it.Title, &it.Author, &it.URL, &it.Passcode, &it.DriveType,
		&it.SizeText, &it.Note, &it.Origin, &ts)
	if errors.Is(err, sql.ErrNoRows) {
		return ShareLink{}, false, nil
	}
	if err != nil {
		return ShareLink{}, false, err
	}
	if ts > 0 {
		it.CreatedAt = time.Unix(ts, 0)
	}
	return it, true, nil
}

func (s *Store) CountShares(ctx context.Context) (int, error) {
	var n int
	err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM share_links`).Scan(&n)
	return n, err
}

func scanShares(rows *sql.Rows) ([]ShareLink, error) {
	out := make([]ShareLink, 0, 16)
	for rows.Next() {
		var it ShareLink
		var created int64
		if err := rows.Scan(&it.ID, &it.Title, &it.Author, &it.URL, &it.Passcode,
			&it.DriveType, &it.SizeText, &it.Note, &it.Origin, &created); err != nil {
			return nil, err
		}
		it.CreatedAt = time.Unix(created, 0)
		out = append(out, it)
	}
	return out, rows.Err()
}

// escapeLike 把用户输入里的 % _ \ 转义，避免「搜 % 全命中」。
func escapeLike(s string) string {
	s = strings.ReplaceAll(s, "\\", "\\\\")
	s = strings.ReplaceAll(s, "%", "\\%")
	s = strings.ReplaceAll(s, "_", "\\_")
	return s
}
