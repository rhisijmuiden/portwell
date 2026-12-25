package vfs

import (
	"crypto/tls"
	"errors"
	"io"
	"io/fs"
	"net"
	"net/textproto"
	"os"
	"path"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/jlaffaye/ftp"
	"github.com/spf13/afero"
)

// ftpFs uses another FTP(S) server as storage. FTP connections carry one
// transfer at a time, so a small pool is kept and each open file holds its
// own connection until it is closed.
type ftpFs struct {
	cfg BackendConfig
	max int // entries in one folder
	sem chan struct{}

	mu     sync.Mutex
	idle   []*ftpConn
	open   map[*ftpConn]bool // all connections, idle or not
	closed bool
}

func newFTP(cfg BackendConfig) (*ftpFs, error) {
	n := cfg.MaxConnections
	if n <= 0 {
		n = 8
	}
	f := &ftpFs{cfg: cfg, max: cfg.maxListing(), sem: make(chan struct{}, n), open: map[*ftpConn]bool{}}
	c, err := f.get()
	if err != nil {
		return nil, err
	}
	f.put(c, false)
	return f, nil
}

func (f *ftpFs) dial() (*ftpConn, error) {
	port := f.cfg.Port
	if port == 0 {
		port = 21
		if f.cfg.TLS == "implicit" {
			port = 990
		}
	}
	tlsCfg := &tls.Config{ServerName: f.cfg.Host, InsecureSkipVerify: f.cfg.SkipTLSVerify, MinVersion: tls.VersionTLS12}
	// The dialer is also used for data connections, whose address the server
	// chooses, so DialControl guards those as well.
	return ftpDial(f.cfg, net.JoinHostPort(f.cfg.Host, strconv.Itoa(port)), tlsCfg, net.Dialer{Timeout: 15 * time.Second, Control: f.cfg.DialControl})
}

// get returns a ready connection, waiting when the pool is exhausted.
func (f *ftpFs) get() (*ftpConn, error) {
	select {
	case f.sem <- struct{}{}:
	case <-time.After(60 * time.Second):
		return nil, errors.New("ftp: all connections are busy")
	}
	for {
		f.mu.Lock()
		if f.closed {
			f.mu.Unlock()
			<-f.sem
			return nil, fs.ErrClosed
		}
		var c *ftpConn
		if n := len(f.idle); n > 0 {
			c, f.idle = f.idle[n-1], f.idle[:n-1]
		}
		f.mu.Unlock()
		if c == nil {
			break
		}
		c.begin(0)
		if c.call(c.NoOp) == nil {
			c.begin(0)
			return c, nil
		}
		f.drop(c)
	}
	c, err := f.dial()
	if err != nil {
		<-f.sem
		return nil, err
	}
	f.mu.Lock()
	closed := f.closed
	if !closed {
		f.open[c] = true
	}
	f.mu.Unlock()
	if closed {
		c.kill()
		<-f.sem
		return nil, fs.ErrClosed
	}
	c.begin(0)
	return c, nil
}

func (f *ftpFs) drop(c *ftpConn) {
	f.mu.Lock()
	delete(f.open, c)
	f.mu.Unlock()
	c.quit()
}

func (f *ftpFs) put(c *ftpConn, broken bool) {
	f.mu.Lock()
	keep := !broken && !f.closed
	if keep {
		f.idle = append(f.idle, c)
	}
	f.mu.Unlock()
	if !keep {
		f.drop(c)
	}
	<-f.sem
}

// ftpBroken reports whether a connection cannot be used after err.
func ftpBroken(err error) bool {
	return isConnErr(err) || errors.Is(err, io.EOF) || ftpRefused(err)
}

// ftpRefused reports an answer that is not worth asking for again.
func ftpRefused(err error) bool {
	return errors.Is(err, errListing) || errors.Is(err, errReplySize) || errors.Is(err, errFTPReply)
}

func (f *ftpFs) do(fn func(c *ftpConn) error) error {
	for attempt := 0; ; attempt++ {
		c, err := f.get()
		if err != nil {
			return err
		}
		err = c.call(func() error { return fn(c) })
		broken := ftpBroken(err)
		f.put(c, broken)
		if attempt == 0 && broken && !ftpRefused(err) {
			continue
		}
		return err
	}
}

// list reads a folder.
func (f *ftpFs) list(c *ftpConn, p string) ([]*ftp.Entry, error) {
	c.begin(f.max)
	defer c.begin(0)
	return c.List(p)
}

