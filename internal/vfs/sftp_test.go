package vfs

import (
	"bytes"
	"crypto/ed25519"
	"crypto/rand"
	"errors"
	"io"
	"io/fs"
	"net"
	"os"
	"path/filepath"
	"syscall"
	"testing"
	"time"

	"github.com/pkg/sftp"
	"golang.org/x/crypto/ssh"
)

// sshServer runs an SFTP server on this machine and returns its port.
func sshServer(t *testing.T) (port int, hostKey string, dropAll func()) {
	t.Helper()
	_, key, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	signer, err := ssh.NewSignerFromKey(key)
	if err != nil {
		t.Fatal(err)
	}
	conf := &ssh.ServerConfig{PasswordCallback: func(_ ssh.ConnMetadata, pw []byte) (*ssh.Permissions, error) {
		if string(pw) != "pw" {
			return nil, errors.New("no")
		}
		return nil, nil
	}}
	conf.AddHostKey(signer)
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ln.Close() })
	conns := make(chan net.Conn, 16)
	go func() {
		for {
			nc, err := ln.Accept()
			if err != nil {
				return
			}
			conns <- nc
			go func() {
				sc, chans, reqs, err := ssh.NewServerConn(nc, conf)
				if err != nil {
					return
				}
				defer sc.Close()
				go ssh.DiscardRequests(reqs)
				for ch := range chans {
					c, reqs, err := ch.Accept()
					if err != nil {
						return
					}
					go func() {
						for r := range reqs {
							r.Reply(r.Type == "subsystem", nil)
						}
					}()
					srv, err := sftp.NewServer(c)
					if err != nil {
						return
					}
					go func() { srv.Serve(); c.Close() }()
				}
			}()
		}
	}()
	return ln.Addr().(*net.TCPAddr).Port, ssh.FingerprintSHA256(signer.PublicKey()), func() {
		for {
			select {
			case c := <-conns:
				c.Close()
			default:
				return
			}
		}
	}
}

func TestSFTPBackend(t *testing.T) {
	t.Parallel()
	if os.PathSeparator != '/' {
		t.Skip("the test server uses POSIX paths")
	}
	port, key, drop := sshServer(t)
	dir := t.TempDir()
	cfg := BackendConfig{Host: "127.0.0.1", Port: port, Username: "u", Password: "pw", Root: dir}

	_, err := Open(TypeSFTP, cfg)
	var hk *HostKeyError
	if !errors.As(err, &hk) || hk.Got != key || hk.Want != "" {
		t.Fatalf("unknown host key: %v", err)
	}
	cfg.HostKey = "SHA256:other"
	if _, err = Open(TypeSFTP, cfg); !errors.As(err, &hk) || hk.Want != "SHA256:other" {
		t.Fatalf("changed host key: %v", err)
	}
	cfg.HostKey = key
	refused := cfg
	refused.DialControl = func(string, string, syscall.RawConn) error { return errors.New("refused by policy") }
	if _, err = Open(TypeSFTP, refused); err == nil {
		t.Fatal("DialControl was ignored")
	}
	b, err := Open(TypeSFTP, cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer b.Close()
	backendSuite(t, b)

	// Write-behind and read-ahead over several buffers.
	big := make([]byte, 3*sftpBuffer+12345)
	rand.Read(big)
	f, err := b.Create("/big.bin")
	if err != nil {
		t.Fatal(err)
	}
	for off := 0; off < len(big); off += 32 << 10 {
		if _, err := f.WriteAt(big[off:min(off+32<<10, len(big))], int64(off)); err != nil {
			t.Fatal(err)
		}
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
	f, err = b.Open("/big.bin")
	if err != nil {
		t.Fatal(err)
	}
	got, err := io.ReadAll(f)
	if err != nil || !bytes.Equal(got, big) {
		t.Fatalf("read back: %d bytes, %v", len(got), err)
	}
	part := make([]byte, 100)
	if _, err := f.ReadAt(part, int64(len(big)-100)); err != nil || !bytes.Equal(part, big[len(big)-100:]) {
		t.Fatalf("read at: %v", err)
	}
	f.Close()

	// A dropped connection is reopened.
	drop()
	time.Sleep(50 * time.Millisecond)
	if _, err := b.Stat("/big.bin"); err != nil {
		t.Fatalf("after a dropped connection: %v", err)
	}

	// Deleting a tree leaves the target of a link alone.
	outside := t.TempDir()
	os.WriteFile(filepath.Join(outside, "keep.txt"), []byte("x"), 0o600)
	os.Mkdir(filepath.Join(dir, "tree"), 0o755)
	if err := os.Symlink(outside, filepath.Join(dir, "tree", "link")); err != nil {
		t.Fatal(err)
	}
	if err := b.RemoveAll("/tree"); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(outside, "keep.txt")); err != nil {
		t.Fatal("removed through a link")
	}
	if _, err := b.Stat("/tree"); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("tree still there: %v", err)
	}
}

