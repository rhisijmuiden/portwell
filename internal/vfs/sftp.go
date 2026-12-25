package vfs

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net"
	"os"
	"path"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/pkg/sftp"
	"github.com/spf13/afero"
	"golang.org/x/crypto/ssh"
)

// HostKeyError is returned when the host key of an SFTP server is not the
// trusted one (Want is empty when none was trusted yet).
type HostKeyError struct{ Got, Want string }

func (e *HostKeyError) Error() string {
	if e.Want == "" {
		return "the host key of this server is not trusted yet: " + e.Got
	}
	return fmt.Sprintf("the host key of this server changed (got %s, expected %s): this can be a man-in-the-middle attack; only trust the new key if the server was reinstalled", e.Got, e.Want)
}

// sftpFs uses a server with SSH (Linux, NAS) as storage. One SSH connection
// is shared and reopened when it drops.
type sftpFs struct {
	cfg BackendConfig
	// resolve returns a path without symbolic links; the last part does not
	// have to exist.
	resolve func(c *sftp.Client, p string) (string, error)

	mu     sync.Mutex
	c      *sftp.Client
	ssh    *ssh.Client // carries c
	meter  *sftpMeter  // of c
	closed bool
}

func newSFTP(cfg BackendConfig) (*sftpFs, error) {
	s := &sftpFs{cfg: cfg, resolve: (*sftp.Client).RealPath}
	if _, err := s.client(); err != nil {
		return nil, err
	}
	return s, nil
}

func (s *sftpFs) dial() (*sftp.Client, *ssh.Client, *sftpMeter, error) {
	var auths []ssh.AuthMethod
	if s.cfg.PrivateKey != "" {
		var signer ssh.Signer
		var err error
		if s.cfg.KeyPassphrase != "" {
			signer, err = ssh.ParsePrivateKeyWithPassphrase([]byte(s.cfg.PrivateKey), []byte(s.cfg.KeyPassphrase))
		} else {
			signer, err = ssh.ParsePrivateKey([]byte(s.cfg.PrivateKey))
		}
		if err != nil {
			return nil, nil, nil, fmt.Errorf("sftp: private key: %w", err)
		}
		auths = append(auths, ssh.PublicKeys(signer))
	}
	if pw := s.cfg.Password; pw != "" {
		auths = append(auths, ssh.Password(pw), ssh.KeyboardInteractive(func(_, _ string, qs []string, _ []bool) ([]string, error) {
			out := make([]string, len(qs))
			for i := range qs {
				out[i] = pw
			}
			return out, nil
		}))
	}
	var hostKey *HostKeyError
	conf := &ssh.ClientConfig{
		User: s.cfg.Username, Auth: auths, Timeout: 15 * time.Second,
		HostKeyCallback: func(_ string, _ net.Addr, key ssh.PublicKey) error {
			if fp := ssh.FingerprintSHA256(key); fp != s.cfg.HostKey {
				hostKey = &HostKeyError{Got: fp, Want: s.cfg.HostKey}
				return hostKey
			}
			return nil
		},
	}
	port := s.cfg.Port
	if port == 0 {
		port = 22
	}
	addr := net.JoinHostPort(s.cfg.Host, strconv.Itoa(port))
	d := net.Dialer{Timeout: 15 * time.Second, Control: s.cfg.DialControl}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	nc, err := d.DialContext(ctx, "tcp", addr)
	if err != nil {
		return nil, nil, nil, fmt.Errorf("sftp: connect: %w", err)
	}
	_ = nc.SetDeadline(time.Now().Add(30 * time.Second)) // handshake and sign-in
	sc, chans, reqs, err := ssh.NewClientConn(nc, addr, conf)
	if err != nil {
		nc.Close()
		if hostKey != nil {
			return nil, nil, nil, hostKey
		}
		return nil, nil, nil, fmt.Errorf("sftp: sign in: %w", err)
	}
	cl := ssh.NewClient(sc, chans, reqs)
	c, m, err := openSFTP(cl)
	if err != nil {
		cl.Close()
		return nil, nil, nil, fmt.Errorf("sftp: the server has no SFTP subsystem: %w", err)
	}
	_ = nc.SetDeadline(time.Time{})
	go keepAlive(cl)
	return c, cl, m, nil
}

