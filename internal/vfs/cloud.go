package vfs

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"net/mail"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"crypto/sha256"
	"encoding/hex"

	_ "github.com/rclone/rclone/backend/azureblob" // storage providers
	_ "github.com/rclone/rclone/backend/drive"
	_ "github.com/rclone/rclone/backend/dropbox"
	_ "github.com/rclone/rclone/backend/local" // for the upload cache
	_ "github.com/rclone/rclone/backend/onedrive"
	_ "github.com/rclone/rclone/backend/s3"
	_ "github.com/rclone/rclone/backend/webdav"
	rfs "github.com/rclone/rclone/fs"
	rconfig "github.com/rclone/rclone/fs/config"
	"github.com/rclone/rclone/fs/config/configmap"
	"github.com/rclone/rclone/fs/config/obscure"
	"github.com/rclone/rclone/fs/object"
	"github.com/rclone/rclone/fs/rc"
	rvfs "github.com/rclone/rclone/vfs"
	"github.com/rclone/rclone/vfs/vfscache/writeback"
	"github.com/rclone/rclone/vfs/vfscommon"
	"github.com/spf13/afero"
)

// Cloud storage uses the providers of rclone (as a library). Files that are
// written land in a cache folder on this server first and are uploaded in
// the background: providers such as OneDrive need the size before the first
// byte, and FTP clients do not wait for a slow upload after the last one.
// The queue survives restarts.

// cloudTypes maps a storage type to its rclone provider.
var cloudTypes = map[string]string{
	TypeOneDrive: "onedrive",
	TypeS3:       "s3",
	TypeAzure:    "azureblob",
	TypeGDrive:   "drive",
	TypeDropbox:  "dropbox",
	TypeWebDAV:   "webdav",
}

// IsCloud reports whether a type uploads in the background.
func IsCloud(typ string) bool { return cloudTypes[typ] != "" }

// S3Providers lists the S3 services with their own settings.
var S3Providers = []string{"AWS", "Cloudflare", "Wasabi", "Backblaze", "DigitalOcean", "Scaleway", "Minio", "Other"}

// SetupCloud sets the folder for files that wait for their upload, and the
// log that upload problems go to.
func SetupCloud(dir string, log *slog.Logger) error {
	rfs.SetLogger(log.Handler())
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	return rconfig.SetCacheDir(dir)
}

func httpURL(s string) bool {
	u, err := url.Parse(s)
	return err == nil && (u.Scheme == "https" || u.Scheme == "http") && u.Host != "" && u.User == nil
}

func (c BackendConfig) validateCloud(typ string) error {
	switch typ {
	case TypeOneDrive:
		switch c.DriveKind {
		case "user":
			if a, err := mail.ParseAddress(c.DriveUser); err != nil || a.Address != c.DriveUser {
				return errors.New("enter the sign-in address of the OneDrive user")
			}
		case "site":
			if u, err := url.Parse(c.SiteURL); err != nil || u.Scheme != "https" || u.Host == "" {
				return errors.New("enter the address of the SharePoint site, for example https://contoso.sharepoint.com/sites/sales")
			}
		default:
			return errors.New("choose the OneDrive of a user or a SharePoint site")
		}
		if !c.UseSSO && (!guid(c.TenantID) || !guid(c.ClientID) || c.ClientSecret == "") {
			return errors.New("enter the tenant ID, client ID and client secret of the app registration")
		}
	case TypeS3:
		if !slices.Contains(S3Providers, c.Provider) {
			return errors.New("choose the S3 provider")
		}
		if c.Bucket == "" || strings.ContainsAny(c.Bucket, "/\\") {
			return errors.New("enter the name of the bucket")
		}
		if c.AccessKey == "" || c.SecretKey == "" {
			return errors.New("access key and secret key are required")
		}
		if c.Provider != "AWS" && c.Endpoint == "" {
			return errors.New("enter the endpoint of the S3 service")
		}
		if strings.Contains(c.Endpoint, "://") && !httpURL(c.Endpoint) {
			return errors.New("the endpoint must be a http or https address")
		}
	case TypeAzure:
		if c.Account == "" || c.SecretKey == "" || c.Container == "" || strings.ContainsAny(c.Container, "/\\") {
			return errors.New("storage account, access key and container are required")
		}
		if strings.ContainsAny(c.Account, "/.:@?#") {
			return errors.New("enter only the name of the storage account")
		}
	case TypeGDrive:
		var k struct {
			Type  string `json:"type"`
			Email string `json:"client_email"`
			Key   string `json:"private_key"`
		}
		if json.Unmarshal([]byte(c.ServiceAccount), &k) != nil || k.Type != "service_account" || k.Email == "" || k.Key == "" {
			return errors.New("paste the JSON key of a Google service account")
		}
		if c.SharedDrive == "" && c.Impersonate == "" && c.FolderID == "" {
			return errors.New("enter a shared drive, a user or a folder that is shared with the service account")
		}
	case TypeDropbox:
		if c.AppKey == "" || c.AppSecret == "" {
			return errors.New("app key and app secret are required")
		}
		if c.Token == "" {
			return errors.New("connect the Dropbox account first")
		}
	case TypeWebDAV:
		if !httpURL(c.URL) {
			return errors.New("enter the WebDAV address, starting with https://")
		}
		switch c.Vendor {
		case "nextcloud", "owncloud", "other":
		default:
			return errors.New("vendor must be nextcloud, owncloud or other")
		}
	}
	return nil
}

