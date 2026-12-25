package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"strings"
	"time"
)

// ---------------------------------------------------------------- sync jobs

// SyncJob keeps two folders on different systems the same.
type SyncJob struct {
	ID        string     `json:"id"`
	OwnerID   string     `json:"ownerId"` // empty for a job of the server
	OwnerName string     `json:"ownerName"`
	Held      bool       `json:"held"` // the owner's account is gone or disabled
	Name      string     `json:"name"`
	Enabled   bool       `json:"enabled"`
	Config    string     `json:"-"` // JSON (secrets sealed), decoded by the syncer package
	StateKey  string     `json:"-"`
	Failures  int        `json:"failures"`
	LastRunAt *time.Time `json:"lastRunAt,omitempty"`
	NextRunAt *time.Time `json:"nextRunAt,omitempty"`
	CreatedAt time.Time  `json:"createdAt"`
	UpdatedAt time.Time  `json:"updatedAt"`
}

const syncJobCols = `id, owner_id, owner_name, held, name, enabled, config, state_key, failures, last_run_at, next_run_at, created_at, updated_at`

func scanSyncJob(r scanner) (*SyncJob, error) {
	var j SyncJob
	var last, next sql.NullTime
	if err := r.Scan(&j.ID, &j.OwnerID, &j.OwnerName, &j.Held, &j.Name, &j.Enabled, &j.Config, &j.StateKey, &j.Failures, &last, &next, &j.CreatedAt, &j.UpdatedAt); err != nil {
		return nil, err
	}
	j.LastRunAt, j.NextRunAt = timePtr(last), timePtr(next)
	return &j, nil
}

// SyncAll selects the jobs or runs of every owner.
const SyncAll = "*"

// ListSyncJobs returns the jobs of one owner ("" = the server, SyncAll = all).
func (s *Store) ListSyncJobs(ctx context.Context, owner string) ([]*SyncJob, error) {
	q, args := `SELECT `+syncJobCols+` FROM sync_jobs`, []any{}
	switch owner {
	case SyncAll:
	default:
		q += ` WHERE owner_id = ?`
		args = append(args, owner)
	}
	rows, err := s.db.QueryContext(ctx, s.q(q+` ORDER BY name, id`), args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []*SyncJob{}
	for rows.Next() {
		j, err := scanSyncJob(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, j)
	}
	return out, rows.Err()
}

// GetSyncJob returns one job.
func (s *Store) GetSyncJob(ctx context.Context, id string) (*SyncJob, error) {
	j, err := scanSyncJob(s.db.QueryRowContext(ctx, s.q(`SELECT `+syncJobCols+` FROM sync_jobs WHERE id = ?`), id))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	return j, err
}

// CreateSyncJob inserts a job.
func (s *Store) CreateSyncJob(ctx context.Context, j *SyncJob) error {
	if j.ID == "" {
		j.ID = NewID()
	}
	now := time.Now().UTC()
	j.CreatedAt, j.UpdatedAt = now, now
	_, err := s.db.ExecContext(ctx, s.q(`INSERT INTO sync_jobs (id, owner_id, owner_name, name, enabled, config, next_run_at, created_at, updated_at) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)`),
		j.ID, j.OwnerID, j.OwnerName, j.Name, j.Enabled, j.Config, nullTime(j.NextRunAt), now, now)
	return err
}

// UpdateSyncJob saves name, enabled, config and the next run, and forgets
// earlier failures.
func (s *Store) UpdateSyncJob(ctx context.Context, j *SyncJob) error {
	j.UpdatedAt, j.Failures = time.Now().UTC(), 0
	return affected(s.db.ExecContext(ctx, s.q(`UPDATE sync_jobs SET name = ?, enabled = ?, config = ?, next_run_at = ?, failures = 0, updated_at = ? WHERE id = ?`),
		j.Name, j.Enabled, j.Config, nullTime(j.NextRunAt), j.UpdatedAt, j.ID))
}

// SetSyncJobRun records when a job ran, when it runs next and how often it
// failed in a row.
func (s *Store) SetSyncJobRun(ctx context.Context, id string, last, next *time.Time, failures int) error {
	_, err := s.db.ExecContext(ctx, s.q(`UPDATE sync_jobs SET last_run_at = COALESCE(?, last_run_at), next_run_at = ?, failures = ? WHERE id = ?`),
		nullTime(last), nullTime(next), failures, id)
	return err
}

// SetSyncJobConfig replaces the configuration of a job when it is still old.
func (s *Store) SetSyncJobConfig(ctx context.Context, id, old, config string) error {
	_, err := s.db.ExecContext(ctx, s.q(`UPDATE sync_jobs SET config = ? WHERE id = ? AND config = ?`), config, id, old)
	return err
}

// HoldSyncJob puts a job on hold, or releases it.
func (s *Store) HoldSyncJob(ctx context.Context, id string, held bool) error {
	return affected(s.db.ExecContext(ctx, s.q(`UPDATE sync_jobs SET held = ? WHERE id = ?`), held, id))
}

// TakeOverSyncJob makes a user's job a job of the server, managed by an
// administrator. What the job remembers stays valid.
func (s *Store) TakeOverSyncJob(ctx context.Context, id, config, stateKey, by string) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err := affected(tx.ExecContext(ctx, s.q(`UPDATE sync_jobs SET owner_id = '', owner_name = ?, held = ?, config = ?, state_key = ?, updated_at = ? WHERE id = ?`),
		by, false, config, stateKey, time.Now().UTC(), id)); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, s.q(`UPDATE sync_runs SET owner_id = '' WHERE job_id = ?`), id); err != nil {
		return err
	}
	return tx.Commit()
}

