package safety

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"path"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/spf13/afero"

	"github.com/rhisijmuiden/portwell/internal/audit"
	pmail "github.com/rhisijmuiden/portwell/internal/mail"
	"github.com/rhisijmuiden/portwell/internal/store"
	"github.com/rhisijmuiden/portwell/internal/vfs"
)

const settingsKey = "safety.settings"

// Folders inside vfs.ReservedDir.
var (
	trashDir      = path.Join(vfs.ReservedDir, "trash")
	versionsDir   = path.Join(vfs.ReservedDir, "versions")
	quarantineDir = path.Join(vfs.ReservedDir, "quarantine")
)

// Options are the components the service uses.
type Options struct {
	Store   *store.Store
	VFS     *vfs.Manager
	Audit   *audit.Log
	Mail    *pmail.Service
	Log     *slog.Logger
	BaseURL func() string
}

// Service implements vfs.Guard.
type Service struct {
	o   Options
	set atomic.Pointer[Settings]

	quota *quotas
	wg    sync.WaitGroup
}

var _ vfs.Guard = (*Service)(nil)

// New loads the settings and usage figures.
func New(ctx context.Context, o Options) *Service {
	if o.BaseURL == nil {
		o.BaseURL = func() string { return "" }
	}
	s := &Service{o: o}
	set := Defaults()
	if v, err := o.Store.GetSetting(ctx, settingsKey); err == nil {
		if err := json.Unmarshal([]byte(v), &set); err != nil {
			o.Log.Warn("file safety settings are invalid, using defaults", "err", err)
			set = Defaults()
		}
	}
	s.set.Store(&set)
	s.quota = newQuotas(s)
	if err := s.quota.load(ctx); err != nil {
		o.Log.Warn("loading storage usage failed", "err", err)
	}
	return s
}

// Settings returns the current settings.
func (s *Service) Settings() Settings { return *s.set.Load() }

// SaveSettings validates and stores new settings.
func (s *Service) SaveSettings(ctx context.Context, set Settings) (Settings, error) {
	if err := set.Validate(); err != nil {
		return set, err
	}
	b, _ := json.Marshal(set)
	if err := s.o.Store.SetSetting(ctx, settingsKey, string(b)); err != nil {
		return set, err
	}
	s.set.Store(&set)
	return set, nil
}

// Run does the housekeeping: recounting quota usage, sending quota
// warnings and removing expired deleted files and versions.
func (s *Service) Run(ctx context.Context) {
	tick := time.NewTicker(time.Minute)
	defer tick.Stop()
	var lastPrune time.Time
	for {
		s.quota.tick(ctx)
		if time.Since(lastPrune) > time.Hour {
			s.Prune(ctx)
			lastPrune = time.Now()
		}
		select {
		case <-ctx.Done():
			s.quota.flush(context.Background())
			s.wg.Wait()
			return
		case <-tick.C:
		}
	}
}

func bg() (context.Context, context.CancelFunc) {
	return context.WithTimeout(context.Background(), 30*time.Second)
}

func (s *Service) backend(ctx context.Context, id string) (afero.Fs, error) {
	return s.o.VFS.Backend(ctx, id)
}

func username(u *store.User) (string, string) {
	if u == nil {
		return "", ""
	}
	return u.ID, u.Username
}

// ---------------------------------------------------------------- recycle bin

// Trash implements vfs.Guard.
func (s *Service) Trash(t vfs.Target) (bool, error) {
	if !s.Settings().Trash.Enabled || skipName(path.Base(t.Path)) {
		return false, nil
	}
	ctx, cancel := bg()
	defer cancel()
	b, err := s.backend(ctx, t.Mount.BackendID)
	if err != nil {
		return false, nil
	}
	src := t.BackendPath()
	fi, err := b.Stat(src)
	if err != nil {
		return false, nil
	}
	size, isDir := fi.Size(), fi.IsDir()
	if isDir {
		size = treeSize(b, src, 20000)
	}
	if !isDir && size == 0 {
		return false, nil // nothing worth keeping
	}
	moved, err := s.recycle(ctx, b, t, size, isDir)
	if err != nil && !moved {
		s.o.Log.Warn("moving to the recycle bin failed, deleting for good", "backend", t.Mount.BackendID, "path", src, "err", err)
		return false, nil
	}
	return true, err
}