func guid(s string) bool {
	if len(s) != 36 {
		return false
	}
	for i, r := range s {
		if i == 8 || i == 13 || i == 18 || i == 23 {
			if r != '-' {
				return false
			}
		} else if !strings.ContainsRune("0123456789abcdefABCDEF", r) {
			return false
		}
	}
	return true
}

// cloudPlace identifies where files go. Uploads that still wait belong to
// one place, so it is part of the name of the cache folder; credentials are
// not, so waiting uploads continue after a key was replaced.
func cloudPlace(typ string, c BackendConfig) string {
	var v []string
	switch typ {
	case TypeOneDrive:
		v = []string{c.DriveKind, c.DriveUser, c.SiteURL, c.Library}
	case TypeS3:
		v = []string{c.Provider, c.Endpoint, c.Region, c.Bucket}
	case TypeAzure:
		v = []string{c.Account, c.Container}
	case TypeGDrive:
		v = []string{c.SharedDrive, c.Impersonate, c.FolderID}
	case TypeDropbox:
		var tok struct {
			Account string `json:"account_id"`
		}
		_ = json.Unmarshal([]byte(c.Token), &tok)
		v = []string{c.AppKey, tok.Account, strconv.FormatBool(c.TeamSpace)}
	case TypeWebDAV:
		v = []string{c.URL, c.Username}
	}
	return strings.Join(append(v, typ, Clean(c.Root)), "\n")
}

func cloudName(typ string, c BackendConfig) string {
	sum := sha256.Sum256([]byte(cloudPlace(typ, c)))
	return "pw-" + c.id + "-" + hex.EncodeToString(sum[:6])
}

// optionDefaults gives rclone the default of every option that is not set.
// Unlike rclone itself it does not read environment variables or a
// configuration file.
type optionDefaults struct{ o rfs.Options }

func (d optionDefaults) Get(key string) (string, bool) {
	if o := d.o.Get(key); o != nil {
		return o.String(), true
	}
	return "", false
}

