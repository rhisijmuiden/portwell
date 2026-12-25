package vfs

import (
	"errors"
	"io"
	"io/fs"
	"os"
	"path"
	"sort"
	"strings"
	"sync/atomic"
	"time"

	"github.com/spf13/afero"

	"github.com/rhisijmuiden/portwell/internal/store"
)

// Mount is one share in a user's view.
type Mount struct {
	Name    string
	ShareID string
	Fs      afero.Fs
	Perm    Perm
	// BackendID and Root locate the share on its storage backend.
	BackendID string
	Root      string
	// Personal is true for a folder of this user only (home folder or
	// personal folder); storage quotas of the user apply to it.
	Personal bool
}

// Event is reported for every file operation (activity log, live view).
type Event struct {
	Action string // download, upload, mkdir, delete, rename
	Path   string
	Target string
	Bytes  int64
	Err    error
}

// Hooks lets protocols observe a user's activity.
type Hooks struct {
	// OnDir is called with the folder the user is looking at or working in.
	OnDir func(dir string)
	// OnEvent is called after an operation finished.
	OnEvent func(Event)
	// OnBytes counts transferred bytes (in = uploaded).
	OnBytes func(in, out int64)
	// Throttle blocks until a transfer of in (uploaded) and out
	// (downloaded) bytes fits the bandwidth limits.
	Throttle func(in, out int)
}

// UserFs is a user's virtual root: one folder per share, permissions
// enforced on every call. It implements afero.Fs.
type UserFs struct {
	mounts  []*Mount
	byName  map[string]*Mount
	created time.Time
	hooks   Hooks
	guard   Guard
	user    *store.User
}

// NewUserFs builds a view of the given mounts.
func NewUserFs(mounts []*Mount) *UserFs {
	u := &UserFs{byName: map[string]*Mount{}, created: time.Now()}
	for _, m := range mounts {
		if m.Perm == 0 {
			continue
		}
		u.mounts = append(u.mounts, m)
		u.byName[m.Name] = m
	}
	sort.Slice(u.mounts, func(i, j int) bool { return u.mounts[i].Name < u.mounts[j].Name })
	return u
}

// WithGuard returns a copy of u protected by g on behalf of user.
func (u *UserFs) WithGuard(g Guard, user *store.User) *UserFs {
	c := *u
	c.guard, c.user = g, user
	return &c
}

// User returns the user this view belongs to (nil when unknown).
func (u *UserFs) User() *store.User { return u.user }

// Target describes a path of this view for the guard.
func (u *UserFs) Target(name string) (Target, bool) {
	m, rest, err := u.resolve("target", name)
	if err != nil || m == nil {
		return Target{}, false
	}
	return Target{User: u.user, Mount: m, Path: rest}, true
}

// WithHooks returns a copy of u that reports to h.
func (u *UserFs) WithHooks(h Hooks) *UserFs {
	c := *u
	c.hooks = h
	return &c
}

// Mounts returns the shares in this view.
func (u *UserFs) Mounts() []*Mount { return u.mounts }

func (u *UserFs) mount(name string) *Mount {
	if m, ok := u.byName[name]; ok {
		return m
	}
	for _, m := range u.mounts { // Windows clients may change the case
		if strings.EqualFold(m.Name, name) {
			return m
		}
	}
	return nil
}

// resolve finds the mount for a path; rest is the path inside the share.
func (u *UserFs) resolve(op, name string) (*Mount, string, error) {
	share, rest := split(name)
	if share == "" {
		return nil, "/", nil
	}
	m := u.mount(share)
	if m == nil {
		return nil, "", errNotExist(op, name)
	}
	return m, rest, nil
}

// PermAt returns the user's permissions at a path (root: list only).
func (u *UserFs) PermAt(name string) Perm {
	m, _, err := u.resolve("perm", name)
	if err != nil {
		return 0
	}
	if m == nil {
		return PermList
	}
	return m.Perm
}

func (u *UserFs) event(e Event) {
	if u.hooks.OnEvent != nil {
		u.hooks.OnEvent(e)
	}
}