// Links may not lead out of the start folder, and a rename on a server that
// cannot replace files does not lose the old one.
func TestSFTPLinksAndReplace(t *testing.T) {
	t.Parallel()
	if os.PathSeparator != '/' {
		t.Skip("the test server uses POSIX paths")
	}
	port, key, _ := sshServer(t)
	base, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	root, outside := filepath.Join(base, "root"), filepath.Join(base, "root-other")
	for _, d := range []string{filepath.Join(root, "real"), outside} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	os.WriteFile(filepath.Join(outside, "secret"), []byte("x"), 0o600)
	os.WriteFile(filepath.Join(root, "real", "a"), []byte("a"), 0o600)
	os.Symlink(outside, filepath.Join(root, "out"))
	os.Symlink(filepath.Join(outside, "new"), filepath.Join(root, "dangling"))
	os.Symlink("real", filepath.Join(root, "in"))

	s, err := newSFTP(BackendConfig{Host: "127.0.0.1", Port: port, Username: "u", Password: "pw", HostKey: key, Root: root})
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	// OpenSSH resolves links, the server of this test does not.
	s.resolve = func(_ *sftp.Client, p string) (string, error) {
		r, err := filepath.EvalSymlinks(p)
		if errors.Is(err, fs.ErrNotExist) {
			if to, lerr := os.Readlink(p); lerr == nil {
				return to, nil
			}
			r, err = filepath.EvalSymlinks(filepath.Dir(p))
			return filepath.Join(r, filepath.Base(p)), err
		}
		return r, err
	}
	in := func(p string) string { return filepath.Join(root, p) }
	create := func(p string) error {
		f, err := s.Create(p)
		if err == nil {
			f.Close()
		}
		return err
	}
	_, statErr := s.Stat(in("out/secret"))
	_, listErr := s.ReadDir(in("out"))
	for what, err := range map[string]error{
		"stat": statErr, "list": listErr,
		"create": create(in("out/x")), "create through link": create(in("dangling")),
		"mkdir": s.Mkdir(in("out/d"), 0o755), "mkdirall": s.MkdirAll(in("out/d/e"), 0o755),
		"remove": s.Remove(in("out/secret")), "removeall": s.RemoveAll(in("out/secret")),
		"rename out": s.Rename(in("real/a"), in("out/a")), "rename in": s.Rename(in("out/secret"), in("b")),
	} {
		if !errors.Is(err, fs.ErrPermission) {
			t.Errorf("%s through a link to outside: %v", what, err)
		}
	}
	if es, _ := os.ReadDir(outside); len(es) != 1 {
		t.Fatalf("changed outside the start folder: %v", es)
	}
	list, err := s.ReadDir(root)
	if err != nil || len(list) != 2 { // real and in
		t.Fatalf("list: %v %v", list, err)
	}
	if _, err := s.Stat(in("in/a")); err != nil {
		t.Fatalf("link inside the start folder: %v", err)
	}
	if err := s.MkdirAll(in("in/x/y"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := s.Remove(in("out")); err != nil { // the link itself may go
		t.Fatal(err)
	}

	c, err := s.client()
	if err != nil {
		t.Fatal(err)
	}
	os.WriteFile(in("old"), []byte("old"), 0o600)
	if err := sftpReplace(c, in("missing"), in("old")); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("rename of a missing file: %v", err)
	}
	if got, _ := os.ReadFile(in("old")); string(got) != "old" {
		t.Fatalf("the target was lost: %q", got)
	}
	if err := sftpReplace(c, in("real/a"), in("old")); err != nil {
		t.Fatal(err)
	}
	if got, _ := os.ReadFile(in("old")); string(got) != "a" {
		t.Fatalf("not replaced: %q", got)
	}
	if left, _ := filepath.Glob(in(".portwell-old-*")); len(left) != 0 {
		t.Fatalf("left behind: %v", left)
	}
}

// What sync uses: links show as links, whatever wraps the backend.
func TestSFTPReadDirLinks(t *testing.T) {
	t.Parallel()
	if os.PathSeparator != '/' {
		t.Skip("the test server uses POSIX paths")
	}
	port, key, _ := sshServer(t)
	base := t.TempDir()
	os.MkdirAll(filepath.Join(base, "backup"), 0o755)
	os.MkdirAll(filepath.Join(base, "app"), 0o755)
	os.WriteFile(filepath.Join(base, "app", "live.db"), []byte("x"), 0o600)
	os.Symlink(filepath.Join(base, "app"), filepath.Join(base, "backup", "current"))
	os.Symlink(filepath.Join(base, "app", "live.db"), filepath.Join(base, "backup", "file"))
	for _, root := range []string{"", base} {
		b, err := Open(TypeSFTP, BackendConfig{Host: "127.0.0.1", Port: port, Username: "u", Password: "pw", HostKey: key, Root: root})
		if err != nil {
			t.Fatal(err)
		}
		defer b.Close()
		dir := "/backup"
		if root == "" {
			dir = filepath.Join(base, dir)
		}
		fis, err := ReadDirLinks(Sub(b, dir), "/")
		if err != nil || len(fis) != 2 {
			t.Fatalf("%v %v", fis, err)
		}
		for _, fi := range fis {
			if fi.Mode()&fs.ModeSymlink == 0 || fi.IsDir() {
				t.Errorf("root %q: %s is not shown as a link: %v", root, fi.Name(), fi.Mode())
			}
		}
	}
}