// keepAlive closes a connection whose server stopped answering, so waiting
// operations fail and the next one reconnects.
func keepAlive(cl *ssh.Client) {
	gone := make(chan struct{})
	go func() { cl.Wait(); close(gone) }()
	t := time.NewTicker(30 * time.Second)
	defer t.Stop()
	defer cl.Close()
	for {
		select {
		case <-gone:
			return
		case <-t.C:
		}
		answer := make(chan error, 1)
		go func() { _, _, err := cl.SendRequest("keepalive@openssh.com", true, nil); answer <- err }()
		select {
		case <-gone:
			return
		case err := <-answer:
			if err != nil {
				return
			}
		case <-time.After(30 * time.Second):
			return
		}
	}
}

func (s *sftpFs) client() (*sftp.Client, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return nil, fs.ErrClosed
	}
	if s.c == nil {
		c, cl, m, err := s.dial()
		if err != nil {
			return nil, err
		}
		s.c, s.ssh, s.meter = c, cl, m
	}
	return s.c, nil
}

func (s *sftpFs) drop(c *sftp.Client) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.c == c {
		s.end()
	}
}

// end closes the connection. The SSH connection goes first: closing the
// SFTP session waits for an answer that may never come.
func (s *sftpFs) end() {
	if s.c != nil {
		s.ssh.Close()
		s.c.Close()
		s.c = nil
	}
}

// readDir lists a folder. On a server with a limit that goes one folder at
// a time, to keep the count.
func (s *sftpFs) readDir(c *sftp.Client, p string) (fis []fs.FileInfo, err error) {
	if s.cfg.MaxListing == 0 {
		return c.ReadDir(p)
	}
	s.mu.Lock()
	m := s.meter
	s.mu.Unlock()
	err = m.list(s.cfg.MaxListing, func() error { fis, err = c.ReadDir(p); return err })
	return fis, err
}

func sftpLost(err error) bool {
	return errors.Is(err, sftp.ErrSSHFxConnectionLost) || errors.Is(err, sftp.ErrSSHFxNoConnection) ||
		errors.Is(err, io.EOF) || errors.Is(err, net.ErrClosed) || errors.Is(err, io.ErrClosedPipe)
}

// do runs fn, once more on a new connection when the old one was gone.
func (s *sftpFs) do(op, name string, fn func(c *sftp.Client, p string) error) error {
	for attempt := 0; ; attempt++ {
		c, err := s.client()
		if err != nil {
			return &fs.PathError{Op: op, Path: name, Err: err}
		}
		err = fn(c, Clean(name))
		if err == nil {
			return nil
		}
		if sftpLost(err) {
			s.drop(c)
			if attempt == 0 && !errors.Is(err, errListing) {
				continue
			}
		}
		var pe *fs.PathError
		if errors.As(err, &pe) {
			return err
		}
		return &fs.PathError{Op: op, Path: name, Err: err}
	}
}

// errOutside is given for a symbolic link that leaves the start folder.
var errOutside = fmt.Errorf("the link leads outside the start folder: %w", fs.ErrPermission)

// inside refuses a path that symbolic links take out of the start folder:
// who may make links on the server could otherwise reach everything the
// server account can.
func (s *sftpFs) inside(c *sftp.Client, p string) error {
	root := Clean(s.cfg.Root)
	if root == "/" {
		return nil
	}
	real, err := s.resolve(c, p)
	if err != nil {
		return err
	}
	if root, err = s.resolve(c, root); err != nil {
		return err
	}
	if root = Clean(root); root != "/" && Clean(real) != root && !strings.HasPrefix(Clean(real), root+"/") {
		return errOutside
	}
	return nil
}

// follow is do for operations that follow a link at the end of the path.
func (s *sftpFs) follow(op, name string, fn func(c *sftp.Client, p string) error) error {
	return s.do(op, name, func(c *sftp.Client, p string) error {
		if err := s.inside(c, p); err != nil {
			return err
		}
		return fn(c, p)
	})
}

// entry is do for operations on the directory entry itself.
func (s *sftpFs) entry(op, name string, fn func(c *sftp.Client, p string) error) error {
	return s.do(op, name, func(c *sftp.Client, p string) error {
		if p != Clean(s.cfg.Root) {
			if err := s.inside(c, path.Dir(p)); err != nil {
				return err
			}
		}
		return fn(c, p)
	})
}

func (s *sftpFs) Close() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.closed = true
	s.end()
	return nil
}

func (s *sftpFs) Name() string { return "sftp" }

