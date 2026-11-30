// Package backup makes full and incremental backups of Portwell (database,
// keys, settings and optionally the files on storage backends) to remote
// targets over FTP, FTPS, SFTP or SCP, and restores them from there.
package backup

import (
	"bufio"
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"path"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/jlaffaye/ftp"
	"github.com/pkg/sftp"
	"golang.org/x/crypto/ssh"
)

// Target types.
const (
	TypeFTP   = "ftp"
	TypeFTPS  = "ftps"
	TypeSFTP  = "sftp"
	TypeSCP   = "scp"
	TypeLocal = "local"
)

// TargetTypes lists the supported targets.
var TargetTypes = []string{TypeFTP, TypeFTPS, TypeSFTP, TypeSCP, TypeLocal}

// TargetConfig is where backups are stored.
type TargetConfig struct {
	Type          string `json:"type"`
	Host          string `json:"host,omitempty"`
	Port          int    `json:"port,omitempty"`
	TLS           string `json:"tls,omitempty"` // ftps: explicit | implicit
	SkipTLSVerify bool   `json:"skipTlsVerify,omitempty"`
	Username      string `json:"username,omitempty"`
	Password      string `json:"password,omitempty"`   // sealed at rest
	PrivateKey    string `json:"privateKey,omitempty"` // sftp/scp: OpenSSH private key, sealed at rest
	KeyPassphrase string `json:"keyPassphrase,omitempty"`
	HostKey       string `json:"hostKey,omitempty"` // sftp/scp: pinned SHA256 fingerprint
	Path          string `json:"path,omitempty"`    // folder on the target
}

// Validate checks the required fields.
func (c *TargetConfig) Validate() error {
	c.Host = strings.TrimSpace(c.Host)
	switch c.Type {
	case TypeLocal:
		if c.Path == "" {
			return errors.New("enter the folder for the backups")
		}
		return nil
	case TypeFTP, TypeFTPS, TypeSFTP, TypeSCP:
	default:
		return fmt.Errorf("unknown target type %q", c.Type)
	}
	if c.Host == "" {
		return errors.New("enter the server of the backup target")
	}
	if c.Username == "" {
		return errors.New("enter the user name for the backup target")
	}
	if c.Type == TypeFTPS && c.TLS != "implicit" {
		c.TLS = "explicit"
	}
	if (c.Type == TypeSFTP || c.Type == TypeSCP) && c.Password == "" && c.PrivateKey == "" {
		return errors.New("enter a password or a private key for the backup target")
	}
	return nil
}

// Entry is a name in a target folder.
type Entry struct {
	Name  string
	IsDir bool
}

// Target stores backup files. Names are slash paths relative to the
// target's folder.
type Target interface {
	MkdirAll(ctx context.Context, dir string) error
	Put(ctx context.Context, name string, r io.Reader, size int64) error
	Get(ctx context.Context, name string) (io.ReadCloser, error)
	List(ctx context.Context, dir string) ([]Entry, error)
	RemoveAll(ctx context.Context, dir string) error
	Close() error
}

// ErrHostKeyUnknown is returned when an SSH target has no pinned host key.
var ErrHostKeyUnknown = errors.New("the host key of the backup target is not verified yet: test the connection and accept its fingerprint")

// HostKeyMismatchError is returned when the SSH host key changed.
type HostKeyMismatchError struct{ Got, Want string }

func (e *HostKeyMismatchError) Error() string {
	return fmt.Sprintf("the host key of the backup target changed (got %s, expected %s): this can be a man-in-the-middle attack; verify and accept the new key if the server was reinstalled", e.Got, e.Want)
}