// cloudOptions translates settings to the options of an rclone provider and
// the path of the start folder. OneDrive also needs its drive looked up.
func cloudOptions(typ string, c BackendConfig) (o configmap.Simple, root string, err error) {
	root = strings.TrimPrefix(Clean(c.Root), "/")
	o = configmap.Simple{}
	switch typ {
	case TypeOneDrive:
		o["client_credentials"], o["tenant"] = "true", c.TenantID
		o["client_id"], o["client_secret"] = c.ClientID, c.ClientSecret
	case TypeS3:
		o["provider"] = c.Provider
		if c.Provider == "Backblaze" {
			o["provider"] = "Other"
		}
		o["access_key_id"], o["secret_access_key"] = c.AccessKey, c.SecretKey
		o["region"], o["endpoint"] = c.Region, c.Endpoint
		if c.Provider == "Cloudflare" && c.Region == "" {
			o["region"] = "auto"
		}
		o["no_check_bucket"], o["directory_markers"] = "true", "true"
		root = path.Join(c.Bucket, root)
	case TypeAzure:
		o["account"], o["key"] = c.Account, c.SecretKey
		o["no_check_container"], o["directory_markers"] = "true", "true"
		root = path.Join(c.Container, root)
	case TypeGDrive:
		o["scope"], o["service_account_credentials"] = "drive", c.ServiceAccount
		o["team_drive"], o["impersonate"], o["root_folder_id"] = c.SharedDrive, c.Impersonate, c.FolderID
		o["skip_gdocs"] = "true" // Google documents have no size and no file content
	case TypeDropbox:
		o["client_id"], o["client_secret"], o["token"] = c.AppKey, c.AppSecret, c.Token
		if c.TeamSpace {
			root = "/" + root
		}
	case TypeWebDAV:
		o["url"], o["vendor"], o["user"] = c.URL, c.Vendor, c.Username
		if c.Password != "" {
			if o["pass"], err = obscure.Obscure(c.Password); err != nil {
				return nil, "", err
			}
		}
	}
	return o, root, nil
}

// openRemote connects to a provider.
func openRemote(ctx context.Context, name, typ string, c BackendConfig) (rfs.Fs, context.Context, error) {
	if err := c.validateCloud(typ); err != nil {
		return nil, nil, err
	}
	ctx, ci := rfs.AddConfig(ctx)
	ci.UserAgent = "Portwell"
	// RCLONE_* variables of the server can set these; they would weaken TLS
	// or write credentials to the log.
	ci.InsecureSkipVerify, ci.Dump, ci.LogLevel = false, 0, rfs.LogLevelNotice
	ci.ConnectTimeout = rfs.Duration(15 * time.Second)
	// S3 keeps the time a client set only in the metadata of each object;
	// reading it takes a request per file in a listing.
	ci.UseServerModTime = typ == TypeS3
	o, root, err := cloudOptions(typ, c)
	if err != nil {
		return nil, nil, err
	}
	if typ == TypeOneDrive {
		if o["drive_id"], o["drive_type"], err = findDrive(ctx, c); err != nil {
			return nil, nil, err
		}
	}
	reg, err := rfs.Find(cloudTypes[typ])
	if err != nil {
		return nil, nil, err
	}
	m := configmap.New().AddGetter(o, configmap.PriorityNormal).AddGetter(optionDefaults{reg.Options}, configmap.PriorityDefault)
	f, err := reg.NewFs(ctx, name, root, m)
	if errors.Is(err, rfs.ErrorIsFile) {
		return nil, nil, errors.New("the start folder is a file")
	} else if err != nil {
		return nil, nil, err
	}
	return f, ctx, nil
}

// checkRoot lists the start folder, and creates it when it is missing and
// is not the bucket or drive itself.
func checkRoot(ctx context.Context, f rfs.Fs, c BackendConfig) (int, error) {
	es, err := f.List(ctx, "")
	if errors.Is(err, rfs.ErrorDirNotFound) && Clean(c.Root) != "/" {
		if err = f.Mkdir(ctx, ""); err == nil {
			es, err = f.List(ctx, "")
		}
	}
	if errors.Is(err, rfs.ErrorDirNotFound) {
		return 0, errors.New("the bucket, container or drive was not found")
	}
	return len(es), err
}

// probeWrite uploads and removes a small file, to know whether the account
// may write before a user's file is accepted.
func probeWrite(ctx context.Context, f rfs.Fs) error {
	data := []byte("portwell")
	name := strings.TrimPrefix(ReservedDir, "/") + "/write-test"
	src := object.NewStaticObjectInfo(name, time.Now(), int64(len(data)), true, nil, f)
	o, err := f.Put(ctx, bytes.NewReader(data), src)
	if err != nil {
		return err
	}
	_ = o.Remove(ctx) // some accounts may write but not delete
	return nil
}

