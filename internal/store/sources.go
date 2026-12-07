package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"
)

// SourceInput 是导入器交给存储层的一条书源。
type SourceInput struct {
	Name    string
	URL     string
	Group   string
	Tier    string
	Meta    string // JSON：规则统计、JS 字段、缺失项
	Config  string // JSON：原始书源（保留完整规则）
	Enabled bool
	Weight  float64
}

// ImportResult 汇报一次导入的去重结果。
type ImportResult struct {
	Inserted int `json:"inserted"`
	Updated  int `json:"updated"`
	Skipped  int `json:"skipped"`
}

// SourceRow 是列表页需要的最小字段集。
type SourceRow struct {
	ID             int64      `json:"id"`
	Name           string     `json:"name"`
	URL            string     `json:"url"`
	Group          string     `json:"group"`
	Tier           string     `json:"tier"`
	Enabled        bool       `json:"enabled"`
	ProbeStatus    string     `json:"probeStatus"`
	ProbeLatencyMS *int64     `json:"probeLatencyMs,omitempty"`
	ProbeAt        *time.Time `json:"probeAt,omitempty"`
	CreatedAt      time.Time  `json:"createdAt"`
	Meta           string     `json:"-"`
}

// SourceFilter 控制列表查询。
type SourceFilter struct {
	Query       string
	Tier        string
	OnlyEnabled bool
	Page        int
	Size        int
}

// SourceStats 是来源页顶部那排数字。
type SourceStats struct {
	Total     int            `json:"total"`
	Enabled   int            `json:"enabled"`
	ByTier    map[string]int `json:"byTier"`
	ByStatus  map[string]int `json:"byStatus"`
	Probed    int            `json:"probed"`
	Reachable int            `json:"reachable"`
}

const sourceTypeLegado = "legado"

