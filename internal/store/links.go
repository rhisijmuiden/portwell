package store

import (
	"context"
	"database/sql"
	"errors"
	"time"
)

// Link is a public sharing link to a file or folder.
type Link struct {
	ID           string     `json:"id"`
	TokenHash    string     `json:"-"`
	TokenSealed  string     `json:"-"`
	UserID       string     `json:"userId"`
	Username     string     `json:"username"`
	Path         string     `json:"path"`
	IsDir        bool       `json:"isDir"`
	AllowUpload  bool       `json:"allowUpload"`
	PasswordHash string     `json:"-"`
	ExpiresAt    *time.Time `json:"expiresAt,omitempty"`
	MaxDownloads int        `json:"maxDownloads"`
	Downloads    int        `json:"downloads"`
	CreatedAt    time.Time  `json:"createdAt"`
	LastUsedAt   *time.Time `json:"lastUsedAt,omitempty"`

	// Kind is "share" (view and download) or "request" (an outside party
	// uploads files into the folder without seeing it).
	Kind        string `json:"kind"`
	Title       string `json:"title"`
	Message     string `json:"message"`
	Notify      bool   `json:"notify"`
	RequireName bool   `json:"requireName"`
	Uploads     int    `json:"uploads"`
	MaxUploads  int    `json:"maxUploads"`
}

// Link kinds.
const (
	LinkShare   = "share"
	LinkRequest = "request"
)

// IsRequest reports whether the link is an upload request.
func (l *Link) IsRequest() bool { return l.Kind == LinkRequest }

// HasPassword reports whether the link is protected by a password.
func (l *Link) HasPassword() bool { return l.PasswordHash != "" }

// Expired reports whether the link can no longer be used.
func (l *Link) Expired() bool {
	if l.ExpiresAt != nil && time.Now().After(*l.ExpiresAt) {
		return true
	}
	if l.IsRequest() {
		return l.MaxUploads > 0 && l.Uploads >= l.MaxUploads
	}
	return l.MaxDownloads > 0 && l.Downloads >= l.MaxDownloads
}

const linkCols = `l.id, l.token_hash, l.token_sealed, l.user_id, COALESCE(u.username, ''), l.path, l.is_dir, l.allow_upload,
	l.password_hash, l.expires_at, l.max_downloads, l.downloads, l.created_at, l.last_used_at,
	l.kind, l.title, l.message, l.notify, l.require_name, l.uploads, l.max_uploads`

func scanLink(r scanner) (*Link, error) {
	var l Link
	var exp, used sql.NullTime
	if err := r.Scan(&l.ID, &l.TokenHash, &l.TokenSealed, &l.UserID, &l.Username, &l.Path, &l.IsDir, &l.AllowUpload,
		&l.PasswordHash, &exp, &l.MaxDownloads, &l.Downloads, &l.CreatedAt, &used,
		&l.Kind, &l.Title, &l.Message, &l.Notify, &l.RequireName, &l.Uploads, &l.MaxUploads); err != nil {
		return nil, err
	}
	l.ExpiresAt, l.LastUsedAt = timePtr(exp), timePtr(used)
	l.CreatedAt = l.CreatedAt.UTC()
	return &l, nil
}

// CreateLink stores a new link.
func (s *Store) CreateLink(ctx context.Context, l *Link) error {
	if l.ID == "" {
		l.ID = NewID()
	}
	l.CreatedAt = now()
	if l.Kind == "" {
		l.Kind = LinkShare
	}
	var exp any
	if l.ExpiresAt != nil {
		exp = l.ExpiresAt.UTC()
	}
	_, err := s.db.ExecContext(ctx, s.q(`INSERT INTO share_links (id, token_hash, token_sealed, user_id, path, is_dir, allow_upload,
		password_hash, expires_at, max_downloads, downloads, created_at, kind, title, message, notify, require_name, max_uploads)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, 0, ?, ?, ?, ?, ?, ?, ?)`),
		l.ID, l.TokenHash, l.TokenSealed, l.UserID, l.Path, l.IsDir, l.AllowUpload, l.PasswordHash, exp, l.MaxDownloads, l.CreatedAt,
		l.Kind, l.Title, l.Message, l.Notify, l.RequireName, l.MaxUploads)
	return err
}

