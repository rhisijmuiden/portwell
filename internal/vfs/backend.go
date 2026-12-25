package vfs

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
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
	TypeSFTP  = "sftp"

	TypeOneDrive = "onedrive" // OneDrive for Business and SharePoint
	TypeS3       = "s3"       // Amazon S3 and compatible services
	TypeAzure    = "azure"    // Azure Blob Storage
	TypeGDrive   = "gdrive"
	TypeDropbox  = "dropbox"
	TypeWebDAV   = "webdav" // Nextcloud, ownCloud and others
)

// Types lists the supported backend types.
var Types = []string{TypeLocal, TypeSMB, TypeNFS, TypeFTP, TypeSFTP, TypeOneDrive, TypeS3, TypeAzure, TypeGDrive, TypeDropbox, TypeWebDAV}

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

	// sftp: private key instead of (or next to) a password, and the pinned
	// fingerprint of the server's host key.
	PrivateKey    string `json:"privateKey,omitempty"`    // sealed at rest
	KeyPassphrase string `json:"keyPassphrase,omitempty"` // sealed at rest
	HostKey       string `json:"hostKey,omitempty"`

	CloudConfig

	// everything but local: folder on the server used as the root.
	Root string `json:"root,omitempty"`

	// DialControl can refuse a connection before it is made (see
	// net.Dialer.Control). It is set for servers that ordinary users enter
	// themselves, and is never stored.
	DialControl func(network, address string, c syscall.RawConn) error `json:"-"`

	// MaxListing is the most entries read from one folder of an FTP or SFTP
	// server (0 = a high default for FTP, no limit for SFTP). It keeps a hostile server from filling
	// the memory, and is never stored.
	MaxListing int `json:"-"`

	// id is the id of the storage backend (empty for a connection test).
	id string
}

func (c BackendConfig) maxListing() int {
	if c.MaxListing > 0 {
		return c.MaxListing
	}
	return defaultMaxListing
}

// CloudConfig holds the settings of the cloud types.
type CloudConfig struct {
	// onedrive: the drive of a user (driveUser) or a document library of a
	// SharePoint site, reached with an Entra ID app registration.
	DriveKind string `json:"driveKind,omitempty"` // user, site
	DriveUser string `json:"driveUser,omitempty"`
	SiteURL   string `json:"siteUrl,omitempty"`
	Library   string `json:"library,omitempty"`
	// UseSSO takes the app registration from the sign-in settings.
	UseSSO       bool   `json:"useSso,omitempty"`
	TenantID     string `json:"tenantId,omitempty"`
	ClientID     string `json:"clientId,omitempty"`
	ClientSecret string `json:"clientSecret,omitempty"` // sealed at rest

	// s3 (secretKey is also the account key for azure).
	Provider  string `json:"provider,omitempty"`
	Endpoint  string `json:"endpoint,omitempty"`
	Region    string `json:"region,omitempty"`
	Bucket    string `json:"bucket,omitempty"`
	AccessKey string `json:"accessKey,omitempty"`
	SecretKey string `json:"secretKey,omitempty"` // sealed at rest

	// azure
	Account   string `json:"account,omitempty"`
	Container string `json:"container,omitempty"`

	// gdrive: service account key (JSON) and what it opens.
	ServiceAccount string `json:"serviceAccount,omitempty"` // sealed at rest
	SharedDrive    string `json:"sharedDrive,omitempty"`
	Impersonate    string `json:"impersonate,omitempty"`
	FolderID       string `json:"folderId,omitempty"`

	// dropbox
	AppKey    string `json:"appKey,omitempty"`
	AppSecret string `json:"appSecret,omitempty"` // sealed at rest
	Token     string `json:"token,omitempty"`     // sealed at rest
	TeamSpace bool   `json:"teamSpace,omitempty"`

	// webdav
	URL    string `json:"url,omitempty"`
	Vendor string `json:"vendor,omitempty"`
}

// Secrets returns the fields that are sealed in the database and masked in
// the API.
func (c *BackendConfig) Secrets() []*string {
	return []*string{&c.Password, &c.PrivateKey, &c.KeyPassphrase, &c.ClientSecret, &c.SecretKey, &c.ServiceAccount, &c.AppSecret, &c.Token}
}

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
	case TypeSFTP:
		if c.Host == "" || c.Username == "" {
			return errors.New("host and user name are required")
		}
		if c.Password == "" && c.PrivateKey == "" {
			return errors.New("enter a password or a private key")
		}
	default:
		if IsCloud(typ) {
			return c.validateCloud(typ)
		}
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
	case TypeSFTP:
		b, err = newSFTP(c)
	default:
		return newCloud(typ, c) // applies the root itself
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

// ReadDirLinks implements LinkLister.
func (r *rootedBackend) ReadDirLinks(n string) ([]fs.FileInfo, error) { return ReadDirLinks(r.Fs, n) }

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
	case TypeSFTP:
		// Accounts of one server see the same files, unless they are locked
		// into a folder of their own; the probe file settles that.
		port := c.Port
		if port == 0 {
			port = 22
		}
		return fmt.Sprintf("%s|%s|%d|%s", typ, host, port, c.Username), root
	}
	if IsCloud(typ) {
		c.Root = ""
		return cloudPlace(typ, c), root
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
	// WriteError tells why a cloud provider refused a test file.
	WriteError string `json:"writeError,omitempty"`
	// HostKeyUnknown and HostKey ask to trust an SSH server.
	HostKeyUnknown bool   `json:"hostKeyUnknown,omitempty"`
	HostKey        string `json:"hostKey,omitempty"`
}

// Test connects, lists the root and checks write access with a temp file.
func Test(ctx context.Context, typ string, c BackendConfig) TestResult {
	start := time.Now()
	done := make(chan TestResult, 1)
	go func() {
		var r TestResult
		if IsCloud(typ) {
			done <- testCloud(ctx, typ, c)
			return
		}
		b, err := Open(typ, c)
		if err != nil {
			r.Error = err.Error()
			var hk *HostKeyError
			if errors.As(err, &hk) {
				r.HostKeyUnknown, r.HostKey = true, hk.Got
			}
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

// IsSignInError reports that a server was reached but refused the account.
func IsSignInError(err error) bool {
	if err == nil {
		return false
	}
	return ftpCode(err) == 530 || strings.Contains(err.Error(), "ssh: unable to authenticate")
}
