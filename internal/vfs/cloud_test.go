package vfs

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/johannesboyne/gofakes3"
	"github.com/johannesboyne/gofakes3/backend/s3mem"
	rfs "github.com/rclone/rclone/fs"
	"golang.org/x/net/webdav"

	"github.com/rhisijmuiden/portwell/internal/secret"
	"github.com/rhisijmuiden/portwell/internal/store"
)

func TestMain(m *testing.M) {
	dir, err := os.MkdirTemp("", "portwell-cloud")
	if err != nil {
		panic(err)
	}
	if err := SetupCloud(dir, slog.New(slog.NewTextHandler(io.Discard, nil))); err != nil {
		panic(err)
	}
	code := m.Run()
	os.RemoveAll(dir)
	os.Exit(code)
}

func put(t *testing.T, b Backend, name, content string) {
	t.Helper()
	f, err := b.Create(name)
	if err != nil {
		t.Fatalf("create %s: %v", name, err)
	}
	if _, err := io.WriteString(f, content); err != nil {
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatalf("close %s: %v", name, err)
	}
}

func get(t *testing.T, b Backend, name string) string {
	t.Helper()
	f, err := b.Open(name)
	if err != nil {
		t.Fatalf("open %s: %v", name, err)
	}
	defer f.Close()
	d, err := io.ReadAll(f)
	if err != nil {
		t.Fatalf("read %s: %v", name, err)
	}
	return string(d)
}

func names(t *testing.T, b Backend, dir string) string {
	t.Helper()
	fis, err := ReadDir(b, dir)
	if err != nil {
		t.Fatalf("readdir %s: %v", dir, err)
	}
	var out []string
	for _, fi := range fis {
		n := fi.Name()
		if fi.IsDir() {
			n += "/"
		}
		if n != ".portwell/" {
			out = append(out, n)
		}
	}
	return strings.Join(out, " ")
}

func flush(t *testing.T, b Backend) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	if err := Flush(ctx, b); err != nil {
		t.Fatalf("flush: %v", err)
	}
}

// backendSuite checks what users, the recycle bin and sync jobs rely on.
func backendSuite(t *testing.T, b Backend) {
	t.Helper()
	if _, err := b.Stat("/none.txt"); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("stat of a missing file: %v", err)
	}
	if err := b.Mkdir("/a", 0o755); err != nil {
		t.Fatal(err)
	}
	if err := b.Mkdir("/a", 0o755); !errors.Is(err, fs.ErrExist) {
		t.Fatalf("mkdir twice: %v", err)
	}
	if err := b.MkdirAll("/a/b/c", 0o755); err != nil {
		t.Fatal(err)
	}
	put(t, b, "/a/één file.txt", "hello")
	if got := get(t, b, "/a/één file.txt"); got != "hello" {
		t.Fatalf("before the upload: %q", got)
	}
	mt := time.Now().Add(-48 * time.Hour).Truncate(time.Second)
	if err := b.Chtimes("/a/één file.txt", mt, mt); err != nil {
		t.Fatal(err)
	}
	flush(t, b)
	Refresh(b, "/")
	fi, err := b.Stat("/a/één file.txt")
	if err != nil || fi.Size() != 5 || fi.IsDir() {
		t.Fatalf("stat: %v %v", fi, err)
	}
	if tr := TraitsOf(b); !tr.NoModTimes && !fi.ModTime().Equal(mt) {
		t.Fatalf("time %v, want %v", fi.ModTime(), mt)
	}
	if got := names(t, b, "/a"); got != "b/ één file.txt" {
		t.Fatalf("listing: %q", got)
	}

	// Append, as a resumed upload does.
	f, err := b.OpenFile("/a/één file.txt", os.O_WRONLY|os.O_APPEND, 0o644)
	if err != nil {
		t.Fatal(err)
	}
	io.WriteString(f, " world")
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
	if got := get(t, b, "/a/één file.txt"); got != "hello world" {
		t.Fatalf("append: %q", got)
	}
	// O_EXCL does not replace.
	if f, err := b.OpenFile("/a/één file.txt", os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644); err == nil {
		f.Close()
		t.Fatal("exclusive create replaced a file")
	}

	// Rename over an existing file, while both may still be uploading.
	put(t, b, "/new.txt", "new content")
	if err := b.Rename("/new.txt", "/a/één file.txt"); err != nil {
		t.Fatal(err)
	}
	flush(t, b)
	Refresh(b, "/")
	if got := get(t, b, "/a/één file.txt"); got != "new content" {
		t.Fatalf("after rename: %q", got)
	}
	if _, err := b.Stat("/new.txt"); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("old name: %v", err)
	}

	// Move a folder into the recycle bin and back.
	if err := b.MkdirAll(ReservedDir+"/trash/1", 0o755); err != nil {
		t.Fatal(err)
	}
	if err := b.Rename("/a", ReservedDir+"/trash/1/a"); err != nil {
		t.Fatal(err)
	}
	if _, err := b.Stat("/a"); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("moved folder: %v", err)
	}
	if err := b.Rename(ReservedDir+"/trash/1/a", "/a"); err != nil {
		t.Fatal(err)
	}
	Refresh(b, "/")
	if got := get(t, b, "/a/één file.txt"); got != "new content" {
		t.Fatalf("restored: %q", got)
	}

	// Random access reads.
	r, err := b.Open("/a/één file.txt")
	if err != nil {
		t.Fatal(err)
	}
	p := make([]byte, 7)
	if _, err := r.ReadAt(p, 4); err != nil && err != io.EOF || string(p) != "content" {
		t.Fatalf("read at: %q %v", p, err)
	}
	r.Close()

	put(t, b, "/a/b/x.txt", "x")
	if err := b.Remove("/a/b/x.txt"); err != nil {
		t.Fatal(err)
	}
	put(t, b, "/a/empty.txt", "")
	put(t, b, "/a/b/y.txt", "y")
	flush(t, b)
	if err := b.RemoveAll("/a"); err != nil {
		t.Fatal(err)
	}
	Refresh(b, "/")
	if got := names(t, b, "/"); got != "" {
		t.Fatalf("left over: %q", got)
	}
	if err := b.RemoveAll("/"); err == nil {
		t.Fatal("the root can be removed")
	}
}