// Dial opens a target. With acceptAnyHostKey an SSH target records the
// fingerprint it saw in *seen instead of failing (connection test).
func Dial(ctx context.Context, c TargetConfig, acceptAnyHostKey bool, seen *string) (Target, error) {
	switch c.Type {
	case TypeLocal:
		if err := os.MkdirAll(c.Path, 0o750); err != nil {
			return nil, err
		}
		return &localTarget{root: c.Path}, nil
	case TypeFTP, TypeFTPS:
		return dialFTP(c)
	case TypeSFTP, TypeSCP:
		cl, err := dialSSH(ctx, c, acceptAnyHostKey, seen)
		if err != nil {
			return nil, err
		}
		if c.Type == TypeSCP {
			return &scpTarget{c: cl, root: rootPath(c.Path)}, nil
		}
		sc, err := sftp.NewClient(cl, sftp.UseConcurrentWrites(true))
		if err != nil {
			cl.Close()
			return nil, fmt.Errorf("start sftp: %w", err)
		}
		return &sftpTarget{ssh: cl, c: sc, root: rootPath(c.Path)}, nil
	}
	return nil, fmt.Errorf("unknown target type %q", c.Type)
}

func rootPath(p string) string {
	p = strings.ReplaceAll(strings.TrimSpace(p), "\\", "/")
	if p == "" {
		return "."
	}
	return strings.TrimRight(p, "/")
}

func join(root, name string) string {
	if name == "" || name == "." {
		return root
	}
	if root == "/" {
		return "/" + name
	}
	return root + "/" + name
}

// ---------------------------------------------------------------- local

type localTarget struct{ root string }

func (l *localTarget) p(name string) string { return filepath.Join(l.root, filepath.FromSlash(name)) }
func (l *localTarget) MkdirAll(_ context.Context, dir string) error {
	return os.MkdirAll(l.p(dir), 0o750)
}

