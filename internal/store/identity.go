package store

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"errors"
	"strings"
	"time"
)

// ErrConflict is returned when a unique value (name, username) is taken.
var ErrConflict = errors.New("already exists")

// ErrInUse is returned when a row is still referenced.
var ErrInUse = errors.New("still in use")

// NewID returns a random 128-bit identifier.
func NewID() string {
	b := make([]byte, 16)
	if _, err := rand.Read(b); err != nil {
		panic(err)
	}
	return hex.EncodeToString(b)
}

func isUnique(err error) bool {
	if err == nil {
		return false
	}
	m := strings.ToLower(err.Error())
	return strings.Contains(m, "unique") || strings.Contains(m, "duplicate key")
}

func nullStr(s string) any {
	if s == "" {
		return nil
	}
	return s
}

func timePtr(t sql.NullTime) *time.Time {
	if !t.Valid {
		return nil
	}
	v := t.Time.UTC()
	return &v
}

func now() time.Time { return time.Now().UTC() }

// ---------------------------------------------------------------- users

// User is a person who can sign in.
type User struct {
	ID           string `json:"id"`
	Username     string `json:"username"`
	Email        string `json:"email"`
	DisplayName  string `json:"displayName"`
	Source       string `json:"source"` // local | entra
	EntraOID     string `json:"entraOid,omitempty"`
	PasswordHash string `json:"-"`
	IsAdmin      bool   `json:"isAdmin"`
	Disabled     bool   `json:"disabled"`
	// WindowsAccount owns the files this user creates on NTFS storage.
	WindowsAccount string     `json:"windowsAccount"`
	CreatedAt      time.Time  `json:"createdAt"`
	UpdatedAt      time.Time  `json:"updatedAt"`
	LastLoginAt    *time.Time `json:"lastLoginAt,omitempty"`
}

// HasPassword reports whether a local password is set.
func (u *User) HasPassword() bool { return u.PasswordHash != "" }

const userCols = `id, username, email, display_name, source, entra_oid, password_hash, is_admin, disabled, windows_account, created_at, updated_at, last_login_at`

type scanner interface{ Scan(...any) error }

func scanUser(r scanner) (*User, error) {
	var u User
	var oid sql.NullString
	var last sql.NullTime
	if err := r.Scan(&u.ID, &u.Username, &u.Email, &u.DisplayName, &u.Source, &oid, &u.PasswordHash, &u.IsAdmin, &u.Disabled, &u.WindowsAccount, &u.CreatedAt, &u.UpdatedAt, &last); err != nil {
		return nil, err
	}
	u.EntraOID, u.LastLoginAt = oid.String, timePtr(last)
	return &u, nil
}

func (s *Store) oneUser(ctx context.Context, where string, arg any) (*User, error) {
	u, err := scanUser(s.db.QueryRowContext(ctx, s.q(`SELECT `+userCols+` FROM users WHERE `+where), arg))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	return u, err
}

// GetUser returns a user by id.
func (s *Store) GetUser(ctx context.Context, id string) (*User, error) {
	return s.oneUser(ctx, "id = ?", id)
}

// GetUserByUsername looks a user up by user name or e-mail (case-insensitive).
func (s *Store) GetUserByUsername(ctx context.Context, name string) (*User, error) {
	name = strings.ToLower(strings.TrimSpace(name))
	u, err := s.oneUser(ctx, "username = ?", name)
	if errors.Is(err, ErrNotFound) && strings.Contains(name, "@") {
		return s.oneUser(ctx, "LOWER(email) = ?", name)
	}
	return u, err
}

// GetUserByEntraOID returns the user linked to an Entra ID object id.
func (s *Store) GetUserByEntraOID(ctx context.Context, oid string) (*User, error) {
	return s.oneUser(ctx, "entra_oid = ?", oid)
}