func fakeS3(t *testing.T) (BackendConfig, *s3mem.Backend) {
	t.Helper()
	mem := s3mem.New()
	srv := httptest.NewServer(gofakes3.New(mem).Server())
	t.Cleanup(srv.Close)
	if err := mem.CreateBucket("files"); err != nil {
		t.Fatal(err)
	}
	return BackendConfig{Root: "/team", CloudConfig: CloudConfig{Provider: "Other", Endpoint: srv.URL, Region: "us-east-1", Bucket: "files", AccessKey: "k", SecretKey: "s"}}, mem
}

func TestS3Backend(t *testing.T) {
	t.Parallel()
	cfg, mem := fakeS3(t)
	r := Test(context.Background(), TypeS3, cfg)
	if !r.OK || !r.Writable {
		t.Fatalf("connection test: %+v", r)
	}
	b, err := Open(TypeS3, cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer b.Close()
	backendSuite(t, b)

	// A bucket that disappears must not look like an empty one: a sync job
	// would delete everything on the other side.
	if err := mem.ForceDeleteBucket("files"); err != nil {
		t.Fatal(err)
	}
	Refresh(b, "/")
	if fis, err := ReadDir(b, "/"); err == nil || errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("deleted bucket: %v %v", fis, err)
	}
	cfg.Bucket = "nope"
	if r := Test(context.Background(), TypeS3, cfg); r.OK && r.Writable {
		t.Fatalf("a bucket that does not exist: %+v", r)
	}
}

func davServer(t *testing.T, refuse *atomic.Bool) BackendConfig {
	t.Helper()
	h := &webdav.Handler{FileSystem: webdav.Dir(t.TempDir()), LockSystem: webdav.NewMemLS()}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if u, p, _ := r.BasicAuth(); u != "u" || p != "pw" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		if refuse != nil && refuse.Load() && r.Method == http.MethodPut {
			io.Copy(io.Discard, r.Body)
			w.WriteHeader(http.StatusForbidden)
			return
		}
		h.ServeHTTP(w, r)
	}))
	t.Cleanup(srv.Close)
	return BackendConfig{Username: "u", Password: "pw", CloudConfig: CloudConfig{URL: srv.URL, Vendor: "other"}}
}