func (s *Store) links(ctx context.Context, where string, args ...any) ([]*Link, error) {
	rows, err := s.db.QueryContext(ctx, s.q(`SELECT `+linkCols+` FROM share_links l LEFT JOIN users u ON u.id = l.user_id `+where+` ORDER BY l.created_at DESC`), args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []*Link{}
	for rows.Next() {
		l, err := scanLink(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, l)
	}
	return out, rows.Err()
}

// ListLinks returns all links, or one user's links when userID is set.
func (s *Store) ListLinks(ctx context.Context, userID string) ([]*Link, error) {
	if userID == "" {
		return s.links(ctx, "")
	}
	return s.links(ctx, "WHERE l.user_id = ?", userID)
}

// GetLink returns a link by id.
func (s *Store) GetLink(ctx context.Context, id string) (*Link, error) {
	return s.oneLink(ctx, "l.id = ?", id)
}

// GetLinkByToken returns a link by the hash of its token.
func (s *Store) GetLinkByToken(ctx context.Context, tokenHash string) (*Link, error) {
	return s.oneLink(ctx, "l.token_hash = ?", tokenHash)
}

func (s *Store) oneLink(ctx context.Context, where string, arg any) (*Link, error) {
	l, err := scanLink(s.db.QueryRowContext(ctx, s.q(`SELECT `+linkCols+` FROM share_links l LEFT JOIN users u ON u.id = l.user_id WHERE `+where), arg))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	return l, err
}

// UpdateLink changes the settings of a link (not its token or path).
func (s *Store) UpdateLink(ctx context.Context, l *Link) error {
	var exp any
	if l.ExpiresAt != nil {
		exp = l.ExpiresAt.UTC()
	}
	return affected(s.db.ExecContext(ctx, s.q(`UPDATE share_links SET allow_upload = ?, password_hash = ?, expires_at = ?, max_downloads = ?,
		title = ?, message = ?, notify = ?, require_name = ?, max_uploads = ? WHERE id = ?`),
		l.AllowUpload, l.PasswordHash, exp, l.MaxDownloads, l.Title, l.Message, l.Notify, l.RequireName, l.MaxUploads, l.ID))
}

// CountLinkDownload records one download of a link.
func (s *Store) CountLinkDownload(ctx context.Context, id string) error {
	_, err := s.db.ExecContext(ctx, s.q(`UPDATE share_links SET downloads = downloads + 1, last_used_at = ? WHERE id = ?`), now(), id)
	return err
}

// CountLinkUpload records one file uploaded through a request link.
func (s *Store) CountLinkUpload(ctx context.Context, id string) error {
	_, err := s.db.ExecContext(ctx, s.q(`UPDATE share_links SET uploads = uploads + 1, last_used_at = ? WHERE id = ?`), now(), id)
	return err
}

// TouchLink records that a link was opened.
func (s *Store) TouchLink(ctx context.Context, id string) error {
	_, err := s.db.ExecContext(ctx, s.q(`UPDATE share_links SET last_used_at = ? WHERE id = ?`), now(), id)
	return err
}

// DeleteLink removes a link.
func (s *Store) DeleteLink(ctx context.Context, id string) error {
	return affected(s.db.ExecContext(ctx, s.q(`DELETE FROM share_links WHERE id = ?`), id))
}

// PruneLinks deletes links that expired before t.
func (s *Store) PruneLinks(ctx context.Context, t time.Time) error {
	_, err := s.db.ExecContext(ctx, s.q(`DELETE FROM share_links WHERE expires_at IS NOT NULL AND expires_at < ?`), t.UTC())
	return err
}