func (u *UserFs) dir(p string) {
	if u.hooks.OnDir != nil {
		u.hooks.OnDir(Clean(p))
	}
}

func (u *UserFs) rootInfos() []fs.FileInfo {
	out := make([]fs.FileInfo, 0, len(u.mounts))
	for _, m := range u.mounts {
		out = append(out, dirInfo(m.Name, u.created))
	}
	return out
}

// Name implements afero.Fs.
func (u *UserFs) Name() string { return "portwell" }

// Stat implements afero.Fs.
func (u *UserFs) Stat(name string) (fs.FileInfo, error) {
	m, rest, err := u.resolve("stat", name)
	if err != nil {
		return nil, err
	}
	if m == nil {
		return dirInfo("/", u.created), nil
	}
	fi, err := m.Fs.Stat(rest)
	if rest == "/" {
		if err != nil {
			// Keep the share visible when its backend is offline.
			return dirInfo(m.Name, u.created), nil
		}
		return withName(fi, m.Name), nil
	}
	return fi, err
}

// ReadDir lists a folder (also used by the FTP server as a fast path).
func (u *UserFs) ReadDir(name string) ([]fs.FileInfo, error) {
	m, rest, err := u.resolve("readdir", name)
	if err != nil {
		return nil, err
	}
	u.dir(name)
	if m == nil {
		return u.rootInfos(), nil
	}
	if !m.Perm.Has(PermList) {
		return nil, errPerm("readdir", name)
	}
	return ReadDir(m.Fs, rest)
}

// Open implements afero.Fs.
func (u *UserFs) Open(name string) (afero.File, error) { return u.OpenFile(name, os.O_RDONLY, 0) }

// Create implements afero.Fs.
func (u *UserFs) Create(name string) (afero.File, error) {
	return u.OpenFile(name, os.O_RDWR|os.O_CREATE|os.O_TRUNC, 0o666)
}

// OpenFile implements afero.Fs.
func (u *UserFs) OpenFile(name string, flag int, perm os.FileMode) (afero.File, error) {
	m, rest, err := u.resolve("open", name)
	if err != nil {
		return nil, err
	}
	write := isWrite(flag)
	if m == nil {
		if write {
			return nil, errPerm("open", name)
		}
		u.dir("/")
		return newDirFile("/", dirInfo("/", u.created), u.rootInfos()), nil
	}
	if rest == "/" && write {
		return nil, errPerm("open", name)
	}
	appendFrom := int64(-1) // append right only: no writes before this offset
	if write {
		op, need := writeNeeds(m.Fs, rest, flag)
		if !m.Perm.Has(need) {
			return nil, errPerm(op, name)
		}
		if op == "append" && !m.Perm.Has(PermOverwrite) {
			if fi, err := m.Fs.Stat(rest); err == nil {
				appendFrom = fi.Size()
			}
		}
	} else if !m.Perm.Any(PermList | PermDownload) {
		return nil, errPerm("open", name)
	}
	t := Target{User: u.user, Mount: m, Path: rest}
	var kept *Preserved
	limit := int64(-1)
	if write && u.guard != nil {
		var old fs.FileInfo
		if fi, err := m.Fs.Stat(rest); err == nil && !fi.IsDir() {
			old = fi
		}
		limit = u.guard.Allowance(t)
		if old != nil && flag&os.O_TRUNC != 0 && flag&os.O_EXCL == 0 {
			if limit >= 0 {
				limit += old.Size()
			}
			if old.Size() > 0 {
				kept = u.guard.Preserve(t)
			}
			if kept != nil {
				flag |= os.O_CREATE // the old file was moved to the versions
			} else {
				t.Replaced = old.Size() // truncated in place
			}
		}
		if limit == 0 {
			if kept != nil {
				kept.Undo()
			}
			u.event(Event{Action: "upload", Path: Clean(name), Err: ErrQuotaExceeded})
			return nil, &fs.PathError{Op: "open", Path: name, Err: ErrQuotaExceeded}
		}
	}
	created := false
	if write && kept == nil && flag&os.O_CREATE != 0 {
		_, serr := m.Fs.Stat(rest)
		created = errors.Is(serr, fs.ErrNotExist)
	}
	f, err := m.Fs.OpenFile(rest, flag, perm)
	if err != nil {
		if kept != nil {
			kept.Undo()
		}
		if write {
			u.event(Event{Action: "upload", Path: Clean(name), Err: err})
		}
		return nil, err
	}
	if fi, err := f.Stat(); err == nil && fi.IsDir() {
		if !write && !m.Perm.Has(PermList) {
			f.Close()
			return nil, errPerm("open", name)
		}
		u.dir(name)
		if rest == "/" {
			return &namedFile{File: f, name: m.Name}, nil
		}
		return f, nil
	}
	if !write && !m.Perm.Has(PermDownload) {
		f.Close()
		return nil, errPerm("open", name)
	}
	if created || (kept != nil && !kept.Replaced()) {
		u.own(m, rest)
	}
	u.dir(path.Dir(Clean(name)))
	if appendFrom >= 0 {
		start := int64(0) // a plain open starts writing at offset 0
		if flag&os.O_APPEND != 0 {
			start = appendFrom // the OS writes every Write at the end
		}
		f = &appendOnlyFile{File: f, min: appendFrom, pos: start}
	}
	if limit > 0 {
		f = &limitedFile{File: f, left: limit}
	}
	return &trackedFile{File: f, fs: u, path: Clean(name), write: write, target: t}, nil
}