// recycle moves an item to the recycle bin. moved is true when only the
// registration failed; the item is back in its place then.
func (s *Service) recycle(ctx context.Context, b afero.Fs, t vfs.Target, size int64, isDir bool) (moved bool, err error) {
	src := t.BackendPath()
	item := &store.BinItem{ID: store.NewID(), Kind: store.BinTrash, BackendID: t.Mount.BackendID, Path: src, IsDir: isDir, Size: size}
	item.UserID, item.Username = username(t.User)
	dir := path.Join(trashDir, item.ID)
	item.Stored = path.Join(dir, path.Base(src))
	if err := b.MkdirAll(dir, 0o750); err != nil {
		return false, err
	}
	if err := b.Rename(src, item.Stored); err != nil {
		_ = b.Remove(dir)
		return false, err
	}
	if err := s.o.Store.AddBinItem(ctx, item); err != nil {
		_ = b.Rename(item.Stored, src)
		_ = b.Remove(dir)
		return true, err
	}
	s.quota.changed(t, -size, isDir)
	return true, nil
}

// Recycle moves a file to the recycle bin for a sync job. Where Trash
// deletes for good when the bin is off or fails, this returns an error and
// leaves the file where it is.
func (s *Service) Recycle(t vfs.Target) error {
	ctx, cancel := bg()
	defer cancel()
	b, err := s.backend(ctx, t.Mount.BackendID)
	if err != nil {
		return err
	}
	fi, err := b.Stat(t.BackendPath())
	if err != nil {
		return err
	}
	if fi.IsDir() {
		return fmt.Errorf("%s is a folder", t.BackendPath())
	}
	_, err = s.recycle(ctx, b, t, fi.Size(), false)
	return err
}

// treeSize adds up the files in a folder, visiting at most limit entries.
func treeSize(b afero.Fs, dir string, limit int) int64 {
	var total int64
	seen := 0
	var walk func(string)
	walk = func(d string) {
		fis, err := vfs.ReadDir(b, d)
		if err != nil {
			return
		}
		for _, fi := range fis {
			if seen++; seen > limit {
				return
			}
			if fi.IsDir() {
				walk(path.Join(d, fi.Name()))
			} else {
				total += fi.Size()
			}
		}
	}
	walk(dir)
	return total
}

// BinView is a recycle bin entry as a user sees it.
type BinView struct {
	*store.BinItem
	Name      string    `json:"name"`
	ViewPath  string    `json:"viewPath,omitempty"`
	ExpiresAt time.Time `json:"expiresAt"`
	CanDelete bool      `json:"canDelete"`
}

// mountFor finds the mount of a view that holds a backend path.
func mountFor(view *vfs.UserFs, backendID, p string) (*vfs.Mount, string) {
	var best *vfs.Mount
	var rel string
	for _, m := range view.Mounts() {
		if m.BackendID != backendID {
			continue
		}
		root := vfs.Clean(m.Root)
		var r string
		switch {
		case root == "/":
			r = p
		case p == root:
			r = "/"
		case strings.HasPrefix(p, root+"/"):
			r = strings.TrimPrefix(p, root)
		default:
			continue
		}
		if best == nil || len(root) > len(vfs.Clean(best.Root)) {
			best, rel = m, r
		}
	}
	return best, rel
}

// ViewPath returns where a recycle bin entry was in the user's view.
func ViewPath(view *vfs.UserFs, it *store.BinItem) string {
	m, rel := mountFor(view, it.BackendID, it.Path)
	if m == nil {
		return it.Path
	}
	return path.Join("/", m.Name, rel)
}

