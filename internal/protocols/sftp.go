package protocols

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/pkg/sftp"
	"golang.org/x/crypto/ssh"

	"github.com/rhisijmuiden/portwell/internal/auth"
	"github.com/rhisijmuiden/portwell/internal/vfs"
)

// sshServer serves SFTP (and SCP when enabled) over SSH.
type sshServer struct {
	deps *Deps
	set  SFTPSettings
	cfg  *ssh.ServerConfig
	ln   net.Listener

	mu    sync.Mutex
	conns map[*ssh.ServerConn]struct{}
	wg    sync.WaitGroup
}

func startSSH(d *Deps, set SFTPSettings) (*sshServer, error) {
	keys, err := hostKeys(d.DataDir)
	if err != nil {
		return nil, fmt.Errorf("ssh host keys: %w", err)
	}
	s := &sshServer{deps: d, set: set, conns: map[*ssh.ServerConn]struct{}{}}
	s.cfg = &ssh.ServerConfig{
		ServerVersion: "SSH-2.0-Portwell",
		MaxAuthTries:  6,
		PasswordCallback: func(c ssh.ConnMetadata, pw []byte) (*ssh.Permissions, error) {
			return s.authPassword(c, string(pw))
		},
		KeyboardInteractiveCallback: func(c ssh.ConnMetadata, ask ssh.KeyboardInteractiveChallenge) (*ssh.Permissions, error) {
			// "Password" must be in the prompt: clients use it to fill in a
			// stored password.
			prompt := "Password (app password): "
			on, page := d.microsoftSignIn()
			if on {
				prompt = "Password or sign-in code: "
			}
			ans, err := ask("", signInInstruction(on, page), []string{prompt}, []bool{false})
			if err != nil || len(ans) != 1 {
				return nil, errors.New("no answer")
			}
			return s.authPassword(c, ans[0])
		},
		PublicKeyCallback: func(c ssh.ConnMetadata, key ssh.PublicKey) (*ssh.Permissions, error) {
			ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
			defer cancel()
			res, err := d.Auth.PublicKey(ctx, c.User(), key, hostOnly(c.RemoteAddr().String()))
			if err != nil {
				return nil, err
			}
			return perms(res), nil
		},
		VerifiedPublicKeyCallback: func(c ssh.ConnMetadata, _ ssh.PublicKey, p *ssh.Permissions, _ string) (*ssh.Permissions, error) {
			if p.Extensions[extMicrosoft] == "" {
				return p, nil
			}
			ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
			defer cancel()
			if err := d.Auth.ConfirmMicrosoft(ctx, auth.ProtoSFTP, p.Extensions["user-id"], hostOnly(c.RemoteAddr().String())); err != nil {
				return nil, s.authError(err)
			}
			return p, nil
		},
		BannerCallback: func(ssh.ConnMetadata) string { return "Portwell: sign in with an app password or SSH key.\n" },
	}
	for _, k := range keys {
		s.cfg.AddHostKey(k)
	}
	ln, err := listen(set.Listen, set.ProxyProtocol, d.TrustedProxies)
	if err != nil {
		return nil, err
	}
	s.ln = ln
	go s.serve()
	return s, nil
}

// extMicrosoft marks a connection that depends on a Microsoft 365 sign-in.
const extMicrosoft = "microsoft"

func perms(res *auth.Result) *ssh.Permissions {
	ext := map[string]string{"user-id": res.User.ID, "method": res.Method}
	if res.Microsoft {
		ext[extMicrosoft] = "1"
	}
	return &ssh.Permissions{Extensions: ext}
}

// signInInstruction explains the Microsoft 365 sign-in in the client. It is
// the same for every user name, so it does not show which accounts exist.
func signInInstruction(on bool, page string) string {
	switch {
	case !on:
		return ""
	case page == "":
		return "Microsoft 365: sign in on the Portwell website, get a code under My account and type it here."
	}
	return "Microsoft 365: open " + page + " , sign in and type the code you get here."
}

// authError adds a message the client shows when the user has to sign in
// with Microsoft again.
func (s *sshServer) authError(err error) error {
	if errors.Is(err, auth.ErrReauth) {
		return &ssh.BannerError{Err: err, Message: s.deps.reauthMessage() + "\n"}
	}
	return err
}

func (s *sshServer) authPassword(c ssh.ConnMetadata, pw string) (*ssh.Permissions, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	res, err := s.deps.Auth.Password(ctx, auth.ProtoSFTP, c.User(), pw, hostOnly(c.RemoteAddr().String()))
	if err != nil {
		return nil, s.authError(err)
	}
	return perms(res), nil
}