func TestWebDAVBackend(t *testing.T) {
	t.Parallel()
	cfg := davServer(t, nil)
	b, err := Open(TypeWebDAV, cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer b.Close()
	backendSuite(t, b)
	cfg.Password = "wrong"
	if r := Test(context.Background(), TypeWebDAV, cfg); r.OK {
		t.Fatal("wrong password accepted")
	}
}

// A storage that refuses files does so before a user's upload is accepted.
func TestCloudReadOnlyAccount(t *testing.T) {
	t.Parallel()
	var refuse atomic.Bool
	refuse.Store(true)
	cfg := davServer(t, &refuse)
	if r := Test(context.Background(), TypeWebDAV, cfg); !r.OK || r.Writable {
		t.Fatalf("connection test: %+v", r)
	}
	b, err := Open(TypeWebDAV, cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer b.Close()
	if f, err := b.Create("/x.txt"); err == nil {
		f.Close()
		t.Fatal("accepted a file that cannot be uploaded")
	}
	if _, err := ReadDir(b, "/"); err != nil {
		t.Fatalf("reading still works: %v", err)
	}
}

// Files that wait for their upload survive a restart.
func TestCloudUploadsContinueAfterRestart(t *testing.T) {
	t.Parallel()
	var refuse atomic.Bool
	cfg := davServer(t, &refuse)
	st, err := store.Open(context.Background(), "sqlite", "", t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	box, _ := secret.New(bytes.Repeat([]byte{1}, 32))
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	m := NewManager(st, box, log)
	enc := m.EncodeConfig(cfg)
	if strings.Contains(enc, `"pw"`) {
		t.Fatal("password is stored in the clear")
	}
	rec := &store.Backend{Name: "cloud", Type: TypeWebDAV, Enabled: true, Config: enc}
	if err := st.CreateBackend(context.Background(), rec); err != nil {
		t.Fatal(err)
	}
	b, err := m.Backend(context.Background(), rec.ID)
	if err != nil {
		t.Fatal(err)
	}
	put(t, b, "/first.txt", "1") // the write check succeeds
	flush(t, b)
	refuse.Store(true)
	put(t, b, "/waiting.txt", "data")
	if u := m.Uploads(rec.ID); u.Pending != 1 || u.Bytes != 4 {
		t.Fatalf("uploads: %+v", u)
	}
	time.Sleep(cloudWriteBack + 500*time.Millisecond)
	m.Close()

	refuse.Store(false)
	m = NewManager(st, box, log)
	if u := m.Uploads(rec.ID); u.Pending != 1 || u.Bytes != 4 { // not open yet: deleting it must still ask
		t.Fatalf("uploads of a closed backend: %+v", u)
	}
	defer m.Close()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go m.RunUploads(ctx, nil)
	direct, err := Open(TypeWebDAV, cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer direct.Close()
	for i := 0; ; i++ {
		Refresh(direct, "/")
		if _, err := direct.Stat("/waiting.txt"); err == nil {
			break
		}
		if i > 100 {
			t.Fatal("the upload did not continue")
		}
		time.Sleep(100 * time.Millisecond)
	}
	if got := get(t, direct, "/waiting.txt"); got != "data" {
		t.Fatalf("uploaded %q", got)
	}
}

func TestFindDrive(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("POST /{tenant}/oauth2/v2.0/token", func(w http.ResponseWriter, r *http.Request) {
		r.ParseForm()
		w.Header().Set("Content-Type", "application/json")
		if r.Form.Get("client_secret")+r.Form.Get("scope") != "sechttps://graph.microsoft.com/.default" {
			if _, p, _ := r.BasicAuth(); p != "sec" {
				w.WriteHeader(401)
				fmt.Fprint(w, `{"error":"invalid_client","error_description":"AADSTS7000215: Invalid client secret provided.\r\nTrace ID: x"}`)
				return
			}
		}
		fmt.Fprint(w, `{"access_token":"at","token_type":"Bearer","expires_in":3600}`)
	})
	mux.HandleFunc("GET /v1/users/{u}/drive", func(w http.ResponseWriter, r *http.Request) {
		if r.PathValue("u") != "sam@contoso.com" {
			w.WriteHeader(404)
			return
		}
		fmt.Fprint(w, `{"id":"d1","driveType":"business"}`)
	})
	mux.HandleFunc("GET /v1/sites/", func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/v1/sites/contoso.sharepoint.com:/sites/sales":
			fmt.Fprint(w, `{"id":"contoso,1,2"}`)
		case "/v1/sites/contoso,1,2/drive":
			fmt.Fprint(w, `{"id":"lib","driveType":"documentLibrary"}`)
		case "/v1/sites/contoso,1,2/drives":
			json.NewEncoder(w).Encode(map[string]any{"value": []map[string]string{{"id": "lib", "name": "Documents"}, {"id": "arch", "name": "Archive", "driveType": "documentLibrary"}}})
		default:
			w.WriteHeader(403)
		}
	})
	srv := httptest.NewServer(mux)
	defer srv.Close()
	oldG, oldE := graphURL, entraURL
	graphURL, entraURL = srv.URL+"/v1", srv.URL
	defer func() { graphURL, entraURL = oldG, oldE }()

	base := CloudConfig{TenantID: "t", ClientID: "c", ClientSecret: "sec"}
	for _, tc := range []struct {
		name       string
		edit       func(*CloudConfig)
		id, errHas string
	}{
		{"user", func(c *CloudConfig) { c.DriveKind, c.DriveUser = "user", "sam@contoso.com" }, "d1", ""},
		{"no drive", func(c *CloudConfig) { c.DriveKind, c.DriveUser = "user", "new@contoso.com" }, "", "has no OneDrive"},
		{"site", func(c *CloudConfig) { c.DriveKind, c.SiteURL = "site", "https://contoso.sharepoint.com/sites/sales/" }, "lib", ""},
		{"library", func(c *CloudConfig) {
			c.DriveKind, c.SiteURL, c.Library = "site", "https://contoso.sharepoint.com/sites/sales", "archive"
		}, "arch", ""},
		{"unknown library", func(c *CloudConfig) {
			c.DriveKind, c.SiteURL, c.Library = "site", "https://contoso.sharepoint.com/sites/sales", "zzz"
		}, "", "Documents, Archive"},
		{"no permission", func(c *CloudConfig) { c.DriveKind, c.SiteURL = "site", "https://contoso.sharepoint.com/sites/hr" }, "", "admin consent"},
		{"secret", func(c *CloudConfig) { c.DriveKind, c.DriveUser, c.ClientSecret = "user", "sam@contoso.com", "bad" }, "", "Invalid client secret"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c := base
			tc.edit(&c)
			id, _, err := findDrive(context.Background(), BackendConfig{CloudConfig: c})
			if tc.errHas == "" && (err != nil || id != tc.id) {
				t.Fatalf("got %q, %v", id, err)
			}
			if tc.errHas != "" && (err == nil || !strings.Contains(err.Error(), tc.errHas)) {
				t.Fatalf("error %v, want %q", err, tc.errHas)
			}
		})
	}
}

// A misspelled option would be ignored without a word.
func TestCloudOptionsExist(t *testing.T) {
	c := BackendConfig{Password: "x", CloudConfig: CloudConfig{Provider: "AWS"}}
	for typ, name := range cloudTypes {
		reg, err := rfs.Find(name)
		if err != nil {
			t.Fatal(err)
		}
		o, _, err := cloudOptions(typ, c)
		if err != nil {
			t.Fatal(err)
		}
		for k := range o {
			if k == "client_id" || k == "client_secret" || k == "client_credentials" || k == "token" {
				continue // shared by all providers with OAuth
			}
			if reg.Options.Get(k) == nil {
				t.Errorf("%s has no option %q", name, k)
			}
		}
	}
}

// Deleting a folder leaves the earlier versions in a versioned bucket, which
// protect against ransomware and mistakes.
func TestS3RemoveAllKeepsVersions(t *testing.T) {
	t.Parallel()
	cfg, mem := fakeS3(t)
	v := gofakes3.VersioningConfiguration{}
	v.SetEnabled(true)
	if err := mem.SetVersioningConfiguration("files", v); err != nil {
		t.Fatal(err)
	}
	b, err := Open(TypeS3, cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer b.Close()
	if err := b.MkdirAll("/dir/sub", 0o755); err != nil {
		t.Fatal(err)
	}
	put(t, b, "/dir/sub/a.txt", "keep")
	flush(t, b)
	if err := b.RemoveAll("/dir"); err != nil {
		t.Fatal(err)
	}
	if _, err := mem.HeadObject("files", "team/dir/sub/a.txt"); err == nil {
		t.Fatal("the file is still there")
	}
	l, err := mem.ListBucketVersions("files", &gofakes3.Prefix{HasPrefix: true, Prefix: "team/dir/sub/a.txt"}, &gofakes3.ListBucketVersionsPage{})
	if err != nil {
		t.Fatal(err)
	}
	for _, i := range l.Versions {
		if _, ok := i.(*gofakes3.Version); ok {
			return
		}
	}
	t.Fatalf("the earlier version is gone: %+v", l.Versions)
}

// After the settings changed nobody gets the old connection again, and an
// upload that was still open does not end as if it arrived.
func TestCloudSettingsChangeDuringUpload(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	st, err := store.Open(ctx, "sqlite", "", t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	box, _ := secret.New(bytes.Repeat([]byte{1}, 32))
	m := NewManager(st, box, slog.New(slog.NewTextHandler(io.Discard, nil)))
	defer m.Close()
	rec := &store.Backend{Name: "cloud", Type: TypeWebDAV, Enabled: true, Config: m.EncodeConfig(davServer(t, nil))}
	if err := st.CreateBackend(ctx, rec); err != nil {
		t.Fatal(err)
	}
	b, err := m.Backend(ctx, rec.ID)
	if err != nil {
		t.Fatal(err)
	}
	f, err := b.Create("/big.bin")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := io.WriteString(f, "first part"); err != nil {
		t.Fatal(err)
	}
	done := make(chan struct{})
	go func() { m.Invalidate(rec.ID); close(done) }()
	time.Sleep(200 * time.Millisecond)
	if err := st.UpdateBackend(ctx, rec); err != nil {
		t.Fatal(err)
	}
	next, err := m.Backend(ctx, rec.ID)
	if err != nil {
		t.Fatal(err)
	}
	if next.(*cloudFs).v == b.(*cloudFs).v {
		t.Fatal("the old connection is used again")
	}
	<-done
	if err := f.Close(); err == nil {
		t.Fatal("an upload on a closed connection was reported as complete")
	}
}

func TestReservedIgnoresCase(t *testing.T) {
	t.Parallel()
	for p, want := range map[string]bool{"/.portwell": true, "/.PortWell/trash/x": true, "/.portwell2": false, "/a/.portwell": false, "/": false} {
		if IsReserved(p) != want {
			t.Errorf("IsReserved(%q) != %v", p, want)
		}
	}
}

func TestCloudErrorsHideAddresses(t *testing.T) {
	t.Parallel()
	cause := errors.New(`Get "https://contoso.example/x?sig=abc": refused`)
	for _, err := range []error{cloudErr("open", "/a", cause), cloudErr("open", "/a", &fs.PathError{Op: "open", Path: "/a", Err: cause})} {
		if strings.Contains(err.Error(), "contoso") || !strings.Contains(err.Error(), "refused") || !errors.Is(err, cause) {
			t.Errorf("%v", err)
		}
	}
	if err := cloudErr("open", "/a", rfs.ErrorObjectNotFound); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("%v", err)
	}
}

// Another Dropbox account is another place: files that wait for the old one
// must not end up there.
func TestDropboxAccountIsPlace(t *testing.T) {
	t.Parallel()
	a := BackendConfig{CloudConfig: CloudConfig{AppKey: "k", Token: `{"access_token":"1","account_id":"a"}`}}
	b := a
	b.Token = `{"access_token":"2","account_id":"a"}`
	if !SamePlace(TypeDropbox, a, TypeDropbox, b) {
		t.Error("a new token for the same account is not a move")
	}
	b.Token = `{"access_token":"2","account_id":"b"}`
	if SamePlace(TypeDropbox, a, TypeDropbox, b) {
		t.Error("another account is a move")
	}
}
