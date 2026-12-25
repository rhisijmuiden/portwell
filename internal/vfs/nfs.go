package vfs

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"math"
	"os"
	"path"
	"strings"
	"sync"
	"time"

	"github.com/spf13/afero"
	"github.com/willscott/go-nfs-client/nfs"
	"github.com/willscott/go-nfs-client/nfs/rpc"
)

// nfsFs is an NFSv3 export, accessed in user space (no mount on the host).
// The export must allow this server's address; most servers also need the
// "insecure" option because Portwell does not run as root.
type nfsFs struct {
	cfg BackendConfig

	mu     sync.Mutex
	mount  *nfs.Mount
	target *nfs.Target
	auth   rpc.Auth
}

func newNFS(cfg BackendConfig) (*nfsFs, error) {
	n := &nfsFs{cfg: cfg}
	if _, err := n.get(); err != nil {
		return nil, err
	}
	return n, nil
}

func (n *nfsFs) get() (*nfs.Target, error) {
	n.mu.Lock()
	defer n.mu.Unlock()
	if n.target != nil {
		return n.target, nil
	}
	var m *nfs.Mount
	if n.cfg.Port > 0 {
		// Single-port servers (MOUNT and NFS on one port, no portmapper).
		c, err := nfs.DialServiceAtPort(n.cfg.Host, n.cfg.Port)
		if err != nil {
			return nil, fmt.Errorf("nfs: connect: %w", err)
		}
		m = &nfs.Mount{Client: c}
	} else {
		var err error
		if m, err = nfs.DialMount(n.cfg.Host, 2*time.Second); err != nil {
			return nil, fmt.Errorf("nfs: connect to mount service (portmapper on port 111): %w", err)
		}
	}
	host, _ := os.Hostname()
	auth := rpc.NewAuthUnix(host, n.cfg.UID, n.cfg.GID)
	n.auth = auth.Auth()
	t, err := m.Mount(n.cfg.Export, n.auth)
	if err != nil {
		m.Close()
		return nil, fmt.Errorf("nfs: mount %s: %w", n.cfg.Export, err)
	}
	n.mount, n.target = m, t
	return t, nil
}

func (n *nfsFs) reset() {
	n.mu.Lock()
	defer n.mu.Unlock()
	if n.target != nil {
		n.target.Close()
		n.mount.Unmount()
		n.mount.Close()
	}
	n.mount, n.target = nil, nil
}

func (n *nfsFs) Close() error { n.reset(); return nil }

func (n *nfsFs) do(fn func(t *nfs.Target) error) error {
	for attempt := 0; ; attempt++ {
		t, err := n.get()
		if err != nil {
			return err
		}
		err = fn(t)
		if attempt == 0 && isConnErr(err) {
			n.reset()
			continue
		}
		return err
	}
}

func nfsPath(name string) string {
	return Clean(name)
}

func (n *nfsFs) Name() string { return "nfs" }

func (n *nfsFs) Stat(name string) (fi fs.FileInfo, err error) {
	err = n.do(func(t *nfs.Target) (err error) {
		fi, _, err = t.Lookup(nfsPath(name))
		return err
	})
	if err != nil {
		return nil, &fs.PathError{Op: "stat", Path: name, Err: err}
	}
	return withName(fi, path.Base(Clean(name))), nil
}

func (n *nfsFs) ReadDir(name string) ([]fs.FileInfo, error) {
	var out []fs.FileInfo
	err := n.do(func(t *nfs.Target) (err error) {
		out, err = nfsReadDir(t, n.auth, nfsPath(name))
		return err
	})
	if err != nil {
		return nil, &fs.PathError{Op: "readdir", Path: name, Err: err}
	}
	return out, nil
}

func (n *nfsFs) Create(name string) (afero.File, error) {
	return n.OpenFile(name, os.O_RDWR|os.O_CREATE|os.O_TRUNC, 0o666)
}
func (n *nfsFs) Open(name string) (afero.File, error) { return n.OpenFile(name, os.O_RDONLY, 0) }

func (n *nfsFs) OpenFile(name string, flag int, perm os.FileMode) (afero.File, error) {
	p := nfsPath(name)
	fi, statErr := n.Stat(name)
	if statErr != nil && !errors.Is(statErr, fs.ErrNotExist) {
		return nil, statErr
	}
	exists := statErr == nil
	if exists && flag&os.O_CREATE != 0 && flag&os.O_EXCL != 0 {
		return nil, &fs.PathError{Op: "open", Path: name, Err: fs.ErrExist}
	}
	if !exists && flag&os.O_CREATE == 0 {
		return nil, &fs.PathError{Op: "open", Path: name, Err: fs.ErrNotExist}
	}
	if exists && fi.IsDir() {
		if isWrite(flag) {
			return nil, &fs.PathError{Op: "open", Path: name, Err: errors.New("is a directory")}
		}
		return &nfsFile{fs: n, name: name, dir: true}, nil
	}
	if perm == 0 {
		perm = 0o644
	}
	var f *nfs.File
	err := n.do(func(t *nfs.Target) (err error) {
		if isWrite(flag) {
			f, err = t.OpenFile(p, perm)
		} else {
			f, err = t.Open(p)
		}
		return err
	})
	if err != nil {
		return nil, &fs.PathError{Op: "open", Path: name, Err: err}
	}
	nf := &nfsFile{fs: n, name: name, f: f}
	if exists && flag&os.O_TRUNC != 0 {
		if err := nf.Truncate(0); err != nil {
			f.Close()
			return nil, err
		}
	}
	if flag&os.O_APPEND != 0 && exists {
		if _, err := f.Seek(fi.Size(), io.SeekStart); err != nil {
			f.Close()
			return nil, err
		}
	}
	return nf, nil
}