func testCloud(ctx context.Context, typ string, c BackendConfig) TestResult {
	var r TestResult
	c.id = "test"
	f, ctx, err := openRemote(ctx, cloudName(typ, c), typ, c)
	if err != nil {
		r.Error = err.Error()
		return r
	}
	n, err := checkRoot(ctx, f, c)
	if err != nil {
		r.Error = err.Error()
		return r
	}
	r.OK, r.Entries = true, n
	if err := probeWrite(ctx, f); err != nil {
		r.WriteError = err.Error()
	} else {
		r.Writable = true
	}
	r.FreeBytes, r.Total, _ = about(ctx, f)
	return r
}

func about(ctx context.Context, f rfs.Fs) (free, total int64, err error) {
	do := f.Features().About
	if do == nil {
		return 0, 0, errUnsupported
	}
	u, err := do(ctx)
	if err != nil {
		return 0, 0, err
	}
	if u.Free == nil || u.Total == nil {
		return 0, 0, errUnsupported
	}
	return *u.Free, *u.Total, nil
}

// cloudFs is an opened cloud backend.
type cloudFs struct {
	typ  string
	f    rfs.Fs
	v    *rvfs.VFS
	ctx  context.Context
	stop context.CancelFunc
	once sync.Once
	// closing is set when Close stops waiting: what is written to files
	// that are still open then may never be uploaded.
	closing atomic.Bool

	probeMu  sync.Mutex
	probed   time.Time
	probeErr error

	spaceMu     sync.Mutex
	spaceAt     time.Time
	free, total int64
	spaceErr    error
}

const (
	// cloudListTime is how long a listing is kept, so changes made outside
	// Portwell show up within a minute.
	cloudListTime = time.Minute
	// cloudWriteBack leaves clients time to set the modification time (and
	// editors to save twice) before the upload starts.
	cloudWriteBack = 2 * time.Second
	// failingTries is after how many attempts an upload counts as failing.
	failingTries = 3
)

func newCloud(typ string, c BackendConfig) (*cloudFs, error) {
	if c.id == "" {
		c.id = "x" + strconv.FormatInt(time.Now().UnixNano(), 36)
	}
	ctx, stop := context.WithCancel(context.Background())
	f, ctx, err := openRemote(ctx, cloudName(typ, c), typ, c)
	if err == nil {
		_, err = checkRoot(ctx, f, c)
	}
	if err != nil {
		stop()
		return nil, err
	}
	o := vfscommon.Opt
	o.CacheMode = vfscommon.CacheModeWrites
	o.CacheMaxAge = rfs.Duration(10 * time.Minute)
	o.CacheMinFreeSpace = 1 * rfs.Gibi
	o.DirCacheTime = rfs.Duration(cloudListTime)
	o.PollInterval = rfs.Duration(30 * time.Second)
	o.WriteBack = rfs.Duration(cloudWriteBack)
	o.CaseInsensitive = f.Features().CaseInsensitive
	o.Umask, o.DirPerms, o.FilePerms = 0, 0o755, 0o644
	v := rvfs.New(ctx, f, &o)
	if v.Opt.CacheMode != vfscommon.CacheModeWrites {
		v.Shutdown()
		stop()
		return nil, errors.New("the folder for waiting uploads cannot be used; see the server log")
	}
	return &cloudFs{typ: typ, f: f, v: v, ctx: ctx, stop: stop}, nil
}

func (b *cloudFs) Name() string { return b.typ }

// Close stops the uploads; what is left continues when it is opened again.
func (b *cloudFs) Close() error {
	b.once.Do(func() {
		// Not WaitForWriters: it dumps the whole cache in the log, which
		// races with a running upload.
		for end := time.Now().Add(5 * time.Second); b.v.Busy() && time.Now().Before(end); {
			time.Sleep(50 * time.Millisecond)
		}
		b.closing.Store(true)
		b.v.Shutdown()
		b.stop()
	})
	return nil
}

// Traits implements Traiter.
func (b *cloudFs) Traits() Traits {
	bucket := b.typ == TypeS3 || b.typ == TypeAzure
	return Traits{
		AtomicWrite: true, WriteBack: true, NoEmptyDirs: bucket,
		NoModTimes:      b.typ == TypeS3 || b.f.Precision() == rfs.ModTimeNotSupported,
		CoarseTimes:     b.f.Precision() >= time.Second,
		CaseInsensitive: b.f.Features().CaseInsensitive,
	}
}

