package store

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"time"
)

// ---------------------------------------------------------------- audit queries

// AuditFilter selects activity log entries. Zero values match everything.
type AuditFilter struct {
	From       time.Time // at >= From
	To         time.Time // at < To
	UserID     string
	Username   string // exact, case-insensitive
	Actions    []string
	Protocol   string
	Query      string // substring of path, target, user, address or detail
	OnlyFailed bool
	Limit      int // 0 = no limit (export)
}

func (s *Store) auditWhere(f AuditFilter) (string, []any) {
	var conds []string
	var args []any
	if !f.From.IsZero() {
		conds, args = append(conds, `at >= ?`), append(args, f.From.UTC())
	}
	if !f.To.IsZero() {
		conds, args = append(conds, `at < ?`), append(args, f.To.UTC())
	}
	if f.UserID != "" {
		conds, args = append(conds, `user_id = ?`), append(args, f.UserID)
	}
	if f.Username != "" {
		conds, args = append(conds, `LOWER(username) = ?`), append(args, strings.ToLower(f.Username))
	}
	if len(f.Actions) > 0 {
		ph := strings.TrimSuffix(strings.Repeat("?,", len(f.Actions)), ",")
		conds = append(conds, `action IN (`+ph+`)`)
		for _, a := range f.Actions {
			args = append(args, a)
		}
	}
	if f.Protocol != "" {
		conds, args = append(conds, `protocol = ?`), append(args, f.Protocol)
	}
	if f.OnlyFailed {
		conds, args = append(conds, `ok = ?`), append(args, false)
	}
	if q := strings.TrimSpace(f.Query); q != "" {
		like := "%" + strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`).Replace(strings.ToLower(q)) + "%"
		cols := []string{"path", "target", "username", "remote_addr", "detail"}
		var or []string
		for _, c := range cols {
			or = append(or, `LOWER(`+c+`) LIKE ? ESCAPE '\'`)
			args = append(args, like)
		}
		conds = append(conds, `(`+strings.Join(or, ` OR `)+`)`)
	}
	if len(conds) == 0 {
		return "1=1", args
	}
	return strings.Join(conds, " AND "), args
}

// QueryAudit calls fn for every matching event, newest first, without
// loading them all in memory (used for exports).
func (s *Store) QueryAudit(ctx context.Context, f AuditFilter, fn func(AuditEvent) error) error {
	where, args := s.auditWhere(f)
	q := `SELECT id, at, user_id, username, protocol, action, path, target, remote_addr, bytes, ok, detail FROM audit_log WHERE ` + where + ` ORDER BY at DESC`
	if f.Limit > 0 {
		q += ` LIMIT ?`
		args = append(args, f.Limit)
	}
	rows, err := s.db.QueryContext(ctx, s.q(q), args...)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var e AuditEvent
		if err := rows.Scan(&e.ID, &e.At, &e.UserID, &e.Username, &e.Protocol, &e.Action, &e.Path, &e.Target, &e.RemoteAddr, &e.Bytes, &e.OK, &e.Detail); err != nil {
			return err
		}
		if err := fn(e); err != nil {
			return err
		}
	}
	return rows.Err()
}

// SearchAudit returns one page of matching events.
func (s *Store) SearchAudit(ctx context.Context, f AuditFilter) ([]AuditEvent, error) {
	if f.Limit <= 0 || f.Limit > 1000 {
		f.Limit = 100
	}
	out := []AuditEvent{}
	err := s.QueryAudit(ctx, f, func(e AuditEvent) error { out = append(out, e); return nil })
	return out, err
}

// UserTraffic is the transfer volume of one user.
type UserTraffic struct {
	Username   string `json:"username"`
	Uploaded   int64  `json:"uploaded"`
	Downloaded int64  `json:"downloaded"`
	Transfers  int64  `json:"transfers"`
}