// DeleteSyncJob removes a job and what it remembered; its run history stays
// until it expires.
func (s *Store) DeleteSyncJob(ctx context.Context, id string) error {
	return affected(s.db.ExecContext(ctx, s.q(`DELETE FROM sync_jobs WHERE id = ?`), id))
}

// ---------------------------------------------------------------- state

// LoadSyncState returns the remembered items of a job (raw JSON by key).
func (s *Store) LoadSyncState(ctx context.Context, jobID string) (map[string]string, error) {
	rows, err := s.db.QueryContext(ctx, s.q(`SELECT item_key, data FROM sync_state WHERE job_id = ?`), jobID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]string{}
	for rows.Next() {
		var k, v string
		if err := rows.Scan(&k, &v); err != nil {
			return nil, err
		}
		out[k] = v
	}
	return out, rows.Err()
}

// SaveSyncState stores changed items; an empty value removes the item.
func (s *Store) SaveSyncState(ctx context.Context, jobID string, changes map[string]string) error {
	if len(changes) == 0 {
		return nil
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	put, err := tx.PrepareContext(ctx, s.q(`INSERT INTO sync_state (job_id, item_key, data) VALUES (?, ?, ?) ON CONFLICT (job_id, item_key) DO UPDATE SET data = excluded.data`))
	if err != nil {
		return err
	}
	defer put.Close()
	del, err := tx.PrepareContext(ctx, s.q(`DELETE FROM sync_state WHERE job_id = ? AND item_key = ?`))
	if err != nil {
		return err
	}
	defer del.Close()
	for k, v := range changes {
		if v == "" {
			_, err = del.ExecContext(ctx, jobID, k)
		} else {
			_, err = put.ExecContext(ctx, jobID, k, v)
		}
		if err != nil {
			return err
		}
	}
	return tx.Commit()
}

// ResetSyncState forgets everything a job remembered and ties the new,
// empty state to key.
func (s *Store) ResetSyncState(ctx context.Context, jobID, key string) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	for _, q := range []string{`DELETE FROM sync_state WHERE job_id = ?`, `DELETE FROM sync_conflicts WHERE job_id = ?`} {
		if _, err := tx.ExecContext(ctx, s.q(q), jobID); err != nil {
			return err
		}
	}
	if _, err := tx.ExecContext(ctx, s.q(`UPDATE sync_jobs SET state_key = ? WHERE id = ?`), key, jobID); err != nil {
		return err
	}
	return tx.Commit()
}

// ---------------------------------------------------------------- conflicts

// SyncConflict is a file that changed on both sides and waits for a choice.
type SyncConflict struct {
	Key        string          `json:"key"`
	Data       json.RawMessage `json:"data"`
	Resolution string          `json:"resolution"`
	FoundAt    time.Time       `json:"foundAt"`
}

