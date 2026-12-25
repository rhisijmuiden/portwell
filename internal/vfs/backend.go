package vfs

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
	"syscall"
	"time"

	"github.com/spf13/afero"
)

// Backend types.
const (
	TypeLocal = "local"
	TypeSMB   = "smb"
	TypeNFS   = "nfs"
	TypeFTP   = "ftp"
)

// Types lists the supported backend types.
var Types = []string{TypeLocal, TypeSMB, TypeNFS, TypeFTP}

// BackendConfig holds the settings of every backend type; each type uses
// the fields it needs.
type BackendConfig struct {
	// local: folder on this machine.
	Path string `json:"path,omitempty"`

	// smb, nfs, ftp: server address.
	Host string `json:"host,omitempty"`
	Port int    `json:"port,omitempty"`

	// smb: share name, account and domain.
	Share    string `json:"share,omitempty"`
	Domain   string `json:"domain,omitempty"`
	Username string `json:"username,omitempty"`
	Password string `json:"password,omitempty"` // sealed at rest

	// nfs: export path and the AUTH_SYS identity used for access.
	Export string `json:"export,omitempty"`
	UID    uint32 `json:"uid,omitempty"`
	GID    uint32 `json:"gid,omitempty"`

	// ftp: TLS mode (none, explicit, implicit), certificate check, pool size.
	TLS            string `json:"tls,omitempty"`
	SkipTLSVerify  bool   `json:"skipTlsVerify,omitempty"`
	MaxConnections int    `json:"maxConnections,omitempty"`

	// smb, nfs, ftp: folder on the server used as the root.
	Root string `json:"root,omitempty"`

	// DialControl can refuse a connection before it is made (see
	// net.Dialer.Control). It is set for servers that ordinary users enter
	// themselves, and is never stored.
	DialControl func(network, address string, c syscall.RawConn) error `json:"-"`
}

// SecretFields are sealed in the database and masked in the API.
var SecretFields = []string{"password"}

// Backend is an opened storage backend.
type Backend interface {
	afero.Fs
	io.Closer
}

// Freer is implemented by backends that know their free space.
type Freer interface {
	Free() (free, total int64, err error)
}

// Validate checks the required fields for a type.
func (c BackendConfig) Validate(typ string) error {
	switch typ {
	case TypeLocal:
		if strings.TrimSpace(c.Path) == "" {
			return errors.New("path is required")
		}
	case TypeSMB:
		if c.Host == "" || c.Share == "" {
			return errors.New("host and share are required")
		}
	case TypeNFS:
		if c.Host == "" || c.Export == "" {
			return errors.New("host and export are required")
		}
	case TypeFTP:
		if c.Host == "" {
			return errors.New("host is required")
		}
		switch c.TLS {
		case "", "none", "explicit", "implicit":
		default:
			return errors.New("tls must be none, explicit or implicit")
		}
	default:
		return fmt.Errorf("unknown storage type %q", typ)
	}
	return nil
}

// Open connects to a backend.
func Open(typ string, c BackendConfig) (Backend, error) {
	if err := c.Validate(typ); err != nil {
		return nil, err
	}
	var (
		b   Backend
		err error
	)
	switch typ {
	case TypeLocal:
		return newLocal(c.Path)
	case TypeSMB:
		b, err = newSMB(c)
	case TypeNFS:
		b, err = newNFS(c)
	case TypeFTP:
		b, err = newFTP(c)
	}
	if err != nil {
		return nil, err
	}
	if c.Root != "" && Clean(c.Root) != "/" {
		return &rootedBackend{Fs: Sub(b, c.Root), closer: b, inner: b}, nil
	}
	return b, nil
}

type rootedBackend struct {
	afero.Fs
	closer io.Closer
	inner  Backend
}

func (r *rootedBackend) Close() error { return r.closer.Close() }

func (r *rootedBackend) Free() (int64, int64, error) {
	if f, ok := r.inner.(Freer); ok {
		return f.Free()
	}
	return 0, 0, errors.ErrUnsupported
}

// Identity names the system behind a backend and the folder of it that is
// the root. Two backends with the same id reach the same files, and a
// backend whose id changed reaches other files than before. Passwords are
// not part of it.
func Identity(typ string, c BackendConfig) (id, root string) {
	host := strings.ToLower(strings.TrimSpace(c.Host))
	root = Clean(c.Root)
	switch typ {
	case TypeLocal:
		return typ, Clean(strings.ReplaceAll(c.Path, `\`, "/"))
	case TypeSMB:
		return fmt.Sprintf("%s|%s|%d|%s", typ, host, c.Port, strings.ToLower(strings.Trim(c.Share, `/\`))), root
	case TypeNFS:
		return fmt.Sprintf("%s|%s|%d|%s", typ, host, c.Port, c.Export), root
	}
	// Every account sees files of its own.
	return fmt.Sprintf("%s|%s|%d|%s", typ, host, c.Port, c.Username), root
}

// TestResult describes a connection test.
type TestResult struct {
	OK        bool          `json:"ok"`
	Entries   int           `json:"entries"`
	Writable  bool          `json:"writable"`
	FreeBytes int64         `json:"freeBytes,omitempty"`
	Total     int64         `json:"totalBytes,omitempty"`
	Latency   time.Duration `json:"latencyMs"`
	Error     string        `json:"error,omitempty"`
}

// Test connects, lists the root and checks write access with a temp file.
func Test(ctx context.Context, typ string, c BackendConfig) TestResult {
	start := time.Now()
	done := make(chan TestResult, 1)
	go func() {
		var r TestResult
		b, err := Open(typ, c)
		if err != nil {
			r.Error = err.Error()
			done <- r
			return
		}
		defer b.Close()
		fis, err := ReadDir(b, "/")
		if err != nil {
			r.Error = err.Error()
			done <- r
			return
		}
		r.OK, r.Entries = true, len(fis)
		probe := fmt.Sprintf("/.portwell-test-%d", time.Now().UnixNano())
		if f, err := b.OpenFile(probe, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0o644); err == nil {
			_, werr := f.Write([]byte("portwell"))
			cerr := f.Close()
			r.Writable = werr == nil && cerr == nil
			_ = b.Remove(probe)
		}
		if fr, ok := b.(Freer); ok {
			r.FreeBytes, r.Total, _ = fr.Free()
		}
		done <- r
	}()
	select {
	case r := <-done:
		r.Latency = time.Since(start) / time.Millisecond
		return r
	case <-ctx.Done():
		return TestResult{Error: "timed out", Latency: time.Since(start) / time.Millisecond}
	}
}
