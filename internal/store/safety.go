package store

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"time"
)

// ---------------------------------------------------------------- quotas

// Quota scopes.
const (
	QuotaUser  = "user"
	QuotaGroup = "group"
	QuotaShare = "share"
)

// Quota is a storage limit for a user, the members of a group or a share.
type Quota struct {
	Scope      string `json:"scope"`
	SubjectID  string `json:"subjectId"`
	LimitBytes int64  `json:"limitBytes"`
}

// ListQuotas returns every quota.
func (s *Store) ListQuotas(ctx context.Context) ([]Quota, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT scope, subject_id, limit_bytes FROM quotas ORDER BY scope, subject_id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Quota{}
	for rows.Next() {
		var q Quota
		if err := rows.Scan(&q.Scope, &q.SubjectID, &q.LimitBytes); err != nil {
			return nil, err
		}
		out = append(out, q)
	}
	return out, rows.Err()
}

// SetQuota creates or changes a quota; limit < 0 removes it.
func (s *Store) SetQuota(ctx context.Context, scope, subjectID string, limit int64) error {
	if limit < 0 {
		_, err := s.db.ExecContext(ctx, s.q(`DELETE FROM quotas WHERE scope = ? AND subject_id = ?`), scope, subjectID)
		return err
	}
	_, err := s.db.ExecContext(ctx, s.q(`INSERT INTO quotas (scope, subject_id, limit_bytes) VALUES (?, ?, ?)
		ON CONFLICT (scope, subject_id) DO UPDATE SET limit_bytes = excluded.limit_bytes`), scope, subjectID, limit)
	return err
}

// QuotaUsage is the measured use of a quota scope ("user:<id>", "share:<id>").
type QuotaUsage struct {
	Key       string     `json:"key"`
	Bytes     int64      `json:"bytes"`
	ScannedAt *time.Time `json:"scannedAt,omitempty"`
	WarnedAt  *time.Time `json:"warnedAt,omitempty"`
}

