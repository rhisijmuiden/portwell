package store

import (
	"context"
	"database/sql"
	"errors"
	"time"
)

// Backend is a storage location an admin connected (local disk, SMB, NFS, FTP).
type Backend struct {
	ID        string    `json:"id"`
	Name      string    `json:"name"`
	Type      string    `json:"type"`
	Config    string    `json:"-"` // JSON with sealed secrets
	Enabled   bool      `json:"enabled"`
	CreatedAt time.Time `json:"createdAt"`
	UpdatedAt time.Time `json:"updatedAt"`
}

func scanBackend(r scanner) (*Backend, error) {
	var b Backend
	err := r.Scan(&b.ID, &b.Name, &b.Type, &b.Config, &b.Enabled, &b.CreatedAt, &b.UpdatedAt)
	return &b, err
}

const backendCols = `id, name, type, config, enabled, created_at, updated_at`

// ListBackends returns all storage backends.
func (s *Store) ListBackends(ctx context.Context) ([]*Backend, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT `+backendCols+` FROM storage_backends ORDER BY name`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []*Backend{}
	for rows.Next() {
		b, err := scanBackend(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, b)
	}
	return out, rows.Err()
}

// GetBackend returns one backend.
func (s *Store) GetBackend(ctx context.Context, id string) (*Backend, error) {
	b, err := scanBackend(s.db.QueryRowContext(ctx, s.q(`SELECT `+backendCols+` FROM storage_backends WHERE id = ?`), id))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	return b, err
}

// CreateBackend inserts b.
func (s *Store) CreateBackend(ctx context.Context, b *Backend) error {
	if b.ID == "" {
		b.ID = NewID()
	}
	b.CreatedAt, b.UpdatedAt = now(), now()
	_, err := s.db.ExecContext(ctx, s.q(`INSERT INTO storage_backends (id, name, type, config, enabled, created_at, updated_at) VALUES (?, ?, ?, ?, ?, ?, ?)`),
		b.ID, b.Name, b.Type, b.Config, b.Enabled, b.CreatedAt, b.UpdatedAt)
	if isUnique(err) {
		return ErrConflict
	}
	return err
}

// UpdateBackend saves b.
func (s *Store) UpdateBackend(ctx context.Context, b *Backend) error {
	b.UpdatedAt = now()
	res, err := s.db.ExecContext(ctx, s.q(`UPDATE storage_backends SET name = ?, type = ?, config = ?, enabled = ?, updated_at = ? WHERE id = ?`),
		b.Name, b.Type, b.Config, b.Enabled, b.UpdatedAt, b.ID)
	if isUnique(err) {
		return ErrConflict
	}
	return affected(res, err)
}

// DeleteBackend removes a backend that no share or personal folder uses.
func (s *Store) DeleteBackend(ctx context.Context, id string) error {
	var n int
	if err := s.db.QueryRowContext(ctx, s.q(`SELECT COUNT(*) FROM shares WHERE backend_id = ?`), id).Scan(&n); err != nil {
		return err
	}
	if n > 0 {
		return ErrInUse
	}
	n, err := s.BackendFolderCount(ctx, id)
	if err != nil {
		return err
	}
	if n > 0 {
		return ErrInUse
	}
	res, err := s.db.ExecContext(ctx, s.q(`DELETE FROM storage_backends WHERE id = ?`), id)
	return affected(res, err)
}

// Share is a folder on a backend that is offered to users and groups.
type Share struct {
	ID          string    `json:"id"`
	Name        string    `json:"name"`
	BackendID   string    `json:"backendId"`
	Path        string    `json:"path"`
	Description string    `json:"description"`
	Enabled     bool      `json:"enabled"`
	CreatedAt   time.Time `json:"createdAt"`
	UpdatedAt   time.Time `json:"updatedAt"`
}

const shareCols = `id, name, backend_id, path, description, enabled, created_at, updated_at`

func scanShare(r scanner) (*Share, error) {
	var sh Share
	err := r.Scan(&sh.ID, &sh.Name, &sh.BackendID, &sh.Path, &sh.Description, &sh.Enabled, &sh.CreatedAt, &sh.UpdatedAt)
	return &sh, err
}

// ListShares returns all shares.
func (s *Store) ListShares(ctx context.Context) ([]*Share, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT `+shareCols+` FROM shares ORDER BY name`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []*Share{}
	for rows.Next() {
		sh, err := scanShare(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, sh)
	}
	return out, rows.Err()
}