var urlInError = regexp.MustCompile(`"?https?://[^\s"]+"?`)

// plainError hides web addresses in what a provider answered: users see
// these errors, and an address can hold a tenant, a bucket or a signature.
type plainError struct{ error }

func (e plainError) Error() string { return urlInError.ReplaceAllString(e.error.Error(), "(address)") }
func (e plainError) Unwrap() error { return e.error }

func cloudErr(op, name string, err error) error {
	switch {
	case err == nil:
		return nil
	case errors.Is(err, rfs.ErrorObjectNotFound), errors.Is(err, rfs.ErrorDirNotFound):
		err = fs.ErrNotExist
	case errors.Is(err, rfs.ErrorPermissionDenied):
		err = fs.ErrPermission
	}
	var pe *fs.PathError
	if errors.As(err, &pe) {
		return plainError{err}
	}
	return &fs.PathError{Op: op, Path: name, Err: plainError{err}}
}

func nodeInfo(n fs.FileInfo) fs.FileInfo {
	i := &info{name: n.Name(), size: n.Size(), mtime: n.ModTime(), mode: n.Mode().Perm()}
	if n.IsDir() {
		i.mode, i.size = fs.ModeDir|i.mode, 0
	}
	return i
}

func (b *cloudFs) Stat(name string) (fs.FileInfo, error) {
	p := Clean(name)
	if p == "/" {
		return dirInfo("/", time.Time{}), nil
	}
	n, err := b.v.Stat(p)
	if err != nil {
		return nil, cloudErr("stat", name, err)
	}
	return nodeInfo(n), nil
}

func (b *cloudFs) ReadDir(name string) ([]fs.FileInfo, error) {
	p := Clean(name)
	fis, err := b.v.ReadDir(p)
	if err != nil {
		return nil, cloudErr("readdir", name, err)
	}
	if len(fis) == 0 {
		// The library shows a folder that is gone as an empty one. That
		// difference matters: an empty bucket is not a deleted bucket.
		_, err := b.f.List(b.ctx, strings.TrimPrefix(p, "/"))
		if errors.Is(err, rfs.ErrorDirNotFound) {
			if p == "/" {
				return nil, &fs.PathError{Op: "readdir", Path: name, Err: errors.New("the start folder of this storage is gone")}
			}
			if b.typ != TypeS3 && b.typ != TypeAzure {
				return nil, errNotExist("readdir", name)
			}
		} else if err != nil {
			return nil, cloudErr("readdir", name, err)
		}
	}
	out := make([]fs.FileInfo, 0, len(fis))
	for _, fi := range fis {
		out = append(out, nodeInfo(fi))
	}
	return out, nil
}

// minCacheFree is kept free on the disk with the waiting uploads: it also
// holds the database, and a slow provider must not fill it.
var minCacheFree int64 = 1 << 30

// cacheRoom refuses writes when that disk is almost full.
func cacheRoom() error {
	free, _, err := (&localFs{dir: rconfig.GetCacheDir()}).Free()
	if err == nil && free < minCacheFree {
		return errors.New("the server has too little disk space for files that wait for their upload")
	}
	return nil
}

// writable refuses files the provider would not accept later.
func (b *cloudFs) writable() error {
	if err := cacheRoom(); err != nil {
		return err
	}
	b.probeMu.Lock()
	defer b.probeMu.Unlock()
	switch age := time.Since(b.probed); {
	case b.probed.IsZero():
	case b.probeErr != nil && age > 20*time.Second:
	case b.probeErr == nil && age > time.Minute && b.uploads().Failing > 0:
	default:
		return b.probeErr
	}
	ctx, cancel := context.WithTimeout(b.ctx, time.Minute)
	defer cancel()
	if err := probeWrite(ctx, b.f); err != nil {
		b.probeErr = fmt.Errorf("the storage provider does not accept files: %w", plainError{err})
	} else {
		b.probeErr = nil
	}
	b.probed = time.Now()
	return b.probeErr
}

func (b *cloudFs) Create(name string) (afero.File, error) {
	return b.OpenFile(name, os.O_RDWR|os.O_CREATE|os.O_TRUNC, 0o666)
}

func (b *cloudFs) Open(name string) (afero.File, error) { return b.OpenFile(name, os.O_RDONLY, 0) }