func (s *Service) binView(it *store.BinItem) BinView {
	days := s.Settings().Trash.Days
	return BinView{BinItem: it, Name: path.Base(it.Path), ExpiresAt: it.DeletedAt.Add(time.Duration(days) * 24 * time.Hour)}
}

// UserBin lists what the user may restore: deleted items in the shares and
// folders of their view where they can write.
func (s *Service) UserBin(ctx context.Context, view *vfs.UserFs) ([]BinView, error) {
	ids := map[string]bool{}
	for _, m := range view.Mounts() {
		if m.Perm.Has(vfs.PermUpload) {
			ids[m.BackendID] = true
		}
	}
	list := make([]string, 0, len(ids))
	for id := range ids {
		list = append(list, id)
	}
	items, err := s.o.Store.ListBinItems(ctx, store.BinTrash, list)
	if err != nil {
		return nil, err
	}
	out := []BinView{}
	for _, it := range items {
		m, rel := mountFor(view, it.BackendID, it.Path)
		if m == nil || !m.Perm.Has(vfs.PermUpload) || rel == "/" {
			continue
		}
		v := s.binView(it)
		v.ViewPath = path.Join("/", m.Name, rel)
		v.CanDelete = m.Perm.Has(vfs.PermDelete)
		out = append(out, v)
	}
	return out, nil
}

// AllBin lists every entry of a kind (administrators).
func (s *Service) AllBin(ctx context.Context, kind string) ([]BinView, error) {
	items, err := s.o.Store.ListBinItems(ctx, kind, nil)
	if err != nil {
		return nil, err
	}
	out := make([]BinView, 0, len(items))
	for _, it := range items {
		v := s.binView(it)
		v.CanDelete = true
		out = append(out, v)
	}
	return out, nil
}

// ErrNoAccess is returned for an entry outside the user's view.
var ErrNoAccess = errors.New("you do not have access to this item")

// CheckAccess verifies that the user may restore (or purge) an entry.
func (s *Service) CheckAccess(view *vfs.UserFs, it *store.BinItem, purge bool) error {
	if it.Kind != store.BinTrash {
		return ErrNoAccess
	}
	m, rel := mountFor(view, it.BackendID, it.Path)
	if m == nil || rel == "/" || !m.Perm.Has(vfs.PermUpload) || (purge && !m.Perm.Has(vfs.PermDelete)) {
		return ErrNoAccess
	}
	return nil
}

// Restore puts an entry back where it was deleted (or released from
// quarantine). When that name is taken, it gets a "(restored)" suffix.
// It returns the backend path the item was restored to.
func (s *Service) Restore(ctx context.Context, it *store.BinItem) (string, error) {
	b, err := s.backend(ctx, it.BackendID)
	if err != nil {
		return "", err
	}
	if _, err := b.Stat(it.Stored); err != nil {
		_ = s.o.Store.DeleteBinItem(ctx, it.ID)
		return "", fmt.Errorf("the deleted item is no longer on the storage: %w", err)
	}
	dest := freeName(b, it.Path)
	if err := b.MkdirAll(path.Dir(dest), 0o755); err != nil {
		return "", err
	}
	if err := b.Rename(it.Stored, dest); err != nil {
		return "", err
	}
	if dir := path.Dir(it.Stored); strings.HasPrefix(dir, trashDir+"/") {
		_ = b.RemoveAll(dir) // the entry's own folder in the recycle bin
	}
	if err := s.o.Store.DeleteBinItem(ctx, it.ID); err != nil {
		return dest, err
	}
	s.quota.dirtyBackend(it.BackendID)
	return dest, nil
}

// freeName returns p, or p with a "(restored)" suffix when p exists.
func freeName(b afero.Fs, p string) string {
	if _, err := b.Stat(p); err != nil {
		return p
	}
	dir, base := path.Split(p)
	ext := path.Ext(base)
	stem := strings.TrimSuffix(base, ext)
	if ext == base {
		stem, ext = base, ""
	}
	for i := 1; ; i++ {
		suffix := " (restored)"
		if i > 1 {
			suffix = fmt.Sprintf(" (restored %d)", i)
		}
		c := path.Join(dir, stem+suffix+ext)
		if _, err := b.Stat(c); err != nil {
			return c
		}
	}
}

