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