func (b *cloudFs) OpenFile(name string, flag int, perm os.FileMode) (afero.File, error) {
	p := Clean(name)
	if !isWrite(flag) {
		fi, err := b.Stat(p)
		if err != nil {
			return nil, err
		}
		if fi.IsDir() {
			list, err := b.ReadDir(p)
			if err != nil {
				return nil, err
			}
			return newDirFile(p, fi, list), nil
		}
	} else if err := b.writable(); err != nil {
		return nil, &fs.PathError{Op: "open", Path: name, Err: err}
	}
	h, err := b.v.OpenFile(p, flag, perm)
	if err != nil {
		return nil, cloudErr("open", name, err)
	}
	return &cloudFile{Handle: h, name: p, b: b, write: isWrite(flag)}, nil
}

func (b *cloudFs) Mkdir(name string, perm os.FileMode) error {
	if _, err := b.v.Stat(Clean(name)); err == nil {
		return &fs.PathError{Op: "mkdir", Path: name, Err: fs.ErrExist}
	}
	return cloudErr("mkdir", name, b.v.Mkdir(Clean(name), perm))
}

func (b *cloudFs) MkdirAll(name string, perm os.FileMode) error {
	return cloudErr("mkdir", name, b.v.MkdirAll(Clean(name), perm))
}

func (b *cloudFs) Remove(name string) error {
	return cloudErr("remove", name, b.v.Remove(Clean(name)))
}

func (b *cloudFs) RemoveAll(name string) error {
	p := Clean(name)
	if p == "/" {
		return errPerm("removeall", name)
	}
	n, err := b.v.Stat(p)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	} else if err != nil {
		return cloudErr("removeall", name, err)
	}
	// Object storage deletes file by file: for S3 a purge also destroys the
	// earlier versions in the bucket, and Azure only purges containers.
	bucket := b.typ == TypeS3 || b.typ == TypeAzure
	purge := b.f.Features().Purge
	if n.IsDir() && purge != nil && !bucket && !b.waiting(p) {
		if err := purge(b.ctx, strings.TrimPrefix(p, "/")); err != nil && !errors.Is(err, rfs.ErrorDirNotFound) {
			return cloudErr("removeall", name, err)
		}
		if root, err := b.v.Root(); err == nil {
			root.ForgetPath(strings.TrimPrefix(p, "/"), rfs.EntryDirectory)
		}
		return nil
	}
	return cloudErr("removeall", name, n.RemoveAll())
}

func (b *cloudFs) Rename(o, n string) error {
	if Clean(o) == Clean(n) {
		return nil
	}
	return cloudErr("rename", o, b.v.Rename(Clean(o), Clean(n)))
}

func (b *cloudFs) Chmod(string, os.FileMode) error { return nil }
func (b *cloudFs) Chown(string, int, int) error    { return nil }
func (b *cloudFs) Chtimes(name string, a, m time.Time) error {
	return cloudErr("chtimes", name, b.v.Chtimes(Clean(name), a, m))
}

func (b *cloudFs) Free() (int64, int64, error) {
	b.spaceMu.Lock()
	defer b.spaceMu.Unlock()
	if time.Since(b.spaceAt) > time.Minute {
		b.free, b.total, b.spaceErr = about(b.ctx, b.f)
		b.spaceAt = time.Now()
	}
	return b.free, b.total, b.spaceErr
}

// Uploads describes the files that are on their way to a provider.
type Uploads struct {
	Pending int   // files, including failing ones
	Bytes   int64 // size of these files
	Failing int   // files that were refused a few times and are retried
}

func (b *cloudFs) queue() []writeback.QueueInfo {
	call := rc.Calls.Get("vfs/queue")
	if call == nil {
		return nil
	}
	out, err := call.Fn(b.ctx, rc.Params{"fs": rfs.ConfigString(b.f)})
	if err != nil {
		return nil
	}
	q, _ := out["queue"].([]writeback.QueueInfo)
	return q
}

func (b *cloudFs) uploads() Uploads {
	var u Uploads
	for _, q := range b.queue() {
		u.Pending++
		u.Bytes += q.Size
		if q.Tries >= failingTries {
			u.Failing++
		}
	}
	return u
}