// UpsertSources 以 (type, url) 为幂等键：重复导入只更新规则，不重置用户的启用开关。
func (s *Store) UpsertSources(ctx context.Context, inputs []SourceInput) (ImportResult, error) {
	var res ImportResult
	if len(inputs) == 0 {
		return res, nil
	}

	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return res, err
	}
	defer func() { _ = tx.Rollback() }()

	now := time.Now().Unix()
	for _, in := range inputs {
		if strings.TrimSpace(in.Name) == "" || strings.TrimSpace(in.URL) == "" {
			res.Skipped++
			continue
		}

		var id int64
		err := tx.QueryRowContext(ctx,
			`SELECT id FROM sources WHERE type = ? AND url = ?`, sourceTypeLegado, in.URL).Scan(&id)
		switch {
		case err == nil:
			_, updateErr := tx.ExecContext(ctx, `UPDATE sources
				SET name = ?, group_name = ?, tier = ?, rule_meta = ?, config = ?, weight = ?
				WHERE id = ?`,
				in.Name, in.Group, in.Tier, in.Meta, in.Config, in.Weight, id)
			if updateErr != nil && isUniqueErr(updateErr) {
				// 同一 URL 换了名字，而新名字已被另一行占用：保留原名字，只刷新规则
				_, updateErr = tx.ExecContext(ctx, `UPDATE sources
					SET group_name = ?, tier = ?, rule_meta = ?, config = ?, weight = ?
					WHERE id = ?`,
					in.Group, in.Tier, in.Meta, in.Config, in.Weight, id)
			}
			if updateErr != nil {
				return res, updateErr
			}
			res.Updated++
		case errors.Is(err, sql.ErrNoRows):
			_, err := tx.ExecContext(ctx, `INSERT INTO sources
				(type, name, url, group_name, config, tier, rule_meta, enabled, weight, created_at)
				VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
				sourceTypeLegado, in.Name, in.URL, in.Group, in.Config, in.Tier, in.Meta, boolInt(in.Enabled), in.Weight, now)
			if err != nil {
				if isUniqueErr(err) {
					// 同名不同站：保留先导入的那一条，计入跳过，避免个别重名让整批失败
					res.Skipped++
					continue
				}
				return res, err
			}
			res.Inserted++
		default:
			return res, err
		}
	}
	if err := tx.Commit(); err != nil {
		return res, err
	}
	return res, nil
}

func (s *Store) ListSources(ctx context.Context, f SourceFilter) ([]SourceRow, int, error) {
	if f.Page < 1 {
		f.Page = 1
	}
	if f.Size < 1 || f.Size > 200 {
		f.Size = 50
	}

	where := []string{"type = ?"}
	args := []any{sourceTypeLegado}
	if q := strings.TrimSpace(f.Query); q != "" {
		where = append(where, "(name LIKE ? OR url LIKE ?)")
		like := "%" + q + "%"
		args = append(args, like, like)
	}
	if t := strings.TrimSpace(f.Tier); t != "" && t != "all" {
		where = append(where, "tier = ?")
		args = append(args, t)
	}
	if f.OnlyEnabled {
		where = append(where, "enabled = 1")
	}
	cond := strings.Join(where, " AND ")

	var total int
	if err := s.db.QueryRowContext(ctx, `SELECT COUNT(1) FROM sources WHERE `+cond, args...).Scan(&total); err != nil {
		return nil, 0, err
	}

	args = append(args, f.Size, (f.Page-1)*f.Size)
	rows, err := s.db.QueryContext(ctx, `SELECT id, name, url, group_name, tier, enabled,
			probe_status, probe_latency_ms, last_probe_at, created_at, rule_meta
		FROM sources WHERE `+cond+` ORDER BY enabled DESC, tier ASC, name ASC LIMIT ? OFFSET ?`, args...)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()

	out := make([]SourceRow, 0, f.Size)
	for rows.Next() {
		var r SourceRow
		var enabled int
		var latency sql.NullInt64
		var probedAt sql.NullInt64
		var created int64
		if err := rows.Scan(&r.ID, &r.Name, &r.URL, &r.Group, &r.Tier, &enabled,
			&r.ProbeStatus, &latency, &probedAt, &created, &r.Meta); err != nil {
			return nil, 0, err
		}
		r.Enabled = enabled == 1
		if latency.Valid {
			v := latency.Int64
			r.ProbeLatencyMS = &v
		}
		if probedAt.Valid {
			t := time.Unix(probedAt.Int64, 0)
			r.ProbeAt = &t
		}
		r.CreatedAt = time.Unix(created, 0)
		out = append(out, r)
	}
	return out, total, rows.Err()
}

func (s *Store) SourceStats(ctx context.Context) (SourceStats, error) {
	st := SourceStats{ByTier: map[string]int{}, ByStatus: map[string]int{}}

	err := s.db.QueryRowContext(ctx,
		`SELECT COUNT(1), COALESCE(SUM(enabled), 0),
		        COALESCE(SUM(CASE WHEN probe_status <> 'unprobed' THEN 1 ELSE 0 END), 0),
		        COALESCE(SUM(CASE WHEN probe_status = 'ok' THEN 1 ELSE 0 END), 0)
		 FROM sources WHERE type = ?`, sourceTypeLegado).
		Scan(&st.Total, &st.Enabled, &st.Probed, &st.Reachable)
	if err != nil {
		return st, err
	}

	rows, err := s.db.QueryContext(ctx,
		`SELECT tier, COUNT(1) FROM sources WHERE type = ? GROUP BY tier`, sourceTypeLegado)
	if err != nil {
		return st, err
	}
	defer rows.Close()
	for rows.Next() {
		var tier string
		var n int
		if err := rows.Scan(&tier, &n); err != nil {
			return st, err
		}
		st.ByTier[tier] = n
	}
	if err := rows.Err(); err != nil {
		return st, err
	}
	rows.Close()

	statusRows, err := s.db.QueryContext(ctx,
		`SELECT probe_status, COUNT(1) FROM sources WHERE type = ? GROUP BY probe_status`, sourceTypeLegado)
	if err != nil {
		return st, err
	}
	defer statusRows.Close()
	for statusRows.Next() {
		var status string
		var n int
		if err := statusRows.Scan(&status, &n); err != nil {
			return st, err
		}
		st.ByStatus[status] = n
	}
	return st, statusRows.Err()
}

func (s *Store) SetSourceEnabled(ctx context.Context, id int64, enabled bool) error {
	res, err := s.db.ExecContext(ctx, `UPDATE sources SET enabled = ? WHERE id = ? AND type = ?`,
		boolInt(enabled), id, sourceTypeLegado)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

func (s *Store) DeleteSource(ctx context.Context, id int64) error {
	res, err := s.db.ExecContext(ctx, `DELETE FROM sources WHERE id = ? AND type = ?`, id, sourceTypeLegado)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

// SearchSource 是搜索时真正要跑的一条源。
type SearchSource struct {
	ID          int64   `json:"id"`
	Name        string  `json:"name"`
	URL         string  `json:"url"`
	Config      string  `json:"-"`
	Weight      float64 `json:"weight"`
	ProbeStatus string  `json:"probeStatus"`
}

// SearchSources 按「探测可达 > 未探测 > 不可达」再按权重排出本轮要跑的源。
// 只取 tier = l1 且启用中的，规则里带 JS 的这条链路跑不动。
func (s *Store) SearchSources(ctx context.Context, limit int) ([]SearchSource, error) {
	if limit <= 0 {
		limit = 20
	}
	if limit > 60 {
		limit = 60
	}
	rows, err := s.db.QueryContext(ctx, `
		SELECT id, name, url, COALESCE(config, ''), COALESCE(weight, 0), COALESCE(probe_status, '')
		FROM sources
		WHERE type = ? AND enabled = 1 AND tier = ?
		ORDER BY
			CASE COALESCE(probe_status, '')
				WHEN 'ok' THEN 0
				WHEN '' THEN 1
				ELSE 2
			END,
			COALESCE(weight, 0) DESC,
			id ASC
		LIMIT ?`, sourceTypeLegado, "l1", limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := make([]SearchSource, 0, limit)
	for rows.Next() {
		var r SearchSource
		if err := rows.Scan(&r.ID, &r.Name, &r.URL, &r.Config, &r.Weight, &r.ProbeStatus); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// ProbeTarget 是待探测的站点。
type ProbeTarget struct {
	ID  int64
	URL string
}

// ProbeTargets 取出需要探测的源；ids 为空表示全部启用中的源。
func (s *Store) ProbeTargets(ctx context.Context, ids []int64) ([]ProbeTarget, error) {
	q := `SELECT id, url FROM sources WHERE type = ? AND url <> ''`
	args := []any{sourceTypeLegado}
	if len(ids) > 0 {
		placeholders := make([]string, len(ids))
		for i, id := range ids {
			placeholders[i] = "?"
			args = append(args, id)
		}
		q += ` AND id IN (` + strings.Join(placeholders, ",") + `)`
	} else {
		q += ` AND enabled = 1`
	}

	rows, err := s.db.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := make([]ProbeTarget, 0, 64)
	for rows.Next() {
		var t ProbeTarget
		if err := rows.Scan(&t.ID, &t.URL); err != nil {
			return nil, err
		}
		out = append(out, t)
	}
	return out, rows.Err()
}

// ProbeUpdate 是一次探测的结果。
type ProbeUpdate struct {
	ID        int64
	Status    string
	LatencyMS int64
	Score     float64
}

func (s *Store) SaveProbes(ctx context.Context, updates []ProbeUpdate) error {
	if len(updates) == 0 {
		return nil
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()

	now := time.Now().Unix()
	for _, u := range updates {
		if _, err := tx.ExecContext(ctx,
			`UPDATE sources SET probe_status = ?, probe_latency_ms = ?, health_score = ?, last_probe_at = ?
			 WHERE id = ?`, u.Status, u.LatencyMS, u.Score, now, u.ID); err != nil {
			return fmt.Errorf("保存探测结果失败: %w", err)
		}
		if _, err := tx.ExecContext(ctx,
			`INSERT INTO probe_logs (source_id, stage, ok, latency_ms, created_at) VALUES (?, 'reach', ?, ?, ?)`,
			u.ID, boolInt(u.Status == "ok"), u.LatencyMS, now); err != nil {
			return err
		}
	}
	return tx.Commit()
}

func boolInt(b bool) int {
	if b {
		return 1
	}
	return 0
}

// isUniqueErr 判断是否是唯一约束冲突。modernc/sqlite 的错误串形如
// "constraint failed: UNIQUE constraint failed: sources.type, sources.name (2067)"。
func isUniqueErr(err error) bool {
	if err == nil {
		return false
	}
	return strings.Contains(strings.ToUpper(err.Error()), "UNIQUE CONSTRAINT")
}
