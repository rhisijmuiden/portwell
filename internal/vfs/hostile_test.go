package vfs

import (
	"bufio"
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"testing/iotest"
	"time"
)

// hostileFTP is an FTP server that answers with whatever the test wants.
// answer returns the replies to a command; data is sent on the data
// connection of LIST, MLSD and RETR.
func hostileFTP(t *testing.T, answer func(cmd string) string, data func(w io.Writer)) int {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ln.Close() })
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			go func() {
				defer c.Close()
				dl, err := net.Listen("tcp", "127.0.0.1:0")
				if err != nil {
					return
				}
				defer dl.Close()
				fmt.Fprint(c, "220 hi\r\n")
				sc := bufio.NewScanner(c)
				for sc.Scan() {
					cmd, _, _ := strings.Cut(sc.Text(), " ")
					if a := answer(cmd); a != "" {
						fmt.Fprint(c, a)
						continue
					}
					switch cmd {
					case "USER":
						fmt.Fprint(c, "331 pw\r\n")
					case "PASS":
						fmt.Fprint(c, "230 ok\r\n")
					case "FEAT":
						fmt.Fprint(c, "500 no\r\n")
					case "EPSV":
						fmt.Fprintf(c, "229 ok (|||%d|)\r\n", dl.Addr().(*net.TCPAddr).Port)
					case "LIST", "RETR":
						fmt.Fprint(c, "150 ok\r\n")
						d, err := dl.Accept()
						if err != nil {
							return
						}
						data(d)
						d.Close()
						fmt.Fprint(c, "226 done\r\n")
					default:
						fmt.Fprint(c, "200 ok\r\n")
					}
				}
			}()
		}
	}()
	return ln.Addr().(*net.TCPAddr).Port
}

func within(t *testing.T, d time.Duration, what string, fn func()) {
	t.Helper()
	done := make(chan struct{})
	go func() { defer close(done); fn() }()
	select {
	case <-done:
	case <-time.After(d):
		t.Fatalf("%s took more than %s", what, d)
	}
}

func none(string) string { return "" }

func endless(line string) func(io.Writer) {
	return func(w io.Writer) {
		b := []byte(strings.Repeat(line, 1000))
		for {
			if _, err := w.Write(b); err != nil {
				return
			}
		}
	}
}

func TestFTPServerThatMakesNoSense(t *testing.T) {
	t.Parallel()
	port := hostileFTP(t, func(cmd string) string {
		switch cmd {
		case "EPSV":
			return "500 no\r\n"
		case "PASV":
			return "227 )(\r\n"
		}
		return ""
	}, nil)
	b, err := Open(TypeFTP, BackendConfig{Host: "127.0.0.1", Port: port, MaxConnections: 2})
	if err != nil {
		t.Fatal(err)
	}
	defer b.Close()
	within(t, 20*time.Second, "using it", func() {
		// More often than there are connections: each one is given back.
		for range 4 {
			if _, err := ReadDir(b, "/"); !errors.Is(err, errFTPReply) {
				t.Errorf("listing: %v", err)
			}
			f := &ftpFile{fs: b.(*ftpFs), name: "/x", size: 5}
			if _, err := f.Read(make([]byte, 5)); err == nil {
				t.Error("reading worked")
			}
			f = &ftpFile{fs: f.fs, name: "/x", write: true}
			_, _ = f.Write([]byte("hello"))
			if err := f.Close(); err == nil {
				t.Error("writing worked")
			}
		}
	})
}

func TestFTPEndlessListing(t *testing.T) {
	t.Parallel()
	port := hostileFTP(t, none, endless("-rw-r--r-- 1 u g 1 Jan 1 2020 file\r\n"))
	b, err := Open(TypeFTP, BackendConfig{Host: "127.0.0.1", Port: port, MaxListing: 20_000})
	if err != nil {
		t.Fatal(err)
	}
	defer b.Close()
	within(t, 30*time.Second, "the listing", func() {
		if _, err := ReadDir(b, "/"); !errors.Is(err, errListing) {
			t.Errorf("listing: %v", err)
		}
	})
}

func TestFTPEndlessReply(t *testing.T) {
	t.Parallel()
	port := hostileFTP(t, func(cmd string) string {
		if cmd == "FEAT" {
			return "211-Features\r\n" + strings.Repeat(" X\r\n", 1<<20)
		}
		return ""
	}, nil)
	within(t, 30*time.Second, "connecting", func() {
		if _, err := Open(TypeFTP, BackendConfig{Host: "127.0.0.1", Port: port}); !errors.Is(err, errReplySize) {
			t.Errorf("connect: %v", err)
		}
	})
}