// Purge removes an entry for good.
func (s *Service) Purge(ctx context.Context, it *store.BinItem) error {
	b, err := s.backend(ctx, it.BackendID)
	if err == nil {
		dir := path.Dir(it.Stored)
		if strings.HasPrefix(dir, vfs.ReservedDir+"/") && dir != trashDir && dir != quarantineDir {
			err = b.RemoveAll(dir)
		} else {
			err = b.RemoveAll(it.Stored)
		}
		if err != nil && !errors.Is(err, fs.ErrNotExist) {
			return err
		}
	} else {
		s.o.Log.Warn("storage unavailable, removing the recycle bin entry only", "backend", it.BackendID, "err", err)
	}
	return s.o.Store.DeleteBinItem(ctx, it.ID)
}

// ---------------------------------------------------------------- versions

// Preserve implements vfs.Guard.
func (s *Service) Preserve(t vfs.Target) *vfs.Preserved {
	set := s.Settings().Versions
	if !set.Enabled || skipName(path.Base(t.Path)) {
		return nil
	}
	ctx, cancel := bg()
	defer cancel()
	b, err := s.backend(ctx, t.Mount.BackendID)
	if err != nil {
		return nil
	}
	src := t.BackendPath()
	fi, err := b.Stat(src)
	if err != nil || fi.IsDir() || fi.Size() == 0 {
		return nil
	}
	p, err := s.preserve(ctx, b, t, fi)
	if err != nil {
		s.o.Log.Warn("cannot keep a file version", "path", src, "err", err)
		return nil
	}
	return p
}

// KeepVersion is Preserve for a sync job: it keeps the file whatever the
// settings are, or returns an error and leaves it where it is.
func (s *Service) KeepVersion(t vfs.Target) (*vfs.Preserved, error) {
	ctx, cancel := bg()
	defer cancel()
	b, err := s.backend(ctx, t.Mount.BackendID)
	if err != nil {
		return nil, err
	}
	fi, err := b.Stat(t.BackendPath())
	if err != nil {
		return nil, err
	}
	if fi.IsDir() {
		return nil, fmt.Errorf("%s is a folder", t.BackendPath())
	}
	return s.preserve(ctx, b, t, fi)
}

func (s *Service) preserve(ctx context.Context, b afero.Fs, t vfs.Target, fi fs.FileInfo) (*vfs.Preserved, error) {
	src := t.BackendPath()
	v := &store.FileVersion{ID: store.NewID(), BackendID: t.Mount.BackendID, Path: src, Size: fi.Size(), ModTime: fi.ModTime()}
	v.UserID, v.Username = username(t.User)
	v.Stored = path.Join(versionsDir, v.ID)
	if err := b.MkdirAll(versionsDir, 0o750); err != nil {
		return nil, err
	}
	if err := b.Rename(src, v.Stored); err != nil {
		return nil, err
	}
	if err := s.o.Store.AddVersion(ctx, v); err != nil {
		_ = b.Rename(v.Stored, src)
		return nil, err
	}
	s.quota.changed(t, -v.Size, false)
	s.wg.Add(1)
	go func() {
		defer s.wg.Done()
		s.trimVersions(t.Mount.BackendID, src, s.Settings().Versions.Keep)
	}()
	undo := func() {
		ctx, cancel := bg()
		defer cancel()
		if _, err := b.Stat(src); err == nil {
			return // something new is there; keep the version
		}
		if err := b.Rename(v.Stored, src); err == nil {
			_ = s.o.Store.DeleteVersion(ctx, v.ID)
			s.quota.changed(t, v.Size, false)
		}
	}
	replaced := func() bool {
		own, err := vfs.CopyAccess(b, v.Stored, src)
		if err != nil && !errors.Is(err, errors.ErrUnsupported) {
			s.o.Log.Warn("could not keep the permissions of a replaced file", "path", src, "err", err)
		}
		return own
	}
	return &vfs.Preserved{Undo: undo, Replaced: replaced}, nil
}