// Mkdir implements afero.Fs.
func (u *UserFs) Mkdir(name string, perm os.FileMode) error {
	m, rest, err := u.resolve("mkdir", name)
	if err != nil {
		return err
	}
	if m == nil || rest == "/" {
		return &fs.PathError{Op: "mkdir", Path: name, Err: fs.ErrExist}
	}
	if !m.Perm.Has(PermMkdir) {
		return errPerm("mkdir", name)
	}
	if perm == 0 {
		perm = 0o755
	}
	if err = m.Fs.Mkdir(rest, perm); err == nil {
		u.own(m, rest)
	}
	u.event(Event{Action: "mkdir", Path: Clean(name), Err: err})
	return err
}

// MkdirAll implements afero.Fs.
func (u *UserFs) MkdirAll(name string, perm os.FileMode) error {
	m, rest, err := u.resolve("mkdir", name)
	if err != nil {
		return err
	}
	if m == nil || rest == "/" {
		return nil
	}
	if !m.Perm.Has(PermMkdir) {
		return errPerm("mkdir", name)
	}
	if perm == 0 {
		perm = 0o755
	}
	missing := missingDirs(m.Fs, rest)
	err = m.Fs.MkdirAll(rest, perm)
	if err == nil {
		for _, d := range missing {
			u.own(m, d)
		}
	}
	return err
}

// Remove implements afero.Fs.
func (u *UserFs) Remove(name string) error { return u.remove(name, false) }

// RemoveAll implements afero.Fs.
func (u *UserFs) RemoveAll(name string) error { return u.remove(name, true) }

// RemoveDir is used by the FTP server for RMD.
func (u *UserFs) RemoveDir(name string) error { return u.remove(name, false) }

func (u *UserFs) remove(name string, all bool) error {
	m, rest, err := u.resolve("remove", name)
	if err != nil {
		return err
	}
	if m == nil || rest == "/" || !m.Perm.Has(PermDelete) {
		return errPerm("remove", name)
	}
	t := Target{User: u.user, Mount: m, Path: rest}
	if u.guard != nil {
		fi, serr := m.Fs.Stat(rest)
		if serr != nil {
			return serr
		}
		// An empty folder removed with Remove needs no recycle bin.
		if all || !fi.IsDir() {
			handled, terr := u.guard.Trash(t)
			if handled {
				u.event(Event{Action: "delete", Path: Clean(name), Err: terr})
				return terr
			}
		}
	}
	if all {
		err = m.Fs.RemoveAll(rest)
	} else {
		err = m.Fs.Remove(rest)
	}
	if err == nil && u.guard != nil {
		u.guard.Removed(t)
	}
	u.event(Event{Action: "delete", Path: Clean(name), Err: err})
	return err
}