func sftpInfo(fi fs.FileInfo, name string) fs.FileInfo {
	i := &info{name: name, size: fi.Size(), mtime: fi.ModTime(), mode: fi.Mode().Perm()}
	if fi.IsDir() {
		i.mode, i.size = fs.ModeDir|i.mode, 0
	}
	return i
}

func (s *sftpFs) Stat(name string) (out fs.FileInfo, err error) {
	err = s.follow("stat", name, func(c *sftp.Client, p string) error {
		fi, err := c.Stat(p)
		if err == nil {
			out = sftpInfo(fi, path.Base(p))
		}
		return err
	})
	return out, err
}

// ReadDirLinks implements LinkLister.
func (s *sftpFs) ReadDirLinks(name string) (out []fs.FileInfo, err error) {
	err = s.follow("readdir", name, func(c *sftp.Client, p string) error {
		fis, err := s.readDir(c, p)
		if err != nil {
			return err
		}
		out = make([]fs.FileInfo, 0, len(fis))
		for _, fi := range fis {
			i := sftpInfo(fi, fi.Name()).(*info)
			i.mode |= fi.Mode() & fs.ModeType
			out = append(out, i)
		}
		return nil
	})
	return out, err
}

func (s *sftpFs) ReadDir(name string) (out []fs.FileInfo, err error) {
	err = s.follow("readdir", name, func(c *sftp.Client, p string) error {
		fis, err := s.readDir(c, p)
		if err != nil {
			return err
		}
		out = make([]fs.FileInfo, 0, len(fis))
		for _, fi := range fis {
			n := fi.Name()
			if fi.Mode()&fs.ModeSymlink != 0 {
				if s.inside(c, path.Join(p, n)) != nil {
					continue
				}
				if fi, err = c.Stat(path.Join(p, n)); err != nil {
					continue // broken link
				}
			}
			out = append(out, sftpInfo(fi, n))
		}
		return nil
	})
	return out, err
}

func (s *sftpFs) Create(name string) (afero.File, error) {
	return s.OpenFile(name, os.O_RDWR|os.O_CREATE|os.O_TRUNC, 0o666)
}

func (s *sftpFs) Open(name string) (afero.File, error) { return s.OpenFile(name, os.O_RDONLY, 0) }

func (s *sftpFs) OpenFile(name string, flag int, _ os.FileMode) (afero.File, error) {
	if !isWrite(flag) {
		fi, err := s.Stat(name)
		if err != nil {
			return nil, err
		}
		if fi.IsDir() {
			list, err := s.ReadDir(name)
			if err != nil {
				return nil, err
			}
			return newDirFile(Clean(name), fi, list), nil
		}
	}
	var f *sftp.File
	err := s.follow("open", name, func(c *sftp.Client, p string) (err error) {
		// Not every server appends by itself; the position is set below.
		f, err = c.OpenFile(p, flag&^os.O_APPEND)
		return err
	})
	if err != nil {
		if flag&os.O_CREATE != 0 && flag&os.O_EXCL != 0 {
			if _, serr := s.Stat(name); serr == nil { // servers answer with a general failure
				err = &fs.PathError{Op: "open", Path: name, Err: fs.ErrExist}
			}
		}
		return nil, err
	}
	out := &sftpFile{f: f, name: Clean(name)}
	if flag&os.O_APPEND != 0 {
		if out.pos, err = f.Seek(0, io.SeekEnd); err != nil {
			f.Close()
			return nil, err
		}
	}
	return out, nil
}

func (s *sftpFs) Mkdir(name string, _ os.FileMode) error {
	err := s.entry("mkdir", name, func(c *sftp.Client, p string) error { return c.Mkdir(p) })
	if err != nil && !errors.Is(err, fs.ErrPermission) {
		if _, serr := s.Stat(name); serr == nil {
			return &fs.PathError{Op: "mkdir", Path: name, Err: fs.ErrExist}
		}
	}
	return err
}

func (s *sftpFs) MkdirAll(name string, _ os.FileMode) error {
	return s.do("mkdir", name, func(c *sftp.Client, p string) error {
		// Check the deepest folder that exists; the rest is new.
		root := Clean(s.cfg.Root)
		for dir := p; strings.HasPrefix(dir, root) && dir != root; dir = path.Dir(dir) {
			if _, err := c.Lstat(dir); errors.Is(err, fs.ErrNotExist) {
				continue
			} else if err != nil {
				return err
			}
			if err := s.inside(c, dir); err != nil {
				return err
			}
			break
		}
		return c.MkdirAll(p)
	})
}