// GetShare returns one share.
func (s *Store) GetShare(ctx context.Context, id string) (*Share, error) {
	sh, err := scanShare(s.db.QueryRowContext(ctx, s.q(`SELECT `+shareCols+` FROM shares WHERE id = ?`), id))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	return sh, err
}

// CreateShare inserts sh.
func (s *Store) CreateShare(ctx context.Context, sh *Share) error {
	if sh.ID == "" {
		sh.ID = NewID()
	}
	sh.CreatedAt, sh.UpdatedAt = now(), now()
	_, err := s.db.ExecContext(ctx, s.q(`INSERT INTO shares (id, name, backend_id, path, description, enabled, created_at, updated_at) VALUES (?, ?, ?, ?, ?, ?, ?, ?)`),
		sh.ID, sh.Name, sh.BackendID, sh.Path, sh.Description, sh.Enabled, sh.CreatedAt, sh.UpdatedAt)
	if isUnique(err) {
		return ErrConflict
	}
	return err
}

// UpdateShare saves sh.
func (s *Store) UpdateShare(ctx context.Context, sh *Share) error {
	sh.UpdatedAt = now()
	res, err := s.db.ExecContext(ctx, s.q(`UPDATE shares SET name = ?, backend_id = ?, path = ?, description = ?, enabled = ?, updated_at = ? WHERE id = ?`),
		sh.Name, sh.BackendID, sh.Path, sh.Description, sh.Enabled, sh.UpdatedAt, sh.ID)
	if isUnique(err) {
		return ErrConflict
	}
	return affected(res, err)
}

// DeleteShare removes a share and its grants.
func (s *Store) DeleteShare(ctx context.Context, id string) error {
	res, err := s.db.ExecContext(ctx, s.q(`DELETE FROM shares WHERE id = ?`), id)
	return affected(res, err)
}

// Grant gives a user or group access to a share. Perms nil means "use
// the group's default permissions".
type Grant struct {
	ShareID     string  `json:"shareId"`
	SubjectType string  `json:"subjectType"` // user | group
	SubjectID   string  `json:"subjectId"`
	Perms       *string `json:"perms"`
}

// ShareGrants lists the grants of a share.
func (s *Store) ShareGrants(ctx context.Context, shareID string) ([]Grant, error) {
	return s.grants(ctx, `WHERE share_id = ?`, shareID)
}

// AllGrants lists every grant.
func (s *Store) AllGrants(ctx context.Context) ([]Grant, error) { return s.grants(ctx, "") }

