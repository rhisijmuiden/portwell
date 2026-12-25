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

	// SSOApp returns the app registration of the sign-in settings, for
	// OneDrive connections that use it.
	SSOApp func(ctx context.Context) (tenantID, clientID, clientSecret string, err error)

	mu       sync.Mutex
	backends map[string]*backendEntry
	opening  map[string]*sync.Mutex // one connection attempt per backend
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
	return &Manager{st: st, box: box, log: log, backends: map[string]*backendEntry{}, opening: map[string]*sync.Mutex{}}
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
	for _, f := range c.Secrets() {
		v, err := m.box.Open(*f)
		if err != nil {
			return c, err
		}
		*f = v
	}
	return c, nil
}

// Unseal decrypts secrets in settings that came from the browser: a Dropbox
// token travels through it sealed.
func (m *Manager) Unseal(c *BackendConfig) error {
	v, err := m.box.Open(c.Token)
	c.Token = v
	return err
}

// Seal encrypts one secret.
func (m *Manager) Seal(v string) string { return m.box.Seal(v) }

// Prepare fills in the settings that are kept elsewhere.
func (m *Manager) Prepare(ctx context.Context, typ string, c BackendConfig) (BackendConfig, error) {
	if typ != TypeOneDrive || !c.UseSSO {
		return c, nil
	}
	if m.SSOApp == nil {
		return c, errors.New("Microsoft 365 sign-in is not configured")
	}
	var err error
	c.TenantID, c.ClientID, c.ClientSecret, err = m.SSOApp(ctx)
	if err == nil && (c.TenantID == "" || c.ClientID == "" || c.ClientSecret == "") {
		err = errors.New("fill in the app registration under Sign-in & SSO first, or enter one for this storage")
	}
	return c, err
}

