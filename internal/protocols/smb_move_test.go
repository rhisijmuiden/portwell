package protocols

import (
	"bytes"
	"encoding/binary"
	"io"
	"net"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/spf13/afero"

	"github.com/rhisijmuiden/portwell/internal/vfs"
)

// TestSMBCopyAndMove needs a share, like TestSMBBackend.
func TestSMBCopyAndMove(t *testing.T) {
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
	defer b.RemoveAll("/move-test")
	must(t, b.MkdirAll("/move-test/a/sub", 0o755))
	must(t, b.MkdirAll("/move-test/b", 0o755))

	// Every 8 bytes are different, so a repeated part shows.
	data := make([]byte, 36<<20+5)
	for i := 0; i+8 <= len(data); i += 8 {
		binary.LittleEndian.PutUint64(data[i:], uint64(i))
	}
	f, err := b.OpenFile("/move-test/a/big.wav", os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0o644)
	must(t, err)
	_, err = io.Copy(f, bytes.NewReader(data))
	must(t, err)
	must(t, f.Close())
	must(t, afero.WriteFile(b, "/move-test/a/sub/small.txt", []byte("hi"), 0o644))
	date := time.Date(2020, 5, 6, 7, 8, 9, 0, time.UTC)
	must(t, b.Chtimes("/move-test/a/big.wav", date, date))

	same := func(name string) {
		t.Helper()
		got, err := afero.ReadFile(b, name)
		must(t, err)
		if !bytes.Equal(got, data) {
			t.Fatalf("%s is damaged (%d bytes, want %d)", name, len(got), len(data))
		}
	}
	view := vfs.NewUserFs([]*vfs.Mount{{Name: "S", Fs: vfs.Sub(b, "/move-test"), Perm: vfs.PermRead | vfs.PermWrite | vfs.PermDelete}})
	must(t, view.Copy("/S/a/big.wav", "/S/a/copy.wav"))
	same("/move-test/a/copy.wav")

	must(t, view.Rename("/S/a/big.wav", "/S/b/big.wav"))
	same("/move-test/b/big.wav")
	fi, err := b.Stat("/move-test/b/big.wav")
	must(t, err)
	if !fi.ModTime().Equal(date) {
		t.Errorf("date changed to %v", fi.ModTime())
	}
	must(t, view.Rename("/S/a", "/S/b/a"))
	same("/move-test/b/a/copy.wav")
	if got, err := afero.ReadFile(b, "/move-test/b/a/sub/small.txt"); err != nil || string(got) != "hi" {
		t.Fatalf("small file: %q %v", got, err)
	}
	ents, err := vfs.ReadDir(b, "/move-test/b")
	must(t, err)
	if len(ents) != 2 {
		t.Fatalf("leftovers: %v", ents)
	}
}