func (s *Store) grants(ctx context.Context, where string, args ...any) ([]Grant, error) {
	rows, err := s.db.QueryContext(ctx, s.q(`SELECT share_id, subject_type, subject_id, perms FROM share_grants `+where+` ORDER BY subject_type, subject_id`), args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Grant{}
	for rows.Next() {
		var g Grant
		var p sql.NullString
		if err := rows.Scan(&g.ShareID, &g.SubjectType, &g.SubjectID, &p); err != nil {
			return nil, err
		}
		if p.Valid {
			v := p.String
			g.Perms = &v
		}
		out = append(out, g)
	}
	return out, rows.Err()
}

// SetShareGrants replaces the grants of a share.
func (s *Store) SetShareGrants(ctx context.Context, shareID string, grants []Grant) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, s.q(`DELETE FROM share_grants WHERE share_id = ?`), shareID); err != nil {
		return err
	}
	for _, g := range grants {
		var p any
		if g.Perms != nil {
			p = *g.Perms
		}
		if _, err := tx.ExecContext(ctx, s.q(`INSERT INTO share_grants (share_id, subject_type, subject_id, perms) VALUES (?, ?, ?, ?) ON CONFLICT (share_id, subject_type, subject_id) DO UPDATE SET perms = excluded.perms`),
			shareID, g.SubjectType, g.SubjectID, p); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// ---------------------------------------------------------------- audit

// AuditEvent is one entry of the activity log.
type AuditEvent struct {
	ID         string    `json:"id"`
	At         time.Time `json:"at"`
	UserID     string    `json:"userId"`
	Username   string    `json:"username"`
	Protocol   string    `json:"protocol"`
	Action     string    `json:"action"`
	Path       string    `json:"path"`
	Target     string    `json:"target,omitempty"`
	RemoteAddr string    `json:"remoteAddr"`
	Bytes      int64     `json:"bytes"`
	OK         bool      `json:"ok"`
	Detail     string    `json:"detail,omitempty"`
}

// InsertAudit writes events in one transaction.
func (s *Store) InsertAudit(ctx context.Context, events []AuditEvent) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	q := s.q(`INSERT INTO audit_log (id, at, user_id, username, protocol, action, path, target, remote_addr, bytes, ok, detail) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`)
	for _, e := range events {
		if e.ID == "" {
			e.ID = NewID()
		}
		if _, err := tx.ExecContext(ctx, q, e.ID, e.At.UTC(), e.UserID, e.Username, e.Protocol, e.Action, e.Path, e.Target, e.RemoteAddr, e.Bytes, e.OK, e.Detail); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// ListAudit returns the newest events, optionally before a time.
func (s *Store) ListAudit(ctx context.Context, limit int, before time.Time, userID string) ([]AuditEvent, error) {
	if limit <= 0 || limit > 1000 {
		limit = 100
	}
	if before.IsZero() {
		before = now().Add(time.Minute)
	}
	where, args := `at < ?`, []any{before.UTC()}
	if userID != "" {
		where += ` AND user_id = ?`
		args = append(args, userID)
	}
	args = append(args, limit)
	rows, err := s.db.QueryContext(ctx, s.q(`SELECT id, at, user_id, username, protocol, action, path, target, remote_addr, bytes, ok, detail FROM audit_log WHERE `+where+` ORDER BY at DESC LIMIT ?`), args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []AuditEvent{}
	for rows.Next() {
		var e AuditEvent
		if err := rows.Scan(&e.ID, &e.At, &e.UserID, &e.Username, &e.Protocol, &e.Action, &e.Path, &e.Target, &e.RemoteAddr, &e.Bytes, &e.OK, &e.Detail); err != nil {
			return nil, err
		}
		out = append(out, e)
	}
	return out, rows.Err()
}

// PruneAudit deletes events older than t.
func (s *Store) PruneAudit(ctx context.Context, t time.Time) error {
	_, err := s.db.ExecContext(ctx, s.q(`DELETE FROM audit_log WHERE at < ?`), t.UTC())
	return err
}

// UserGrants lists the share grants set directly for a user.
func (s *Store) UserGrants(ctx context.Context, userID string) ([]Grant, error) {
	return s.grants(ctx, `WHERE subject_type = 'user' AND subject_id = ?`, userID)
}

// SetUserGrants replaces the share grants set directly for a user. A grant
// with an empty permission list means "no access" (it overrides groups).
func (s *Store) SetUserGrants(ctx context.Context, userID string, grants []Grant) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, s.q(`DELETE FROM share_grants WHERE subject_type = 'user' AND subject_id = ?`), userID); err != nil {
		return err
	}
	for _, g := range grants {
		p := ""
		if g.Perms != nil {
			p = *g.Perms
		}
		if _, err := tx.ExecContext(ctx, s.q(`INSERT INTO share_grants (share_id, subject_type, subject_id, perms) VALUES (?, 'user', ?, ?) ON CONFLICT (share_id, subject_type, subject_id) DO UPDATE SET perms = excluded.perms`),
			g.ShareID, userID, p); err != nil {
			return err
		}
	}
	return tx.Commit()
}
