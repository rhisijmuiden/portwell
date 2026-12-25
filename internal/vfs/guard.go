package vfs

import (
	"errors"
	"io/fs"
	"os"
	"path"
	"strings"
	"time"

	"github.com/spf13/afero"

	"github.com/rhisijmuiden/portwell/internal/store"
)

// ReservedDir is the folder at the root of every storage backend where
// Portwell keeps the recycle bin, earlier file versions and quarantined
// files. Users never see it.
const ReservedDir = "/.portwell"

// IsReserved reports whether a backend path is inside ReservedDir. Case is
// ignored, because OneDrive, Dropbox and Windows shares ignore it too.
func IsReserved(p string) bool {
	first, _, _ := strings.Cut(strings.TrimPrefix(Clean(p), "/"), "/")
	return strings.EqualFold("/"+first, ReservedDir)
}

// ErrQuotaExceeded is returned when a write would go over a storage quota.
var ErrQuotaExceeded = errors.New("storage quota exceeded: delete files or ask your administrator for more space")

// InfectedError is returned when the virus scanner rejected an upload.
type InfectedError struct{ Signature string }

func (e *InfectedError) Error() string {
	return "upload rejected: the virus scanner found " + e.Signature
}

// ErrScanFailed is returned when an upload could not be scanned and the
// administrator blocks files that were not scanned.
var ErrScanFailed = errors.New("upload rejected: the virus scanner is not available")

// Target identifies a file or folder in a user's view and on its backend.
type Target struct {
	User  *store.User // nil for system operations
	Mount *Mount
	Path  string // inside the share, "/a/b.txt"
	// Replaced is the size of a file a write truncated in place (0 for new
	// files and for files the guard kept as a version).
	Replaced int64
}

// BackendPath is the location of the target on its storage backend.
func (t Target) BackendPath() string { return path.Join(t.Mount.Root, t.Path) }

// ViewPath is the location of the target in the user's view.
func (t Target) ViewPath() string { return path.Join("/", t.Mount.Name, t.Path) }

// Preserved is a file that was moved to the versions to make room for a
// replacement.
type Preserved struct {
	// Undo puts it back when the replacement could not be started.
	Undo func()
	// Replaced gives the replacement the owner and permissions of the
	// original, as if its content was changed in place. It returns false
	// when the original belonged to the service account, so the user who
	// replaced it can become the owner.
	Replaced func() bool
}

// Guard adds data protection to every user's view: a recycle bin, file
// versions, storage quotas and virus scanning. It applies to every
// protocol because they all work on the view.
type Guard interface {
	// Trash moves a file or folder to the recycle bin. handled is false
	// when it should be deleted for good instead.
	Trash(t Target) (handled bool, err error)
	// Preserve keeps the current content of a file that is about to be
	// replaced as an earlier version. It returns nil when nothing was kept.
	Preserve(t Target) *Preserved
	// Allowance returns how many bytes may still be written at t, or -1
	// when there is no limit.
	Allowance(t Target) int64
	// Quota returns the free and total bytes of the quota that applies to
	// a mount, when there is one.
	Quota(u *store.User, m *Mount) (free, total int64, ok bool)
	// Written is called when a file was written and closed. An error
	// rejects the file; the guard has removed it already.
	Written(t Target, n int64) error
	// Removed is called after files were deleted for good.
	Removed(t Target)
	// Renamed is called after a move inside one backend.
	Renamed(from, to Target)
}

// reservedFs hides ReservedDir on a backend (paths are backend paths).
type reservedFs struct{ afero.Fs }

func hideReserved(fsys afero.Fs) afero.Fs { return &reservedFs{fsys} }

func (r *reservedFs) check(op, name string) error {
	if IsReserved(name) {
		return errNotExist(op, name)
	}
	return nil
}

func (r *reservedFs) Create(n string) (afero.File, error) {
	if err := r.check("create", n); err != nil {
		return nil, err
	}
	return r.Fs.Create(n)
}

func (r *reservedFs) Open(n string) (afero.File, error) { return r.OpenFile(n, os.O_RDONLY, 0) }

