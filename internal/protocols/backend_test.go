package protocols

import (
	"bytes"
	"context"
	"io"
	"net"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/go-git/go-billy/v5/osfs"
	gonfs "github.com/willscott/go-nfs"
	nfshelper "github.com/willscott/go-nfs/helpers"

	"github.com/rhisijmuiden/portwell/internal/vfs"
)

// TestFTPBackend uses a Portwell FTP server as the external FTP storage of
// another view, covering the ftp backend end to end.
func TestFTPBackend(t *testing.T) {
	e := setupEnv(t)
	host, port, _ := net.SplitHostPort(e.addr("ftp"))
	p, _ := strconv.Atoi(port)
	for _, mode := range []string{"none", "explicit"} {
		t.Run(mode, func(t *testing.T) {
			cfg := vfs.BackendConfig{Host: host, Port: p, Username: "jan@example.com", Password: e.appPw, Root: "/Team", TLS: mode, SkipTLSVerify: true, MaxConnections: 3}
			res := vfs.Test(context.Background(), vfs.TypeFTP, cfg)
			if !res.OK || !res.Writable {
				t.Fatalf("test: %+v", res)
			}
			b, err := vfs.Open(vfs.TypeFTP, cfg)
			must(t, err)
			defer b.Close()
			exerciseBackend(t, b)
		})
	}
}

// exerciseBackend runs the operations every backend must support.
func exerciseBackend(t *testing.T, b vfs.Backend) {
	t.Helper()
	data := bytes.Repeat([]byte("0123456789"), 120_000) // 1.2 MB
	must(t, b.MkdirAll("/x/y", 0o755))
	f, err := b.OpenFile("/x/y/file.bin", os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0o644)
	must(t, err)
	_, err = io.Copy(f, bytes.NewReader(data))
	must(t, err)
	must(t, f.Close())

	fi, err := b.Stat("/x/y/file.bin")
	must(t, err)
	if fi.Size() != int64(len(data)) || fi.IsDir() || fi.Name() != "file.bin" {
		t.Fatalf("stat: %s %d %v", fi.Name(), fi.Size(), fi.IsDir())
	}
	r, err := b.Open("/x/y/file.bin")
	must(t, err)
	buf := make([]byte, 10)
	if _, err := r.ReadAt(buf, 1_000_005); err != nil || string(buf) != "5678901234" {
		t.Fatalf("readat: %q %v", buf, err)
	}
	if _, err := r.Seek(0, io.SeekStart); err != nil {
		t.Fatal(err)
	}
	all, _ := io.ReadAll(r)
	r.Close()
	if !bytes.Equal(all, data) {
		t.Fatalf("content mismatch (%d bytes)", len(all))
	}
	ents, err := vfs.ReadDir(b, "/x/y")
	must(t, err)
	if len(ents) != 1 || ents[0].Name() != "file.bin" {
		t.Fatalf("readdir: %v", ents)
	}
	must(t, b.Rename("/x/y/file.bin", "/x/renamed.bin"))
	if _, err := b.Stat("/x/y/file.bin"); !os.IsNotExist(err) && err == nil {
		t.Fatal("old name still exists")
	}
	if _, err := b.Stat("/nope/missing"); err == nil {
		t.Fatal("missing file has no error")
	}
	must(t, b.RemoveAll("/x"))
	if _, err := b.Stat("/x"); err == nil {
		t.Fatal("removeall left the folder")
	}
	_ = time.Second
}

// TestNFSBackend runs the NFS backend against an in-process NFSv3 server.
func TestNFSBackend(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	must(t, err)
	defer ln.Close()
	mem := osfs.New(t.TempDir())
	go gonfs.Serve(ln, nfshelper.NewCachingHandler(nfshelper.NewNullAuthHandler(mem), 1024))
	host, port, _ := net.SplitHostPort(ln.Addr().String())
	p, _ := strconv.Atoi(port)
	cfg := vfs.BackendConfig{Host: host, Port: p, Export: "/", UID: 1000, GID: 1000}
	res := vfs.Test(context.Background(), vfs.TypeNFS, cfg)
	if !res.OK || !res.Writable {
		t.Fatalf("test: %+v", res)
	}
	b, err := vfs.Open(vfs.TypeNFS, cfg)
	must(t, err)
	defer b.Close()
	exerciseBackend(t, b)
}

// TestSMBBackend needs a Samba/Windows share; set PORTWELL_TEST_SMB to
// host:port/share/user/password to run it.
func TestSMBBackend(t *testing.T) {
	spec := os.Getenv("PORTWELL_TEST_SMB")
	if spec == "" {
		t.Skip("PORTWELL_TEST_SMB not set")
	}
	parts := strings.SplitN(spec, "/", 4)
	host, port, _ := net.SplitHostPort(parts[0])
	p, _ := strconv.Atoi(port)
	cfg := vfs.BackendConfig{Host: host, Port: p, Share: parts[1], Username: parts[2], Password: parts[3]}
	res := vfs.Test(context.Background(), vfs.TypeSMB, cfg)
	if !res.OK || !res.Writable {
		t.Fatalf("test: %+v", res)
	}
	b, err := vfs.Open(vfs.TypeSMB, cfg)
	must(t, err)
	defer b.Close()
	exerciseBackend(t, b)
	cfg.Password = "wrong"
	if res := vfs.Test(context.Background(), vfs.TypeSMB, cfg); res.OK {
		t.Fatal("wrong password accepted")
	}
}