func (s *sshServer) addr() string { return s.ln.Addr().String() }

func (s *sshServer) stop() {
	s.ln.Close()
	s.mu.Lock()
	for c := range s.conns {
		c.Close()
	}
	s.mu.Unlock()
}

func (s *sshServer) serve() {
	for {
		nc, err := s.ln.Accept()
		if err != nil {
			if errors.Is(err, net.ErrClosed) {
				return
			}
			s.deps.Log.Debug("ssh accept", "err", err)
			time.Sleep(50 * time.Millisecond)
			continue
		}
		go s.handle(nc)
	}
}

// idleConn closes a connection after a period without traffic.
type idleConn struct {
	net.Conn
	timeout time.Duration
}

func (c *idleConn) Read(b []byte) (int, error) {
	c.Conn.SetDeadline(time.Now().Add(c.timeout))
	return c.Conn.Read(b)
}

func (c *idleConn) Write(b []byte) (int, error) {
	c.Conn.SetDeadline(time.Now().Add(c.timeout))
	return c.Conn.Write(b)
}

func (s *sshServer) handle(nc net.Conn) {
	if !s.deps.allowed(auth.ProtoSFTP, nc.RemoteAddr().String()) {
		nc.Close()
		return
	}
	timeout := time.Duration(s.set.IdleTimeout) * time.Second
	if timeout <= 0 {
		timeout = 15 * time.Minute
	}
	nc.SetDeadline(time.Now().Add(30 * time.Second)) // handshake
	conn, chans, reqs, err := ssh.NewServerConn(&idleConn{Conn: nc, timeout: timeout}, s.cfg)
	if err != nil {
		nc.Close()
		return
	}
	s.mu.Lock()
	s.conns[conn] = struct{}{}
	s.mu.Unlock()
	defer func() {
		s.mu.Lock()
		delete(s.conns, conn)
		s.mu.Unlock()
		conn.Close()
	}()
	go ssh.DiscardRequests(reqs)

	ctx := context.Background()
	u, err := s.deps.Store.GetUser(ctx, conn.Permissions.Extensions["user-id"])
	if err != nil {
		return
	}
	for nch := range chans {
		if nch.ChannelType() != "session" {
			nch.Reject(ssh.UnknownChannelType, "only session channels are supported")
			continue
		}
		ch, creqs, err := nch.Accept()
		if err != nil {
			continue
		}
		go s.session(ctx, conn, u.ID, ch, creqs)
	}
}

func (s *sshServer) session(ctx context.Context, conn *ssh.ServerConn, userID string, ch ssh.Channel, reqs <-chan *ssh.Request) {
	defer ch.Close()
	for req := range reqs {
		switch req.Type {
		case "subsystem":
			if len(req.Payload) < 4 || string(req.Payload[4:]) != "sftp" {
				req.Reply(false, nil)
				continue
			}
			req.Reply(true, nil)
			go ssh.DiscardRequests(reqs)
			s.runSFTP(ctx, conn, userID, ch)
			return
		case "exec":
			cmd := parseString(req.Payload)
			if !s.set.SCP || !strings.HasPrefix(cmd, "scp ") {
				req.Reply(false, nil)
				fmt.Fprintln(ch.Stderr(), "Portwell only offers SFTP and SCP.")
				exit(ch, 1)
				return
			}
			req.Reply(true, nil)
			go ssh.DiscardRequests(reqs)
			code := s.runSCP(ctx, conn, userID, ch, cmd)
			exit(ch, code)
			return
		case "shell":
			req.Reply(false, nil)
			fmt.Fprintln(ch.Stderr(), "Portwell does not provide a shell. Use SFTP or SCP.")
			exit(ch, 1)
			return
		case "env", "pty-req", "window-change":
			req.Reply(true, nil)
		default:
			req.Reply(false, nil)
		}
	}
}

func parseString(p []byte) string {
	if len(p) < 4 {
		return ""
	}
	n := binary.BigEndian.Uint32(p)
	if int(n) > len(p)-4 {
		return ""
	}
	return string(p[4 : 4+n])
}

func exit(ch ssh.Channel, code uint32) {
	b := make([]byte, 4)
	binary.BigEndian.PutUint32(b, code)
	ch.SendRequest("exit-status", false, b)
}