// waiting reports whether files below a folder still have to be uploaded.
func (b *cloudFs) waiting(dir string) bool {
	for _, q := range b.queue() {
		if strings.HasPrefix("/"+strings.TrimPrefix(q.Name, "/"), dir+"/") {
			return true
		}
	}
	return false
}

// Flush implements Flusher.
func (b *cloudFs) Flush(ctx context.Context) error {
	t := time.NewTicker(200 * time.Millisecond)
	defer t.Stop()
	for {
		u := b.uploads()
		if u.Pending == 0 {
			return nil
		}
		if u.Failing > 0 && u.Failing == u.Pending {
			return fmt.Errorf("%d files could not be uploaded to the storage provider yet; see the server log", u.Failing)
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-b.ctx.Done():
			return fs.ErrClosed
		case <-t.C:
		}
	}
}

// Refresh implements Refresher.
func (b *cloudFs) Refresh(dir string) {
	if n, err := b.v.Stat(Clean(dir)); err == nil {
		if d, ok := n.(*rvfs.Dir); ok {
			d.ForgetAll()
		}
	}
}

// cloudFile gives an open file the full path as its name.
type cloudFile struct {
	rvfs.Handle
	name  string
	b     *cloudFs
	write bool
	// unchecked counts what was written since the last look at the disk.
	unchecked atomic.Int64
}

// ready reports whether n more bytes can be written.
func (f *cloudFile) ready(n int) error {
	if err := f.lost("write"); err != nil {
		return err
	}
	if f.unchecked.Add(int64(n)) >= 64<<20 {
		f.unchecked.Store(0)
		if err := cacheRoom(); err != nil {
			return &fs.PathError{Op: "write", Path: f.name, Err: err}
		}
	}
	return nil
}

// lost tells a writer that the connection was closed underneath it (its
// settings changed), so an upload that will not arrive is not reported as
// complete.
func (f *cloudFile) lost(op string) error {
	if f.write && f.b.closing.Load() {
		return &fs.PathError{Op: op, Path: f.name, Err: errors.New("the storage connection was restarted; upload the file again")}
	}
	return nil
}

func (f *cloudFile) Write(p []byte) (int, error) {
	if err := f.ready(len(p)); err != nil {
		return 0, err
	}
	return f.Handle.Write(p)
}

func (f *cloudFile) WriteAt(p []byte, off int64) (int, error) {
	if err := f.ready(len(p)); err != nil {
		return 0, err
	}
	return f.Handle.WriteAt(p, off)
}

func (f *cloudFile) WriteString(s string) (int, error) { return f.Write([]byte(s)) }

func (f *cloudFile) Close() error {
	err := f.Handle.Close()
	if lost := f.lost("close"); lost != nil {
		return lost
	}
	return err
}

func (f *cloudFile) Name() string { return f.name }

func (f *cloudFile) Stat() (fs.FileInfo, error) {
	n, err := f.Handle.Stat()
	if err != nil {
		return nil, cloudErr("stat", f.name, err)
	}
	return nodeInfo(n), nil
}

// storedUploads counts the files that wait for their upload while their
// backend is not open (disabled, or the provider cannot be reached).
func storedUploads(id string) Uploads {
	var u Uploads
	dirs, _ := filepath.Glob(filepath.Join(rconfig.GetCacheDir(), "vfsMeta", "pw-"+id+"-*"))
	for _, dir := range dirs {
		_ = filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
			if err != nil || d.IsDir() {
				return nil //nolint:nilerr // count what can be read
			}
			var m struct {
				Size  int64
				Dirty bool
			}
			if data, err := os.ReadFile(p); err == nil && json.Unmarshal(data, &m) == nil && m.Dirty {
				u.Pending++
				u.Bytes += m.Size
			}
			return nil
		})
	}
	return u
}

// removeCloudCache deletes the cached files of a backend.
func removeCloudCache(id string) {
	for _, sub := range []string{"vfs", "vfsMeta"} {
		m, _ := filepath.Glob(filepath.Join(rconfig.GetCacheDir(), sub, "pw-"+id+"-*"))
		for _, d := range m {
			os.RemoveAll(d)
		}
	}
}