// trimVersions keeps the newest keep versions of a file.
func (s *Service) trimVersions(backendID, p string, keep int) {
	ctx, cancel := bg()
	defer cancel()
	list, err := s.o.Store.ListVersions(ctx, backendID, p)
	if err != nil || len(list) <= keep {
		return
	}
	for _, v := range list[keep:] {
		_ = s.removeVersion(ctx, v)
	}
}

func (s *Service) removeVersion(ctx context.Context, v *store.FileVersion) error {
	if b, err := s.backend(ctx, v.BackendID); err == nil {
		if err := b.Remove(v.Stored); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return err
		}
	}
	return s.o.Store.DeleteVersion(ctx, v.ID)
}

// Versions lists the earlier versions of a file in the user's view.
func (s *Service) Versions(ctx context.Context, view *vfs.UserFs, p string) ([]*store.FileVersion, error) {
	t, ok := view.Target(p)
	if !ok || t.Path == "/" || !t.Mount.Perm.Has(vfs.PermDownload) {
		return nil, fs.ErrNotExist
	}
	return s.o.Store.ListVersions(ctx, t.Mount.BackendID, t.BackendPath())
}

// version loads a version of the file at p in the view.
func (s *Service) version(ctx context.Context, view *vfs.UserFs, p, id string) (*store.FileVersion, vfs.Target, error) {
	t, ok := view.Target(p)
	if !ok || t.Path == "/" || !t.Mount.Perm.Has(vfs.PermDownload) {
		return nil, t, fs.ErrNotExist
	}
	v, err := s.o.Store.GetVersion(ctx, id)
	if err != nil || v.BackendID != t.Mount.BackendID || v.Path != t.BackendPath() {
		return nil, t, fs.ErrNotExist
	}
	return v, t, nil
}

// OpenVersion opens the content of a version for download.
func (s *Service) OpenVersion(ctx context.Context, view *vfs.UserFs, p, id string) (afero.File, *store.FileVersion, error) {
	v, _, err := s.version(ctx, view, p, id)
	if err != nil {
		return nil, nil, err
	}
	b, err := s.backend(ctx, v.BackendID)
	if err != nil {
		return nil, nil, err
	}
	f, err := b.Open(v.Stored)
	return f, v, err
}

// RestoreVersion makes a version the current content; the content it
// replaces is kept as a version itself.
func (s *Service) RestoreVersion(ctx context.Context, view *vfs.UserFs, p, id string) error {
	v, t, err := s.version(ctx, view, p, id)
	if err != nil {
		return err
	}
	if !t.Mount.Perm.Has(vfs.PermOverwrite) {
		return fs.ErrPermission
	}
	b, err := s.backend(ctx, v.BackendID)
	if err != nil {
		return err
	}
	if _, err := b.Stat(v.Stored); err != nil {
		_ = s.o.Store.DeleteVersion(ctx, v.ID)
		return fmt.Errorf("this version is no longer on the storage: %w", err)
	}
	if fi, err := b.Stat(v.Path); err == nil && !fi.IsDir() && fi.Size() > 0 {
		t.User = view.User()
		if s.Preserve(t) == nil {
			if err := b.Remove(v.Path); err != nil {
				return err
			}
		}
	} else if err == nil {
		_ = b.Remove(v.Path)
	}
	if err := b.MkdirAll(path.Dir(v.Path), 0o755); err != nil {
		return err
	}
	if err := b.Rename(v.Stored, v.Path); err != nil {
		return err
	}
	_ = b.Chtimes(v.Path, time.Now(), v.ModTime)
	s.quota.changed(t, v.Size, false)
	return s.o.Store.DeleteVersion(ctx, v.ID)
}

