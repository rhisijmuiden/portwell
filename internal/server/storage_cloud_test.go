package server

import (
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"golang.org/x/net/webdav"

	"github.com/rhisijmuiden/portwell/internal/vfs"
)

// An administrator connects cloud storage and publishes it; a user gets
// exactly the rights Portwell gives.
func TestCloudStorageAPI(t *testing.T) {
	if err := vfs.SetupCloud(t.TempDir(), slog.New(slog.NewTextHandler(io.Discard, nil))); err != nil {
		t.Fatal(err)
	}
	dav := httptest.NewServer(&webdav.Handler{FileSystem: webdav.NewMemFS(), LockSystem: webdav.NewMemLS()})
	defer dav.Close()
	ts, token := setup(t)
	c := newClient(t, ts.URL)
	c.do("POST", "/api/v1/auth/login", map[string]string{"token": token}, http.StatusOK)

	cfg := map[string]any{"url": dav.URL, "vendor": "other", "username": "svc", "password": "geheim"}
	in := map[string]any{"name": "Cloud", "type": "webdav", "config": cfg}
	if r := c.do("POST", "/api/v1/storage/test", in, http.StatusOK); r["ok"] != true || r["writable"] != true {
		t.Fatalf("test: %v", r)
	}
	b := c.do("POST", "/api/v1/storage/backends", in, http.StatusCreated)
	got := b["config"].(map[string]any)
	if got["password"] != secretMask || b["pendingUploads"] != 0.0 {
		t.Fatalf("view: %v", b)
	}
	// The mask keeps the stored password.
	in["name"], in["config"] = "Cloud 2", got
	c.do("PUT", "/api/v1/storage/backends/"+b["id"].(string), in, http.StatusOK)
	if r := c.do("POST", "/api/v1/storage/backends/"+b["id"].(string)+"/test", nil, http.StatusOK); r["ok"] != true {
		t.Fatalf("saved test: %v", r)
	}

	c.do("POST", "/api/v1/storage/backends", map[string]any{"name": "Linux", "type": "sftp",
		"config": map[string]any{"host": "h", "username": "u", "password": "p"}}, http.StatusBadRequest)
	c.do("POST", "/api/v1/storage/dropbox/token", map[string]any{"appKey": "k", "appSecret": secretMask}, http.StatusBadRequest)

	c.do("DELETE", "/api/v1/storage/backends/"+b["id"].(string), nil, http.StatusOK)
	if resp, _ := http.Post(ts.URL+"/api/v1/storage/dropbox/token", "application/json", strings.NewReader("{}")); resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("dropbox token without session: %d", resp.StatusCode)
	}
}
