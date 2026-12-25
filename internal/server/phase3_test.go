package server

import (
	"archive/zip"
	"bytes"
	"io"
	"net/http"
	"net/url"
	"path/filepath"
	"strings"
	"testing"

	"github.com/rhisijmuiden/portwell/internal/presence"
)

// fileWorld sets up a backend, a shared and a personal share, and a user.
func fileWorld(t *testing.T) (ts string, admin, piet *client) {
	t.Helper()
	srv, token := setup(t)
	admin = newClient(t, srv.URL)
	admin.do("POST", "/api/v1/auth/login", map[string]string{"token": token}, 200)
	dir := t.TempDir()
	b := admin.do("POST", "/api/v1/storage/backends", map[string]any{"name": "Disk", "type": "local", "config": map[string]any{"path": filepath.Join(dir, "data")}}, 201)
	g := admin.do("POST", "/api/v1/groups", map[string]any{"name": "Team", "defaultPerms": []string{"read", "write", "delete"}}, 201)
	grant := []map[string]any{{"subjectType": "group", "subjectId": g["id"], "permissions": nil}}
	admin.do("POST", "/api/v1/shares", map[string]any{"name": "Projects", "backendId": b["id"], "path": "/projects", "grants": grant}, 201)
	admin.do("POST", "/api/v1/shares", map[string]any{"name": "Home", "backendId": b["id"], "path": "/home/{username}", "grants": grant}, 201)
	for _, n := range []string{"piet", "kees"} {
		admin.do("POST", "/api/v1/users", map[string]any{"username": n, "password": "Sterk-wachtwoord-1", "groupIds": []string{g["id"].(string)}}, 201)
	}
	piet = newClient(t, srv.URL)
	piet.do("POST", "/api/v1/auth/login/password", map[string]string{"username": "piet", "password": "Sterk-wachtwoord-1"}, 200)
	return srv.URL, admin, piet
}

