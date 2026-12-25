package vfs

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/hirochachacha/go-smb2"
	"github.com/spf13/afero"
)

// smbFs is an SMB2/3 share (Windows file server, NAS, Samba). One session
// is shared by all users and re-established when the connection drops.
type smbFs struct {
	cfg BackendConfig

	mu    sync.Mutex
	conn  net.Conn
	sess  *smb2.Session
	share *smb2.Share
}

func newSMB(cfg BackendConfig) (*smbFs, error) {
	if cfg.Host == "" || cfg.Share == "" {
		return nil, errors.New("smb: host and share are required")
	}
	s := &smbFs{cfg: cfg}
	if _, err := s.get(); err != nil {
		return nil, err
	}
	return s, nil
}

func (s *smbFs) get() (*smb2.Share, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.share != nil {
		return s.share, nil
	}
	port := s.cfg.Port
	if port == 0 {
		port = 445
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	var d net.Dialer
	conn, err := d.DialContext(ctx, "tcp", net.JoinHostPort(s.cfg.Host, strconv.Itoa(port)))
	if err != nil {
		return nil, fmt.Errorf("smb: connect: %w", err)
	}
	dialer := &smb2.Dialer{Initiator: &smb2.NTLMInitiator{User: s.cfg.Username, Password: s.cfg.Password, Domain: s.cfg.Domain}}
	sess, err := dialer.DialContext(ctx, conn)
	if err != nil {
		conn.Close()
		return nil, fmt.Errorf("smb: sign in: %w", err)
	}
	share, err := sess.Mount(`\\` + s.cfg.Host + `\` + strings.Trim(s.cfg.Share, `\/`))
	if err != nil {
		sess.Logoff()
		conn.Close()
		return nil, fmt.Errorf("smb: mount %s: %w", s.cfg.Share, err)
	}
	s.conn, s.sess, s.share = conn, sess, share
	return share, nil
}

func (s *smbFs) reset() {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.share != nil {
		s.share.Umount()
		s.sess.Logoff()
		s.conn.Close()
	}
	s.share, s.sess, s.conn = nil, nil, nil
}

// Close ends the session.
func (s *smbFs) Close() error { s.reset(); return nil }

// isConnErr tells transport failures (reconnect) from file errors.
func isConnErr(err error) bool {
	if err == nil {
		return false
	}
	var te *smb2.TransportError
	var ne net.Error
	if errors.As(err, &te) || errors.As(err, &ne) || errors.Is(err, io.ErrUnexpectedEOF) || errors.Is(err, net.ErrClosed) {
		return true
	}
	m := err.Error()
	return strings.Contains(m, "broken pipe") || strings.Contains(m, "connection reset") || strings.Contains(m, "use of closed")
}

// guardSMB turns a panic of the SMB library into an error: a file server
// that sends a broken folder listing can cause one (GO-2026-5051, no fixed
// version of the library exists).
func guardSMB(sh *smb2.Share, fn func(sh *smb2.Share) error) (err error) {
	defer func() {
		if r := recover(); r != nil {
			err = fmt.Errorf("the SMB server sent an invalid answer: %v", r)
		}
	}()
	return fn(sh)
}

func (s *smbFs) do(fn func(sh *smb2.Share) error) error {
	for attempt := 0; ; attempt++ {
		sh, err := s.get()
		if err != nil {
			return err
		}
		err = guardSMB(sh, fn)
		if attempt == 0 && isConnErr(err) {
			s.reset()
			continue
		}
		return err
	}
}

func smbPath(name string) string { return strings.TrimPrefix(Clean(name), "/") }

func (s *smbFs) Name() string { return "smb" }

func (s *smbFs) Create(name string) (afero.File, error) {
	return s.OpenFile(name, os.O_RDWR|os.O_CREATE|os.O_TRUNC, 0o666)
}
func (s *smbFs) Open(name string) (afero.File, error) { return s.OpenFile(name, os.O_RDONLY, 0) }

func (s *smbFs) OpenFile(name string, flag int, perm os.FileMode) (afero.File, error) {
	var f *smb2.File
	err := s.do(func(sh *smb2.Share) (err error) {
		f, err = sh.OpenFile(smbPath(name), flag, perm)
		return err
	})
	if err != nil {
		return nil, err
	}
	return smbFile{f}, nil
}

// smbFile keeps io.Copy between two files on a share away from the
// library's server-side copy (go-smb2 v1.1.0). That one is refused when the
// target is open for writing only, and otherwise repeats the first 16 MB of
// a larger file instead of moving on, which damages the copy.
type smbFile struct{ *smb2.File }

func (f smbFile) ReadFrom(r io.Reader) (int64, error) {
	return f.File.ReadFrom(struct{ io.Reader }{r})
}

// Readdir and Readdirnames are guarded like the calls on the share.
func (f smbFile) Readdir(n int) (fis []fs.FileInfo, err error) {
	gerr := guardSMB(nil, func(*smb2.Share) error {
		fis, err = f.File.Readdir(n)
		return nil
	})
	if gerr != nil {
		return nil, gerr
	}
	return fis, err
}

func (f smbFile) Readdirnames(n int) ([]string, error) {
	fis, err := f.Readdir(n)
	names := make([]string, len(fis))
	for i, fi := range fis {
		names[i] = fi.Name()
	}
	return names, err
}

func (f smbFile) WriteTo(w io.Writer) (int64, error) {
	return f.File.WriteTo(struct{ io.Writer }{w})
}

func (s *smbFs) Mkdir(name string, perm os.FileMode) error {
	return s.do(func(sh *smb2.Share) error { return sh.Mkdir(smbPath(name), perm) })
}
func (s *smbFs) MkdirAll(name string, perm os.FileMode) error {
	return s.do(func(sh *smb2.Share) error { return sh.MkdirAll(smbPath(name), perm) })
}
func (s *smbFs) Remove(name string) error {
	return s.do(func(sh *smb2.Share) error { return sh.Remove(smbPath(name)) })
}
func (s *smbFs) RemoveAll(name string) error {
	if smbPath(name) == "" {
		return errPerm("removeall", name)
	}
	return s.do(func(sh *smb2.Share) error { return sh.RemoveAll(smbPath(name)) })
}
func (s *smbFs) Rename(o, n string) error {
	if err := s.do(func(sh *smb2.Share) error { return sh.Rename(smbPath(o), smbPath(n)) }); err != nil {
		return err
	}
	if changesFolder(o, n) {
		s.moved(n)
	}
	return nil
}
func (s *smbFs) Stat(name string) (fi fs.FileInfo, err error) {
	err = s.do(func(sh *smb2.Share) (err error) {
		p := smbPath(name)
		if p == "" {
			p = "."
		}
		fi, err = sh.Stat(p)
		return err
	})
	return fi, err
}
func (s *smbFs) Chmod(name string, mode os.FileMode) error {
	return s.do(func(sh *smb2.Share) error { return sh.Chmod(smbPath(name), mode) })
}
func (s *smbFs) Chown(string, int, int) error { return nil }
func (s *smbFs) Chtimes(name string, a, m time.Time) error {
	return s.do(func(sh *smb2.Share) error { return sh.Chtimes(smbPath(name), a, m) })
}

// ReadDir lists a folder in one round trip.
func (s *smbFs) ReadDir(name string) (fis []fs.FileInfo, err error) {
	err = s.do(func(sh *smb2.Share) (err error) {
		p := smbPath(name)
		if p == "" {
			p = "."
		}
		fis, err = sh.ReadDir(p)
		return err
	})
	return fis, err
}

// Free reports free and total bytes.
func (s *smbFs) Free() (free, total int64, err error) {
	err = s.do(func(sh *smb2.Share) error {
		st, err := sh.Statfs(".")
		if err != nil {
			return err
		}
		bs := int64(st.BlockSize())
		free, total = int64(st.AvailableBlockCount())*bs, int64(st.TotalBlockCount())*bs
		return nil
	})
	return free, total, err
}