// Close ends all connections, also those in use.
func (f *ftpFs) Close() error {
	f.mu.Lock()
	f.closed = true
	open := f.open
	f.open, f.idle = map[*ftpConn]bool{}, nil
	f.mu.Unlock()
	for c := range open {
		c.kill()
	}
	return nil
}

func ftpCode(err error) int {
	var te *textproto.Error
	if errors.As(err, &te) {
		return te.Code
	}
	return 0
}

func ftpErr(op, name string, err error) error {
	if err == nil {
		return nil
	}
	switch ftpCode(err) {
	case 550, 450:
		return &fs.PathError{Op: op, Path: name, Err: fs.ErrNotExist}
	case 553, 532, 530:
		return &fs.PathError{Op: op, Path: name, Err: fs.ErrPermission}
	}
	return &fs.PathError{Op: op, Path: name, Err: err}
}

func entryInfo(e *ftp.Entry) fs.FileInfo {
	i := &info{name: e.Name, size: int64(e.Size), mtime: e.Time, mode: 0o644}
	if e.Type == ftp.EntryTypeFolder {
		i.mode, i.size = fs.ModeDir|0o755, 0
	}
	return i
}

func (f *ftpFs) Name() string { return "ftp" }

func (f *ftpFs) Stat(name string) (fs.FileInfo, error) {
	p := Clean(name)
	if p == "/" {
		if err := f.do(func(c *ftpConn) error { _, err := f.list(c, "/"); return err }); err != nil {
			return nil, ftpErr("stat", name, err)
		}
		return dirInfo("/", time.Time{}), nil
	}
	var fi fs.FileInfo
	err := f.do(func(c *ftpConn) error {
		if e, err := c.GetEntry(p); err == nil && e != nil {
			e.Name = path.Base(p)
			fi = entryInfo(e)
			return nil
		}
		ents, err := f.list(c, path.Dir(p))
		if err != nil {
			return err
		}
		for _, e := range ents {
			if e.Name == path.Base(p) {
				fi = entryInfo(e)
				return nil
			}
		}
		return &textproto.Error{Code: 550, Msg: "not found"}
	})
	if err != nil {
		return nil, ftpErr("stat", name, err)
	}
	return fi, nil
}

func (f *ftpFs) ReadDir(name string) ([]fs.FileInfo, error) { return f.readDir(name, false) }

// ReadDirLinks implements LinkLister, as far as the server tells.
func (f *ftpFs) ReadDirLinks(name string) ([]fs.FileInfo, error) { return f.readDir(name, true) }

func (f *ftpFs) readDir(name string, links bool) ([]fs.FileInfo, error) {
	var ents []*ftp.Entry
	if err := f.do(func(c *ftpConn) (err error) { ents, err = f.list(c, Clean(name)); return err }); err != nil {
		return nil, ftpErr("readdir", name, err)
	}
	out := make([]fs.FileInfo, 0, len(ents))
	for _, e := range ents {
		if e.Name == "." || e.Name == ".." || e.Name == "" {
			continue
		}
		fi := entryInfo(e)
		if links && e.Type == ftp.EntryTypeLink {
			fi.(*info).mode |= fs.ModeSymlink
		}
		out = append(out, fi)
	}
	return out, nil
}

func (f *ftpFs) Create(name string) (afero.File, error) {
	return f.OpenFile(name, os.O_RDWR|os.O_CREATE|os.O_TRUNC, 0o666)
}
func (f *ftpFs) Open(name string) (afero.File, error) { return f.OpenFile(name, os.O_RDONLY, 0) }

func (f *ftpFs) OpenFile(name string, flag int, _ os.FileMode) (afero.File, error) {
	p := Clean(name)
	fi, err := f.Stat(p)
	exists := err == nil
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return nil, err
	}
	writing := flag&(os.O_WRONLY|os.O_APPEND|os.O_CREATE|os.O_TRUNC) != 0
	if exists && fi.IsDir() {
		if writing {
			return nil, &fs.PathError{Op: "open", Path: name, Err: errors.New("is a directory")}
		}
		return &ftpFile{fs: f, name: p, dir: true, size: 0}, nil
	}
	if !writing {
		if !exists {
			return nil, &fs.PathError{Op: "open", Path: name, Err: fs.ErrNotExist}
		}
		return &ftpFile{fs: f, name: p, size: fi.Size()}, nil
	}
	if exists && flag&os.O_CREATE != 0 && flag&os.O_EXCL != 0 {
		return nil, &fs.PathError{Op: "open", Path: name, Err: fs.ErrExist}
	}
	if !exists && flag&os.O_CREATE == 0 {
		return nil, &fs.PathError{Op: "open", Path: name, Err: fs.ErrNotExist}
	}
	w := &ftpFile{fs: f, name: p, write: true, appendMode: flag&os.O_APPEND != 0}
	if exists && flag&os.O_TRUNC == 0 {
		w.size = fi.Size()
		if w.appendMode {
			w.pos = fi.Size()
		}
	}
	return w, nil
}

