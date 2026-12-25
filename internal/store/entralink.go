package store

import (
	"context"
	"database/sql"
	"errors"
	"time"
)

// Entra link states.
const (
	EntraLinkOK     = "ok"
	EntraLinkReauth = "reauth" // the user must sign in with Microsoft again
)

// EntraLink is a user's standing Microsoft 365 sign-in, used to check with
// Entra ID that file access is still allowed.
type EntraLink struct {
	UserID       string
	RefreshToken string // sealed by the caller
	Status       string
	Reason       string
	CheckedAt    time.Time // last time Entra ID accepted the sign-in
	LinkedAt     time.Time
}

// GetEntraLink returns a user's link (ErrNotFound when there is none).
func (s *Store) GetEntraLink(ctx context.Context, userID string) (*EntraLink, error) {
	var l EntraLink
	err := s.db.QueryRowContext(ctx, s.q(`SELECT user_id, refresh_token, status, reason, checked_at, linked_at FROM entra_links WHERE user_id = ?`), userID).
		Scan(&l.UserID, &l.RefreshToken, &l.Status, &l.Reason, &l.CheckedAt, &l.LinkedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	return &l, nil
}

// SaveEntraLink stores the token of a fresh web sign-in.
func (s *Store) SaveEntraLink(ctx context.Context, userID, sealed string) error {
	n := now()
	_, err := s.db.ExecContext(ctx, s.q(`INSERT INTO entra_links (user_id, refresh_token, status, reason, checked_at, linked_at, updated_at)
		VALUES (?, ?, 'ok', '', ?, ?, ?)
		ON CONFLICT (user_id) DO UPDATE SET refresh_token = excluded.refresh_token, status = 'ok', reason = '',
		checked_at = excluded.checked_at, linked_at = excluded.linked_at, updated_at = excluded.updated_at`), userID, sealed, n, n, n)
	return err
}

// RenewEntraLink records a successful check. It only applies while the link
// still holds the token that was checked (oldSealed), so it never replaces
// the token of a newer sign-in; the result says whether it applied.
func (s *Store) RenewEntraLink(ctx context.Context, userID, oldSealed, newSealed string) (bool, error) {
	n := now()
	return applied(s.db.ExecContext(ctx, s.q(`UPDATE entra_links SET refresh_token = ?, checked_at = ?, updated_at = ? WHERE user_id = ? AND refresh_token = ? AND status = 'ok'`),
		newSealed, n, n, userID, oldSealed))
}

// RefuseEntraLink marks a link as refused by Entra ID, under the same
// condition as RenewEntraLink. The useless token is dropped.
func (s *Store) RefuseEntraLink(ctx context.Context, userID, oldSealed, reason string) (bool, error) {
	return applied(s.db.ExecContext(ctx, s.q(`UPDATE entra_links SET refresh_token = '', status = 'reauth', reason = ?, updated_at = ? WHERE user_id = ? AND refresh_token = ?`),
		reason, now(), userID, oldSealed))
}

// RefuseAllEntraLinks makes every user sign in with Microsoft again.
func (s *Store) RefuseAllEntraLinks(ctx context.Context, reason string) error {
	_, err := s.db.ExecContext(ctx, s.q(`UPDATE entra_links SET refresh_token = '', status = 'reauth', reason = ?, updated_at = ?`), reason, now())
	return err
}

func applied(res sql.Result, err error) (bool, error) {
	if err != nil {
		return false, err
	}
	n, err := res.RowsAffected()
	return n > 0, err
}