// Discard deletes a file for good, without the recycle bin (used to clean
// up an upload that failed).
func (u *UserFs) Discard(name string) error {
	m, rest, err := u.resolve("remove", name)
	if err != nil {
		return err
	}
	if m == nil || rest == "/" || !m.Perm.Has(PermUpload) {
		return errPerm("remove", name)
	}
	if err := m.Fs.Remove(rest); err != nil {
		return err
	}
	if u.guard != nil {
		u.guard.Removed(Target{User: u.user, Mount: m, Path: rest})
	}
	return nil
}

// Rename implements afero.Fs; moves between shares are copied.
func (u *UserFs) Rename(oldname, newname string) error {
	om, orest, err := u.resolve("rename", oldname)
	if err != nil {
		return err
	}
	nm, nrest, err := u.resolve("rename", newname)
	if err != nil {
		return err
	}
	if om == nil || nm == nil || orest == "/" || nrest == "/" {
		return errPerm("rename", oldname)
	}
	if err := renameAllowed(om, orest, nm, nrest); err != nil {
		return errPerm(err.Error(), oldname)
	}
	from, to := Target{User: u.user, Mount: om, Path: orest}, Target{User: u.user, Mount: nm, Path: nrest}
	var kept *Preserved
	if u.guard != nil && !(om == nm && strings.EqualFold(orest, nrest)) {
		// Replacing a file keeps the old one as a version (safe-save
		// clients write a temporary file and rename it over the original).
		if fi, err := nm.Fs.Stat(nrest); err == nil && !fi.IsDir() && fi.Size() > 0 {
			kept = u.guard.Preserve(to)
		}
	}
	if om == nm {
		err = om.Fs.Rename(orest, nrest)
	} else {
		err = moveAcross(om.Fs, orest, nm.Fs, nrest, func(p string) { u.own(nm, p) })
	}
	if kept != nil {
		if err != nil {
			kept.Undo()
		} else if !kept.Replaced() {
			u.own(nm, nrest)
		}
	}
	if err == nil && u.guard != nil {
		u.guard.Renamed(from, to)
	}
	u.event(Event{Action: "rename", Path: Clean(oldname), Target: Clean(newname), Err: err})
	return err
}

// Copy copies a file or folder inside the view.
func (u *UserFs) Copy(src, dst string) error {
	sm, srest, err := u.resolve("copy", src)
	if err != nil {
		return err
	}
	dm, drest, err := u.resolve("copy", dst)
	if err != nil {
		return err
	}
	if sm == nil || dm == nil || drest == "/" || !sm.Perm.Has(PermDownload) || !dm.Perm.Has(PermUpload) {
		return errPerm("copy", src)
	}
	if fi, err := sm.Fs.Stat(srest); err == nil && fi.IsDir() && !(sm.Perm.Has(PermList) && dm.Perm.Has(PermMkdir)) {
		return errPerm("copy", src)
	}
	if _, err := dm.Fs.Stat(drest); err == nil {
		return &fs.PathError{Op: "copy", Path: dst, Err: fs.ErrExist}
	}
	err = copyTree(sm.Fs, srest, dm.Fs, drest, func(p string) { u.own(dm, p) })
	u.event(Event{Action: "copy", Path: Clean(src), Target: Clean(dst), Err: err})
	return err
}

// Chmod implements afero.Fs.
func (u *UserFs) Chmod(name string, mode os.FileMode) error {
	m, rest, err := u.writable("chmod", name)
	if err != nil {
		return err
	}
	return m.Fs.Chmod(rest, mode)
}

// Chown implements afero.Fs (ignored).
func (u *UserFs) Chown(string, int, int) error { return nil }

// Chtimes implements afero.Fs.
func (u *UserFs) Chtimes(name string, a, mt time.Time) error {
	m, rest, err := u.writable("chtimes", name)
	if err != nil {
		return err
	}
	return m.Fs.Chtimes(rest, a, mt)
}