func (f *ftpFs) Mkdir(name string, _ os.FileMode) error {
	return ftpErr("mkdir", name, f.do(func(c *ftpConn) error { return c.MakeDir(Clean(name)) }))
}

func (f *ftpFs) MkdirAll(name string, perm os.FileMode) error {
	cur := "/"
	for _, part := range strings.Split(strings.TrimPrefix(Clean(name), "/"), "/") {
		if part == "" {
			continue
		}
		cur = path.Join(cur, part)
		if fi, err := f.Stat(cur); err == nil {
			if !fi.IsDir() {
				return &fs.PathError{Op: "mkdir", Path: cur, Err: errors.New("not a directory")}
			}
			continue
		}
		if err := f.Mkdir(cur, perm); err != nil {
			return err
		}
	}
	return nil
}

func (f *ftpFs) Remove(name string) error {
	fi, err := f.Stat(name)
	if err != nil {
		return err
	}
	return ftpErr("remove", name, f.do(func(c *ftpConn) error {
		if fi.IsDir() {
			return c.RemoveDir(Clean(name))
		}
		return c.Delete(Clean(name))
	}))
}

func (f *ftpFs) RemoveAll(name string) error {
	if Clean(name) == "/" {
		return errPerm("removeall", name)
	}
	fi, err := f.Stat(name)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	} else if err != nil {
		return err
	}
	return f.removeTree(Clean(name), fi.IsDir(), 0)
}

func (f *ftpFs) removeTree(p string, dir bool, depth int) error {
	if dir {
		if depth > 200 {
			return &fs.PathError{Op: "removeall", Path: p, Err: errors.New("too many nested folders")}
		}
		fis, err := f.ReadDir(p)
		if err != nil {
			return err
		}
		for _, fi := range fis {
			if strings.Contains(fi.Name(), "/") {
				return &fs.PathError{Op: "removeall", Path: p, Err: errFTPReply}
			}
			if err := f.removeTree(path.Join(p, fi.Name()), fi.IsDir(), depth+1); err != nil {
				return err
			}
		}
	}
	return ftpErr("removeall", p, f.do(func(c *ftpConn) error {
		if dir {
			return c.RemoveDir(p)
		}
		return c.Delete(p)
	}))
}

func (f *ftpFs) Rename(o, n string) error {
	return ftpErr("rename", o, f.do(func(c *ftpConn) error { return c.Rename(Clean(o), Clean(n)) }))
}

func (f *ftpFs) Chmod(string, os.FileMode) error { return nil }
func (f *ftpFs) Chown(string, int, int) error    { return nil }
func (f *ftpFs) Chtimes(name string, _, m time.Time) error {
	return f.do(func(c *ftpConn) error {
		if !c.IsSetTimeSupported() {
			return nil
		}
		return c.SetTime(Clean(name), m)
	})
}

// ftpFile streams one transfer over a dedicated connection. Reads support
// seeking (REST); writes are sequential.
type ftpFile struct {
	fs         *ftpFs
	name       string
	dir        bool
	write      bool
	appendMode bool

	mu   sync.Mutex
	size int64
	pos  int64

	// reading
	conn *ftpConn
	resp *ftp.Response

	// writing
	pw      *io.PipeWriter
	started bool
	done    chan error

	list []fs.FileInfo
	off  int
}

func (f *ftpFile) Name() string { return f.name }

func (f *ftpFile) closeRead() {
	if f.resp != nil {
		f.conn.begin(0)
		err := f.conn.call(f.resp.Close)
		f.fs.put(f.conn, err != nil)
		f.resp, f.conn = nil, nil
	}
}

func (f *ftpFile) Read(p []byte) (int, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.readLocked(p)
}

