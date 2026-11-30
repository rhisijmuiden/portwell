package store

import (
	"context"
	"database/sql"
	"errors"
	"time"
)

// ---------------------------------------------------------------- two-factor

// MFA is a user's TOTP enrolment. Secret is stored encrypted by the caller.
type MFA struct {
	UserID    string
	Secret    string
	Enabled   bool
	LastStep  int64
	CreatedAt time.Time
	EnabledAt *time.Time
}

// GetMFA returns a user's enrolment (ErrNotFound when there is none).
func (s *Store) GetMFA(ctx context.Context, userID string) (*MFA, error) {
	var m MFA
	var en sql.NullTime
	err := s.db.QueryRowContext(ctx, s.q(`SELECT user_id, secret, enabled, last_step, created_at, enabled_at FROM user_mfa WHERE user_id = ?`), userID).
		Scan(&m.UserID, &m.Secret, &m.Enabled, &m.LastStep, &m.CreatedAt, &en)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	m.EnabledAt = timePtr(en)
	return &m, nil
}

// MFAEnabled reports whether a user has working two-factor sign-in.
func (s *Store) MFAEnabled(ctx context.Context, userID string) bool {
	m, err := s.GetMFA(ctx, userID)
	return err == nil && m.Enabled
}

// MFAEnabledUsers returns the ids of users with two-factor sign-in.
func (s *Store) MFAEnabledUsers(ctx context.Context) (map[string]bool, error) {
	rows, err := s.db.QueryContext(ctx, s.q(`SELECT user_id FROM user_mfa WHERE enabled = ?`), true)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]bool{}
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		out[id] = true
	}
	return out, rows.Err()
}

// StartMFA stores a new, not yet confirmed secret (replacing a pending one).
// It refuses to overwrite an active enrolment.
func (s *Store) StartMFA(ctx context.Context, userID, secret string) error {
	if m, err := s.GetMFA(ctx, userID); err == nil && m.Enabled {
		return ErrConflict
	}
	if _, err := s.db.ExecContext(ctx, s.q(`DELETE FROM user_mfa WHERE user_id = ?`), userID); err != nil {
		return err
	}
	_, err := s.db.ExecContext(ctx, s.q(`INSERT INTO user_mfa (user_id, secret, enabled, last_step, created_at) VALUES (?, ?, ?, 0, ?)`), userID, secret, false, now())
	return err
}

// EnableMFA activates the pending enrolment and replaces the recovery codes.
func (s *Store) EnableMFA(ctx context.Context, userID string, step int64, codeHashes []string) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	res, err := tx.ExecContext(ctx, s.q(`UPDATE user_mfa SET enabled = ?, enabled_at = ?, last_step = ? WHERE user_id = ?`), true, now(), step, userID)
	if err := affected(res, err); err != nil {
		return err
	}
	if err := s.replaceCodes(ctx, tx, userID, codeHashes); err != nil {
		return err
	}
	return tx.Commit()
}

// UseMFAStep records an accepted time step. It returns false when the step
// (or a later one) was already used, which blocks replaying a code.
func (s *Store) UseMFAStep(ctx context.Context, userID string, step int64) (bool, error) {
	res, err := s.db.ExecContext(ctx, s.q(`UPDATE user_mfa SET last_step = ? WHERE user_id = ? AND last_step < ?`), step, userID, step)
	if err != nil {
		return false, err
	}
	n, err := res.RowsAffected()
	return n == 1, err
}

// DisableMFA removes two-factor sign-in and the recovery codes.
func (s *Store) DisableMFA(ctx context.Context, userID string) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, s.q(`DELETE FROM user_mfa WHERE user_id = ?`), userID); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, s.q(`DELETE FROM user_recovery_codes WHERE user_id = ?`), userID); err != nil {
		return err
	}
	return tx.Commit()
}

func (s *Store) replaceCodes(ctx context.Context, tx *sql.Tx, userID string, hashes []string) error {
	if _, err := tx.ExecContext(ctx, s.q(`DELETE FROM user_recovery_codes WHERE user_id = ?`), userID); err != nil {
		return err
	}
	for _, h := range hashes {
		if _, err := tx.ExecContext(ctx, s.q(`INSERT INTO user_recovery_codes (id, user_id, code_hash) VALUES (?, ?, ?)`), NewID(), userID, h); err != nil {
			return err
		}
	}
	return nil
}

