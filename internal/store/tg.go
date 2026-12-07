package store

// Telegram 频道订阅表（tg_channels）。
//
// 只记公开频道名和「上次抓到哪条」，不存 api_id/api_hash、不存登录态：
// 抓的是 t.me/s/<channel> 的网页预览，任何一份凭据都不该落在库里。

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"time"
)

// TGChannel 是一个被订阅的公开频道。
type TGChannel struct {
	ID         int64
	Channel    string
	Note       string
	Enabled    bool
	LastPostID int64
	LastSyncAt time.Time
	LastStatus string
	LastFound  int
	CreatedAt  time.Time
}

const tgChannelCols = `id, channel, COALESCE(note,''), enabled, last_post_id, last_sync_at,
	COALESCE(last_status,''), last_found, created_at`

// UpsertTGChannel 幂等添加：同一个频道重复添加只更新备注，不报错。
func (s *Store) UpsertTGChannel(ctx context.Context, channel, note string) (TGChannel, error) {
	channel = strings.TrimSpace(channel)
	now := time.Now().Unix()
	_, err := s.db.ExecContext(ctx, `
		INSERT INTO tg_channels (channel, note, enabled, created_at)
		VALUES (?, ?, 1, ?)
		ON CONFLICT(channel) DO UPDATE SET
			note = CASE WHEN excluded.note <> '' THEN excluded.note ELSE tg_channels.note END,
			enabled = 1`, channel, strings.TrimSpace(note), now)
	if err != nil {
		return TGChannel{}, err
	}
	return s.TGChannelByName(ctx, channel)
}

func (s *Store) TGChannelByName(ctx context.Context, channel string) (TGChannel, error) {
	row := s.db.QueryRowContext(ctx, `SELECT `+tgChannelCols+` FROM tg_channels WHERE channel = ?`, channel)
	return scanTGChannel(row)
}

func (s *Store) TGChannelByID(ctx context.Context, id int64) (TGChannel, error) {
	row := s.db.QueryRowContext(ctx, `SELECT `+tgChannelCols+` FROM tg_channels WHERE id = ?`, id)
	return scanTGChannel(row)
}

// ListTGChannels 给管理页用：带 disabled 一起列，方便看出哪些被停掉了。
func (s *Store) ListTGChannels(ctx context.Context) ([]TGChannel, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT `+tgChannelCols+` FROM tg_channels ORDER BY id ASC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]TGChannel, 0, 8)
	for rows.Next() {
		c, err := scanTGChannel(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

// EnabledTGChannels 给批量抓取用。
func (s *Store) EnabledTGChannels(ctx context.Context) ([]TGChannel, error) {
	all, err := s.ListTGChannels(ctx)
	if err != nil {
		return nil, err
	}
	out := all[:0]
	for _, c := range all {
		if c.Enabled {
			out = append(out, c)
		}
	}
	return out, nil
}

func (s *Store) DeleteTGChannel(ctx context.Context, id int64) error {
	res, err := s.db.ExecContext(ctx, `DELETE FROM tg_channels WHERE id = ?`, id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

// MarkTGSync 记一次抓取结果。lastPostID 只往前走，避免并发/重放把它退回去。
func (s *Store) MarkTGSync(ctx context.Context, id, lastPostID int64, status string, found int) error {
	_, err := s.db.ExecContext(ctx, `
		UPDATE tg_channels
		SET last_sync_at = ?, last_status = ?, last_found = ?,
		    last_post_id = CASE WHEN ? > last_post_id THEN ? ELSE last_post_id END
		WHERE id = ?`,
		time.Now().Unix(), TrimStatus(status), found, lastPostID, lastPostID, id)
	return err
}

// TrimStatus 状态文案限长，别让一个超长报错把列表撑坏。
func TrimStatus(s string) string {
	s = strings.TrimSpace(s)
	if len([]rune(s)) > 160 {
		return string([]rune(s)[:160]) + "…"
	}
	return s
}

func scanTGChannel(row interface{ Scan(...any) error }) (TGChannel, error) {
	var c TGChannel
	var enabled int
	var syncAt, created int64
	err := row.Scan(&c.ID, &c.Channel, &c.Note, &enabled, &c.LastPostID, &syncAt,
		&c.LastStatus, &c.LastFound, &created)
	if errors.Is(err, sql.ErrNoRows) {
		return TGChannel{}, ErrNotFound
	}
	if err != nil {
		return TGChannel{}, err
	}
	c.Enabled = enabled != 0
	if syncAt > 0 {
		c.LastSyncAt = time.Unix(syncAt, 0)
	}
	c.CreatedAt = time.Unix(created, 0)
	return c, nil
}