// ListQuotaUsage returns the stored usage of every scope.
func (s *Store) ListQuotaUsage(ctx context.Context) ([]QuotaUsage, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT scope_key, bytes, scanned_at, warned_at FROM quota_usage`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []QuotaUsage{}
	for rows.Next() {
		var u QuotaUsage
		var sc, wa sql.NullTime
		if err := rows.Scan(&u.Key, &u.Bytes, &sc, &wa); err != nil {
			return nil, err
		}
		u.ScannedAt, u.WarnedAt = timePtr(sc), timePtr(wa)
		out = append(out, u)
	}
	return out, rows.Err()
}

// SaveQuotaUsage stores the usage of a scope.
func (s *Store) SaveQuotaUsage(ctx context.Context, u QuotaUsage) error {
	var sc, wa any
	if u.ScannedAt != nil {
		sc = u.ScannedAt.UTC()
	}
	if u.WarnedAt != nil {
		wa = u.WarnedAt.UTC()
	}
	_, err := s.db.ExecContext(ctx, s.q(`INSERT INTO quota_usage (scope_key, bytes, scanned_at, warned_at) VALUES (?, ?, ?, ?)
		ON CONFLICT (scope_key) DO UPDATE SET bytes = excluded.bytes, scanned_at = excluded.scanned_at, warned_at = excluded.warned_at`),
		u.Key, u.Bytes, sc, wa)
	return err
}

// DeleteQuotaUsage forgets the usage of a scope.
func (s *Store) DeleteQuotaUsage(ctx context.Context, key string) error {
	_, err := s.db.ExecContext(ctx, s.q(`DELETE FROM quota_usage WHERE scope_key = ?`), key)
	return err
}

// GroupMemberIDs returns the ids of a group's members.
func (s *Store) GroupMemberIDs(ctx context.Context, groupID string) ([]string, error) {
	rows, err := s.db.QueryContext(ctx, s.q(`SELECT user_id FROM group_members WHERE group_id = ?`), groupID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		out = append(out, id)
	}
	return out, rows.Err()
}

// ---------------------------------------------------------------- recycle bin

// Recycle bin kinds.
const (
	BinTrash      = "trash"
	BinQuarantine = "quarantine"
)

// BinItem is a deleted file or folder, or a quarantined upload.
type BinItem struct {
	ID        string    `json:"id"`
	Kind      string    `json:"kind"`
	BackendID string    `json:"backendId"`
	Path      string    `json:"path"`
	Stored    string    `json:"-"`
	IsDir     bool      `json:"isDir"`
	Size      int64     `json:"size"`
	UserID    string    `json:"userId"`
	Username  string    `json:"username"`
	Detail    string    `json:"detail,omitempty"`
	DeletedAt time.Time `json:"deletedAt"`
}

const binCols = `id, kind, backend_id, path, stored, is_dir, size, user_id, username, detail, deleted_at`

func scanBin(r scanner) (*BinItem, error) {
	var b BinItem
	if err := r.Scan(&b.ID, &b.Kind, &b.BackendID, &b.Path, &b.Stored, &b.IsDir, &b.Size, &b.UserID, &b.Username, &b.Detail, &b.DeletedAt); err != nil {
		return nil, err
	}
	b.DeletedAt = b.DeletedAt.UTC()
	return &b, nil
}

// AddBinItem stores a recycle bin entry.
func (s *Store) AddBinItem(ctx context.Context, b *BinItem) error {
	if b.ID == "" {
		b.ID = NewID()
	}
	if b.DeletedAt.IsZero() {
		b.DeletedAt = now()
	}
	_, err := s.db.ExecContext(ctx, s.q(`INSERT INTO recycle_bin (`+binCols+`) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`),
		b.ID, b.Kind, b.BackendID, b.Path, b.Stored, b.IsDir, b.Size, b.UserID, b.Username, b.Detail, b.DeletedAt.UTC())
	return err
}

// ListBinItems returns entries of a kind, newest first; backendIDs limits
// the result when not empty.
func (s *Store) ListBinItems(ctx context.Context, kind string, backendIDs []string) ([]*BinItem, error) {
	where, args := `kind = ?`, []any{kind}
	if backendIDs != nil {
		if len(backendIDs) == 0 {
			return []*BinItem{}, nil
		}
		where += ` AND backend_id IN (?` + strings.Repeat(", ?", len(backendIDs)-1) + `)`
		for _, id := range backendIDs {
			args = append(args, id)
		}
	}
	return s.binItems(ctx, `WHERE `+where+` ORDER BY deleted_at DESC`, args...)
}

func (s *Store) binItems(ctx context.Context, tail string, args ...any) ([]*BinItem, error) {
	rows, err := s.db.QueryContext(ctx, s.q(`SELECT `+binCols+` FROM recycle_bin `+tail), args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []*BinItem{}
	for rows.Next() {
		b, err := scanBin(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, b)
	}
	return out, rows.Err()
}

// GetBinItem returns one entry.
func (s *Store) GetBinItem(ctx context.Context, id string) (*BinItem, error) {
	b, err := scanBin(s.db.QueryRowContext(ctx, s.q(`SELECT `+binCols+` FROM recycle_bin WHERE id = ?`), id))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	return b, err
}

// DeleteBinItem removes an entry.
func (s *Store) DeleteBinItem(ctx context.Context, id string) error {
	return affected(s.db.ExecContext(ctx, s.q(`DELETE FROM recycle_bin WHERE id = ?`), id))
}

// ExpiredBinItems returns entries of a kind deleted before t.
func (s *Store) ExpiredBinItems(ctx context.Context, kind string, t time.Time) ([]*BinItem, error) {
	return s.binItems(ctx, `WHERE kind = ? AND deleted_at < ? ORDER BY deleted_at`, kind, t.UTC())
}

// ---------------------------------------------------------------- versions

// FileVersion is an earlier content of a file.
type FileVersion struct {
	ID        string    `json:"id"`
	BackendID string    `json:"-"`
	Path      string    `json:"-"`
	Stored    string    `json:"-"`
	Size      int64     `json:"size"`
	ModTime   time.Time `json:"modTime"`
	UserID    string    `json:"userId"`
	Username  string    `json:"username"`
	CreatedAt time.Time `json:"createdAt"`
}

const versionCols = `id, backend_id, path, stored, size, mod_time, user_id, username, created_at`

func scanVersion(r scanner) (*FileVersion, error) {
	var v FileVersion
	if err := r.Scan(&v.ID, &v.BackendID, &v.Path, &v.Stored, &v.Size, &v.ModTime, &v.UserID, &v.Username, &v.CreatedAt); err != nil {
		return nil, err
	}
	v.ModTime, v.CreatedAt = v.ModTime.UTC(), v.CreatedAt.UTC()
	return &v, nil
}

func (s *Store) versions(ctx context.Context, tail string, args ...any) ([]*FileVersion, error) {
	rows, err := s.db.QueryContext(ctx, s.q(`SELECT `+versionCols+` FROM file_versions `+tail), args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []*FileVersion{}
	for rows.Next() {
		v, err := scanVersion(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, v)
	}
	return out, rows.Err()
}

// AddVersion stores a version entry.
func (s *Store) AddVersion(ctx context.Context, v *FileVersion) error {
	if v.ID == "" {
		v.ID = NewID()
	}
	if v.CreatedAt.IsZero() {
		v.CreatedAt = now()
	}
	_, err := s.db.ExecContext(ctx, s.q(`INSERT INTO file_versions (`+versionCols+`) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)`),
		v.ID, v.BackendID, v.Path, v.Stored, v.Size, v.ModTime.UTC(), v.UserID, v.Username, v.CreatedAt.UTC())
	return err
}

// ListVersions returns the versions of a file, newest first.
func (s *Store) ListVersions(ctx context.Context, backendID, path string) ([]*FileVersion, error) {
	return s.versions(ctx, `WHERE backend_id = ? AND path = ? ORDER BY created_at DESC`, backendID, path)
}

// GetVersion returns one version.
func (s *Store) GetVersion(ctx context.Context, id string) (*FileVersion, error) {
	v, err := scanVersion(s.db.QueryRowContext(ctx, s.q(`SELECT `+versionCols+` FROM file_versions WHERE id = ?`), id))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	return v, err
}

// DeleteVersion removes a version entry.
func (s *Store) DeleteVersion(ctx context.Context, id string) error {
	return affected(s.db.ExecContext(ctx, s.q(`DELETE FROM file_versions WHERE id = ?`), id))
}

// ExpiredVersions returns versions created before t.
func (s *Store) ExpiredVersions(ctx context.Context, t time.Time) ([]*FileVersion, error) {
	return s.versions(ctx, `WHERE created_at < ? ORDER BY created_at`, t.UTC())
}

// MoveVersions makes the versions of a file or folder follow a move on the
// same backend.
func (s *Store) MoveVersions(ctx context.Context, backendID, from, to string) error {
	if _, err := s.db.ExecContext(ctx, s.q(`UPDATE file_versions SET path = ? WHERE backend_id = ? AND path = ?`), to, backendID, from); err != nil {
		return err
	}
	list, err := s.versions(ctx, `WHERE backend_id = ? AND path LIKE ?`, backendID, likePrefix(from)+"/%")
	if err != nil {
		return err
	}
	for _, v := range list {
		if !strings.HasPrefix(v.Path, from+"/") {
			continue
		}
		np := to + strings.TrimPrefix(v.Path, from)
		if _, err := s.db.ExecContext(ctx, s.q(`UPDATE file_versions SET path = ? WHERE id = ?`), np, v.ID); err != nil {
			return err
		}
	}
	return nil
}

// likePrefix escapes the LIKE wildcards of a literal prefix.
func likePrefix(p string) string {
	return strings.NewReplacer("%", "_", "_", "_").Replace(p) // "_" matches any one char; checked again in Go
}

// VersionStats sums the stored versions.
func (s *Store) VersionStats(ctx context.Context) (count, bytes int64, err error) {
	err = s.db.QueryRowContext(ctx, `SELECT COUNT(*), COALESCE(SUM(size), 0) FROM file_versions`).Scan(&count, &bytes)
	return
}

// BinStats sums the recycle bin entries of a kind.
func (s *Store) BinStats(ctx context.Context, kind string) (count, bytes int64, err error) {
	err = s.db.QueryRowContext(ctx, s.q(`SELECT COUNT(*), COALESCE(SUM(size), 0) FROM recycle_bin WHERE kind = ?`), kind).Scan(&count, &bytes)
	return
}