func (s *sftpFs) Remove(name string) error {
	return s.entry("remove", name, func(c *sftp.Client, p string) error {
		fi, err := c.Lstat(p)
		if err != nil {
			return err
		}
		if fi.IsDir() {
			return c.RemoveDirectory(p)
		}
		return c.Remove(p)
	})
}

func (s *sftpFs) RemoveAll(name string) error {
	if Clean(name) == "/" {
		return errPerm("removeall", name)
	}
	err := s.entry("removeall", name, func(c *sftp.Client, p string) error {
		fi, err := c.Lstat(p)
		if err != nil {
			return err
		}
		return s.removeTree(c, p, fi, 0)
	})
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	return err
}

// removeTree deletes a tree without following symbolic links.
func (s *sftpFs) removeTree(c *sftp.Client, p string, fi fs.FileInfo, depth int) error {
	if !fi.IsDir() {
		return c.Remove(p)
	}
	if depth > 200 {
		return errors.New("too many nested folders")
	}
	fis, err := s.readDir(c, p)
	if err != nil {
		return err
	}
	for _, e := range fis {
		if err := s.removeTree(c, path.Join(p, e.Name()), e, depth+1); err != nil {
			return err
		}
	}
	return c.RemoveDirectory(p)
}

func (s *sftpFs) Rename(o, n string) error {
	return s.entry("rename", o, func(c *sftp.Client, p string) error {
		to := Clean(n)
		if err := s.inside(c, path.Dir(to)); err != nil {
			return err
		}
		if _, ok := c.HasExtension("posix-rename@openssh.com"); ok {
			return c.PosixRename(p, to)
		}
		return sftpReplace(c, p, to)
	})
}

// sftpReplace renames on servers whose rename does not replace an existing
// file. The old file is set aside until the new one is in its place.
func sftpReplace(c *sftp.Client, from, to string) error {
	if _, err := c.Lstat(from); err != nil {
		return err
	}
	fi, err := c.Lstat(to)
	if err != nil || fi.IsDir() || strings.EqualFold(from, to) {
		return c.Rename(from, to)
	}
	aside := path.Join(path.Dir(to), ".portwell-old-"+strconv.FormatInt(time.Now().UnixNano(), 36))
	if err := c.Rename(to, aside); err != nil {
		return err
	}
	if err := c.Rename(from, to); err != nil {
		if rerr := c.Rename(aside, to); rerr != nil {
			return fmt.Errorf("%w (the replaced file is kept as %s)", err, path.Base(aside))
		}
		return err
	}
	_ = c.Remove(aside)
	return nil
}

func (s *sftpFs) Chmod(name string, m os.FileMode) error {
	return s.follow("chmod", name, func(c *sftp.Client, p string) error { return c.Chmod(p, m) })
}
func (s *sftpFs) Chown(string, int, int) error { return nil }
func (s *sftpFs) Chtimes(name string, a, m time.Time) error {
	return s.follow("chtimes", name, func(c *sftp.Client, p string) error { return c.Chtimes(p, a, m) })
}

func (s *sftpFs) Free() (free, total int64, err error) {
	err = s.do("statfs", "/", func(c *sftp.Client, p string) error {
		if _, ok := c.HasExtension("statvfs@openssh.com"); !ok {
			return errUnsupported
		}
		if r := Clean(s.cfg.Root); r != "/" {
			p = r
		}
		v, err := c.StatVFS(p)
		if err == nil {
			free, total = int64(v.Bavail*v.Frsize), int64(v.Blocks*v.Frsize)
		}
		return err
	})
	return free, total, err
}

// Traits implements Traiter: times have a resolution of a second.
func (s *sftpFs) Traits() Traits { return Traits{CoarseTimes: true} }

// sftpBuffer is how much is read ahead or collected before it is sent.
// The SFTP client splits it into parallel requests, so the speed does not
// depend on the round-trip time.
const sftpBuffer = 1 << 20

// sftpFile adds read-ahead and write-behind to a remote file.
type sftpFile struct {
	f    *sftp.File
	name string

	mu   sync.Mutex
	pos  int64
	rbuf []byte // data at rpos
	rpos int64
	wbuf []byte // unsent data at wpos
	wpos int64
	werr error
	done bool
}

func (f *sftpFile) Name() string { return f.name }