// Renamed implements vfs.Guard: versions follow a file within a backend.
func (s *Service) Renamed(from, to vfs.Target) {
	ctx, cancel := bg()
	defer cancel()
	if from.Mount.BackendID == to.Mount.BackendID {
		if err := s.o.Store.MoveVersions(ctx, from.Mount.BackendID, from.BackendPath(), to.BackendPath()); err != nil {
			s.o.Log.Warn("versions did not follow a move", "err", err)
		}
	}
	if s.quota.key(from) != s.quota.key(to) {
		s.quota.dirty(s.quota.key(from))
		s.quota.dirty(s.quota.key(to))
	}
}

// Removed implements vfs.Guard.
func (s *Service) Removed(t vfs.Target) { s.quota.dirty(s.quota.key(t)) }

// ---------------------------------------------------------------- cleanup

// Prune removes deleted files, quarantined files and versions that are
// older than the configured number of days.
func (s *Service) Prune(ctx context.Context) {
	set := s.Settings()
	cut := time.Now().Add(-time.Duration(set.Trash.Days) * 24 * time.Hour)
	for _, kind := range []string{store.BinTrash, store.BinQuarantine} {
		items, err := s.o.Store.ExpiredBinItems(ctx, kind, cut)
		if err != nil {
			s.o.Log.Warn("recycle bin cleanup failed", "err", err)
			continue
		}
		for _, it := range items {
			if err := s.Purge(ctx, it); err != nil {
				s.o.Log.Warn("removing an expired deleted item failed", "path", it.Path, "err", err)
			}
		}
	}
	vs, err := s.o.Store.ExpiredVersions(ctx, time.Now().Add(-time.Duration(set.Versions.Days)*24*time.Hour))
	if err != nil {
		s.o.Log.Warn("version cleanup failed", "err", err)
		return
	}
	for _, v := range vs {
		if err := s.removeVersion(ctx, v); err != nil {
			s.o.Log.Warn("removing an expired version failed", "path", v.Path, "err", err)
		}
	}
}

// Stats summarises what the protection keeps.
type Stats struct {
	TrashItems      int64 `json:"trashItems"`
	TrashBytes      int64 `json:"trashBytes"`
	VersionCount    int64 `json:"versionCount"`
	VersionBytes    int64 `json:"versionBytes"`
	QuarantineItems int64 `json:"quarantineItems"`
	QuarantineBytes int64 `json:"quarantineBytes"`
}

// Stats returns the current totals.
func (s *Service) Stats(ctx context.Context) (Stats, error) {
	var st Stats
	var err error
	if st.TrashItems, st.TrashBytes, err = s.o.Store.BinStats(ctx, store.BinTrash); err != nil {
		return st, err
	}
	if st.QuarantineItems, st.QuarantineBytes, err = s.o.Store.BinStats(ctx, store.BinQuarantine); err != nil {
		return st, err
	}
	st.VersionCount, st.VersionBytes, err = s.o.Store.VersionStats(ctx)
	return st, err
}

// adminEmails returns the mail addresses of enabled administrators.
func (s *Service) adminEmails(ctx context.Context) []string {
	users, err := s.o.Store.ListUsers(ctx)
	if err != nil {
		return nil
	}
	var out []string
	for _, u := range users {
		if u.IsAdmin && !u.Disabled && strings.Contains(u.Email, "@") {
			out = append(out, u.Email)
		}
	}
	return out
}

func (s *Service) sendMail(to []string, tpl string, data any) {
	if s.o.Mail == nil || len(to) == 0 {
		return
	}
	s.wg.Add(1)
	go func() {
		defer s.wg.Done()
		ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
		defer cancel()
		if !s.o.Mail.Enabled(ctx) {
			return
		}
		if err := s.o.Mail.Send(ctx, pmail.Message{To: to, Template: tpl, Data: data}); err != nil {
			s.o.Log.Warn("notification mail not sent", "template", tpl, "err", err)
		}
	}()
}