// ListUsers returns all users ordered by user name.
func (s *Store) ListUsers(ctx context.Context) ([]*User, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT `+userCols+` FROM users ORDER BY username`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []*User
	for rows.Next() {
		u, err := scanUser(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, u)
	}
	return out, rows.Err()
}

// CountAdmins returns the number of enabled users with admin rights
// (directly or through a group).
func (s *Store) CountAdmins(ctx context.Context) (int, error) {
	var n int
	err := s.db.QueryRowContext(ctx, `SELECT COUNT(DISTINCT u.id) FROM users u
		LEFT JOIN group_members m ON m.user_id = u.id
		LEFT JOIN user_groups g ON g.id = m.group_id
		WHERE u.disabled = FALSE AND (u.is_admin = TRUE OR g.is_admin = TRUE)`).Scan(&n)
	return n, err
}

// CreateUser inserts u; ID and timestamps are filled in.
func (s *Store) CreateUser(ctx context.Context, u *User) error {
	if u.ID == "" {
		u.ID = NewID()
	}
	u.Username = strings.ToLower(strings.TrimSpace(u.Username))
	if u.Source == "" {
		u.Source = "local"
	}
	u.CreatedAt, u.UpdatedAt = now(), now()
	_, err := s.db.ExecContext(ctx, s.q(`INSERT INTO users (id, username, email, display_name, source, entra_oid, password_hash, is_admin, disabled, windows_account, created_at, updated_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`),
		u.ID, u.Username, u.Email, u.DisplayName, u.Source, nullStr(u.EntraOID), u.PasswordHash, u.IsAdmin, u.Disabled, u.WindowsAccount, u.CreatedAt, u.UpdatedAt)
	if isUnique(err) {
		return ErrConflict
	}
	return err
}

// UpdateUser saves the editable fields of u (not the password).
func (s *Store) UpdateUser(ctx context.Context, u *User) error {
	u.Username = strings.ToLower(strings.TrimSpace(u.Username))
	u.UpdatedAt = now()
	res, err := s.db.ExecContext(ctx, s.q(`UPDATE users SET username = ?, email = ?, display_name = ?, source = ?, entra_oid = ?, is_admin = ?, disabled = ?, windows_account = ?, updated_at = ? WHERE id = ?`),
		u.Username, u.Email, u.DisplayName, u.Source, nullStr(u.EntraOID), u.IsAdmin, u.Disabled, u.WindowsAccount, u.UpdatedAt, u.ID)
	if isUnique(err) {
		return ErrConflict
	}
	return affected(res, err)
}

// SetPasswordHash replaces a user's local password hash.
func (s *Store) SetPasswordHash(ctx context.Context, userID, hash string) error {
	res, err := s.db.ExecContext(ctx, s.q(`UPDATE users SET password_hash = ?, updated_at = ? WHERE id = ?`), hash, now(), userID)
	return affected(res, err)
}

// TouchLogin records a successful sign-in.
func (s *Store) TouchLogin(ctx context.Context, userID string) error {
	_, err := s.db.ExecContext(ctx, s.q(`UPDATE users SET last_login_at = ? WHERE id = ?`), now(), userID)
	return err
}

// DeleteUser removes a user and everything that belongs to them.
func (s *Store) DeleteUser(ctx context.Context, id string) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	for _, q := range []string{
		`DELETE FROM share_grants WHERE subject_type = 'user' AND subject_id = ?`,
		`DELETE FROM sessions WHERE user_id = ?`,
		`DELETE FROM user_folders WHERE user_id = ?`,
	} {
		if _, err := tx.ExecContext(ctx, s.q(q), id); err != nil {
			return err
		}
	}
	res, err := tx.ExecContext(ctx, s.q(`DELETE FROM users WHERE id = ?`), id)
	if err := affected(res, err); err != nil {
		return err
	}
	return tx.Commit()
}

func affected(res sql.Result, err error) error {
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

// ---------------------------------------------------------------- groups

// Group bundles users; its default permissions apply to shares that are
// granted to the group without explicit permissions.
type Group struct {
	ID           string    `json:"id"`
	Name         string    `json:"name"`
	Description  string    `json:"description"`
	EntraGroupID string    `json:"entraGroupId,omitempty"`
	IsAdmin      bool      `json:"isAdmin"`
	DefaultPerms string    `json:"defaultPerms"` // comma separated permission names (see vfs.ParsePerm)
	MemberCount  int       `json:"memberCount"`
	CreatedAt    time.Time `json:"createdAt"`
}

const groupCols = `g.id, g.name, g.description, g.entra_group_id, g.is_admin, g.default_perms, g.created_at,
	(SELECT COUNT(*) FROM group_members m WHERE m.group_id = g.id)`

func scanGroup(r scanner) (*Group, error) {
	var g Group
	var eid sql.NullString
	if err := r.Scan(&g.ID, &g.Name, &g.Description, &eid, &g.IsAdmin, &g.DefaultPerms, &g.CreatedAt, &g.MemberCount); err != nil {
		return nil, err
	}
	g.EntraGroupID = eid.String
	return &g, nil
}

func (s *Store) groups(ctx context.Context, where string, args ...any) ([]*Group, error) {
	rows, err := s.db.QueryContext(ctx, s.q(`SELECT `+groupCols+` FROM user_groups g `+where+` ORDER BY g.name`), args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []*Group
	for rows.Next() {
		g, err := scanGroup(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, g)
	}
	return out, rows.Err()
}

// ListGroups returns all groups.
func (s *Store) ListGroups(ctx context.Context) ([]*Group, error) { return s.groups(ctx, "") }

// UserGroups returns the groups a user is a member of.
func (s *Store) UserGroups(ctx context.Context, userID string) ([]*Group, error) {
	return s.groups(ctx, `JOIN group_members gm ON gm.group_id = g.id WHERE gm.user_id = ?`, userID)
}

// MappedGroups returns groups linked to an Entra ID group.
func (s *Store) MappedGroups(ctx context.Context) ([]*Group, error) {
	return s.groups(ctx, `WHERE g.entra_group_id IS NOT NULL`)
}

// GetGroup returns one group.
func (s *Store) GetGroup(ctx context.Context, id string) (*Group, error) {
	gs, err := s.groups(ctx, "WHERE g.id = ?", id)
	if err != nil {
		return nil, err
	}
	if len(gs) == 0 {
		return nil, ErrNotFound
	}
	return gs[0], nil
}

// CreateGroup inserts g.
func (s *Store) CreateGroup(ctx context.Context, g *Group) error {
	if g.ID == "" {
		g.ID = NewID()
	}
	g.CreatedAt = now()
	_, err := s.db.ExecContext(ctx, s.q(`INSERT INTO user_groups (id, name, description, entra_group_id, is_admin, default_perms, created_at) VALUES (?, ?, ?, ?, ?, ?, ?)`),
		g.ID, g.Name, g.Description, nullStr(g.EntraGroupID), g.IsAdmin, g.DefaultPerms, g.CreatedAt)
	if isUnique(err) {
		return ErrConflict
	}
	return err
}

// UpdateGroup saves g.
func (s *Store) UpdateGroup(ctx context.Context, g *Group) error {
	res, err := s.db.ExecContext(ctx, s.q(`UPDATE user_groups SET name = ?, description = ?, entra_group_id = ?, is_admin = ?, default_perms = ? WHERE id = ?`),
		g.Name, g.Description, nullStr(g.EntraGroupID), g.IsAdmin, g.DefaultPerms, g.ID)
	if isUnique(err) {
		return ErrConflict
	}
	return affected(res, err)
}

// DeleteGroup removes a group, its memberships and its grants.
func (s *Store) DeleteGroup(ctx context.Context, id string) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, s.q(`DELETE FROM share_grants WHERE subject_type = 'group' AND subject_id = ?`), id); err != nil {
		return err
	}
	res, err := tx.ExecContext(ctx, s.q(`DELETE FROM user_groups WHERE id = ?`), id)
	if err := affected(res, err); err != nil {
		return err
	}
	return tx.Commit()
}

// Member is a user in a group.
type Member struct {
	UserID      string `json:"userId"`
	Username    string `json:"username"`
	DisplayName string `json:"displayName"`
	Source      string `json:"source"` // manual | entra
}

// GroupMembers lists the members of a group.
func (s *Store) GroupMembers(ctx context.Context, groupID string) ([]Member, error) {
	rows, err := s.db.QueryContext(ctx, s.q(`SELECT u.id, u.username, u.display_name, m.source FROM group_members m JOIN users u ON u.id = m.user_id WHERE m.group_id = ? ORDER BY u.username`), groupID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Member{}
	for rows.Next() {
		var m Member
		if err := rows.Scan(&m.UserID, &m.Username, &m.DisplayName, &m.Source); err != nil {
			return nil, err
		}
		out = append(out, m)
	}
	return out, rows.Err()
}

// SetManualMembers replaces the manually added members of a group;
// memberships synced from Entra ID are kept.
func (s *Store) SetManualMembers(ctx context.Context, groupID string, userIDs []string) error {
	return s.setMembers(ctx, `group_id = ?`, groupID, "manual", userIDs, func(uid string) (string, string) { return groupID, uid })
}

// SetEntraGroupMembers replaces the Entra-synced members of one group.
func (s *Store) SetEntraGroupMembers(ctx context.Context, groupID string, userIDs []string) error {
	return s.setMembers(ctx, `group_id = ?`, groupID, "entra", userIDs, func(uid string) (string, string) { return groupID, uid })
}

// SetEntraUserGroups replaces the Entra-synced group memberships of one user.
func (s *Store) SetEntraUserGroups(ctx context.Context, userID string, groupIDs []string) error {
	return s.setMembers(ctx, `user_id = ?`, userID, "entra", groupIDs, func(gid string) (string, string) { return gid, userID })
}

func (s *Store) setMembers(ctx context.Context, where, key, source string, ids []string, pair func(string) (string, string)) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, s.q(`DELETE FROM group_members WHERE `+where+` AND source = ?`), key, source); err != nil {
		return err
	}
	seen := map[string]bool{}
	for _, id := range ids {
		if id == "" || seen[id] {
			continue
		}
		seen[id] = true
		g, u := pair(id)
		// A manual membership wins over a synced one.
		if _, err := tx.ExecContext(ctx, s.q(`INSERT INTO group_members (group_id, user_id, source) VALUES (?, ?, ?) ON CONFLICT (group_id, user_id) DO NOTHING`), g, u, source); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// ---------------------------------------------------------------- credentials

// AppPassword lets a user sign in to FTP, SFTP or WebDAV.
type AppPassword struct {
	ID         string     `json:"id"`
	UserID     string     `json:"userId"`
	Name       string     `json:"name"`
	Hash       string     `json:"-"`
	Protocols  []string   `json:"protocols"`
	CreatedAt  time.Time  `json:"createdAt"`
	LastUsedAt *time.Time `json:"lastUsedAt,omitempty"`
	ExpiresAt  *time.Time `json:"expiresAt,omitempty"`
	// Linked passwords only work while Entra ID accepts the user's sign-in.
	Linked bool `json:"linked"`
}

// ListAppPasswords returns a user's app passwords.
func (s *Store) ListAppPasswords(ctx context.Context, userID string) ([]*AppPassword, error) {
	rows, err := s.db.QueryContext(ctx, s.q(`SELECT id, user_id, name, hash, protocols, created_at, last_used_at, expires_at, linked FROM app_passwords WHERE user_id = ? ORDER BY created_at`), userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []*AppPassword{}
	for rows.Next() {
		var p AppPassword
		var protos string
		var used, exp sql.NullTime
		if err := rows.Scan(&p.ID, &p.UserID, &p.Name, &p.Hash, &protos, &p.CreatedAt, &used, &exp, &p.Linked); err != nil {
			return nil, err
		}
		p.Protocols = splitCSV(protos)
		p.LastUsedAt, p.ExpiresAt = timePtr(used), timePtr(exp)
		out = append(out, &p)
	}
	return out, rows.Err()
}

// CreateAppPassword stores p (Hash must be set).
func (s *Store) CreateAppPassword(ctx context.Context, p *AppPassword) error {
	if p.ID == "" {
		p.ID = NewID()
	}
	p.CreatedAt = now()
	var exp any
	if p.ExpiresAt != nil {
		exp = p.ExpiresAt.UTC()
	}
	_, err := s.db.ExecContext(ctx, s.q(`INSERT INTO app_passwords (id, user_id, name, hash, protocols, created_at, expires_at, linked) VALUES (?, ?, ?, ?, ?, ?, ?, ?)`),
		p.ID, p.UserID, p.Name, p.Hash, strings.Join(p.Protocols, ","), p.CreatedAt, exp, p.Linked)
	return err
}

// DeleteAppPassword removes one app password of a user.
func (s *Store) DeleteAppPassword(ctx context.Context, userID, id string) error {
	res, err := s.db.ExecContext(ctx, s.q(`DELETE FROM app_passwords WHERE id = ? AND user_id = ?`), id, userID)
	return affected(res, err)
}

// TouchAppPassword records use of an app password.
func (s *Store) TouchAppPassword(ctx context.Context, id string) error {
	_, err := s.db.ExecContext(ctx, s.q(`UPDATE app_passwords SET last_used_at = ? WHERE id = ?`), now(), id)
	return err
}

// SSHKey is a public key for SFTP/SCP.
type SSHKey struct {
	ID          string     `json:"id"`
	UserID      string     `json:"userId"`
	Name        string     `json:"name"`
	PublicKey   string     `json:"publicKey"`
	Fingerprint string     `json:"fingerprint"`
	CreatedAt   time.Time  `json:"createdAt"`
	LastUsedAt  *time.Time `json:"lastUsedAt,omitempty"`
}

// ListSSHKeys returns a user's SSH keys.
func (s *Store) ListSSHKeys(ctx context.Context, userID string) ([]*SSHKey, error) {
	rows, err := s.db.QueryContext(ctx, s.q(`SELECT id, user_id, name, public_key, fingerprint, created_at, last_used_at FROM ssh_keys WHERE user_id = ? ORDER BY created_at`), userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []*SSHKey{}
	for rows.Next() {
		var k SSHKey
		var used sql.NullTime
		if err := rows.Scan(&k.ID, &k.UserID, &k.Name, &k.PublicKey, &k.Fingerprint, &k.CreatedAt, &used); err != nil {
			return nil, err
		}
		k.LastUsedAt = timePtr(used)
		out = append(out, &k)
	}
	return out, rows.Err()
}

// CreateSSHKey stores k.
func (s *Store) CreateSSHKey(ctx context.Context, k *SSHKey) error {
	if k.ID == "" {
		k.ID = NewID()
	}
	k.CreatedAt = now()
	_, err := s.db.ExecContext(ctx, s.q(`INSERT INTO ssh_keys (id, user_id, name, public_key, fingerprint, created_at) VALUES (?, ?, ?, ?, ?, ?)`),
		k.ID, k.UserID, k.Name, k.PublicKey, k.Fingerprint, k.CreatedAt)
	if isUnique(err) {
		return ErrConflict
	}
	return err
}

// DeleteSSHKey removes one key of a user.
func (s *Store) DeleteSSHKey(ctx context.Context, userID, id string) error {
	res, err := s.db.ExecContext(ctx, s.q(`DELETE FROM ssh_keys WHERE id = ? AND user_id = ?`), id, userID)
	return affected(res, err)
}

// FindSSHKey returns the key of a user with the given fingerprint.
func (s *Store) FindSSHKey(ctx context.Context, userID, fingerprint string) (*SSHKey, error) {
	var k SSHKey
	err := s.db.QueryRowContext(ctx, s.q(`SELECT id, user_id, name, public_key, fingerprint, created_at FROM ssh_keys WHERE user_id = ? AND fingerprint = ?`), userID, fingerprint).
		Scan(&k.ID, &k.UserID, &k.Name, &k.PublicKey, &k.Fingerprint, &k.CreatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	return &k, err
}

// TouchSSHKey records use of a key.
func (s *Store) TouchSSHKey(ctx context.Context, id string) error {
	_, err := s.db.ExecContext(ctx, s.q(`UPDATE ssh_keys SET last_used_at = ? WHERE id = ?`), now(), id)
	return err
}

// ---------------------------------------------------------------- invites

// CreateInvite stores a one-time set-password token for a user, replacing
// older ones.
func (s *Store) CreateInvite(ctx context.Context, tokenHash, userID string, expires time.Time) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, s.q(`DELETE FROM invites WHERE user_id = ? OR expires_at < ?`), userID, now()); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, s.q(`INSERT INTO invites (token_hash, user_id, created_at, expires_at) VALUES (?, ?, ?, ?)`), tokenHash, userID, now(), expires.UTC()); err != nil {
		return err
	}
	return tx.Commit()
}

// InviteUser returns the user id of a valid invite.
func (s *Store) InviteUser(ctx context.Context, tokenHash string) (string, error) {
	var uid string
	var exp time.Time
	err := s.db.QueryRowContext(ctx, s.q(`SELECT user_id, expires_at FROM invites WHERE token_hash = ?`), tokenHash).Scan(&uid, &exp)
	if errors.Is(err, sql.ErrNoRows) || (err == nil && time.Now().After(exp)) {
		return "", ErrNotFound
	}
	return uid, err
}

// DeleteInvite consumes an invite.
func (s *Store) DeleteInvite(ctx context.Context, tokenHash string) error {
	_, err := s.db.ExecContext(ctx, s.q(`DELETE FROM invites WHERE token_hash = ?`), tokenHash)
	return err
}

func splitCSV(s string) []string {
	out := []string{}
	for _, p := range strings.Split(s, ",") {
		if p = strings.TrimSpace(p); p != "" {
			out = append(out, p)
		}
	}
	return out
}
