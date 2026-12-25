package server

import (
	"bytes"
	"encoding/json"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/cookiejar"
	"path/filepath"
	"strings"
	"testing"
)

type client struct {
	t  *testing.T
	c  *http.Client
	ts string
}

func newClient(t *testing.T, base string) *client {
	jar, _ := cookiejar.New(nil)
	return &client{t: t, c: &http.Client{Jar: jar}, ts: base}
}

func (c *client) do(method, path string, body any, want int) map[string]any {
	c.t.Helper()
	var r io.Reader
	if body != nil {
		b, _ := json.Marshal(body)
		r = bytes.NewReader(b)
	}
	req, _ := http.NewRequest(method, c.ts+path, r)
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := c.c.Do(req)
	if err != nil {
		c.t.Fatal(err)
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != want {
		c.t.Fatalf("%s %s: want %d, got %d: %s", method, path, want, resp.StatusCode, raw)
	}
	var out map[string]any
	if len(raw) > 0 && raw[0] == '{' {
		json.Unmarshal(raw, &out)
	}
	return out
}

func (c *client) list(path string) []any {
	c.t.Helper()
	resp, err := c.c.Get(c.ts + path)
	if err != nil {
		c.t.Fatal(err)
	}
	defer resp.Body.Close()
	var out []any
	json.NewDecoder(resp.Body).Decode(&out)
	return out
}

func TestAdminAndUserFlow(t *testing.T) {
	ts, token := setup(t)
	admin := newClient(t, ts.URL)
	admin.do("POST", "/api/v1/auth/login", map[string]string{"token": token}, 200)

	// Cannot disable the token before an admin account exists.
	admin.do("PUT", "/api/v1/settings/auth", map[string]bool{"tokenLogin": false}, 400)

	dir := t.TempDir()
	b := admin.do("POST", "/api/v1/storage/backends", map[string]any{"name": "Disk", "type": "local", "config": map[string]any{"path": filepath.Join(dir, "data")}}, 201)
	backendID := b["id"].(string)
	res := admin.do("POST", "/api/v1/storage/test", map[string]any{"type": "local", "config": map[string]any{"path": filepath.Join(dir, "data")}}, 200)
	if res["ok"] != true || res["writable"] != true {
		t.Fatalf("test: %v", res)
	}
	g := admin.do("POST", "/api/v1/groups", map[string]any{"name": "Editors", "defaultPerms": []string{"read", "write"}}, 201)
	groupID := g["id"].(string)
	sh := admin.do("POST", "/api/v1/shares", map[string]any{
		"name": "Projects", "backendId": backendID, "path": "/projects",
		"grants": []map[string]any{{"subjectType": "group", "subjectId": groupID, "permissions": nil}},
	}, 201)
	grants := sh["grants"].([]any)
	if eff := grants[0].(map[string]any)["effective"].([]any); len(eff) != 4 { // read,write = list,download,upload,mkdir
		t.Fatalf("effective perms: %v", eff)
	}
	admin.do("POST", "/api/v1/shares", map[string]any{"name": "bad/name", "backendId": backendID}, 400)

	u := admin.do("POST", "/api/v1/users", map[string]any{"username": "Piet", "displayName": "Piet", "password": "weak"}, 400)
	_ = u
	u = admin.do("POST", "/api/v1/users", map[string]any{"username": "Piet", "displayName": "Piet", "password": "Sterk-wachtwoord-1", "groupIds": []string{groupID}}, 201)
	if u["username"] != "piet" || len(u["groups"].([]any)) != 1 {
		t.Fatalf("user: %v", u)
	}
	userID := u["id"].(string)

	// Sign in as the user.
	piet := newClient(t, ts.URL)
	piet.do("POST", "/api/v1/auth/login/password", map[string]string{"username": "piet", "password": "nope"}, 401)
	piet.do("POST", "/api/v1/auth/login/password", map[string]string{"username": "PIET", "password": "Sterk-wachtwoord-1"}, 200)
	sess := piet.do("GET", "/api/v1/auth/session", nil, 200)
	if sess["admin"] != false || sess["user"] == nil {
		t.Fatalf("session: %v", sess)
	}
	piet.do("GET", "/api/v1/users", nil, 403)
	shares := piet.list("/api/v1/me/shares")
	if len(shares) != 1 {
		t.Fatalf("shares: %v", shares)
	}
	ap := piet.do("POST", "/api/v1/me/app-passwords", map[string]any{"name": "FileZilla", "protocols": []string{"ftp", "sftp"}}, 201)
	if pw, _ := ap["password"].(string); len(pw) != 29 {
		t.Fatalf("app password: %v", ap)
	}
	piet.do("POST", "/api/v1/me/ssh-keys", map[string]any{"publicKey": "not a key"}, 400)
	piet.do("POST", "/api/v1/me/ssh-keys", map[string]any{"publicKey": "ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIGb2vNFEPUrJfjgWmVE7wKqEZ8u3w1yXy5hJ0Ej5I8z6 piet@laptop"}, 201)
	if keys := piet.list("/api/v1/me/ssh-keys"); len(keys) != 1 || keys[0].(map[string]any)["name"] != "piet@laptop" {
		t.Fatalf("keys: %v", keys)
	}

	// Files API: upload, list, download, move, delete (no delete right).
	req, _ := http.NewRequest("PUT", ts.URL+"/api/v1/files/upload?path=/Projects/plan.txt", strings.NewReader("plan v1"))
	resp, _ := piet.c.Do(req)
	if resp.StatusCode != 201 {
		t.Fatalf("upload: %d", resp.StatusCode)
	}
	var mp bytes.Buffer
	mw := multipart.NewWriter(&mp)
	fw, _ := mw.CreateFormFile("file", "sub/notes.md")
	fw.Write([]byte("# notes"))
	mw.Close()
	resp, _ = piet.c.Post(ts.URL+"/api/v1/files/upload?path=/Projects", mw.FormDataContentType(), &mp)
	body, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != 200 || strings.Contains(string(body), "error") {
		t.Fatalf("multipart: %d %s", resp.StatusCode, body)
	}
	l := piet.do("GET", "/api/v1/files?path=/Projects", nil, 200)
	if n := len(l["entries"].([]any)); n != 2 {
		t.Fatalf("entries: %v", l)
	}
	if pr := l["presence"].([]any); len(pr) != 1 {
		t.Fatalf("presence: %v", pr)
	}
	resp, _ = piet.c.Get(ts.URL + "/api/v1/files/download?path=/Projects/plan.txt")
	body, _ = io.ReadAll(resp.Body)
	if string(body) != "plan v1" {
		t.Fatalf("download: %q", body)
	}
	piet.do("POST", "/api/v1/files/delete", map[string]any{"paths": []string{"/Projects/plan.txt"}}, 403)
	piet.do("POST", "/api/v1/files/mkdir", map[string]any{"path": "/Projects/new"}, 201)

	// Admin view: connections and activity.
	if conns := admin.list("/api/v1/connections"); len(conns) != 1 {
		t.Fatalf("connections: %v", conns)
	}
	access := admin.list("/api/v1/users/" + userID + "/access")
	if len(access) != 1 {
		t.Fatalf("access: %v", access)
	}

	// Disabling the user ends their session.
	admin.do("PUT", "/api/v1/users/"+userID, map[string]any{"username": "piet", "disabled": true}, 200)
	piet.do("GET", "/api/v1/me", nil, 401)

	// Invite link for a new local user.
	nu := admin.do("POST", "/api/v1/users", map[string]any{"username": "extern@partner.nl"}, 201)
	inv := admin.do("POST", "/api/v1/users/"+nu["id"].(string)+"/invite", map[string]any{"hours": 24}, 200)
	link := inv["url"].(string)
	tok := link[strings.LastIndex(link, "/")+1:]
	guest := newClient(t, ts.URL)
	guest.do("GET", "/api/v1/auth/invite/"+tok, nil, 200)
	guest.do("POST", "/api/v1/auth/invite/"+tok, map[string]string{"password": "Welkom-partner-2026"}, 200)
	guest.do("GET", "/api/v1/me", nil, 200)
	guest.do("GET", "/api/v1/auth/invite/"+tok, nil, 404)

	// With an admin account the token can be switched off.
	admin.do("PUT", "/api/v1/users/"+nu["id"].(string), map[string]any{"username": "extern@partner.nl", "isAdmin": true}, 200)
	admin.do("PUT", "/api/v1/settings/auth", map[string]bool{"tokenLogin": false}, 200)
	newClient(t, ts.URL).do("POST", "/api/v1/auth/login", map[string]string{"token": token}, 401)

	if ev := admin.list("/api/v1/activity?limit=200"); len(ev) == 0 {
		t.Log("activity log is written asynchronously")
	}
}

func TestClientIPBehindProxy(t *testing.T) {
	s := &Server{trusted: ParseCIDRs([]string{"10.0.0.5"})}
	r, _ := http.NewRequest("GET", "/", nil)
	r.RemoteAddr = "10.0.0.5:5555"
	r.Header.Set("X-Forwarded-For", "1.2.3.4, 10.0.0.5")
	if ip := s.clientIP(r); ip != "1.2.3.4" {
		t.Fatalf("via proxy: %s", ip)
	}
	r.RemoteAddr = "8.8.8.8:1"
	if ip := s.clientIP(r); ip != "8.8.8.8" {
		t.Fatalf("spoofed header trusted: %s", ip)
	}
}

func (c *client) list2(t *testing.T, path string, body any) []any {
	t.Helper()
	b, _ := json.Marshal(body)
	resp, err := c.c.Post(c.ts+path, "application/json", bytes.NewReader(b))
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	var out []any
	json.NewDecoder(resp.Body).Decode(&out)
	return out
}