func (s *sshServer) open(ctx context.Context, conn *ssh.ServerConn, userID, proto string) (*Session, error) {
	u, err := s.deps.Store.GetUser(ctx, userID)
	if err != nil || u.Disabled {
		return nil, errors.New("account not available")
	}
	// Between channels the connection is not registered, so the background
	// check does not see it. Ask again for each channel.
	if conn.Permissions.Extensions[extMicrosoft] != "" {
		cctx, cancel := context.WithTimeout(ctx, 15*time.Second)
		defer cancel()
		if err := s.deps.Auth.ConfirmMicrosoft(cctx, auth.ProtoSFTP, u.ID, hostOnly(conn.RemoteAddr().String())); err != nil {
			return nil, err
		}
	}
	return OpenSession(ctx, s.deps, u, SessionOptions{
		Protocol: proto, RemoteAddr: conn.RemoteAddr().String(), Client: string(conn.ClientVersion()),
		Method: conn.Permissions.Extensions["method"], Microsoft: conn.Permissions.Extensions[extMicrosoft] != "", CloseFn: func() { conn.Close() },
	})
}

func (s *sshServer) runSFTP(ctx context.Context, conn *ssh.ServerConn, userID string, ch ssh.Channel) {
	sess, err := s.open(ctx, conn, userID, "sftp")
	if err != nil {
		return
	}
	defer sess.Close(s.deps)
	h := &sftpHandler{fs: sess.Fs}
	srv := sftp.NewRequestServer(ch, sftp.Handlers{FileGet: h, FilePut: h, FileCmd: h, FileList: h})
	if err := srv.Serve(); err != nil && !errors.Is(err, io.EOF) {
		s.deps.Log.Debug("sftp session ended", "user", sess.User.Username, "err", err)
	}
	srv.Close()
}

// ---------------------------------------------------------------- SFTP handlers

type sftpHandler struct{ fs *vfs.UserFs }

func (h *sftpHandler) Fileread(r *sftp.Request) (io.ReaderAt, error) {
	f, err := h.fs.OpenFile(r.Filepath, os.O_RDONLY, 0)
	if err != nil {
		return nil, err
	}
	return f, nil
}

func openFlags(p sftp.FileOpenFlags) int {
	var f int
	switch {
	case p.Read && p.Write:
		f = os.O_RDWR
	case p.Write:
		f = os.O_WRONLY
	default:
		f = os.O_RDONLY
	}
	if p.Append {
		f |= os.O_APPEND
	}
	if p.Creat {
		f |= os.O_CREATE
	}
	if p.Trunc {
		f |= os.O_TRUNC
	}
	if p.Excl {
		f |= os.O_EXCL
	}
	return f
}

func (h *sftpHandler) Filewrite(r *sftp.Request) (io.WriterAt, error) {
	flags := openFlags(r.Pflags())
	if flags&(os.O_WRONLY|os.O_RDWR) == 0 {
		flags |= os.O_WRONLY
	}
	f, err := h.fs.OpenFile(r.Filepath, flags, 0o644)
	if err != nil {
		return nil, err
	}
	return newSequencer(f), nil
}

// OpenFile handles read+write handles.
func (h *sftpHandler) OpenFile(r *sftp.Request) (sftp.WriterAtReaderAt, error) {
	f, err := h.fs.OpenFile(r.Filepath, openFlags(r.Pflags()), 0o644)
	if err != nil {
		return nil, err
	}
	return f, nil
}

func (h *sftpHandler) Filecmd(r *sftp.Request) error {
	switch r.Method {
	case "Setstat":
		return h.setstat(r)
	case "Rename":
		if _, err := h.fs.Stat(r.Target); err == nil {
			return &fs.PathError{Op: "rename", Path: r.Target, Err: fs.ErrExist}
		}
		return h.fs.Rename(r.Filepath, r.Target)
	case "Rmdir":
		return h.fs.Remove(r.Filepath)
	case "Mkdir":
		return h.fs.Mkdir(r.Filepath, 0o755)
	case "Remove":
		return h.fs.Remove(r.Filepath)
	}
	return sftp.ErrSSHFxOpUnsupported
}

// PosixRename overwrites the target, as rename(2) does.
func (h *sftpHandler) PosixRename(r *sftp.Request) error {
	if fi, err := h.fs.Stat(r.Target); err == nil && !fi.IsDir() {
		if err := h.fs.Remove(r.Target); err != nil {
			return err
		}
	}
	return h.fs.Rename(r.Filepath, r.Target)
}