func (u *UserFs) writable(op, name string) (*Mount, string, error) {
	m, rest, err := u.resolve(op, name)
	if err != nil {
		return nil, "", err
	}
	if m == nil || rest == "/" || !m.Perm.Any(PermUpload|PermAppend|PermOverwrite) {
		return nil, "", errPerm(op, name)
	}
	return m, rest, nil
}

// Free returns free space of the share holding name, when known.
func (u *UserFs) Free(name string) (int64, int64, error) {
	m, _, err := u.resolve("statfs", name)
	if err != nil || m == nil {
		return 0, 0, errors.ErrUnsupported
	}
	if u.guard != nil {
		if free, total, ok := u.guard.Quota(u.user, m); ok {
			return free, total, nil
		}
	}
	if f, ok := m.Fs.(Freer); ok {
		return f.Free()
	}
	return 0, 0, errors.ErrUnsupported
}

// ---------------------------------------------------------------- files

type namedFile struct {
	afero.File
	name string
}

func (n *namedFile) Stat() (fs.FileInfo, error) {
	fi, err := n.File.Stat()
	if err != nil {
		return nil, err
	}
	return withName(fi, n.name), nil
}

// trackedFile counts bytes and reports a download/upload when closed.
type trackedFile struct {
	afero.File
	fs     *UserFs
	path   string
	write  bool
	target Target
	in     atomic.Int64
	out    atomic.Int64
	closed atomic.Bool
}

func (t *trackedFile) count(in, out int) {
	t.in.Add(int64(in))
	t.out.Add(int64(out))
	if t.fs.hooks.OnBytes != nil {
		t.fs.hooks.OnBytes(int64(in), int64(out))
	}
}

func (t *trackedFile) throttle(in, out int) {
	if t.fs.hooks.Throttle != nil {
		t.fs.hooks.Throttle(in, out)
	}
}

func (t *trackedFile) Read(p []byte) (int, error) {
	n, err := t.File.Read(p)
	t.count(0, n)
	t.throttle(0, n)
	return n, err
}

func (t *trackedFile) ReadAt(p []byte, off int64) (int, error) {
	n, err := t.File.ReadAt(p, off)
	t.count(0, n)
	t.throttle(0, n)
	return n, err
}

func (t *trackedFile) Write(p []byte) (int, error) {
	t.throttle(len(p), 0)
	n, err := t.File.Write(p)
	t.count(n, 0)
	return n, err
}

func (t *trackedFile) WriteAt(p []byte, off int64) (int, error) {
	t.throttle(len(p), 0)
	n, err := t.File.WriteAt(p, off)
	t.count(n, 0)
	return n, err
}

func (t *trackedFile) WriteString(s string) (int, error) { return t.Write([]byte(s)) }

// ReadFrom keeps io.Copy on the counted path.
func (t *trackedFile) ReadFrom(r io.Reader) (int64, error) {
	return io.Copy(struct{ io.Writer }{t}, r)
}

func (t *trackedFile) Close() error {
	err := t.File.Close()
	if t.closed.Swap(true) {
		return err
	}
	switch {
	case t.write:
		if err == nil && t.fs.guard != nil {
			err = t.fs.guard.Written(t.target, t.in.Load())
		}
		t.fs.event(Event{Action: "upload", Path: t.path, Bytes: t.in.Load(), Err: err})
	case t.out.Load() > 0:
		t.fs.event(Event{Action: "download", Path: t.path, Bytes: t.out.Load(), Err: err})
	}
	return err
}

// ---------------------------------------------------------------- copy

func copyFile(src afero.Fs, sp string, dst afero.Fs, dp string, created func(string)) error {
	in, err := src.Open(sp)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := dst.OpenFile(dp, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0o644)
	if err != nil {
		return err
	}
	created(dp)
	if _, err := io.Copy(out, in); err != nil {
		out.Close()
		dst.Remove(dp)
		return err
	}
	return out.Close()
}

