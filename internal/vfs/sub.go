package vfs

import (
	"io/fs"
	"os"
	"path"
	"time"

	"github.com/spf13/afero"
)

// subFs exposes a folder of another Fs as its root. Paths are cleaned
// before joining, so ".." cannot climb above base.
type subFs struct {
	fs   afero.Fs
	base string
}

// Sub returns fsys limited to dir.
func Sub(fsys afero.Fs, dir string) afero.Fs {
	dir = Clean(dir)
	if dir == "/" {
		return fsys
	}
	return &subFs{fs: fsys, base: dir}
}

func (s *subFs) p(name string) string { return path.Join(s.base, Clean(name)) }

func (s *subFs) Name() string                           { return s.fs.Name() }
func (s *subFs) Create(n string) (afero.File, error)    { return s.fs.Create(s.p(n)) }
func (s *subFs) Open(n string) (afero.File, error)      { return s.fs.Open(s.p(n)) }
func (s *subFs) Mkdir(n string, m os.FileMode) error    { return s.fs.Mkdir(s.p(n), m) }
func (s *subFs) MkdirAll(n string, m os.FileMode) error { return s.fs.MkdirAll(s.p(n), m) }
func (s *subFs) Remove(n string) error                  { return s.fs.Remove(s.p(n)) }
func (s *subFs) RemoveAll(n string) error {
	if Clean(n) == "/" {
		return errPerm("removeall", n)
	}
	return s.fs.RemoveAll(s.p(n))
}
func (s *subFs) Rename(o, n string) error               { return s.fs.Rename(s.p(o), s.p(n)) }
func (s *subFs) Stat(n string) (fs.FileInfo, error)     { return s.fs.Stat(s.p(n)) }
func (s *subFs) Chmod(n string, m os.FileMode) error    { return s.fs.Chmod(s.p(n), m) }
func (s *subFs) Chown(n string, u, g int) error         { return s.fs.Chown(s.p(n), u, g) }
func (s *subFs) Chtimes(n string, a, m time.Time) error { return s.fs.Chtimes(s.p(n), a, m) }
func (s *subFs) OpenFile(n string, f int, m os.FileMode) (afero.File, error) {
	return s.fs.OpenFile(s.p(n), f, m)
}

func (s *subFs) ReadDir(n string) ([]fs.FileInfo, error) { return ReadDir(s.fs, s.p(n)) }

func (s *subFs) ReadDirLinks(n string) ([]fs.FileInfo, error) { return ReadDirLinks(s.fs, s.p(n)) }

func (s *subFs) Free() (int64, int64, error) {
	if f, ok := s.fs.(Freer); ok {
		return f.Free()
	}
	return 0, 0, errUnsupported
}