// StatVFS reports free space (used by "df" in sftp clients).
func (h *sftpHandler) StatVFS(r *sftp.Request) (*sftp.StatVFS, error) {
	free, total, err := h.fs.Free(r.Filepath)
	if err != nil {
		return nil, sftp.ErrSSHFxOpUnsupported
	}
	const bs = 4096
	return &sftp.StatVFS{Bsize: bs, Frsize: bs, Blocks: uint64(total) / bs, Bfree: uint64(free) / bs, Bavail: uint64(free) / bs, Namemax: 255}, nil
}

func (h *sftpHandler) setstat(r *sftp.Request) error {
	flags, attrs := r.AttrFlags(), r.Attributes()
	if flags.Size {
		// Cutting a file changes its content: that needs the overwrite
		// right. Growing or "truncating" an empty file (some clients do
		// this right after creating it) only needs upload.
		perm := h.fs.PermAt(r.Filepath)
		if !perm.Has(vfs.PermOverwrite) {
			fi, err := h.fs.Stat(r.Filepath)
			if err != nil || fi.Size() > 0 || !perm.Has(vfs.PermUpload) {
				return os.ErrPermission
			}
		}
		f, err := h.fs.OpenFile(r.Filepath, os.O_WRONLY, 0)
		if err != nil {
			return err
		}
		err = f.Truncate(int64(attrs.Size))
		if cerr := f.Close(); err == nil {
			err = cerr
		}
		if err != nil {
			return err
		}
	}
	if flags.Acmodtime {
		_ = h.fs.Chtimes(r.Filepath, time.Unix(int64(attrs.Atime), 0), time.Unix(int64(attrs.Mtime), 0))
	}
	if flags.Permissions {
		_ = h.fs.Chmod(r.Filepath, fs.FileMode(attrs.Mode).Perm())
	}
	return nil
}

type listerAt []fs.FileInfo

func (l listerAt) ListAt(out []fs.FileInfo, off int64) (int, error) {
	if off >= int64(len(l)) {
		return 0, io.EOF
	}
	n := copy(out, l[off:])
	if n < len(out) {
		return n, io.EOF
	}
	return n, nil
}

func (h *sftpHandler) Filelist(r *sftp.Request) (sftp.ListerAt, error) {
	switch r.Method {
	case "List":
		fis, err := h.fs.ReadDir(r.Filepath)
		if err != nil {
			return nil, err
		}
		return listerAt(fis), nil
	case "Stat":
		fi, err := h.fs.Stat(r.Filepath)
		if err != nil {
			return nil, err
		}
		return listerAt{fi}, nil
	}
	return nil, sftp.ErrSSHFxOpUnsupported
}

// ---------------------------------------------------------------- write ordering

// sequencer turns out-of-order WriteAt calls (SFTP clients pipeline
// requests) into sequential writes, which streaming backends such as
// external FTP require. Chunks that arrive early are kept in memory up to
// a limit; beyond that WriteAt is passed through.
type sequencer struct {
	f       io.WriterAt
	w       io.Writer
	closer  io.Closer
	mu      sync.Mutex
	next    int64
	started bool
	pending map[int64][]byte
	size    int
	err     error
}

const maxPending = 64 << 20

func newSequencer(f interface {
	io.WriterAt
	io.Writer
	io.Closer
}) *sequencer {
	return &sequencer{f: f, w: f, closer: f, pending: map[int64][]byte{}}
}

func (s *sequencer) WriteAt(p []byte, off int64) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.err != nil {
		return 0, s.err
	}
	if !s.started { // resumed uploads start at an offset
		s.started, s.next = true, off
	}
	if off != s.next {
		if s.size+len(p) > maxPending {
			return s.f.WriteAt(p, off)
		}
		s.pending[off] = append([]byte(nil), p...)
		s.size += len(p)
		return len(p), nil
	}
	if _, err := s.f.WriteAt(p, off); err != nil {
		s.err = err
		return 0, err
	}
	s.next += int64(len(p))
	for {
		b, ok := s.pending[s.next]
		if !ok {
			break
		}
		delete(s.pending, s.next)
		s.size -= len(b)
		if _, err := s.f.WriteAt(b, s.next); err != nil {
			s.err = err
			return len(p), err
		}
		s.next += int64(len(b))
	}
	return len(p), nil
}

func (s *sequencer) Close() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	var err error
	for off, b := range s.pending { // gaps: write what is left at its offset
		if _, werr := s.f.WriteAt(b, off); werr != nil && err == nil {
			err = werr
		}
	}
	s.pending = nil
	if cerr := s.closer.Close(); err == nil {
		err = cerr
	}
	if err == nil {
		err = s.err
	}
	return err
}