// TopUsers returns the users that transferred the most data since t.
func (s *Store) TopUsers(ctx context.Context, since time.Time, limit int) ([]UserTraffic, error) {
	rows, err := s.db.QueryContext(ctx, s.q(`SELECT username,
		SUM(CASE WHEN action = 'upload' THEN bytes ELSE 0 END),
		SUM(CASE WHEN action = 'download' THEN bytes ELSE 0 END),
		COUNT(*)
		FROM audit_log WHERE at >= ? AND action IN ('upload', 'download') AND username <> ''
		GROUP BY username ORDER BY SUM(bytes) DESC LIMIT ?`), since.UTC(), limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []UserTraffic{}
	for rows.Next() {
		var u UserTraffic
		if err := rows.Scan(&u.Username, &u.Uploaded, &u.Downloaded, &u.Transfers); err != nil {
			return nil, err
		}
		out = append(out, u)
	}
	return out, rows.Err()
}

// ActionCount is how often an action happened.
type ActionCount struct {
	Action string `json:"action"`
	Count  int64  `json:"count"`
	Failed int64  `json:"failed"`
}

// CountActions counts events per action since t.
func (s *Store) CountActions(ctx context.Context, since time.Time) ([]ActionCount, error) {
	rows, err := s.db.QueryContext(ctx, s.q(`SELECT action, COUNT(*), SUM(CASE WHEN ok THEN 0 ELSE 1 END)
		FROM audit_log WHERE at >= ? GROUP BY action ORDER BY COUNT(*) DESC`), since.UTC())
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []ActionCount{}
	for rows.Next() {
		var a ActionCount
		if err := rows.Scan(&a.Action, &a.Count, &a.Failed); err != nil {
			return nil, err
		}
		out = append(out, a)
	}
	return out, rows.Err()
}

// ---------------------------------------------------------------- alert rules

// AlertRule is a stored alert rule; Config is JSON owned by package alerts.
type AlertRule struct {
	ID          string
	Name        string
	Enabled     bool
	Config      string
	LastFiredAt *time.Time
	FiredCount  int64
	CreatedAt   time.Time
	UpdatedAt   time.Time
}

const alertCols = `id, name, enabled, config, last_fired_at, fired_count, created_at, updated_at`

func scanAlert(sc interface{ Scan(...any) error }) (AlertRule, error) {
	var a AlertRule
	var last sql.NullTime
	err := sc.Scan(&a.ID, &a.Name, &a.Enabled, &a.Config, &last, &a.FiredCount, &a.CreatedAt, &a.UpdatedAt)
	if last.Valid {
		t := last.Time
		a.LastFiredAt = &t
	}
	return a, err
}

// ListAlertRules returns all rules by name.
func (s *Store) ListAlertRules(ctx context.Context) ([]AlertRule, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT `+alertCols+` FROM alert_rules ORDER BY LOWER(name)`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []AlertRule{}
	for rows.Next() {
		a, err := scanAlert(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, a)
	}
	return out, rows.Err()
}

// GetAlertRule returns one rule or ErrNotFound.
func (s *Store) GetAlertRule(ctx context.Context, id string) (AlertRule, error) {
	a, err := scanAlert(s.db.QueryRowContext(ctx, s.q(`SELECT `+alertCols+` FROM alert_rules WHERE id = ?`), id))
	if errors.Is(err, sql.ErrNoRows) {
		return a, ErrNotFound
	}
	return a, err
}

// CreateAlertRule inserts a rule and fills its ID.
func (s *Store) CreateAlertRule(ctx context.Context, a *AlertRule) error {
	a.ID = NewID()
	a.CreatedAt, a.UpdatedAt = now(), now()
	_, err := s.db.ExecContext(ctx, s.q(`INSERT INTO alert_rules (id, name, enabled, config, created_at, updated_at) VALUES (?, ?, ?, ?, ?, ?)`),
		a.ID, a.Name, a.Enabled, a.Config, a.CreatedAt, a.UpdatedAt)
	return err
}

// UpdateAlertRule changes a rule's name, state and settings.
func (s *Store) UpdateAlertRule(ctx context.Context, a *AlertRule) error {
	a.UpdatedAt = now()
	res, err := s.db.ExecContext(ctx, s.q(`UPDATE alert_rules SET name = ?, enabled = ?, config = ?, updated_at = ? WHERE id = ?`),
		a.Name, a.Enabled, a.Config, a.UpdatedAt, a.ID)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

// DeleteAlertRule removes a rule.
func (s *Store) DeleteAlertRule(ctx context.Context, id string) error {
	res, err := s.db.ExecContext(ctx, s.q(`DELETE FROM alert_rules WHERE id = ?`), id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

// MarkAlertFired records that a rule sent a mail.
func (s *Store) MarkAlertFired(ctx context.Context, id string, at time.Time) error {
	_, err := s.db.ExecContext(ctx, s.q(`UPDATE alert_rules SET last_fired_at = ?, fired_count = fired_count + 1 WHERE id = ?`), at.UTC(), id)
	return err
}

// ---------------------------------------------------------------- traffic

// TrafficSample is the traffic of one protocol in one hour.
type TrafficSample struct {
	Bucket    time.Time `json:"bucket"`
	Protocol  string    `json:"protocol"`
	BytesIn   int64     `json:"bytesIn"`
	BytesOut  int64     `json:"bytesOut"`
	PeakConns int       `json:"peakConns"`
}

// AddTraffic adds bytes to an hourly bucket and raises its peak.
func (s *Store) AddTraffic(ctx context.Context, samples []TrafficSample) error {
	if len(samples) == 0 {
		return nil
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	q := s.q(`INSERT INTO traffic_stats (bucket, protocol, bytes_in, bytes_out, peak_conns) VALUES (?, ?, ?, ?, ?)
		ON CONFLICT (bucket, protocol) DO UPDATE SET
			bytes_in = traffic_stats.bytes_in + excluded.bytes_in,
			bytes_out = traffic_stats.bytes_out + excluded.bytes_out,
			peak_conns = CASE WHEN excluded.peak_conns > traffic_stats.peak_conns THEN excluded.peak_conns ELSE traffic_stats.peak_conns END`)
	for _, t := range samples {
		if _, err := tx.ExecContext(ctx, q, t.Bucket.UTC().Truncate(time.Hour), t.Protocol, t.BytesIn, t.BytesOut, t.PeakConns); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// ListTraffic returns the hourly buckets since t, oldest first.
func (s *Store) ListTraffic(ctx context.Context, since time.Time) ([]TrafficSample, error) {
	rows, err := s.db.QueryContext(ctx, s.q(`SELECT bucket, protocol, bytes_in, bytes_out, peak_conns FROM traffic_stats WHERE bucket >= ? ORDER BY bucket`), since.UTC())
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []TrafficSample{}
	for rows.Next() {
		var t TrafficSample
		if err := rows.Scan(&t.Bucket, &t.Protocol, &t.BytesIn, &t.BytesOut, &t.PeakConns); err != nil {
			return nil, err
		}
		out = append(out, t)
	}
	return out, rows.Err()
}

// PruneTraffic deletes buckets older than t.
func (s *Store) PruneTraffic(ctx context.Context, t time.Time) error {
	_, err := s.db.ExecContext(ctx, s.q(`DELETE FROM traffic_stats WHERE bucket < ?`), t.UTC())
	return err
}

// DatabaseSize returns the size of the database in bytes, if known.
func (s *Store) DatabaseSize(ctx context.Context) int64 {
	var n int64
	switch s.driver {
	case "sqlite":
		var pages, size int64
		if s.db.QueryRowContext(ctx, `PRAGMA page_count`).Scan(&pages) == nil && s.db.QueryRowContext(ctx, `PRAGMA page_size`).Scan(&size) == nil {
			n = pages * size
		}
	case "postgres":
		_ = s.db.QueryRowContext(ctx, `SELECT pg_database_size(current_database())`).Scan(&n)
	}
	return n
}