// ListSyncConflicts returns the open conflicts of a job.
func (s *Store) ListSyncConflicts(ctx context.Context, jobID string) ([]*SyncConflict, error) {
	rows, err := s.db.QueryContext(ctx, s.q(`SELECT item_key, data, resolution, found_at FROM sync_conflicts WHERE job_id = ? ORDER BY item_key`), jobID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []*SyncConflict{}
	for rows.Next() {
		var c SyncConflict
		var data string
		if err := rows.Scan(&c.Key, &data, &c.Resolution, &c.FoundAt); err != nil {
			return nil, err
		}
		c.Data = json.RawMessage(data)
		out = append(out, &c)
	}
	return out, rows.Err()
}

// CountSyncConflicts returns the number of open conflicts per job.
func (s *Store) CountSyncConflicts(ctx context.Context) (map[string]int, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT job_id, COUNT(*) FROM sync_conflicts GROUP BY job_id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]int{}
	for rows.Next() {
		var id string
		var n int
		if err := rows.Scan(&id, &n); err != nil {
			return nil, err
		}
		out[id] = n
	}
	return out, rows.Err()
}

// ReplaceSyncConflicts stores the conflicts a run left open. Conflicts that
// were already known keep the time they were found.
func (s *Store) ReplaceSyncConflicts(ctx context.Context, jobID string, list []*SyncConflict) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, s.q(`DELETE FROM sync_conflicts WHERE job_id = ?`), jobID); err != nil {
		return err
	}
	q := s.q(`INSERT INTO sync_conflicts (job_id, item_key, data, resolution, found_at) VALUES (?, ?, ?, ?, ?)`)
	for _, c := range list {
		if _, err := tx.ExecContext(ctx, q, jobID, c.Key, string(c.Data), c.Resolution, c.FoundAt.UTC()); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// ResolveSyncConflict records the choice for one conflict.
func (s *Store) ResolveSyncConflict(ctx context.Context, jobID, key, resolution string) error {
	return affected(s.db.ExecContext(ctx, s.q(`UPDATE sync_conflicts SET resolution = ? WHERE job_id = ? AND item_key = ?`), resolution, jobID, key))
}

// ---------------------------------------------------------------- runs

// SyncRun is one execution (or preview) of a job.
type SyncRun struct {
	ID         string          `json:"id"`
	JobID      string          `json:"jobId"`
	OwnerID    string          `json:"ownerId"`
	JobName    string          `json:"jobName"`
	Kind       string          `json:"kind"`
	Origin     string          `json:"origin"`
	Username   string          `json:"username"`
	Status     string          `json:"status"`
	Summary    json.RawMessage `json:"summary"`
	Changes    int64           `json:"changes"`
	Bytes      int64           `json:"bytes"`
	Error      string          `json:"error"`
	StartedAt  time.Time       `json:"startedAt"`
	FinishedAt *time.Time      `json:"finishedAt,omitempty"`
}

const syncRunCols = `id, job_id, owner_id, job_name, kind, origin, username, status, summary, changes, bytes, error, started_at, finished_at`

func scanSyncRun(r scanner) (*SyncRun, error) {
	var v SyncRun
	var fin sql.NullTime
	var sum string
	if err := r.Scan(&v.ID, &v.JobID, &v.OwnerID, &v.JobName, &v.Kind, &v.Origin, &v.Username, &v.Status, &sum, &v.Changes, &v.Bytes, &v.Error, &v.StartedAt, &fin); err != nil {
		return nil, err
	}
	v.Summary, v.FinishedAt = json.RawMessage(sum), timePtr(fin)
	return &v, nil
}

// CreateSyncRun inserts a run. A new preview replaces the earlier ones of
// the job.
func (s *Store) CreateSyncRun(ctx context.Context, r *SyncRun) error {
	if r.ID == "" {
		r.ID = NewID()
	}
	r.StartedAt = time.Now().UTC()
	if len(r.Summary) == 0 {
		r.Summary = json.RawMessage("{}")
	}
	if r.Kind == "preview" {
		if _, err := s.db.ExecContext(ctx, s.q(`DELETE FROM sync_runs WHERE job_id = ? AND kind = 'preview'`), r.JobID); err != nil {
			return err
		}
	}
	_, err := s.db.ExecContext(ctx, s.q(`INSERT INTO sync_runs (id, job_id, owner_id, job_name, kind, origin, username, status, summary, started_at) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`),
		r.ID, r.JobID, r.OwnerID, r.JobName, r.Kind, r.Origin, r.Username, r.Status, string(r.Summary), r.StartedAt)
	return err
}

// FinishSyncRun stores the outcome of a run.
func (s *Store) FinishSyncRun(ctx context.Context, r *SyncRun) error {
	now := time.Now().UTC()
	r.FinishedAt = &now
	_, err := s.db.ExecContext(ctx, s.q(`UPDATE sync_runs SET status = ?, summary = ?, changes = ?, bytes = ?, error = ?, finished_at = ? WHERE id = ?`),
		r.Status, string(r.Summary), r.Changes, r.Bytes, r.Error, now, r.ID)
	return err
}

// GetSyncRun returns one run.
func (s *Store) GetSyncRun(ctx context.Context, id string) (*SyncRun, error) {
	r, err := scanSyncRun(s.db.QueryRowContext(ctx, s.q(`SELECT `+syncRunCols+` FROM sync_runs WHERE id = ?`), id))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	return r, err
}

// LastSyncPreview returns the last preview of a job.
func (s *Store) LastSyncPreview(ctx context.Context, jobID string) (*SyncRun, error) {
	r, err := scanSyncRun(s.db.QueryRowContext(ctx, s.q(`SELECT `+syncRunCols+` FROM sync_runs WHERE job_id = ? AND kind = 'preview' ORDER BY started_at DESC LIMIT 1`), jobID))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	return r, err
}

// SyncRunFilter selects runs.
type SyncRunFilter struct {
	Owner       string // "" = the server, SyncAll = everybody
	JobID       string
	ChangesOnly bool // leave out runs that found nothing to do
	Since       time.Time
	Limit       int // 0 = no limit
}

// ListSyncRuns returns finished and running runs, newest first (no previews).
func (s *Store) ListSyncRuns(ctx context.Context, f SyncRunFilter) ([]*SyncRun, error) {
	q, args := `SELECT `+syncRunCols+` FROM sync_runs WHERE kind = 'run'`, []any{}
	if f.Owner != SyncAll {
		q += ` AND owner_id = ?`
		args = append(args, f.Owner)
	}
	if f.JobID != "" {
		q += ` AND job_id = ?`
		args = append(args, f.JobID)
	}
	if f.ChangesOnly {
		q += ` AND (changes > 0 OR status <> 'ok')`
	}
	if !f.Since.IsZero() {
		q += ` AND started_at >= ?`
		args = append(args, f.Since.UTC())
	}
	q += ` ORDER BY started_at DESC`
	if f.Limit > 0 {
		q += ` LIMIT ?`
		args = append(args, f.Limit)
	}
	rows, err := s.db.QueryContext(ctx, s.q(q), args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []*SyncRun{}
	for rows.Next() {
		r, err := scanSyncRun(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// FailRunningSyncs marks runs left "running" by a crash or restart.
func (s *Store) FailRunningSyncs(ctx context.Context) error {
	_, err := s.db.ExecContext(ctx, s.q(`UPDATE sync_runs SET status = 'failed', error = 'Interrupted: Portwell stopped during this run. The next run continues where it stopped.', finished_at = ? WHERE status = 'running'`), time.Now().UTC())
	return err
}

// PruneSyncRuns removes old runs of one job ("" = runs of deleted jobs).
// Runs that found nothing to do go after idle already.
func (s *Store) PruneSyncRuns(ctx context.Context, jobID string, before, idle time.Time) error {
	where, args := `job_id = ?`, []any{jobID}
	if jobID == "" {
		where, args = `job_id NOT IN (SELECT id FROM sync_jobs)`, nil
	}
	args = append(args, before.UTC(), idle.UTC())
	_, err := s.db.ExecContext(ctx, s.q(`DELETE FROM sync_runs WHERE `+where+` AND status <> 'running' AND (started_at < ? OR (started_at < ? AND changes = 0 AND status = 'ok'))`), args...)
	return err
}

// PruneSyncSkips removes the lines about skipped items from older runs of a
// job. A folder full of links would otherwise repeat them in every run.
func (s *Store) PruneSyncSkips(ctx context.Context, jobID string, before time.Time) error {
	_, err := s.db.ExecContext(ctx, s.q(`DELETE FROM sync_items WHERE action = 'skip' AND run_id IN (SELECT id FROM sync_runs WHERE job_id = ? AND started_at < ?)`), jobID, before.UTC())
	return err
}

// ---------------------------------------------------------------- audit log

// SyncItem is one line of a run's audit log.
type SyncItem struct {
	Seq    int       `json:"seq"`
	At     time.Time `json:"at"`
	Action string    `json:"action"`
	Side   string    `json:"side"`
	Path   string    `json:"path"`
	Size   int64     `json:"size"`
	OK     bool      `json:"ok"`
	Reason string    `json:"reason"`
	Detail string    `json:"detail"`
}

// AddSyncItems appends lines to the audit log of a run.
func (s *Store) AddSyncItems(ctx context.Context, runID string, items []SyncItem) error {
	if len(items) == 0 {
		return nil
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	st, err := tx.PrepareContext(ctx, s.q(`INSERT INTO sync_items (run_id, seq, at, action, side, path, size, ok, reason, detail) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`))
	if err != nil {
		return err
	}
	defer st.Close()
	clean := func(v string) string { return strings.ReplaceAll(strings.ToValidUTF8(v, "\uFFFD"), "\x00", "\uFFFD") }
	for _, i := range items {
		if _, err := st.ExecContext(ctx, runID, i.Seq, i.At.UTC(), i.Action, i.Side, clean(i.Path), i.Size, i.OK, i.Reason, clean(i.Detail)); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// SyncItemFilter selects lines of a run's audit log.
type SyncItemFilter struct {
	Action string // an action, or "failed"
	Query  string
	After  int // seq
	Limit  int
}

// ListSyncItems returns lines of the audit log in order.
func (s *Store) ListSyncItems(ctx context.Context, runID string, f SyncItemFilter) ([]SyncItem, error) {
	q, args := `SELECT seq, at, action, side, path, size, ok, reason, detail FROM sync_items WHERE run_id = ? AND seq > ?`, []any{runID, f.After}
	switch f.Action {
	case "":
	case "failed":
		q += ` AND ok = ?`
		args = append(args, false)
	default:
		q += ` AND action = ?`
		args = append(args, f.Action)
	}
	if f.Query != "" {
		q += ` AND LOWER(path) LIKE ? ESCAPE '\'`
		args = append(args, "%"+strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`).Replace(strings.ToLower(f.Query))+"%")
	}
	if f.Limit <= 0 || f.Limit > 1000 {
		f.Limit = 200
	}
	rows, err := s.db.QueryContext(ctx, s.q(q+` ORDER BY seq LIMIT ?`), append(args, f.Limit)...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []SyncItem{}
	for rows.Next() {
		var i SyncItem
		if err := rows.Scan(&i.Seq, &i.At, &i.Action, &i.Side, &i.Path, &i.Size, &i.OK, &i.Reason, &i.Detail); err != nil {
			return nil, err
		}
		out = append(out, i)
	}
	return out, rows.Err()
}

// ---------------------------------------------------------------- status mails

// SyncReport is a user's subscription to status mails.
type SyncReport struct {
	UserID string
	Config string
	LastAt *time.Time
	NextAt *time.Time
}

// GetSyncReport returns a user's subscription.
func (s *Store) GetSyncReport(ctx context.Context, userID string) (*SyncReport, error) {
	r := SyncReport{UserID: userID}
	var last, next sql.NullTime
	err := s.db.QueryRowContext(ctx, s.q(`SELECT config, last_at, next_at FROM sync_reports WHERE user_id = ?`), userID).Scan(&r.Config, &last, &next)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	r.LastAt, r.NextAt = timePtr(last), timePtr(next)
	return &r, err
}

// SaveSyncReport creates or replaces a subscription.
func (s *Store) SaveSyncReport(ctx context.Context, r *SyncReport) error {
	_, err := s.db.ExecContext(ctx, s.q(`INSERT INTO sync_reports (user_id, config, last_at, next_at) VALUES (?, ?, ?, ?)
		ON CONFLICT (user_id) DO UPDATE SET config = excluded.config, last_at = excluded.last_at, next_at = excluded.next_at`),
		r.UserID, r.Config, nullTime(r.LastAt), nullTime(r.NextAt))
	return err
}

// DueSyncReports returns the subscriptions whose time has come.
func (s *Store) DueSyncReports(ctx context.Context, now time.Time) ([]*SyncReport, error) {
	rows, err := s.db.QueryContext(ctx, s.q(`SELECT user_id, config, last_at, next_at FROM sync_reports WHERE next_at IS NOT NULL AND next_at <= ?`), now.UTC())
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []*SyncReport
	for rows.Next() {
		var r SyncReport
		var last, next sql.NullTime
		if err := rows.Scan(&r.UserID, &r.Config, &last, &next); err != nil {
			return nil, err
		}
		r.LastAt, r.NextAt = timePtr(last), timePtr(next)
		out = append(out, &r)
	}
	return out, rows.Err()
}
