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
type Perm uint16

// Permission bits.
const (
	PermList      Perm = 1 << iota // see folder contents
	PermDownload                   // read files (download, copy from, preview, zip)
	PermUpload                     // create new files
	PermAppend                     // add to an existing file / resume an upload
	PermOverwrite                  // replace the content of an existing non-empty file
	PermRename                     // rename or move within a share
	PermDelete                     // delete files and folders
	PermMkdir                      // create folders
)

// PermAll grants everything.
const PermAll = PermList | PermDownload | PermUpload | PermAppend | PermOverwrite | PermRename | PermDelete | PermMkdir

// Common combinations.
const (
	PermReadOnly  = PermList | PermDownload
	PermReadWrite = PermAll &^ PermDelete
)

var permNames = []struct {
	p    Perm
	name string
}{
	{PermList, "list"}, {PermDownload, "download"}, {PermUpload, "upload"}, {PermAppend, "append"},
	{PermOverwrite, "overwrite"}, {PermRename, "rename"}, {PermDelete, "delete"}, {PermMkdir, "mkdir"},
}

// ParsePerm parses a comma separated list such as "list,download,upload".
//
// The names of the first version (read, write, delete) are still accepted
// so existing databases and API clients keep their meaning:
//   - read = list + download
//   - write = upload + mkdir
//   - write together with delete also gives rename, overwrite and append
//   - delete without write (old style) also gives rename ("rename away")
func ParsePerm(s string) Perm {
	var p Perm
	var legacy, read, write, del bool
	for _, part := range strings.Split(s, ",") {
		part = strings.ToLower(strings.TrimSpace(part))
		switch part {
		case "read":
			legacy, read = true, true
			continue
		case "write":
			legacy, write = true, true
			continue
		case "delete":
			del = true
		}
		for _, n := range permNames {
			if part == n.name {
				p |= n.p
			}
		}
	}
	if legacy {
		if read {
			p |= PermReadOnly
		}
		if write {
			p |= PermUpload | PermMkdir
		}
		if del && write {
			p |= PermRename | PermOverwrite | PermAppend
		} else if del {
			p |= PermRename
		}
	}
	return p
}

// String formats p as "list,download,...".
func (p Perm) String() string { return strings.Join(p.Strings(), ",") }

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

// Any reports whether p has at least one bit of q.
func (p Perm) Any(q Perm) bool { return p&q != 0 }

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

// LinkLister is implemented by storage whose ReadDir shows what symbolic
// links point to.
type LinkLister interface {
	// ReadDirLinks lists a folder with links as links.
	ReadDirLinks(name string) ([]fs.FileInfo, error)
}

// ReadDirLinks lists a folder and never follows symbolic links in it.
func ReadDirLinks(fsys afero.Fs, name string) ([]fs.FileInfo, error) {
	if l, ok := fsys.(LinkLister); ok {
		return l.ReadDirLinks(name)
	}
	return ReadDir(fsys, name)
}

// isWrite reports whether open flags ask for write access.
func isWrite(flag int) bool {
	return flag&(os.O_WRONLY|os.O_RDWR|os.O_APPEND|os.O_CREATE|os.O_TRUNC) != 0
}