func (l *localTarget) Put(_ context.Context, name string, r io.Reader, _ int64) error {
	tmp := l.p(name) + ".part"
	f, err := os.Create(tmp)
	if err != nil {
		return err
	}
	if _, err := io.Copy(f, r); err != nil {
		f.Close()
		os.Remove(tmp)
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	return os.Rename(tmp, l.p(name))
}

func (l *localTarget) Get(_ context.Context, name string) (io.ReadCloser, error) {
	return os.Open(l.p(name))
}

func (l *localTarget) List(_ context.Context, dir string) ([]Entry, error) {
	des, err := os.ReadDir(l.p(dir))
	if err != nil {
		return nil, err
	}
	out := make([]Entry, 0, len(des))
	for _, d := range des {
		out = append(out, Entry{Name: d.Name(), IsDir: d.IsDir()})
	}
	return out, nil
}
func (l *localTarget) RemoveAll(_ context.Context, dir string) error { return os.RemoveAll(l.p(dir)) }
func (l *localTarget) Close() error                                  { return nil }

// ---------------------------------------------------------------- ftp / ftps

type ftpTarget struct {
	c    *ftp.ServerConn
	root string
}

func dialFTP(c TargetConfig) (*ftpTarget, error) {
	port := c.Port
	tlsCfg := &tls.Config{ServerName: c.Host, InsecureSkipVerify: c.SkipTLSVerify, MinVersion: tls.VersionTLS12} //nolint:gosec // admin opt-in
	opts := []ftp.DialOption{ftp.DialWithTimeout(30 * time.Second), ftp.DialWithShutTimeout(30 * time.Second)}
	if c.Type == TypeFTPS {
		if c.TLS == "implicit" {
			opts = append(opts, ftp.DialWithTLS(tlsCfg))
			if port == 0 {
				port = 990
			}
		} else {
			opts = append(opts, ftp.DialWithExplicitTLS(tlsCfg))
		}
	}
	if port == 0 {
		port = 21
	}
	conn, err := ftp.Dial(net.JoinHostPort(c.Host, strconv.Itoa(port)), opts...)
	if err != nil {
		return nil, fmt.Errorf("connect %s: %w", c.Host, err)
	}
	if err := conn.Login(c.Username, c.Password); err != nil {
		conn.Quit()
		return nil, fmt.Errorf("sign in to %s: %w", c.Host, err)
	}
	return &ftpTarget{c: conn, root: rootPath(c.Path)}, nil
}

func (f *ftpTarget) MkdirAll(_ context.Context, dir string) error {
	full := join(f.root, dir)
	cur := ""
	if strings.HasPrefix(full, "/") {
		cur = "/"
	}
	for _, part := range strings.Split(strings.Trim(full, "/"), "/") {
		if part == "" || part == "." {
			continue
		}
		cur = path.Join(cur, part)
		if err := f.c.MakeDir(cur); err != nil {
			// Exists already, or a real error that the next call reports.
			continue
		}
	}
	return nil
}

func (f *ftpTarget) Put(_ context.Context, name string, r io.Reader, _ int64) error {
	p := join(f.root, name)
	if err := f.c.Stor(p+".part", r); err != nil {
		return fmt.Errorf("upload %s: %w", name, err)
	}
	_ = f.c.Delete(p)
	if err := f.c.Rename(p+".part", p); err != nil {
		return fmt.Errorf("rename %s: %w", name, err)
	}
	return nil
}

func (f *ftpTarget) Get(_ context.Context, name string) (io.ReadCloser, error) {
	r, err := f.c.Retr(join(f.root, name))
	if err != nil {
		return nil, fmt.Errorf("download %s: %w", name, err)
	}
	return r, nil
}

func (f *ftpTarget) List(_ context.Context, dir string) ([]Entry, error) {
	es, err := f.c.List(join(f.root, dir))
	if err != nil {
		return nil, err
	}
	out := []Entry{}
	for _, e := range es {
		if e.Name == "." || e.Name == ".." {
			continue
		}
		out = append(out, Entry{Name: path.Base(e.Name), IsDir: e.Type == ftp.EntryTypeFolder})
	}
	return out, nil
}

func (f *ftpTarget) RemoveAll(_ context.Context, dir string) error {
	p := join(f.root, dir)
	if f.c.Delete(p) == nil {
		return nil // it was a file
	}
	return f.c.RemoveDirRecur(p)
}
func (f *ftpTarget) Close() error { return f.c.Quit() }

// ---------------------------------------------------------------- ssh

// Fingerprint formats an SSH public key like OpenSSH does.
func Fingerprint(k ssh.PublicKey) string { return ssh.FingerprintSHA256(k) }

func dialSSH(ctx context.Context, c TargetConfig, acceptAny bool, seen *string) (*ssh.Client, error) {
	var auths []ssh.AuthMethod
	if c.PrivateKey != "" {
		var signer ssh.Signer
		var err error
		if c.KeyPassphrase != "" {
			signer, err = ssh.ParsePrivateKeyWithPassphrase([]byte(c.PrivateKey), []byte(c.KeyPassphrase))
		} else {
			signer, err = ssh.ParsePrivateKey([]byte(c.PrivateKey))
		}
		if err != nil {
			return nil, fmt.Errorf("private key: %w", err)
		}
		auths = append(auths, ssh.PublicKeys(signer))
	}
	if c.Password != "" {
		pw := c.Password
		auths = append(auths, ssh.Password(pw), ssh.KeyboardInteractive(func(_, _ string, qs []string, _ []bool) ([]string, error) {
			out := make([]string, len(qs))
			for i := range qs {
				out[i] = pw
			}
			return out, nil
		}))
	}
	cfg := &ssh.ClientConfig{
		User: c.Username, Auth: auths, Timeout: 30 * time.Second,
		HostKeyCallback: func(_ string, _ net.Addr, key ssh.PublicKey) error {
			fp := Fingerprint(key)
			if seen != nil {
				*seen = fp
			}
			switch {
			case c.HostKey != "" && c.HostKey == fp:
				return nil
			case c.HostKey != "":
				if acceptAny {
					return nil
				}
				return &HostKeyMismatchError{Got: fp, Want: c.HostKey}
			case acceptAny:
				return nil
			}
			return ErrHostKeyUnknown
		},
	}
	port := c.Port
	if port == 0 {
		port = 22
	}
	addr := net.JoinHostPort(c.Host, strconv.Itoa(port))
	d := net.Dialer{Timeout: 30 * time.Second}
	conn, err := d.DialContext(ctx, "tcp", addr)
	if err != nil {
		return nil, fmt.Errorf("connect %s: %w", addr, err)
	}
	sc, chans, reqs, err := ssh.NewClientConn(conn, addr, cfg)
	if err != nil {
		conn.Close()
		var mm *HostKeyMismatchError
		if errors.As(err, &mm) || errors.Is(err, ErrHostKeyUnknown) {
			if errors.As(err, &mm) {
				return nil, mm
			}
			return nil, ErrHostKeyUnknown
		}
		return nil, fmt.Errorf("ssh %s: %w", addr, err)
	}
	return ssh.NewClient(sc, chans, reqs), nil
}

type sftpTarget struct {
	ssh  *ssh.Client
	c    *sftp.Client
	root string
}

func (s *sftpTarget) MkdirAll(_ context.Context, dir string) error {
	return s.c.MkdirAll(join(s.root, dir))
}

func (s *sftpTarget) Put(_ context.Context, name string, r io.Reader, _ int64) error {
	p := join(s.root, name)
	f, err := s.c.Create(p + ".part")
	if err != nil {
		return fmt.Errorf("upload %s: %w", name, err)
	}
	if _, err := f.ReadFrom(r); err != nil {
		f.Close()
		_ = s.c.Remove(p + ".part")
		return fmt.Errorf("upload %s: %w", name, err)
	}
	if err := f.Close(); err != nil {
		return err
	}
	_ = s.c.Remove(p)
	return s.c.Rename(p+".part", p)
}

func (s *sftpTarget) Get(_ context.Context, name string) (io.ReadCloser, error) {
	f, err := s.c.Open(join(s.root, name))
	if err != nil {
		return nil, fmt.Errorf("download %s: %w", name, err)
	}
	return f, nil
}

func (s *sftpTarget) List(_ context.Context, dir string) ([]Entry, error) {
	fis, err := s.c.ReadDir(join(s.root, dir))
	if err != nil {
		return nil, err
	}
	out := make([]Entry, 0, len(fis))
	for _, fi := range fis {
		out = append(out, Entry{Name: fi.Name(), IsDir: fi.IsDir()})
	}
	return out, nil
}

func (s *sftpTarget) RemoveAll(_ context.Context, dir string) error {
	return s.c.RemoveAll(join(s.root, dir))
}

func (s *sftpTarget) Close() error {
	s.c.Close()
	return s.ssh.Close()
}

// ---------------------------------------------------------------- scp

// scpTarget speaks the classic SCP protocol ("scp -t" / "scp -f") and uses
// a POSIX shell on the server for listing and deleting.
type scpTarget struct {
	c    *ssh.Client
	root string
}

func shellQuote(s string) string { return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'" }

func (s *scpTarget) run(cmd string) (string, error) {
	sess, err := s.c.NewSession()
	if err != nil {
		return "", err
	}
	defer sess.Close()
	out, err := sess.CombinedOutput(cmd)
	if err != nil {
		return string(out), fmt.Errorf("%s: %w: %s", cmd, err, strings.TrimSpace(string(out)))
	}
	return string(out), nil
}

func (s *scpTarget) MkdirAll(_ context.Context, dir string) error {
	_, err := s.run("mkdir -p -- " + shellQuote(join(s.root, dir)))
	return err
}

func scpAck(r *bufio.Reader) error {
	b, err := r.ReadByte()
	if err != nil {
		return err
	}
	if b == 0 {
		return nil
	}
	msg, _ := r.ReadString('\n')
	return fmt.Errorf("scp: %s", strings.TrimSpace(msg))
}

func (s *scpTarget) Put(_ context.Context, name string, r io.Reader, size int64) error {
	if size < 0 {
		return errors.New("scp needs the size of the upload")
	}
	full := join(s.root, name)
	sess, err := s.c.NewSession()
	if err != nil {
		return err
	}
	defer sess.Close()
	stdin, _ := sess.StdinPipe()
	stdout, _ := sess.StdoutPipe()
	br := bufio.NewReader(stdout)
	if err := sess.Start("scp -qt -- " + shellQuote(path.Dir(full))); err != nil {
		return fmt.Errorf("start scp: %w", err)
	}
	if err := scpAck(br); err != nil {
		return err
	}
	if _, err := fmt.Fprintf(stdin, "C0640 %d %s\n", size, path.Base(full)); err != nil {
		return err
	}
	if err := scpAck(br); err != nil {
		return err
	}
	if n, err := io.Copy(stdin, io.LimitReader(r, size)); err != nil || n != size {
		return fmt.Errorf("scp upload %s: wrote %d of %d bytes: %v", name, n, size, err)
	}
	if _, err := stdin.Write([]byte{0}); err != nil {
		return err
	}
	if err := scpAck(br); err != nil {
		return err
	}
	stdin.Close()
	return sess.Wait()
}

type scpReader struct {
	io.Reader
	sess  *ssh.Session
	stdin io.WriteCloser
}

func (r *scpReader) Close() error {
	r.stdin.Write([]byte{0})
	r.stdin.Close()
	return r.sess.Close()
}

func (s *scpTarget) Get(_ context.Context, name string) (io.ReadCloser, error) {
	sess, err := s.c.NewSession()
	if err != nil {
		return nil, err
	}
	stdin, _ := sess.StdinPipe()
	stdout, _ := sess.StdoutPipe()
	br := bufio.NewReader(stdout)
	if err := sess.Start("scp -qf -- " + shellQuote(join(s.root, name))); err != nil {
		sess.Close()
		return nil, fmt.Errorf("start scp: %w", err)
	}
	stdin.Write([]byte{0})
	line, err := br.ReadString('\n')
	if err != nil {
		sess.Close()
		return nil, fmt.Errorf("scp download %s: %w", name, err)
	}
	if !strings.HasPrefix(line, "C") {
		sess.Close()
		return nil, fmt.Errorf("scp download %s: %s", name, strings.TrimSpace(strings.TrimLeft(line, "\x01\x02")))
	}
	parts := strings.SplitN(strings.TrimSpace(line), " ", 3)
	if len(parts) < 3 {
		sess.Close()
		return nil, fmt.Errorf("scp download %s: bad header %q", name, line)
	}
	size, err := strconv.ParseInt(parts[1], 10, 64)
	if err != nil {
		sess.Close()
		return nil, fmt.Errorf("scp download %s: bad size", name)
	}
	stdin.Write([]byte{0})
	return &scpReader{Reader: io.LimitReader(br, size), sess: sess, stdin: stdin}, nil
}

func (s *scpTarget) List(_ context.Context, dir string) ([]Entry, error) {
	out, err := s.run("ls -1Ap -- " + shellQuote(join(s.root, dir)))
	if err != nil {
		return nil, err
	}
	es := []Entry{}
	for _, l := range strings.Split(out, "\n") {
		l = strings.TrimRight(l, "\r")
		if l == "" {
			continue
		}
		if strings.HasSuffix(l, "/") {
			es = append(es, Entry{Name: strings.TrimSuffix(l, "/"), IsDir: true})
		} else {
			es = append(es, Entry{Name: l})
		}
	}
	return es, nil
}

func (s *scpTarget) RemoveAll(_ context.Context, dir string) error {
	full := join(s.root, dir)
	if full == "/" || full == "." || full == "" {
		return errors.New("refusing to remove the target root")
	}
	_, err := s.run("rm -rf -- " + shellQuote(full))
	return err
}
func (s *scpTarget) Close() error { return s.c.Close() }