func (c *client) put(path, body string, want int) {
	c.t.Helper()
	req, _ := http.NewRequest("PUT", c.ts+path, strings.NewReader(body))
	resp, err := c.c.Do(req)
	if err != nil {
		c.t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != want {
		c.t.Fatalf("PUT %s: want %d, got %d", path, want, resp.StatusCode)
	}
}

func (c *client) get(path string, want int) ([]byte, http.Header) {
	c.t.Helper()
	resp, err := c.c.Get(c.ts + path)
	if err != nil {
		c.t.Fatal(err)
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != want {
		c.t.Fatalf("GET %s: want %d, got %d: %s", path, want, resp.StatusCode, b)
	}
	return b, resp.Header
}

func TestZipSearchAndPreviewHeaders(t *testing.T) {
	_, _, piet := fileWorld(t)
	piet.put("/api/v1/files/upload?path=/Projects/a/report.txt", "hello", 201)
	piet.put("/api/v1/files/upload?path=/Projects/a/b/report-2.txt", "world", 201)
	piet.put("/api/v1/files/upload?path=/Projects/evil.html", "<script>alert(1)</script>", 201)

	raw, hdr := piet.get("/api/v1/files/zip?path=/Projects/a", 200)
	if !strings.Contains(hdr.Get("Content-Disposition"), "a.zip") {
		t.Fatalf("zip name: %s", hdr.Get("Content-Disposition"))
	}
	zr, err := zip.NewReader(bytes.NewReader(raw), int64(len(raw)))
	if err != nil {
		t.Fatal(err)
	}
	names := map[string]bool{}
	for _, f := range zr.File {
		names[f.Name] = true
	}
	if !names["a/report.txt"] || !names["a/b/report-2.txt"] {
		t.Fatalf("zip entries: %v", names)
	}

	res := piet.do("GET", "/api/v1/files/search?path=/Projects&q=REPORT", nil, 200)
	if n := len(res["entries"].([]any)); n != 2 {
		t.Fatalf("search: %v", res)
	}
	piet.do("GET", "/api/v1/files/search?path=/&q=x", nil, 400)

	_, hdr = piet.get("/api/v1/files/download?path=/Projects/evil.html&inline=1", 200)
	if hdr.Get("Content-Type") != "text/plain; charset=utf-8" || !strings.Contains(hdr.Get("Content-Security-Policy"), "sandbox") {
		t.Fatalf("inline html not neutralised: %v", hdr)
	}
	st := piet.do("GET", "/api/v1/files/stat?path=/Projects/a", nil, 200)
	if st["entry"].(map[string]any)["isDir"] != true {
		t.Fatalf("stat: %v", st)
	}
}

func TestSharingLinks(t *testing.T) {
	ts, admin, piet := fileWorld(t)
	piet.put("/api/v1/files/upload?path=/Projects/docs/manual.pdf", "%PDF-1.4 test", 201)
	piet.put("/api/v1/files/upload?path=/Projects/docs/readme.txt", "read me", 201)

	piet.do("POST", "/api/v1/me/links", map[string]any{"path": "/"}, 400)
	piet.do("POST", "/api/v1/me/links", map[string]any{"path": "/Projects/missing"}, 404)
	piet.do("POST", "/api/v1/me/links", map[string]any{"path": "/Projects/docs/readme.txt", "allowUpload": true}, 400)

	// A file link: public download counts and a download limit ends it.
	fl := piet.do("POST", "/api/v1/me/links", map[string]any{"path": "/Projects/docs/readme.txt", "maxDownloads": 1}, 201)
	tok := fl["token"].(string)
	if !strings.HasSuffix(fl["url"].(string), "/s/"+tok) {
		t.Fatalf("link url: %v", fl)
	}
	anon := newClient(t, ts)
	info := anon.do("GET", "/api/v1/public/links/"+tok, nil, 200)
	if info["name"] != "readme.txt" || info["isDir"] != false || info["unlocked"] != true {
		t.Fatalf("info: %v", info)
	}
	if b, _ := anon.get("/api/v1/public/links/"+tok+"/download", 200); string(b) != "read me" {
		t.Fatalf("download: %q", b)
	}
	anon.get("/api/v1/public/links/"+tok, 404)

	// A folder link with a password and file drop.
	dl := piet.do("POST", "/api/v1/me/links", map[string]any{"path": "/Projects/docs", "password": "geheim", "allowUpload": true}, 201)
	dtok := dl["token"].(string)
	info = anon.do("GET", "/api/v1/public/links/"+dtok, nil, 200)
	if info["hasPassword"] != true || info["unlocked"] != false || info["allowUpload"] != true {
		t.Fatalf("folder info: %v", info)
	}
	anon.get("/api/v1/public/links/"+dtok+"/list", 401)
	anon.do("POST", "/api/v1/public/links/"+dtok+"/unlock", map[string]string{"password": "fout"}, 401)
	anon.do("POST", "/api/v1/public/links/"+dtok+"/unlock", map[string]string{"password": "geheim"}, 200)
	list := anon.do("GET", "/api/v1/public/links/"+dtok+"/list", nil, 200)
	if n := len(list["entries"].([]any)); n != 2 {
		t.Fatalf("list: %v", list)
	}
	// Paths cannot escape the shared folder.
	anon.get("/api/v1/public/links/"+dtok+"/download?path=../../Home/x", 404)
	anon.get("/api/v1/public/links/"+dtok+"/download?path=/readme.txt", 200)
	anon.put("/api/v1/public/links/"+dtok+"/upload?path=/readme.txt", "from a partner", 201)
	l := piet.do("GET", "/api/v1/files?path=/Projects/docs", nil, 200)
	found := false
	for _, e := range l["entries"].([]any) {
		if e.(map[string]any)["name"] == "readme (2).txt" {
			found = true
		}
	}
	if !found {
		t.Fatalf("file drop did not keep both files: %v", l["entries"])
	}
	if b, _ := anon.get("/api/v1/public/links/"+dtok+"/zip", 200); len(b) < 20 {
		t.Fatal("empty zip")
	}

	// Owners see their links; the admin sees and can revoke all of them.
	if mine := piet.list("/api/v1/me/links"); len(mine) != 2 {
		t.Fatalf("my links: %v", mine)
	}
	all := admin.list("/api/v1/links")
	if len(all) != 2 {
		t.Fatalf("all links: %v", all)
	}
	admin.do("DELETE", "/api/v1/links/"+dl["id"].(string), nil, 200)
	anon.get("/api/v1/public/links/"+dtok, 404)

	// Policy: passwords required, links turned off.
	admin.do("PUT", "/api/v1/settings/links", map[string]any{"enabled": true, "requirePassword": true, "maxDays": 30}, 200)
	piet.do("POST", "/api/v1/me/links", map[string]any{"path": "/Projects/docs"}, 400)
	admin.do("PUT", "/api/v1/settings/links", map[string]any{"enabled": false}, 200)
	piet.do("POST", "/api/v1/me/links", map[string]any{"path": "/Projects/docs"}, 403)
}

func TestPresenceScopeHidesHomeFolders(t *testing.T) {
	sc := presenceScope{me: "u1", shares: map[string]bool{"projects": false, "home": true}}
	cases := []struct {
		user, path string
		want       bool
	}{
		{"u2", "/Projects/x", true},
		{"u2", "/", true},
		{"u2", "/Home", false},
		{"u1", "/Home/sub", true},
		{"u2", "/Secret", false},
	}
	for _, c := range cases {
		if got := sc.sees(c.user, c.path); got != c.want {
			t.Errorf("sees(%s, %s) = %v", c.user, c.path, got)
		}
	}
	list := sc.filter([]presence.Snapshot{{UserID: "u2", Path: "/Home"}, {UserID: "u2", Path: "/Projects"}})
	if len(list) != 1 || list[0].Path != "/Projects" {
		t.Fatalf("filter: %v", list)
	}
}

func TestDriveScript(t *testing.T) {
	u, _ := url.Parse("https://files.example.com/dav")
	s := driveScript(u, "P", "piet@example.com", "Portwell", true)
	for _, want := range []string{
		`net use P: "https://files.example.com/dav" /user:"piet@example.com" * /persistent:yes`,
		`MountPoints2\##files.example.com@SSL#DavWWWRoot#dav`,
		"FileSizeLimitInBytes",
		"\r\n",
	} {
		if !strings.Contains(s, want) {
			t.Errorf("script misses %q", want)
		}
	}
	if !strings.Contains(s, "Microsoft 365 linked password") {
		t.Error("script does not mention the linked password")
	}
	if strings.Contains(s, "BasicAuthLevel") {
		t.Error("HTTPS script should not lower the Basic auth level")
	}
	u, _ = url.Parse("http://10.0.0.2:8080/dav")
	if s := driveScript(u, "Q", "kees", "Files", false); !strings.Contains(s, "BasicAuthLevel") || !strings.Contains(s, "##10.0.0.2@8080#DavWWWRoot#dav") {
		t.Errorf("http script: %s", s)
	}
}

func TestPresenceStreamFlushes(t *testing.T) {
	ts, _, piet := fileWorld(t)
	_ = ts
	resp, err := piet.c.Get(piet.ts + "/api/v1/presence/stream")
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 || resp.Header.Get("Content-Type") != "text/event-stream" {
		t.Fatalf("stream: %d %s", resp.StatusCode, resp.Header.Get("Content-Type"))
	}
	buf := make([]byte, 64)
	n, _ := resp.Body.Read(buf)
	if !strings.HasPrefix(string(buf[:n]), "event: snapshot") {
		t.Fatalf("first event: %q", buf[:n])
	}
}
