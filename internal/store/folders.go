package store

import (
	"context"
	"time"
)

// UserFolder is a folder on a storage backend that is assigned directly to
// one user (for example their personal folder on a file share).
type UserFolder struct {
	ID        string    `json:"id"`
	UserID    string    `json:"userId"`
	Name      string    `json:"name"`
	BackendID string    `json:"backendId"`
	Path      string    `json:"path"`
	Perms     string    `json:"-"`
	CreatedAt time.Time `json:"createdAt"`
	UpdatedAt time.Time `json:"updatedAt"`
}

const folderCols = `id, user_id, name, backend_id, path, perms, created_at, updated_at`

// UserFolders lists the personal folders of a user.
func (s *Store) UserFolders(ctx context.Context, userID string) ([]*UserFolder, error) {
	rows, err := s.db.QueryContext(ctx, s.q(`SELECT `+folderCols+` FROM user_folders WHERE user_id = ? ORDER BY name`), userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []*UserFolder{}
	for rows.Next() {
		var f UserFolder
		if err := rows.Scan(&f.ID, &f.UserID, &f.Name, &f.BackendID, &f.Path, &f.Perms, &f.CreatedAt, &f.UpdatedAt); err != nil {
			return nil, err
		}
		out = append(out, &f)
	}
	return out, rows.Err()
}

// SetUserFolders replaces the personal folders of a user. Folders with a
// known id keep it (and their creation time); the others get a new id.
func (s *Store) SetUserFolders(ctx context.Context, userID string, folders []*UserFolder) error {
	old, err := s.UserFolders(ctx, userID)
	if err != nil {
		return err
	}
	created := map[string]time.Time{}
	for _, f := range old {
		created[f.ID] = f.CreatedAt
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, s.q(`DELETE FROM user_folders WHERE user_id = ?`), userID); err != nil {
		return err
	}
	for _, f := range folders {
		f.UserID = userID
		if c, ok := created[f.ID]; ok {
			f.CreatedAt = c
		} else {
			f.ID, f.CreatedAt = NewID(), now()
		}
		f.UpdatedAt = now()
		_, err := tx.ExecContext(ctx, s.q(`INSERT INTO user_folders (`+folderCols+`) VALUES (?, ?, ?, ?, ?, ?, ?, ?)`),
			f.ID, f.UserID, f.Name, f.BackendID, f.Path, f.Perms, f.CreatedAt, f.UpdatedAt)
		if isUnique(err) {
			return ErrConflict
		}
		if err != nil {
			return err
		}
	}
	return tx.Commit()
}

// BackendFolderCount returns how many personal folders use a backend.
func (s *Store) BackendFolderCount(ctx context.Context, backendID string) (int, error) {
	var n int
	err := s.db.QueryRowContext(ctx, s.q(`SELECT COUNT(*) FROM user_folders WHERE backend_id = ?`), backendID).Scan(&n)
	return n, err
}