func (f *ftpFile) readLocked(p []byte) (int, error) {
	if f.dir || f.write {
		return 0, &fs.PathError{Op: "read", Path: f.name, Err: errors.ErrUnsupported}
	}
	if f.pos >= f.size && f.size >= 0 {
		return 0, io.EOF
	}
	if f.resp == nil {
		c, err := f.fs.get()
		if err != nil {
			return 0, err
		}
		var r *ftp.Response
		err = c.call(func() (err error) { r, err = c.RetrFrom(f.name, uint64(f.pos)); return err })
		if err != nil {
			f.fs.put(c, ftpBroken(err))
			return 0, ftpErr("read", f.name, err)
		}
		f.conn, f.resp = c, r
	}
	n, err := f.resp.Read(p)
	f.pos += int64(n)
	if err == io.EOF {
		f.closeRead()
	}
	return n, err
}

func (f *ftpFile) ReadAt(p []byte, off int64) (int, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if off != f.pos {
		f.closeRead()
		f.pos = off
	}
	total := 0
	for total < len(p) {
		n, err := f.readLocked(p[total:])
		total += n
		if err != nil {
			return total, err
		}
	}
	return total, nil
}

func (f *ftpFile) Seek(offset int64, whence int) (int64, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	var np int64
	switch whence {
	case io.SeekStart:
		np = offset
	case io.SeekCurrent:
		np = f.pos + offset
	case io.SeekEnd:
		np = f.size + offset
	}
	if np < 0 {
		return 0, errors.New("negative position")
	}
	if f.write {
		if f.started && np != f.pos {
			return f.pos, &fs.PathError{Op: "seek", Path: f.name, Err: errors.ErrUnsupported}
		}
		f.pos = np
		return np, nil
	}
	if np != f.pos {
		f.closeRead()
		f.pos = np
	}
	return np, nil
}

func (f *ftpFile) startWrite() error {
	c, err := f.fs.get()
	if err != nil {
		return err
	}
	pr, pw := io.Pipe()
	f.pw, f.done, f.started = pw, make(chan error, 1), true
	start := f.pos
	go func() {
		err := c.call(func() error {
			switch {
			case f.appendMode:
				return c.Append(f.name, pr)
			case start > 0:
				return c.StorFrom(f.name, pr, uint64(start))
			default:
				return c.Stor(f.name, pr)
			}
		})
		pr.CloseWithError(err)
		f.fs.put(c, ftpBroken(err))
		f.done <- err
	}()
	return nil
}

func (f *ftpFile) Write(p []byte) (int, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.writeLocked(p)
}

func (f *ftpFile) writeLocked(p []byte) (int, error) {
	if !f.write {
		return 0, &fs.PathError{Op: "write", Path: f.name, Err: fs.ErrPermission}
	}
	if !f.started {
		if err := f.startWrite(); err != nil {
			return 0, err
		}
	}
	n, err := f.pw.Write(p)
	f.pos += int64(n)
	if f.pos > f.size {
		f.size = f.pos
	}
	return n, err
}

func (f *ftpFile) WriteAt(p []byte, off int64) (int, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if off != f.pos {
		if f.started {
			return 0, &fs.PathError{Op: "write", Path: f.name, Err: errors.New("ftp storage only supports sequential writes")}
		}
		f.pos = off
	}
	return f.writeLocked(p)
}

func (f *ftpFile) WriteString(s string) (int, error) { return f.Write([]byte(s)) }

func (f *ftpFile) Close() error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if !f.write {
		f.closeRead()
		return nil
	}
	if !f.started {
		if err := f.startWrite(); err != nil { // create the (empty) file
			return err
		}
	}
	f.pw.Close()
	return ftpErr("close", f.name, <-f.done)
}

func (f *ftpFile) Readdir(count int) ([]fs.FileInfo, error) {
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

func (f *ftpFile) Readdirnames(n int) ([]string, error) {
	fis, err := f.Readdir(n)
	out := make([]string, len(fis))
	for i, fi := range fis {
		out[i] = fi.Name()
	}
	return out, err
}

func (f *ftpFile) Stat() (fs.FileInfo, error) {
	if f.dir {
		return dirInfo(path.Base(f.name), time.Time{}), nil
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	return &info{name: path.Base(f.name), size: f.size, mode: 0o644, mtime: time.Now()}, nil
}

func (f *ftpFile) Sync() error { return nil }

func (f *ftpFile) Truncate(size int64) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.write && !f.started && size == 0 {
		f.size, f.pos = 0, 0
		return nil
	}
	return &fs.PathError{Op: "truncate", Path: f.name, Err: errors.ErrUnsupported}
}