func (n *nfsFs) Mkdir(name string, perm os.FileMode) error {
	if perm == 0 {
		perm = 0o755
	}
	return n.do(func(t *nfs.Target) error { _, err := t.Mkdir(nfsPath(name), perm|0o700); return err })
}

func (n *nfsFs) MkdirAll(name string, perm os.FileMode) error {
	cur := "/"
	for _, part := range strings.Split(strings.TrimPrefix(Clean(name), "/"), "/") {
		if part == "" {
			continue
		}
		cur = path.Join(cur, part)
		fi, err := n.Stat(cur)
		if err == nil {
			if !fi.IsDir() {
				return &fs.PathError{Op: "mkdir", Path: cur, Err: errors.New("not a directory")}
			}
			continue
		}
		if err := n.Mkdir(cur, perm); err != nil && !errors.Is(err, fs.ErrExist) {
			return err
		}
	}
	return nil
}

func (n *nfsFs) Remove(name string) error {
	fi, err := n.Stat(name)
	if err != nil {
		return err
	}
	return n.do(func(t *nfs.Target) error {
		if fi.IsDir() {
			return t.RmDir(nfsPath(name))
		}
		return t.Remove(nfsPath(name))
	})
}

func (n *nfsFs) RemoveAll(name string) error {
	if nfsPath(name) == "/" {
		return errPerm("removeall", name)
	}
	fi, err := n.Stat(name)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	} else if err != nil {
		return err
	}
	if !fi.IsDir() {
		return n.Remove(name)
	}
	return n.do(func(t *nfs.Target) error { return t.RemoveAll(nfsPath(name)) })
}

func (n *nfsFs) Rename(o, nw string) error {
	return n.do(func(t *nfs.Target) error { return t.Rename(nfsPath(o), nfsPath(nw)) })
}

func (n *nfsFs) Chmod(name string, mode os.FileMode) error {
	return n.do(func(t *nfs.Target) error {
		return t.Setattr(nfsPath(name), nfs.Sattr3{Mode: nfs.SetMode{SetIt: true, Mode: uint32(mode.Perm())}})
	})
}
func (n *nfsFs) Chown(string, int, int) error { return nil }

// Chtimes keeps the modification time of a copied file.
func (n *nfsFs) Chtimes(name string, _, m time.Time) error {
	if m.Unix() < 0 || m.Unix() > math.MaxUint32 {
		return nil // NFSv3 cannot store it
	}
	return n.do(func(t *nfs.Target) error {
		return t.Setattr(nfsPath(name), nfs.Sattr3{Mtime: nfs.SetTime{
			SetIt: nfs.SetToClientTime,
			Time:  nfs.NFS3Time{Seconds: uint32(m.Unix()), Nseconds: uint32(m.Nanosecond())},
		}})
	})
}

// nfsFile adapts nfs.File to afero.File.
type nfsFile struct {
	fs   *nfsFs
	name string
	f    *nfs.File
	dir  bool
	mu   sync.Mutex
	list []fs.FileInfo
	off  int
}

func (f *nfsFile) Name() string { return f.name }

func (f *nfsFile) Close() error {
	if f.f == nil {
		return nil
	}
	return f.f.Close()
}

func (f *nfsFile) Read(p []byte) (int, error) {
	if f.dir {
		return 0, errIsDir(f.name)
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.f.Read(p)
}

func (f *nfsFile) ReadAt(p []byte, off int64) (int, error) {
	if f.dir {
		return 0, errIsDir(f.name)
	}
	return f.f.ReadAt(p, off)
}

func (f *nfsFile) Seek(off int64, whence int) (int64, error) {
	if f.dir {
		return 0, nil
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if whence == io.SeekEnd {
		fi, err := f.Stat()
		if err != nil {
			return 0, err
		}
		return f.f.Seek(fi.Size()+off, io.SeekStart)
	}
	return f.f.Seek(off, whence)
}

func (f *nfsFile) Write(p []byte) (int, error) {
	if f.dir {
		return 0, errPerm("write", f.name)
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.f.Write(p)
}

func (f *nfsFile) WriteAt(p []byte, off int64) (int, error) {
	if f.dir {
		return 0, errPerm("write", f.name)
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if _, err := f.f.Seek(off, io.SeekStart); err != nil {
		return 0, err
	}
	return f.f.Write(p)
}

func (f *nfsFile) WriteString(s string) (int, error) { return f.Write([]byte(s)) }

func (f *nfsFile) Readdir(count int) ([]fs.FileInfo, error) {
	if !f.dir {
		return nil, &fs.PathError{Op: "readdir", Path: f.name, Err: errors.New("not a directory")}
	}
	if f.list == nil {
		l, err := f.fs.ReadDir(f.name)
		if err != nil {
			return nil, err
		}
		f.list = l
	}
	rest := f.list[f.off:]
	if count <= 0 {
		f.off = len(f.list)
		return rest, nil
	}
	if len(rest) == 0 {
		return nil, io.EOF
	}
	if count > len(rest) {
		count = len(rest)
	}
	f.off += count
	return rest[:count], nil
}

func (f *nfsFile) Readdirnames(n int) ([]string, error) {
	fis, err := f.Readdir(n)
	out := make([]string, len(fis))
	for i, fi := range fis {
		out[i] = fi.Name()
	}
	return out, err
}

func (f *nfsFile) Stat() (fs.FileInfo, error) { return f.fs.Stat(f.name) }
func (f *nfsFile) Sync() error                { return nil }

func (f *nfsFile) Truncate(size int64) error {
	return f.fs.do(func(t *nfs.Target) error {
		return t.Setattr(nfsPath(f.name), nfs.Sattr3{Size: nfs.SetSize{SetIt: true, Size: uint64(size)}})
	})
}