// ReplaceRecoveryCodes stores a fresh set of recovery codes.
func (s *Store) ReplaceRecoveryCodes(ctx context.Context, userID string, hashes []string) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err := s.replaceCodes(ctx, tx, userID, hashes); err != nil {
		return err
	}
	return tx.Commit()
}

// UseRecoveryCode marks an unused code with this hash as used.
func (s *Store) UseRecoveryCode(ctx context.Context, userID, hash string) (bool, error) {
	res, err := s.db.ExecContext(ctx, s.q(`UPDATE user_recovery_codes SET used_at = ? WHERE user_id = ? AND code_hash = ? AND used_at IS NULL`), now(), userID, hash)
	if err != nil {
		return false, err
	}
	n, err := res.RowsAffected()
	return n > 0, err
}

// RecoveryCodesLeft counts unused recovery codes.
func (s *Store) RecoveryCodesLeft(ctx context.Context, userID string) (int, error) {
	var n int
	err := s.db.QueryRowContext(ctx, s.q(`SELECT COUNT(*) FROM user_recovery_codes WHERE user_id = ? AND used_at IS NULL`), userID).Scan(&n)
	return n, err
}

// ---------------------------------------------------------------- bandwidth

// Bandwidth is a transfer limit in KiB/s (0 = no limit).
type Bandwidth struct {
	UpKBps   int `json:"upKBps"`
	DownKBps int `json:"downKBps"`
}

// IsZero reports whether no limit is set.
func (b Bandwidth) IsZero() bool { return b.UpKBps <= 0 && b.DownKBps <= 0 }

func (s *Store) getBandwidth(ctx context.Context, table, col, id string) (Bandwidth, error) {
	var b Bandwidth
	err := s.db.QueryRowContext(ctx, s.q(`SELECT up_kbps, down_kbps FROM `+table+` WHERE `+col+` = ?`), id).Scan(&b.UpKBps, &b.DownKBps)
	if errors.Is(err, sql.ErrNoRows) {
		return Bandwidth{}, nil
	}
	return b, err
}

func (s *Store) setBandwidth(ctx context.Context, table, col, id string, b Bandwidth) error {
	if _, err := s.db.ExecContext(ctx, s.q(`DELETE FROM `+table+` WHERE `+col+` = ?`), id); err != nil {
		return err
	}
	if b.IsZero() {
		return nil
	}
	_, err := s.db.ExecContext(ctx, s.q(`INSERT INTO `+table+` (`+col+`, up_kbps, down_kbps) VALUES (?, ?, ?)`), id, max(b.UpKBps, 0), max(b.DownKBps, 0))
	return err
}

// UserBandwidth returns the limit set on the user itself.
func (s *Store) UserBandwidth(ctx context.Context, userID string) (Bandwidth, error) {
	return s.getBandwidth(ctx, "user_bandwidth", "user_id", userID)
}

// SetUserBandwidth sets (or with a zero value clears) a user's limit.
func (s *Store) SetUserBandwidth(ctx context.Context, userID string, b Bandwidth) error {
	return s.setBandwidth(ctx, "user_bandwidth", "user_id", userID, b)
}

// GroupBandwidth returns the limit set on a group.
func (s *Store) GroupBandwidth(ctx context.Context, groupID string) (Bandwidth, error) {
	return s.getBandwidth(ctx, "group_bandwidth", "group_id", groupID)
}

// SetGroupBandwidth sets (or with a zero value clears) a group's limit.
func (s *Store) SetGroupBandwidth(ctx context.Context, groupID string, b Bandwidth) error {
	return s.setBandwidth(ctx, "group_bandwidth", "group_id", groupID, b)
}

// UserGroupBandwidths returns the limits of the groups a user is in.
func (s *Store) UserGroupBandwidths(ctx context.Context, userID string) ([]Bandwidth, error) {
	rows, err := s.db.QueryContext(ctx, s.q(`SELECT b.up_kbps, b.down_kbps FROM group_bandwidth b JOIN group_members m ON m.group_id = b.group_id WHERE m.user_id = ?`), userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Bandwidth
	for rows.Next() {
		var b Bandwidth
		if err := rows.Scan(&b.UpKBps, &b.DownKBps); err != nil {
			return nil, err
		}
		out = append(out, b)
	}
	return out, rows.Err()
}