func (r *reservedFs) OpenFile(n string, f int, p os.FileMode) (afero.File, error) {
	if err := r.check("open", n); err != nil {
		return nil, err
	}
	file, err := r.Fs.OpenFile(n, f, p)
	if err != nil || Clean(n) != "/" {
		return file, err
	}
	return &reservedRoot{File: file}, nil
}

func (r *reservedFs) Mkdir(n string, p os.FileMode) error {
	if err := r.check("mkdir", n); err != nil {
		return errPerm("mkdir", n)
	}
	return r.Fs.Mkdir(n, p)
}

func (r *reservedFs) MkdirAll(n string, p os.FileMode) error {
	if err := r.check("mkdir", n); err != nil {
		return errPerm("mkdir", n)
	}
	return r.Fs.MkdirAll(n, p)
}

func (r *reservedFs) Remove(n string) error {
	if err := r.check("remove", n); err != nil {
		return err
	}
	return r.Fs.Remove(n)
}

func (r *reservedFs) RemoveAll(n string) error {
	if err := r.check("remove", n); err != nil {
		return err
	}
	return r.Fs.RemoveAll(n)
}

func (r *reservedFs) Rename(o, n string) error {
	if err := r.check("rename", o); err != nil {
		return err
	}
	if IsReserved(n) {
		return errPerm("rename", n)
	}
	return r.Fs.Rename(o, n)
}

func (r *reservedFs) Stat(n string) (fs.FileInfo, error) {
	if err := r.check("stat", n); err != nil {
		return nil, err
	}
	return r.Fs.Stat(n)
}

func (r *reservedFs) ReadDir(n string) ([]fs.FileInfo, error) {
	if err := r.check("readdir", n); err != nil {
		return nil, err
	}
	fis, err := ReadDir(r.Fs, n)
	if err != nil || Clean(n) != "/" {
		return fis, err
	}
	return dropReserved(fis), nil
}

func (r *reservedFs) Chmod(n string, m os.FileMode) error {
	if err := r.check("chmod", n); err != nil {
		return err
	}
	return r.Fs.Chmod(n, m)
}

func (r *reservedFs) Chtimes(n string, a, m time.Time) error {
	if err := r.check("chtimes", n); err != nil {
		return err
	}
	return r.Fs.Chtimes(n, a, m)
}

func (r *reservedFs) Free() (int64, int64, error) {
	if f, ok := r.Fs.(Freer); ok {
		return f.Free()
	}
	return 0, 0, errUnsupported
}

func dropReserved(fis []fs.FileInfo) []fs.FileInfo {
	out := fis[:0]
	for _, fi := range fis {
		if !IsReserved(fi.Name()) {
			out = append(out, fi)
		}
	}
	return out
}

// reservedRoot filters ReservedDir out of a backend root listing.
type reservedRoot struct{ afero.File }

func (r *reservedRoot) Readdir(n int) ([]fs.FileInfo, error) {
	fis, err := r.File.Readdir(n)
	return dropReserved(fis), err
}

func (r *reservedRoot) Readdirnames(n int) ([]string, error) {
	fis, err := r.Readdir(n)
	out := make([]string, len(fis))
	for i, fi := range fis {
		out[i] = fi.Name()
	}
	return out, err
}

// limitedFile stops writes that go over a quota.
type limitedFile struct {
	afero.File
	left int64
}

func (l *limitedFile) take(n int) error {
	if int64(n) > l.left {
		return ErrQuotaExceeded
	}
	l.left -= int64(n)
	return nil
}

func (l *limitedFile) Write(p []byte) (int, error) {
	if err := l.take(len(p)); err != nil {
		return 0, err
	}
	return l.File.Write(p)
}

func (l *limitedFile) WriteAt(p []byte, off int64) (int, error) {
	if err := l.take(len(p)); err != nil {
		return 0, err
	}
	return l.File.WriteAt(p, off)
}

func (l *limitedFile) WriteString(s string) (int, error) { return l.Write([]byte(s)) }
