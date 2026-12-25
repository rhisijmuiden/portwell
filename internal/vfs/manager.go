package vfs

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"os"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/spf13/afero"

	"github.com/rhisijmuiden/portwell/internal/secret"
	"github.com/rhisijmuiden/portwell/internal/store"
)

// Manager opens storage backends on demand, keeps them connected and
// builds each user's view of the shares they may use.
type Manager struct {
	st    *store.Store
	box   *secret.Box
	log   *slog.Logger
	guard Guard

	mu       sync.Mutex
	backends map[string]*backendEntry
}

type backendEntry struct {
	b       Backend
	version time.Time
	err     error
	failed  time.Time
}

// retryAfter limits reconnect attempts to an offline backend.
const retryAfter = 20 * time.Second

// NewManager returns a manager.
func NewManager(st *store.Store, box *secret.Box, log *slog.Logger) *Manager {
	return &Manager{st: st, box: box, log: log, backends: map[string]*backendEntry{}}
}

// SetGuard adds data protection (recycle bin, versions, quotas, virus
// scanning) to every view built from now on.
func (m *Manager) SetGuard(g Guard) { m.guard = g }

// DecodeConfig returns a backend's settings with secrets decrypted.
func (m *Manager) DecodeConfig(b *store.Backend) (BackendConfig, error) {
	var c BackendConfig
	if err := json.Unmarshal([]byte(b.Config), &c); err != nil {
		return c, fmt.Errorf("backend %s: bad config: %w", b.Name, err)
	}
	pw, err := m.box.Open(c.Password)
	if err != nil {
		return c, err
	}
	c.Password = pw
	return c, nil
}

// EncodeConfig serialises settings with secrets sealed.
func (m *Manager) EncodeConfig(c BackendConfig) string {
	c.Password = m.box.Seal(c.Password)
	b, _ := json.Marshal(c)
	return string(b)
}

// Backend returns the opened backend with the given id.
func (m *Manager) Backend(ctx context.Context, id string) (Backend, error) {
	rec, err := m.st.GetBackend(ctx, id)
	if err != nil {
		return nil, err
	}
	if !rec.Enabled {
		return nil, fmt.Errorf("storage %q is disabled", rec.Name)
	}
	m.mu.Lock()
	e := m.backends[id]
	if e != nil && e.version.Equal(rec.UpdatedAt) {
		if e.b != nil {
			m.mu.Unlock()
			return e.b, nil
		}
		if time.Since(e.failed) < retryAfter {
			m.mu.Unlock()
			return nil, e.err
		}
	}
	m.mu.Unlock()

	cfg, err := m.DecodeConfig(rec)
	if err != nil {
		return nil, err
	}
	b, err := Open(rec.Type, cfg)

	m.mu.Lock()
	defer m.mu.Unlock()
	if old := m.backends[id]; old != nil && old.b != nil {
		go old.b.Close()
	}
	if err != nil {
		err = fmt.Errorf("storage %q is unavailable: %w", rec.Name, err)
		m.backends[id] = &backendEntry{version: rec.UpdatedAt, err: err, failed: time.Now()}
		m.log.Warn("storage backend unavailable", "backend", rec.Name, "err", err)
		return nil, err
	}
	m.backends[id] = &backendEntry{b: b, version: rec.UpdatedAt}
	m.log.Info("storage backend connected", "backend", rec.Name, "type", rec.Type)
	return b, nil
}

// Storage returns a backend that is looked up again for every call, so work
// that takes hours survives a reconnect. Nothing is hidden from the caller.
func (m *Manager) Storage(id string) afero.Fs { return &lazyFs{m: m, id: id} }

// Invalidate closes a cached backend (after it was changed or deleted).
func (m *Manager) Invalidate(id string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if e := m.backends[id]; e != nil && e.b != nil {
		go e.b.Close()
	}
	delete(m.backends, id)
}

// Status reports the connection state of every opened backend.
func (m *Manager) Status() map[string]string {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := map[string]string{}
	for id, e := range m.backends {
		if e.b != nil {
			out[id] = "connected"
		} else if e.err != nil {
			out[id] = e.err.Error()
		}
	}
	return out
}

// Close disconnects all backends.
func (m *Manager) Close() {
	m.mu.Lock()
	defer m.mu.Unlock()
	for id, e := range m.backends {
		if e.b != nil {
			e.b.Close()
		}
		delete(m.backends, id)
	}
}

// Access is a share or personal folder a user can reach, with the
// resulting permissions and where they come from.
type Access struct {
	Share *store.Share
	Perm  Perm
	// Source is "folder" (a personal folder of the user), "user" (a
	// permission set for the user on a share) or "group" (via groups).
	Source string
	// Groups names the groups the permissions come from (Source "group").
	Groups []string
	// Personal is true when the folder belongs to this user only.
	Personal bool
}