// EncodeConfig serialises settings with secrets sealed.
func (m *Manager) EncodeConfig(c BackendConfig) string {
	for _, f := range c.Secrets() {
		*f = m.box.Seal(*f)
	}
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
	if b, err, ok := m.cached(rec); ok {
		return b, err
	}
	// Two connections to one cloud backend would each upload the files that
	// still wait, so they are opened one at a time.
	lock := m.openLock(id)
	lock.Lock()
	defer lock.Unlock()
	// The settings may have changed, or the backend may be gone, while this
	// call waited.
	if rec, err = m.st.GetBackend(ctx, id); err != nil {
		return nil, err
	}
	if !rec.Enabled {
		return nil, fmt.Errorf("storage %q is disabled", rec.Name)
	}
	if b, err, ok := m.cached(rec); ok {
		return b, err
	}

	m.mu.Lock()
	old := m.backends[id]
	if old != nil && old.b != nil {
		delete(m.backends, id)
	}
	m.mu.Unlock()
	if old != nil && old.b != nil {
		if IsCloud(rec.Type) {
			old.b.Close()
		} else {
			go old.b.Close()
		}
	}

	cfg, err := m.DecodeConfig(rec)
	if err != nil {
		return nil, err
	}
	cfg.id = id
	cfg, err = m.Prepare(ctx, rec.Type, cfg)
	var b Backend
	if err == nil {
		b, err = Open(rec.Type, cfg)
	}

	m.mu.Lock()
	defer m.mu.Unlock()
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

// cached returns the open backend, or the error of an attempt that failed a
// moment ago.
func (m *Manager) cached(rec *store.Backend) (Backend, error, bool) { //nolint:staticcheck // ok goes last
	m.mu.Lock()
	defer m.mu.Unlock()
	e := m.backends[rec.ID]
	if e == nil || !e.version.Equal(rec.UpdatedAt) {
		return nil, nil, false
	}
	if e.b != nil {
		return e.b, nil, true
	}
	return nil, e.err, time.Since(e.failed) < retryAfter
}

// openLock returns the lock that is held while a backend opens or a cloud
// backend closes.
func (m *Manager) openLock(id string) *sync.Mutex {
	m.mu.Lock()
	defer m.mu.Unlock()
	lock := m.opening[id]
	if lock == nil {
		lock = &sync.Mutex{}
		m.opening[id] = lock
	}
	return lock
}

// take removes a backend from the open ones.
func (m *Manager) take(id string) Backend {
	m.mu.Lock()
	defer m.mu.Unlock()
	e := m.backends[id]
	delete(m.backends, id)
	if e == nil {
		return nil
	}
	return e.b
}

// Invalidate closes a cached backend (after it was changed or deleted).
func (m *Manager) Invalidate(id string) {
	m.mu.Lock()
	e := m.backends[id]
	m.mu.Unlock()
	if e != nil {
		if _, ok := e.b.(*cloudFs); ok {
			// Nobody may open it again before it is closed: the library
			// would hand out the old connection, with the old credentials.
			lock := m.openLock(id)
			lock.Lock()
			defer lock.Unlock()
			m.closeCloud(id)
			return
		}
	}
	if b := m.take(id); b != nil {
		go b.Close()
	}
}

// closeCloud closes a backend and waits for it (openLock is held).
func (m *Manager) closeCloud(id string) {
	if b := m.take(id); b != nil {
		b.Close()
	}
}

// Forget closes a backend that was deleted and removes its cached files.
func (m *Manager) Forget(id string) {
	lock := m.openLock(id)
	lock.Lock()
	defer lock.Unlock()
	m.closeCloud(id)
	removeCloudCache(id)
}

// SamePlace reports whether two configurations store files in the same
// place, so uploads that still wait end up where they belong.
func SamePlace(typA string, a BackendConfig, typB string, b BackendConfig) bool {
	return cloudPlace(typA, a) == cloudPlace(typB, b)
}

// Uploads returns the files of a backend that are on their way to the
// provider.
func (m *Manager) Uploads(id string) Uploads {
	m.mu.Lock()
	e := m.backends[id]
	m.mu.Unlock()
	if e != nil {
		if c, ok := e.b.(*cloudFs); ok {
			return c.uploads()
		}
	}
	return storedUploads(id)
}

// RunUploads opens the cloud backends, so uploads that were waiting when
// Portwell stopped continue, and reports uploads that keep failing. It
// returns when ctx ends.
func (m *Manager) RunUploads(ctx context.Context, failing func(name string, files int)) {
	reported := map[string]bool{}
	t := time.NewTicker(time.Minute)
	defer t.Stop()
	for {
		bs, err := m.st.ListBackends(ctx)
		if err != nil && ctx.Err() == nil {
			m.log.Warn("cloud uploads: list storage", "err", err)
		}
		for _, b := range bs {
			if !b.Enabled || !IsCloud(b.Type) {
				continue
			}
			if _, err := m.Backend(ctx, b.ID); err != nil {
				continue // logged by Backend, tried again in a minute
			}
			n := m.Uploads(b.ID).Failing
			if n > 0 && !reported[b.ID] {
				m.log.Warn("files cannot be uploaded to cloud storage", "backend", b.Name, "files", n)
				if failing != nil {
					failing(b.Name, n)
				}
			}
			reported[b.ID] = n > 0
		}
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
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
	var wg sync.WaitGroup
	for id, e := range m.backends {
		if e.b != nil {
			wg.Add(1)
			go func() { defer wg.Done(); e.b.Close() }()
		}
		delete(m.backends, id)
	}
	wg.Wait()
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
func (l *lazyFs) ReadDirLinks(n string) ([]fs.FileInfo, error) {
	b, err := l.b()
	if err != nil {
		return nil, err
	}
	return ReadDirLinks(b, n)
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
func (e *ensureDirFs) ReadDirLinks(n string) ([]fs.FileInfo, error) {
	e.ensure()
	return ReadDirLinks(e.Fs, n)
}
