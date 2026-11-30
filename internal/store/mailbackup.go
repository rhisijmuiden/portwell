package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"os/exec"
	"strings"
	"time"
)

// ---------------------------------------------------------------- mail log

// MailLogEntry is one sent (or failed) mail.
type MailLogEntry struct {
	ID         string    `json:"id"`
	Recipients string    `json:"recipients"`
	Subject    string    `json:"subject"`
	Template   string    `json:"template"`
	OK         bool      `json:"ok"`
	Error      string    `json:"error"`
	CreatedAt  time.Time `json:"createdAt"`
}

// AddMailLog records a sent mail and keeps the log to the last 1000 rows.
func (s *Store) AddMailLog(ctx context.Context, e MailLogEntry) error {
	if e.ID == "" {
		e.ID = NewID()
	}
	_, err := s.db.ExecContext(ctx, s.q(`INSERT INTO mail_log (id, recipients, subject, template, ok, error, created_at) VALUES (?, ?, ?, ?, ?, ?, ?)`),
		e.ID, e.Recipients, e.Subject, e.Template, e.OK, e.Error, time.Now().UTC())
	if err != nil {
		return err
	}
	_, _ = s.db.ExecContext(ctx, s.q(`DELETE FROM mail_log WHERE created_at < ?`), time.Now().UTC().AddDate(0, 0, -90))
	return nil
}