// FolderSharePrefix marks the share id of a personal folder in a view.
const FolderSharePrefix = "folder:"

// UserAccess computes which shares and personal folders a user may use.
//
// Precedence, from most to least specific:
//  1. Personal folders assigned to the user use exactly the permissions
//     set on the folder.
//  2. On a share, a permission set for the user directly replaces what
//     the user would get through groups (so an admin can both widen and
//     narrow the access of one person).
//  3. Otherwise the grants of all the user's groups are combined; a group
//     grant without explicit permissions uses the group's defaults.
func (m *Manager) UserAccess(ctx context.Context, u *store.User) ([]Access, error) {
	groups, err := m.st.UserGroups(ctx, u.ID)
	if err != nil {
		return nil, err
	}
	inGroup := map[string]*store.Group{}
	for _, g := range groups {
		inGroup[g.ID] = g
	}
	grants, err := m.st.AllGrants(ctx)
	if err != nil {
		return nil, err
	}
	direct := map[string]Perm{}
	viaGroup := map[string]Perm{}
	groupNames := map[string][]string{}
	for _, g := range grants {
		switch {
		case g.SubjectType == "user" && g.SubjectID == u.ID:
			if g.Perms != nil {
				direct[g.ShareID] = ParsePerm(*g.Perms)
			} else {
				direct[g.ShareID] = PermReadOnly
			}
		case g.SubjectType == "group" && inGroup[g.SubjectID] != nil:
			grp := inGroup[g.SubjectID]
			p := ParsePerm(grp.DefaultPerms)
			if g.Perms != nil {
				p = ParsePerm(*g.Perms)
			}
			if p != 0 {
				viaGroup[g.ShareID] |= p
				groupNames[g.ShareID] = append(groupNames[g.ShareID], grp.Name)
			}
		}
	}
	shares, err := m.st.ListShares(ctx)
	if err != nil {
		return nil, err
	}
	var out []Access
	taken := map[string]bool{}
	for _, sh := range shares {
		if !sh.Enabled {
			continue
		}
		a := Access{Share: sh}
		if p, ok := direct[sh.ID]; ok {
			a.Perm, a.Source = p, "user"
		} else if p := viaGroup[sh.ID]; p != 0 {
			a.Perm, a.Source, a.Groups = p, "group", groupNames[sh.ID]
			sort.Strings(a.Groups)
		}
		if a.Perm != 0 {
			_, a.Personal = ExpandSharePath(sh.Path, u)
			out = append(out, a)
			taken[strings.ToLower(sh.Name)] = true
		}
	}
	folders, err := m.st.UserFolders(ctx, u.ID)
	if err != nil {
		return nil, err
	}
	for _, f := range folders {
		p := ParsePerm(f.Perms)
		if p == 0 {
			continue
		}
		name := f.Name
		for i := 2; taken[strings.ToLower(name)]; i++ { // a share was given the same name later
			name = fmt.Sprintf("%s (%d)", f.Name, i)
		}
		taken[strings.ToLower(name)] = true
		sh := &store.Share{ID: FolderSharePrefix + f.ID, Name: name, BackendID: f.BackendID, Path: f.Path, Enabled: true, CreatedAt: f.CreatedAt, UpdatedAt: f.UpdatedAt}
		out = append(out, Access{Share: sh, Perm: p, Source: "folder", Personal: true})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Share.Name < out[j].Share.Name })
	return out, nil
}

// EnsureFolder creates path on a backend when it does not exist yet.
func (m *Manager) EnsureFolder(ctx context.Context, backendID, path string) error {
	b, err := m.Backend(ctx, backendID)
	if err != nil {
		return err
	}
	path = Clean(path)
	if fi, err := b.Stat(path); err == nil {
		if !fi.IsDir() {
			return fmt.Errorf("%s exists but is not a folder", path)
		}
		return nil
	}
	return b.MkdirAll(path, 0o750)
}

// View builds the file system a user sees.
func (m *Manager) View(ctx context.Context, u *store.User) (*UserFs, error) {
	access, err := m.UserAccess(ctx, u)
	if err != nil {
		return nil, err
	}
	mounts := make([]*Mount, 0, len(access))
	for _, a := range access {
		sharePath, _ := ExpandSharePath(a.Share.Path, u)
		var fsys afero.Fs = hideReserved(&lazyFs{m: m, id: a.Share.BackendID})
		// The share's folder (or personal folder) is created on first use.
		fsys = &ensureDirFs{Fs: Sub(fsys, sharePath)}
		mounts = append(mounts, &Mount{
			Name: a.Share.Name, ShareID: a.Share.ID, Fs: fsys, Perm: a.Perm,
			BackendID: a.Share.BackendID, Root: sharePath, Personal: a.Personal,
		})
	}
	v := NewUserFs(mounts)
	v.user = u
	if m.guard != nil {
		v = v.WithGuard(m.guard, u)
	}
	return v, nil
}