func (f *sftpFile) flush() error {
	if f.werr != nil {
		return f.werr
	}
	if len(f.wbuf) > 0 {
		_, f.werr = f.f.WriteAt(f.wbuf, f.wpos)
		f.wbuf = f.wbuf[:0]
	}
	return f.werr
}

func (f *sftpFile) readAt(p []byte, off int64) (int, error) {
	if err := f.flush(); err != nil {
		return 0, err
	}
	if len(p) == 0 {
		return 0, nil
	}
	if off < f.rpos || off >= f.rpos+int64(len(f.rbuf)) {
		if len(p) >= sftpBuffer {
			return f.f.ReadAt(p, off)
		}
		if cap(f.rbuf) == 0 {
			f.rbuf = make([]byte, sftpBuffer)
		}
		// A jump in the file reads no more than asked, a stream reads ahead.
		want := sftpBuffer
		if off != f.rpos+int64(len(f.rbuf)) && off != 0 {
			want = max(len(p), 64<<10)
		}
		n, err := f.f.ReadAt(f.rbuf[:want], off)
		f.rbuf, f.rpos = f.rbuf[:n], off
		if n == 0 {
			if err == nil {
				err = io.EOF
			}
			return 0, err
		}
		if err != nil && err != io.EOF {
			f.rbuf = f.rbuf[:0]
			return 0, err
		}
	}
	return copy(p, f.rbuf[off-f.rpos:]), nil
}

func (f *sftpFile) Read(p []byte) (int, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	n, err := f.readAt(p, f.pos)
	f.pos += int64(n)
	return n, err
}

func (f *sftpFile) ReadAt(p []byte, off int64) (int, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	total := 0
	for total < len(p) {
		n, err := f.readAt(p[total:], off+int64(total))
		total += n
		if err != nil {
			return total, err
		}
	}
	return total, nil
}

func (f *sftpFile) writeAt(p []byte, off int64) (int, error) {
	if f.done {
		return 0, fs.ErrClosed
	}
	f.rbuf = f.rbuf[:0]
	if len(f.wbuf) > 0 && (off != f.wpos+int64(len(f.wbuf)) || len(f.wbuf)+len(p) > sftpBuffer) {
		if err := f.flush(); err != nil {
			return 0, err
		}
	}
	if f.werr != nil {
		return 0, f.werr
	}
	if len(f.wbuf) == 0 {
		f.wpos = off
	}
	f.wbuf = append(f.wbuf, p...)
	return len(p), nil
}

func (f *sftpFile) Write(p []byte) (int, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	n, err := f.writeAt(p, f.pos)
	f.pos += int64(n)
	return n, err
}

func (f *sftpFile) WriteAt(p []byte, off int64) (int, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.writeAt(p, off)
}

func (f *sftpFile) WriteString(s string) (int, error) { return f.Write([]byte(s)) }

func (f *sftpFile) Seek(off int64, whence int) (int64, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	switch whence {
	case io.SeekCurrent:
		off += f.pos
	case io.SeekEnd:
		if err := f.flush(); err != nil {
			return f.pos, err
		}
		fi, err := f.f.Stat()
		if err != nil {
			return f.pos, err
		}
		off += fi.Size()
	}
	if off < 0 {
		return f.pos, errors.New("negative position")
	}
	f.pos = off
	return off, nil
}

func (f *sftpFile) Stat() (fs.FileInfo, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if err := f.flush(); err != nil {
		return nil, err
	}
	fi, err := f.f.Stat()
	if err != nil {
		return nil, err
	}
	return sftpInfo(fi, path.Base(f.name)), nil
}

func (f *sftpFile) Sync() error {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.flush()
}

func (f *sftpFile) Truncate(size int64) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if err := f.flush(); err != nil {
		return err
	}
	f.rbuf = f.rbuf[:0]
	return f.f.Truncate(size)
}

func (f *sftpFile) Close() error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.done {
		return fs.ErrClosed
	}
	err := f.flush()
	f.done = true
	if cerr := f.f.Close(); err == nil {
		err = cerr
	}
	return err
}

func (f *sftpFile) Readdir(int) ([]fs.FileInfo, error) {
	return nil, &fs.PathError{Op: "readdir", Path: f.name, Err: errors.New("not a directory")}
}

func (f *sftpFile) Readdirnames(int) ([]string, error) {
	_, err := f.Readdir(0)
	return nil, err
}