// ListMailLog returns the most recent mails.
func (s *Store) ListMailLog(ctx context.Context, limit int) ([]MailLogEntry, error) {
	if limit <= 0 || limit > 500 {
		limit = 100
	}
	rows, err := s.db.QueryContext(ctx, s.q(`SELECT id, recipients, subject, template, ok, error, created_at FROM mail_log ORDER BY created_at DESC LIMIT ?`), limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []MailLogEntry{}
	for rows.Next() {
		var e MailLogEntry
		if err := rows.Scan(&e.ID, &e.Recipients, &e.Subject, &e.Template, &e.OK, &e.Error, &e.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, e)
	}
	return out, rows.Err()
}

// ---------------------------------------------------------------- backup jobs

// BackupJob is a scheduled backup to a remote target.
type BackupJob struct {
	ID        string     `json:"id"`
	Name      string     `json:"name"`
	Enabled   bool       `json:"enabled"`
	Config    string     `json:"-"` // JSON, secrets sealed
	LastRunAt *time.Time `json:"lastRunAt,omitempty"`
	NextRunAt *time.Time `json:"nextRunAt,omitempty"`
	CreatedAt time.Time  `json:"createdAt"`
	UpdatedAt time.Time  `json:"updatedAt"`
}

const jobCols = `id, name, enabled, config, last_run_at, next_run_at, created_at, updated_at`

func scanJob(r scanner) (*BackupJob, error) {
	var j BackupJob
	var last, next sql.NullTime
	if err := r.Scan(&j.ID, &j.Name, &j.Enabled, &j.Config, &last, &next, &j.CreatedAt, &j.UpdatedAt); err != nil {
		return nil, err
	}
	if last.Valid {
		t := last.Time
		j.LastRunAt = &t
	}
	if next.Valid {
		t := next.Time
		j.NextRunAt = &t
	}
	return &j, nil
}

func nullTime(t *time.Time) any {
	if t == nil {
		return nil
	}
	return t.UTC()
}

// ListBackupJobs returns all backup jobs.
func (s *Store) ListBackupJobs(ctx context.Context) ([]*BackupJob, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT `+jobCols+` FROM backup_jobs ORDER BY name`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []*BackupJob{}
	for rows.Next() {
		j, err := scanJob(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, j)
	}
	return out, rows.Err()
}

// GetBackupJob returns one job.
func (s *Store) GetBackupJob(ctx context.Context, id string) (*BackupJob, error) {
	j, err := scanJob(s.db.QueryRowContext(ctx, s.q(`SELECT `+jobCols+` FROM backup_jobs WHERE id = ?`), id))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	return j, err
}

// CreateBackupJob inserts a job.
func (s *Store) CreateBackupJob(ctx context.Context, j *BackupJob) error {
	if j.ID == "" {
		j.ID = NewID()
	}
	now := time.Now().UTC()
	j.CreatedAt, j.UpdatedAt = now, now
	_, err := s.db.ExecContext(ctx, s.q(`INSERT INTO backup_jobs (id, name, enabled, config, next_run_at, created_at, updated_at) VALUES (?, ?, ?, ?, ?, ?, ?)`),
		j.ID, j.Name, j.Enabled, j.Config, nullTime(j.NextRunAt), now, now)
	if isUnique(err) {
		return ErrConflict
	}
	return err
}

// UpdateBackupJob saves name, enabled, config and the next run.
func (s *Store) UpdateBackupJob(ctx context.Context, j *BackupJob) error {
	j.UpdatedAt = time.Now().UTC()
	res, err := s.db.ExecContext(ctx, s.q(`UPDATE backup_jobs SET name = ?, enabled = ?, config = ?, next_run_at = ?, updated_at = ? WHERE id = ?`),
		j.Name, j.Enabled, j.Config, nullTime(j.NextRunAt), j.UpdatedAt, j.ID)
	if isUnique(err) {
		return ErrConflict
	}
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

// SetBackupJobRun records when a job last ran and when it runs next.
func (s *Store) SetBackupJobRun(ctx context.Context, id string, last, next *time.Time) error {
	_, err := s.db.ExecContext(ctx, s.q(`UPDATE backup_jobs SET last_run_at = COALESCE(?, last_run_at), next_run_at = ? WHERE id = ?`),
		nullTime(last), nullTime(next), id)
	return err
}

// DeleteBackupJob removes a job (its run history stays).
func (s *Store) DeleteBackupJob(ctx context.Context, id string) error {
	res, err := s.db.ExecContext(ctx, s.q(`DELETE FROM backup_jobs WHERE id = ?`), id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

// ---------------------------------------------------------------- backup runs

// BackupRun is one backup or restore execution.
type BackupRun struct {
	ID         string     `json:"id"`
	JobID      string     `json:"jobId"`
	JobName    string     `json:"jobName"`
	Kind       string     `json:"kind"`   // full | incremental | restore
	Status     string     `json:"status"` // running | ok | failed
	SetID      string     `json:"setId"`
	Files      int64      `json:"files"`
	Bytes      int64      `json:"bytes"`
	Error      string     `json:"error"`
	Log        string     `json:"log,omitempty"`
	StartedAt  time.Time  `json:"startedAt"`
	FinishedAt *time.Time `json:"finishedAt,omitempty"`
}

const runCols = `id, job_id, job_name, kind, status, set_id, files, bytes, error, log, started_at, finished_at`

func scanRun(r scanner) (*BackupRun, error) {
	var b BackupRun
	var fin sql.NullTime
	if err := r.Scan(&b.ID, &b.JobID, &b.JobName, &b.Kind, &b.Status, &b.SetID, &b.Files, &b.Bytes, &b.Error, &b.Log, &b.StartedAt, &fin); err != nil {
		return nil, err
	}
	if fin.Valid {
		t := fin.Time
		b.FinishedAt = &t
	}
	return &b, nil
}

// CreateBackupRun inserts a run.
func (s *Store) CreateBackupRun(ctx context.Context, b *BackupRun) error {
	if b.ID == "" {
		b.ID = NewID()
	}
	b.StartedAt = time.Now().UTC()
	_, err := s.db.ExecContext(ctx, s.q(`INSERT INTO backup_runs (id, job_id, job_name, kind, status, set_id, started_at) VALUES (?, ?, ?, ?, ?, ?, ?)`),
		b.ID, b.JobID, b.JobName, b.Kind, b.Status, b.SetID, b.StartedAt)
	return err
}

// FinishBackupRun stores the outcome of a run.
func (s *Store) FinishBackupRun(ctx context.Context, b *BackupRun) error {
	t := time.Now().UTC()
	b.FinishedAt = &t
	_, err := s.db.ExecContext(ctx, s.q(`UPDATE backup_runs SET status = ?, kind = ?, set_id = ?, files = ?, bytes = ?, error = ?, log = ?, finished_at = ? WHERE id = ?`),
		b.Status, b.Kind, b.SetID, b.Files, b.Bytes, b.Error, b.Log, t, b.ID)
	return err
}

// ListBackupRuns returns recent runs, optionally for one job.
func (s *Store) ListBackupRuns(ctx context.Context, jobID string, limit int) ([]*BackupRun, error) {
	if limit <= 0 || limit > 500 {
		limit = 50
	}
	q := `SELECT ` + runCols + ` FROM backup_runs`
	args := []any{}
	if jobID != "" {
		q += ` WHERE job_id = ?`
		args = append(args, jobID)
	}
	q += ` ORDER BY started_at DESC LIMIT ?`
	args = append(args, limit)
	rows, err := s.db.QueryContext(ctx, s.q(q), args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []*BackupRun{}
	for rows.Next() {
		b, err := scanRun(rows)
		if err != nil {
			return nil, err
		}
		b.Log = "" // fetched per run
		out = append(out, b)
	}
	return out, rows.Err()
}

// GetBackupRun returns one run including its log.
func (s *Store) GetBackupRun(ctx context.Context, id string) (*BackupRun, error) {
	b, err := scanRun(s.db.QueryRowContext(ctx, s.q(`SELECT `+runCols+` FROM backup_runs WHERE id = ?`), id))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	return b, err
}

// FailRunningBackups marks runs left "running" by a crash or restart as failed.
func (s *Store) FailRunningBackups(ctx context.Context) error {
	_, err := s.db.ExecContext(ctx, s.q(`UPDATE backup_runs SET status = 'failed', error = 'Interrupted: Portwell stopped during this run.', finished_at = ? WHERE status = 'running'`), time.Now().UTC())
	return err
}

// ---------------------------------------------------------------- snapshots

// Snapshot writes a consistent copy of the database to path. SQLite uses
// VACUUM INTO; PostgreSQL uses pg_dump (which must be on the PATH).
func (s *Store) Snapshot(ctx context.Context, path, dsn string) error {
	switch s.driver {
	case "sqlite":
		_, err := s.db.ExecContext(ctx, `VACUUM INTO '`+strings.ReplaceAll(path, "'", "''")+`'`)
		return err
	case "postgres":
		bin, err := exec.LookPath("pg_dump")
		if err != nil {
			return fmt.Errorf("pg_dump is not installed on this server, so the PostgreSQL database cannot be backed up (install the PostgreSQL client tools)")
		}
		cmd := exec.CommandContext(ctx, bin, "--clean", "--if-exists", "--no-owner", "--file", path, dsn)
		if out, err := cmd.CombinedOutput(); err != nil {
			return fmt.Errorf("pg_dump: %v: %s", err, strings.TrimSpace(string(out)))
		}
		return nil
	}
	return fmt.Errorf("unsupported driver %s", s.driver)
}
