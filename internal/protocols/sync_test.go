package protocols

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"net"
	"os"
	"path"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/spf13/afero"

	"github.com/rhisijmuiden/portwell/internal/syncer"
	"github.com/rhisijmuiden/portwell/internal/vfs"
)

// syncBackend syncs a local folder with a real server in both directions.
func syncBackend(t *testing.T, remote vfs.Backend, dir string) {
	local := afero.NewBasePathFs(afero.NewOsFs(), t.TempDir())
	far := vfs.Sub(remote, dir)
	must(t, remote.MkdirAll(dir, 0o755))
	c := &syncer.Config{Mode: syncer.ModeTwoWay, DeleteOnA: true, DeleteOnB: true, Verify: true, GuardPercent: 100, Exclude: syncer.DefaultExclude}
	c.Normalize()
	state := map[string]*syncer.State{}
	run := func(want int64) {
		t.Helper()
		next := map[string]*syncer.State{}
		for k, v := range state {
			next[k] = v
		}
		var log []syncer.Item
		r := &syncer.Runner{Config: c, JobID: "x", State: state, Workers: 3, Stall: time.Minute, Ends: [2]*syncer.End{
			{FS: local, Name: "local"}, {FS: far, Traits: vfs.TraitsOf(remote), Name: "server"},
		}}
		r.Save = func(ch map[string]*syncer.State) error {
			for k, v := range ch {
				if v == nil {
					delete(next, k)
				} else {
					next[k] = v
				}
			}
			return nil
		}
		r.Log = func(it []syncer.Item) error { log = append(log, it...); return nil }
		res := r.Run(context.Background())
		state = next
		if res.Status != syncer.StatusOK || res.Changes() != want {
			t.Fatalf("status %s %q, %d changes instead of %d: %+v", res.Status, res.Error, res.Changes(), want, log)
		}
	}
	write := func(fsys afero.Fs, p string, data []byte) {
		t.Helper()
		must(t, fsys.MkdirAll(path.Dir(p), 0o755))
		must(t, afero.WriteFile(fsys, p, data, 0o644))
	}
	same := func(p string, data []byte) {
		t.Helper()
		for _, f := range []afero.Fs{local, far} {
			got, err := afero.ReadFile(f, p)
			if err != nil || !bytes.Equal(got, data) {
				t.Fatalf("%s: %d bytes, %v", p, len(got), err)
			}
		}
	}
	big := bytes.Repeat([]byte("Portwell"), 400_000) // 3.2 MB
	write(local, "/a/big.bin", big)
	for i := range 12 {
		write(local, fmt.Sprintf("/a/n%d.txt", i), []byte(strconv.Itoa(i)))
	}
	write(far, "/Ünï côdé/é.txt", []byte("remote"))
	write(far, "/empty.txt", nil)
	run(17) // 13 files up, 2 down, a folder on each side
	same("/a/big.bin", big)
	same("/Ünï côdé/é.txt", []byte("remote"))
	run(0)
	run(0)

	// Another size, another time and a deletion, on both sides.
	write(local, "/a/n0.txt", []byte("changed here"))
	write(far, "/a/n1.txt", []byte("changed there"))
	must(t, local.Remove("/a/n2.txt"))
	must(t, far.Remove("/a/n3.txt"))
	run(4)
	same("/a/n0.txt", []byte("changed here"))
	same("/a/n1.txt", []byte("changed there"))
	for _, p := range []string{"/a/n2.txt", "/a/n3.txt"} {
		for _, f := range []afero.Fs{local, far} {
			if _, err := f.Stat(p); !os.IsNotExist(err) {
				t.Fatalf("%s still exists: %v", p, err)
			}
		}
	}
	run(0)
	// A folder goes with everything in it.
	fis, err := vfs.ReadDir(far, "/a")
	must(t, err)
	for _, fi := range fis {
		must(t, far.Remove("/a/"+fi.Name()))
	}
	must(t, far.Remove("/a"))
	run(int64(len(fis)) + 1)
	if _, err := local.Stat("/a"); !os.IsNotExist(err) {
		t.Fatal("folder still exists")
	}
	run(0)
	fis, err = vfs.ReadDir(far, "/")
	must(t, err)
	for _, fi := range fis {
		if strings.HasPrefix(fi.Name(), ".") {
			t.Errorf("%s left behind", fi.Name())
		}
	}
}

func TestSyncFTP(t *testing.T) {
	e := setupEnv(t)
	host, port, _ := net.SplitHostPort(e.addr("ftp"))
	p, _ := strconv.Atoi(port)
	b, err := vfs.Open(vfs.TypeFTP, vfs.BackendConfig{Host: host, Port: p, Username: "jan@example.com", Password: e.appPw, Root: "/Team", TLS: "explicit", SkipTLSVerify: true, MaxConnections: 3})
	must(t, err)
	defer b.Close()
	syncBackend(t, b, "/sync")
}

func TestSyncSMB(t *testing.T) {
	spec := os.Getenv("PORTWELL_TEST_SMB")
	if spec == "" {
		t.Skip("PORTWELL_TEST_SMB not set")
	}
	parts := strings.SplitN(spec, "/", 4)
	host, port, _ := net.SplitHostPort(parts[0])
	p, _ := strconv.Atoi(port)
	b, err := vfs.Open(vfs.TypeSMB, vfs.BackendConfig{Host: host, Port: p, Share: parts[1], Username: parts[2], Password: parts[3]})
	must(t, err)
	defer b.Close()
	dir := fmt.Sprintf("/sync-%d", time.Now().UnixNano())
	defer b.RemoveAll(dir)
	syncBackend(t, b, dir)
}

func TestSyncSFTP(t *testing.T) {
	e := setupEnv(t)
	host, port, _ := net.SplitHostPort(e.addr("sftp"))
	p, _ := strconv.Atoi(port)
	c := vfs.BackendConfig{Host: host, Port: p, Username: "jan@example.com", Password: e.appPw, Root: "/Team"}
	b, err := vfs.Open(vfs.TypeSFTP, c)
	if err == nil {
		// The connection opens at the first call.
		_, err = b.Stat("/")
	}
	var key *vfs.HostKeyError
	if !errors.As(err, &key) {
		t.Fatalf("unknown host key accepted: %v", err)
	}
	c.HostKey = key.Got
	b, err = vfs.Open(vfs.TypeSFTP, c)
	must(t, err)
	defer b.Close()
	syncBackend(t, b, "/sync")
}