// ExpandSharePath fills in {username} and {userid}; personal is true when
// the path depends on the user (a home folder).
func ExpandSharePath(p string, u *store.User) (string, bool) {
	safe := strings.NewReplacer("/", "_", "\\", "_", "..", "_", ":", "_").Replace(u.Username)
	out := strings.NewReplacer("{username}", safe, "{userid}", u.ID).Replace(p)
	return Clean(out), out != p
}

// lazyFs resolves the backend on every call, so changed settings and
// reconnects apply to sessions that are already open.
type lazyFs struct {
	m  *Manager
	id string
}

func (l *lazyFs) b() (Backend, error) { return l.m.Backend(context.Background(), l.id) }

func (l *lazyFs) Name() string { return "storage" }
func (l *lazyFs) Create(n string) (afero.File, error) {
	b, err := l.b()
	if err != nil {
		return nil, err
	}
	return b.Create(n)
}
func (l *lazyFs) Open(n string) (afero.File, error) {
	b, err := l.b()
	if err != nil {
		return nil, err
	}
	return b.Open(n)
}
func (l *lazyFs) OpenFile(n string, f int, p os.FileMode) (afero.File, error) {
	b, err := l.b()
	if err != nil {
		return nil, err
	}
	return b.OpenFile(n, f, p)
}
func (l *lazyFs) Stat(n string) (fs.FileInfo, error) {
	b, err := l.b()
	if err != nil {
		return nil, err
	}
	return b.Stat(n)
}
func (l *lazyFs) ReadDir(n string) ([]fs.FileInfo, error) {
	b, err := l.b()
	if err != nil {
		return nil, err
	}
	return ReadDir(b, n)
}
func (l *lazyFs) Free() (int64, int64, error) {
	b, err := l.b()
	if err != nil {
		return 0, 0, err
	}
	if f, ok := b.(Freer); ok {
		return f.Free()
	}
	return 0, 0, errors.ErrUnsupported
}
func (l *lazyFs) call(fn func(Backend) error) error {
	b, err := l.b()
	if err != nil {
		return err
	}
	return fn(b)
}
func (l *lazyFs) Mkdir(n string, p os.FileMode) error {
	return l.call(func(b Backend) error { return b.Mkdir(n, p) })
}
func (l *lazyFs) MkdirAll(n string, p os.FileMode) error {
	return l.call(func(b Backend) error { return b.MkdirAll(n, p) })
}
func (l *lazyFs) Remove(n string) error { return l.call(func(b Backend) error { return b.Remove(n) }) }
func (l *lazyFs) RemoveAll(n string) error {
	return l.call(func(b Backend) error { return b.RemoveAll(n) })
}
func (l *lazyFs) Rename(o, n string) error {
	return l.call(func(b Backend) error { return b.Rename(o, n) })
}
func (l *lazyFs) Chmod(n string, m os.FileMode) error {
	return l.call(func(b Backend) error { return b.Chmod(n, m) })
}
func (l *lazyFs) Chown(n string, u, g int) error {
	return l.call(func(b Backend) error { return b.Chown(n, u, g) })
}
func (l *lazyFs) Chtimes(n string, a, mt time.Time) error {
	return l.call(func(b Backend) error { return b.Chtimes(n, a, mt) })
}

// ensureDirFs creates a personal folder the first time it is used.
type ensureDirFs struct {
	afero.Fs
	mu   sync.Mutex
	done bool
}

func (e *ensureDirFs) ensure() {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.done {
		return
	}
	if _, err := e.Fs.Stat("/"); err == nil {
		e.done = true
		return
	}
	if err := e.Fs.MkdirAll("/", 0o750); err == nil {
		e.done = true
	}
}

func (e *ensureDirFs) Stat(n string) (fs.FileInfo, error) { e.ensure(); return e.Fs.Stat(n) }
func (e *ensureDirFs) Open(n string) (afero.File, error)  { e.ensure(); return e.Fs.Open(n) }
func (e *ensureDirFs) OpenFile(n string, f int, p os.FileMode) (afero.File, error) {
	e.ensure()
	return e.Fs.OpenFile(n, f, p)
}
func (e *ensureDirFs) Mkdir(n string, p os.FileMode) error { e.ensure(); return e.Fs.Mkdir(n, p) }
func (e *ensureDirFs) ReadDir(n string) ([]fs.FileInfo, error) {
	e.ensure()
	return ReadDir(e.Fs, n)
}
