// Package vfs is Portwell's virtual file system. Storage backends (local
// disk, SMB, NFS, external FTP) are exposed as afero.Fs; a user's view
// combines the shares they may access under one root and enforces their
// permissions. FTP, SFTP, SCP, WebDAV and the web file manager all work on
// this view, so permissions and activity tracking behave the same for every
// protocol.
package vfs

import (
	"errors"
	"io"
	"io/fs"
	"os"
	"path"
	"sort"
	"strings"
	"time"

	"github.com/spf13/afero"
)

// Perm is a set of share permissions.
type Perm uint8

// Permission bits.
const (
	PermRead   Perm = 1 << iota // list folders and download
	PermWrite                   // upload, create folders, change files
	PermDelete                  // delete, rename away, overwrite
)

// PermAll grants everything.
const PermAll = PermRead | PermWrite | PermDelete

var permNames = []struct {
	p    Perm
	name string
}{{PermRead, "read"}, {PermWrite, "write"}, {PermDelete, "delete"}}

// ParsePerm parses "read,write,delete".
func ParsePerm(s string) Perm {
	var p Perm
	for _, part := range strings.Split(s, ",") {
		for _, n := range permNames {
			if strings.EqualFold(strings.TrimSpace(part), n.name) {
				p |= n.p
			}
		}
	}
	return p
}

// String formats p as "read,write,delete".
func (p Perm) String() string {
	var out []string
	for _, n := range permNames {
		if p&n.p != 0 {
			out = append(out, n.name)
		}
	}
	return strings.Join(out, ",")
}

// Strings returns the permission names.
func (p Perm) Strings() []string {
	out := []string{}
	for _, n := range permNames {
		if p&n.p != 0 {
			out = append(out, n.name)
		}
	}
	return out
}

// Has reports whether all bits of q are in p.
func (p Perm) Has(q Perm) bool { return p&q == q }

// Clean normalises a client path to an absolute slash path.
func Clean(p string) string {
	p = strings.ReplaceAll(p, "\\", "/")
	return path.Clean("/" + p)
}

// split returns the first segment (the share name) and the rest.
func split(p string) (string, string) {
	p = strings.TrimPrefix(Clean(p), "/")
	if p == "" {
		return "", "/"
	}
	name, rest, _ := strings.Cut(p, "/")
	return name, "/" + rest
}

func errPerm(op, name string) error { return &fs.PathError{Op: op, Path: name, Err: fs.ErrPermission} }

func errNotExist(op, name string) error {
	return &fs.PathError{Op: op, Path: name, Err: fs.ErrNotExist}
}

// ErrCrossDevice is returned for operations that cannot span backends.
var ErrCrossDevice = errors.New("operation not supported across shares")

var errUnsupported = errors.ErrUnsupported

// ---------------------------------------------------------------- file info

type info struct {
	name  string
	size  int64
	mode  fs.FileMode
	mtime time.Time
}

func (i *info) Name() string       { return i.name }
func (i *info) Size() int64        { return i.size }
func (i *info) Mode() fs.FileMode  { return i.mode }
func (i *info) ModTime() time.Time { return i.mtime }
func (i *info) IsDir() bool        { return i.mode.IsDir() }
func (i *info) Sys() any           { return nil }

func dirInfo(name string, t time.Time) fs.FileInfo {
	return &info{name: name, mode: fs.ModeDir | 0o755, mtime: t}
}

// renamed wraps a FileInfo with a different name.
type renamed struct {
	fs.FileInfo
	name string
}

func (r renamed) Name() string { return r.name }

func withName(fi fs.FileInfo, name string) fs.FileInfo {
	if fi.Name() == name {
		return fi
	}
	return renamed{fi, name}
}

// ---------------------------------------------------------------- virtual dir

// dirFile is a read-only directory listing held in memory.
type dirFile struct {
	name    string
	self    fs.FileInfo
	entries []fs.FileInfo
	off     int
}

func newDirFile(name string, self fs.FileInfo, entries []fs.FileInfo) *dirFile {
	sort.Slice(entries, func(i, j int) bool { return entries[i].Name() < entries[j].Name() })
	return &dirFile{name: name, self: self, entries: entries}
}

func (d *dirFile) Close() error                       { return nil }
func (d *dirFile) Read([]byte) (int, error)           { return 0, errIsDir(d.name) }
func (d *dirFile) ReadAt([]byte, int64) (int, error)  { return 0, errIsDir(d.name) }
func (d *dirFile) Seek(int64, int) (int64, error)     { return 0, nil }
func (d *dirFile) Write([]byte) (int, error)          { return 0, errPerm("write", d.name) }
func (d *dirFile) WriteAt([]byte, int64) (int, error) { return 0, errPerm("write", d.name) }
func (d *dirFile) WriteString(string) (int, error)    { return 0, errPerm("write", d.name) }
func (d *dirFile) Name() string                       { return d.name }
func (d *dirFile) Stat() (fs.FileInfo, error)         { return d.self, nil }
func (d *dirFile) Sync() error                        { return nil }
func (d *dirFile) Truncate(int64) error               { return errPerm("truncate", d.name) }

func (d *dirFile) Readdir(count int) ([]fs.FileInfo, error) {
	rest := d.entries[d.off:]
	if count <= 0 {
		d.off = len(d.entries)
		return rest, nil
	}
	if len(rest) == 0 {
		return nil, io.EOF
	}
	if count > len(rest) {
		count = len(rest)
	}
	d.off += count
	return rest[:count], nil
}

func (d *dirFile) Readdirnames(n int) ([]string, error) {
	fis, err := d.Readdir(n)
	names := make([]string, len(fis))
	for i, fi := range fis {
		names[i] = fi.Name()
	}
	return names, err
}

func errIsDir(name string) error {
	return &fs.PathError{Op: "read", Path: name, Err: errors.New("is a directory")}
}

// ReadDir lists a directory of any afero.Fs.
func ReadDir(fsys afero.Fs, name string) ([]fs.FileInfo, error) {
	if rd, ok := fsys.(interface {
		ReadDir(string) ([]fs.FileInfo, error)
	}); ok {
		return rd.ReadDir(name)
	}
	f, err := fsys.Open(name)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	return f.Readdir(-1)
}

// isWrite reports whether open flags ask for write access.
func isWrite(flag int) bool {
	return flag&(os.O_WRONLY|os.O_RDWR|os.O_APPEND|os.O_CREATE|os.O_TRUNC) != 0
}
