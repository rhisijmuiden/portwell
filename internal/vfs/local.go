package vfs

import (
	"io/fs"
	"os"
	"strings"
	"time"

	"github.com/spf13/afero"
)

// localFs serves a directory on this machine through os.Root, so paths
// (including symlinks) can never escape the configured folder.
type localFs struct {
	root *os.Root
	dir  string
	// remote is true when dir is a share on another machine.
	remote bool
}

func newLocal(dir string) (*localFs, error) {
	if err := os.MkdirAll(dir, 0o750); err != nil {
		return nil, err
	}
	r, err := os.OpenRoot(dir)
	if err != nil {
		return nil, err
	}
	return &localFs{root: r, dir: dir}, nil
}

func rel(name string) string {
	p := strings.TrimPrefix(Clean(name), "/")
	if p == "" {
		return "."
	}
	return p
}

func (l *localFs) Close() error { return l.root.Close() }
func (l *localFs) Name() string { return "local" }

func (l *localFs) Create(name string) (afero.File, error) {
	return l.OpenFile(name, os.O_RDWR|os.O_CREATE|os.O_TRUNC, 0o666)
}
func (l *localFs) Open(name string) (afero.File, error) { return l.OpenFile(name, os.O_RDONLY, 0) }
func (l *localFs) OpenFile(name string, flag int, perm os.FileMode) (afero.File, error) {
	f, err := l.root.OpenFile(rel(name), flag, perm)
	if err != nil {
		return nil, err
	}
	return f, nil
}
func (l *localFs) Mkdir(name string, perm os.FileMode) error { return l.root.Mkdir(rel(name), perm) }
func (l *localFs) MkdirAll(name string, perm os.FileMode) error {
	return l.root.MkdirAll(rel(name), perm)
}
func (l *localFs) Remove(name string) error { return l.root.Remove(rel(name)) }
func (l *localFs) RemoveAll(name string) error {
	if rel(name) == "." {
		return errPerm("removeall", name)
	}
	return l.root.RemoveAll(rel(name))
}
func (l *localFs) Rename(o, n string) error {
	if err := l.root.Rename(rel(o), rel(n)); err != nil {
		return err
	}
	l.moved(o, n)
	return nil
}
func (l *localFs) Stat(name string) (fs.FileInfo, error)     { return l.root.Stat(rel(name)) }
func (l *localFs) Chmod(name string, mode os.FileMode) error { return l.root.Chmod(rel(name), mode) }
func (l *localFs) Chown(name string, uid, gid int) error     { return l.root.Chown(rel(name), uid, gid) }
func (l *localFs) Chtimes(name string, a, m time.Time) error { return l.root.Chtimes(rel(name), a, m) }