// copyTree copies a file or folder; created is called for everything it
// creates on dst.
func copyTree(src afero.Fs, sp string, dst afero.Fs, dp string, created func(string)) error {
	fi, err := src.Stat(sp)
	if err != nil {
		return err
	}
	if !fi.IsDir() {
		return copyFile(src, sp, dst, dp, created)
	}
	if err := dst.Mkdir(dp, 0o755); err == nil {
		created(dp)
	} else if !errors.Is(err, fs.ErrExist) {
		return err
	}
	ents, err := ReadDir(src, sp)
	if err != nil {
		return err
	}
	for _, e := range ents {
		if err := copyTree(src, path.Join(sp, e.Name()), dst, path.Join(dp, e.Name()), created); err != nil {
			return err
		}
	}
	return nil
}

func moveAcross(src afero.Fs, sp string, dst afero.Fs, dp string, created func(string)) error {
	if _, err := dst.Stat(dp); err == nil {
		return &fs.PathError{Op: "rename", Path: dp, Err: fs.ErrExist}
	}
	if err := copyTree(src, sp, dst, dp, created); err != nil {
		return err
	}
	return src.RemoveAll(sp)
}

// writeNeeds returns the right a write open needs: upload for a new (or
// empty) file, overwrite to truncate a file with content, append to add to
// one.
func writeNeeds(fsys afero.Fs, rest string, flag int) (string, Perm) {
	fi, err := fsys.Stat(rest)
	if err != nil || fi.IsDir() || fi.Size() == 0 {
		return "upload", PermUpload
	}
	if flag&os.O_TRUNC != 0 {
		return "overwrite", PermOverwrite
	}
	// A write without O_APPEND at an offset (FTP REST+STOR, SFTP resume)
	// counts as append; without the overwrite right OpenFile wraps the file
	// in appendOnlyFile, so it cannot change bytes that were already there.
	return "append", PermAppend
}

// appendOnlyFile refuses writes and truncation before min, the size the
// file had when it was opened by a user who may append but not overwrite.
type appendOnlyFile struct {
	afero.File
	min, pos int64
}

func (a *appendOnlyFile) Seek(off int64, whence int) (int64, error) {
	n, err := a.File.Seek(off, whence)
	if err == nil {
		a.pos = n
	}
	return n, err
}

func (a *appendOnlyFile) Write(p []byte) (int, error) {
	if a.pos < a.min {
		return 0, errPerm("write", a.Name())
	}
	n, err := a.File.Write(p)
	a.pos += int64(n)
	return n, err
}

func (a *appendOnlyFile) WriteAt(p []byte, off int64) (int, error) {
	if off < a.min {
		return 0, errPerm("write", a.Name())
	}
	return a.File.WriteAt(p, off)
}

func (a *appendOnlyFile) WriteString(s string) (int, error) { return a.Write([]byte(s)) }

func (a *appendOnlyFile) Truncate(size int64) error {
	if size < a.min {
		return errPerm("truncate", a.Name())
	}
	return a.File.Truncate(size)
}

// renameAllowed checks a rename or move. Inside one share it needs rename
// (and overwrite when it replaces a file with content); a move to another
// share also needs download and delete on the source and upload (plus mkdir
// for a folder) on the destination.
func renameAllowed(om *Mount, orest string, nm *Mount, nrest string) error {
	if !om.Perm.Has(PermRename) {
		return errors.New("rename")
	}
	if om == nm {
		if fi, err := nm.Fs.Stat(nrest); err == nil && !fi.IsDir() && fi.Size() > 0 && !strings.EqualFold(orest, nrest) && !nm.Perm.Has(PermOverwrite) {
			return errors.New("overwrite")
		}
		return nil
	}
	if !om.Perm.Has(PermDownload | PermDelete) {
		return errors.New("move")
	}
	need := PermUpload
	if fi, err := om.Fs.Stat(orest); err == nil && fi.IsDir() {
		need |= PermMkdir
	}
	if !nm.Perm.Has(need) {
		return errors.New("move")
	}
	return nil
}