// Close ends what is still going on, so a timeout frees everything.
func TestFTPCloseStopsTransfers(t *testing.T) {
	t.Parallel()
	started := make(chan struct{})
	port := hostileFTP(t, none, func(w io.Writer) {
		close(started)
		_, _ = w.Write([]byte("-rw-r--r-- 1 u g 1 Jan 1 2020 file\r\n"))
		time.Sleep(time.Minute)
	})
	b, err := Open(TypeFTP, BackendConfig{Host: "127.0.0.1", Port: port})
	if err != nil {
		t.Fatal(err)
	}
	go func() { <-started; time.Sleep(50 * time.Millisecond); b.Close() }()
	within(t, 10*time.Second, "closing", func() {
		if _, err := ReadDir(b, "/"); err == nil {
			t.Error("the listing worked")
		}
	})
}

func TestSFTPListingLimit(t *testing.T) {
	t.Parallel()
	if runtime.GOOS == "windows" {
		t.Skip("the test server uses POSIX paths")
	}
	port, key, _ := sshServer(t)
	dir := t.TempDir()
	for _, d := range []string{"small", "large"} {
		os.Mkdir(filepath.Join(dir, d), 0o755)
	}
	for i := range 300 {
		os.WriteFile(filepath.Join(dir, "large", fmt.Sprint("file", i)), nil, 0o600)
		if i < 200 {
			os.WriteFile(filepath.Join(dir, "small", fmt.Sprint("file", i)), nil, 0o600)
		}
	}
	b, err := Open(TypeSFTP, BackendConfig{Host: "127.0.0.1", Port: port, Username: "u", Password: "pw", HostKey: key, Root: dir, MaxListing: 250})
	if err != nil {
		t.Fatal(err)
	}
	defer b.Close()
	for range 3 {
		if fis, err := ReadDir(b, "/small"); err != nil || len(fis) != 200 {
			t.Fatalf("small folder: %d, %v", len(fis), err)
		}
	}
	if _, err := ReadDir(b, "/large"); !errors.Is(err, errListing) {
		t.Fatalf("large folder: %v", err)
	}
	if fis, err := ReadDir(b, "/small"); err != nil || len(fis) != 200 {
		t.Fatalf("after the refusal: %d, %v", len(fis), err)
	}
}

// The meter follows packets however they are cut up.
func TestSFTPMeter(t *testing.T) {
	packet := func(typ byte, body []byte) []byte {
		b := binary.BigEndian.AppendUint32(nil, uint32(len(body)+1))
		return append(append(b, typ), body...)
	}
	name := func(n uint32) []byte {
		return packet(sftpName, append(binary.BigEndian.AppendUint32([]byte{0, 0, 0, 1}, n), "names and attributes"...))
	}
	stream := bytes.Join([][]byte{packet(2, []byte{0, 0, 0, 3}), packet(103, nil), name(3), packet(103, bytes.Repeat([]byte{sftpName}, 1000)), packet(101, []byte{1}), name(4)}, nil)
	for i, wrap := range []func(io.Reader) io.Reader{iotest.OneByteReader, iotest.HalfReader, func(r io.Reader) io.Reader { return r }} {
		for limit, want := range map[int]error{7: nil, 6: errListing} {
			m := &sftpMeter{r: wrap(bytes.NewReader(stream))}
			var got []byte
			err := m.list(limit, func() (err error) { got, err = io.ReadAll(m); return err })
			if !errors.Is(err, want) || (want == nil && !bytes.Equal(got, stream)) {
				t.Errorf("reader %d, limit %d: %d bytes, %v", i, limit, len(got), err)
			}
		}
	}
}

func TestFTPReadDirLinks(t *testing.T) {
	t.Parallel()
	port := hostileFTP(t, none, func(w io.Writer) {
		fmt.Fprint(w, "lrwxrwxrwx 1 u g 1 Jan 1 2020 current -> /app\r\n-rw-r--r-- 1 u g 1 Jan 1 2020 file\r\n")
	})
	b, err := Open(TypeFTP, BackendConfig{Host: "127.0.0.1", Port: port, Root: "/x"})
	if err != nil {
		t.Fatal(err)
	}
	defer b.Close()
	fis, err := ReadDirLinks(b, "/")
	if err != nil || len(fis) != 2 || fis[0].Mode()&fs.ModeSymlink == 0 || !fis[1].Mode().IsRegular() {
		t.Fatalf("%v %v", fis, err)
	}
}
