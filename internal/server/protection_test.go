package server

import (
	"encoding/binary"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func (c *client) raw(method, path string, body io.Reader) (int, string) {
	c.t.Helper()
	req, _ := http.NewRequest(method, c.ts+path, body)
	resp, err := c.c.Do(req)
	if err != nil {
		c.t.Fatal(err)
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, string(b)
}

type protectEnv struct {
	admin, jan *client
	root       string
	backendID  string
	janID      string
	groupID    string
	teamID     string
}

func protectSetup(t *testing.T) protectEnv {
	ts, token := setup(t)
	e := protectEnv{admin: newClient(t, ts.URL), jan: newClient(t, ts.URL)}
	e.admin.do("POST", "/api/v1/auth/login", map[string]string{"token": token}, 200)
	e.root = filepath.Join(t.TempDir(), "data")
	b := e.admin.do("POST", "/api/v1/storage/backends", map[string]any{"name": "Disk", "type": "local", "config": map[string]any{"path": e.root}}, 201)
	e.backendID = b["id"].(string)
	g := e.admin.do("POST", "/api/v1/groups", map[string]any{"name": "Staff", "defaultPerms": []string{"read", "write", "delete"}}, 201)
	e.groupID = g["id"].(string)
	sh := e.admin.do("POST", "/api/v1/shares", map[string]any{
		"name": "Team", "backendId": e.backendID, "path": "/",
		"grants": []map[string]any{{"subjectType": "group", "subjectId": e.groupID, "permissions": nil}},
	}, 201)
	e.teamID = sh["id"].(string)
	e.admin.do("POST", "/api/v1/shares", map[string]any{
		"name": "Home", "backendId": e.backendID, "path": "/home/{username}",
		"grants": []map[string]any{{"subjectType": "group", "subjectId": e.groupID, "permissions": nil}},
	}, 201)
	u := e.admin.do("POST", "/api/v1/users", map[string]any{"username": "jan", "email": "jan@example.com", "password": "Sterk-wachtwoord-1", "groupIds": []string{e.groupID}}, 201)
	e.janID = u["id"].(string)
	e.jan.do("POST", "/api/v1/auth/login/password", map[string]string{"username": "jan", "password": "Sterk-wachtwoord-1"}, 200)
	return e
}

func (e protectEnv) upload(t *testing.T, p, body string, overwrite bool) (int, string) {
	t.Helper()
	q := "/api/v1/files/upload?path=" + url.QueryEscape(p)
	if overwrite {
		q += "&overwrite=1"
	}
	return e.jan.raw("PUT", q, strings.NewReader(body))
}

func TestRecycleBinAndVersions(t *testing.T) {
	e := protectSetup(t)

	if code, body := e.upload(t, "/Team/report.txt", "version one", false); code != 201 {
		t.Fatalf("upload: %d %s", code, body)
	}
	if code, body := e.upload(t, "/Team/report.txt", "version two!", true); code != 201 {
		t.Fatalf("overwrite: %d %s", code, body)
	}
	// The old content is a version.
	v := e.jan.do("GET", "/api/v1/files/versions?path=/Team/report.txt", nil, 200)
	vs := v["versions"].([]any)
	if len(vs) != 1 || vs[0].(map[string]any)["size"].(float64) != 11 {
		t.Fatalf("versions: %v", v)
	}
	vid := vs[0].(map[string]any)["id"].(string)
	if code, body := e.jan.raw("GET", "/api/v1/files/versions/"+vid+"/download?path=/Team/report.txt", nil); code != 200 || body != "version one" {
		t.Fatalf("version download: %d %q", code, body)
	}
	// The reserved folder is invisible and unreachable.
	if _, err := os.Stat(filepath.Join(e.root, ".portwell", "versions")); err != nil {
		t.Fatalf("versions folder: %v", err)
	}
	list := e.jan.do("GET", "/api/v1/files?path=/Team", nil, 200)
	for _, x := range list["entries"].([]any) {
		if strings.HasPrefix(x.(map[string]any)["name"].(string), ".portwell") {
			t.Fatalf("reserved folder listed: %v", list)
		}
	}
	e.jan.do("GET", "/api/v1/files/stat?path=/Team/.portwell", nil, 404)
	if code, _ := e.jan.raw("GET", "/api/v1/files/download?path=/Team/.portwell/versions/"+vid, nil); code != 404 {
		t.Fatalf("reserved download: %d", code)
	}
	e.jan.do("POST", "/api/v1/files/mkdir", map[string]string{"path": "/Team/.portwell"}, 403)

	// Restoring the version keeps the current content as a version too.
	e.jan.do("POST", "/api/v1/files/versions/"+vid+"/restore", map[string]string{"path": "/Team/report.txt"}, 200)
	if code, body := e.jan.raw("GET", "/api/v1/files/download?path=/Team/report.txt", nil); code != 200 || body != "version one" {
		t.Fatalf("after restore: %d %q", code, body)
	}
	v = e.jan.do("GET", "/api/v1/files/versions?path=/Team/report.txt", nil, 200)
	if vs := v["versions"].([]any); len(vs) != 1 || vs[0].(map[string]any)["size"].(float64) != 12 {
		t.Fatalf("versions after restore: %v", v)
	}

	// Versions follow a rename.
	e.jan.do("POST", "/api/v1/files/move", map[string]any{"from": []string{"/Team/report.txt"}, "to": "/Team/final.txt"}, 200)
	v = e.jan.do("GET", "/api/v1/files/versions?path=/Team/final.txt", nil, 200)
	if len(v["versions"].([]any)) != 1 {
		t.Fatalf("versions did not follow the rename: %v", v)
	}

	// Delete goes to the recycle bin; restore puts it back.
	e.upload(t, "/Team/docs/a.txt", "aaa", false)
	e.jan.do("POST", "/api/v1/files/delete", map[string]any{"paths": []string{"/Team/final.txt", "/Team/docs"}}, 200)
	if _, err := os.Stat(filepath.Join(e.root, "final.txt")); !os.IsNotExist(err) {
		t.Fatalf("file still there: %v", err)
	}
	bin := e.jan.do("GET", "/api/v1/files/trash", nil, 200)
	items := bin["items"].([]any)
	if len(items) != 2 {
		t.Fatalf("bin: %v", bin)
	}
	var fileID, dirID string
	for _, x := range items {
		m := x.(map[string]any)
		switch m["viewPath"] {
		case "/Team/final.txt":
			fileID = m["id"].(string)
		case "/Team/docs":
			dirID = m["id"].(string)
			if m["isDir"] != true || m["size"].(float64) != 3 {
				t.Fatalf("folder entry: %v", m)
			}
		}
	}
	if fileID == "" || dirID == "" {
		t.Fatalf("bin paths: %v", items)
	}
	// Another user without access to Team cannot see or restore it.
	e.admin.do("POST", "/api/v1/users", map[string]any{"username": "kim", "password": "Sterk-wachtwoord-1"}, 201)
	kim := newClient(t, e.jan.ts)
	kim.do("POST", "/api/v1/auth/login/password", map[string]string{"username": "kim", "password": "Sterk-wachtwoord-1"}, 200)
	if b := kim.do("GET", "/api/v1/files/trash", nil, 200); len(b["items"].([]any)) != 0 {
		t.Fatalf("kim sees: %v", b)
	}
	kim.do("POST", "/api/v1/files/trash/restore", map[string]any{"ids": []string{fileID}}, 403)

	// A new file with the same name: the restore gets a suffix.
	e.upload(t, "/Team/final.txt", "new", false)
	r := e.jan.do("POST", "/api/v1/files/trash/restore", map[string]any{"ids": []string{fileID, dirID}}, 200)
	got := r["restored"].([]any)
	if len(got) != 2 || got[0] != "/Team/final (restored).txt" || got[1] != "/Team/docs" {
		t.Fatalf("restored: %v", r)
	}
	if b, _ := os.ReadFile(filepath.Join(e.root, "docs", "a.txt")); string(b) != "aaa" {
		t.Fatalf("folder content: %q", b)
	}
	// Purge removes for good.
	e.jan.do("POST", "/api/v1/files/delete", map[string]any{"paths": []string{"/Team/final.txt"}}, 200)
	bin = e.jan.do("GET", "/api/v1/files/trash", nil, 200)
	id := bin["items"].([]any)[0].(map[string]any)["id"].(string)
	e.jan.do("POST", "/api/v1/files/trash/delete", map[string]any{"ids": []string{id}}, 200)
	if ents, _ := os.ReadDir(filepath.Join(e.root, ".portwell", "trash")); len(ents) != 0 {
		t.Fatalf("trash folder not emptied: %v", ents)
	}
	// Temporary files skip the bin.
	e.upload(t, "/Team/~$lock.docx", "x", false)
	e.jan.do("POST", "/api/v1/files/delete", map[string]any{"paths": []string{"/Team/~$lock.docx"}}, 200)
	if b := e.jan.do("GET", "/api/v1/files/trash", nil, 200); len(b["items"].([]any)) != 0 {
		t.Fatalf("temp file in bin: %v", b)
	}

	// Admin overview and settings.
	st := e.admin.do("GET", "/api/v1/protection/stats", nil, 200)
	if st["versionCount"].(float64) < 1 {
		t.Fatalf("stats: %v", st)
	}
	set := e.admin.do("GET", "/api/v1/settings/protection", nil, 200)
	set["trash"].(map[string]any)["enabled"] = false
	e.admin.do("PUT", "/api/v1/settings/protection", set, 200)
	e.upload(t, "/Team/gone.txt", "bye", false)
	e.jan.do("POST", "/api/v1/files/delete", map[string]any{"paths": []string{"/Team/gone.txt"}}, 200)
	if b := e.jan.do("GET", "/api/v1/files/trash", nil, 200); len(b["items"].([]any)) != 0 {
		t.Fatalf("bin used while off: %v", b)
	}
	set["trash"].(map[string]any)["days"] = 0
	e.admin.do("PUT", "/api/v1/settings/protection", set, 400)
}

func TestQuota(t *testing.T) {
	e := protectSetup(t)
	// 1 KB for the group's members; personal storage only.
	e.admin.do("PUT", "/api/v1/quotas", map[string]any{"scope": "group", "subjectId": e.groupID, "limitBytes": 1024}, 200)
	e.admin.do("PUT", "/api/v1/quotas", map[string]any{"scope": "group", "subjectId": e.groupID, "limitBytes": 0}, 400)

	if code, body := e.upload(t, "/Home/a.bin", strings.Repeat("a", 800), false); code != 201 {
		t.Fatalf("upload: %d %s", code, body)
	}
	q := e.jan.do("GET", "/api/v1/me/quota", nil, 200)
	if q["limitBytes"].(float64) != 1024 || q["usedBytes"].(float64) != 800 {
		t.Fatalf("my quota: %v", q)
	}
	code, body := e.upload(t, "/Home/b.bin", strings.Repeat("b", 400), false)
	if code != http.StatusInsufficientStorage || !strings.Contains(body, "quota_exceeded") {
		t.Fatalf("over quota: %d %s", code, body)
	}
	if _, err := os.Stat(filepath.Join(e.root, "home", "jan", "b.bin")); !os.IsNotExist(err) {
		t.Fatalf("partial upload left behind: %v", err)
	}
	if b := e.jan.do("GET", "/api/v1/files/trash", nil, 200); len(b["items"].([]any)) != 0 {
		t.Fatalf("failed upload in bin: %v", b)
	}
	// Shared folders are not part of personal storage.
	if code, body := e.upload(t, "/Team/big.bin", strings.Repeat("c", 4000), false); code != 201 {
		t.Fatalf("team upload: %d %s", code, body)
	}
	// Replacing a file frees its old size.
	if code, body := e.upload(t, "/Home/a.bin", strings.Repeat("a", 900), true); code != 201 {
		t.Fatalf("replace within quota: %d %s", code, body)
	}
	// A user quota overrides the group; 0 = unlimited.
	e.admin.do("PUT", "/api/v1/quotas", map[string]any{"scope": "user", "subjectId": e.janID, "limitBytes": 0}, 200)
	if code, body := e.upload(t, "/Home/b.bin", strings.Repeat("b", 4000), false); code != 201 {
		t.Fatalf("unlimited: %d %s", code, body)
	}
	// Share quota.
	e.admin.do("PUT", "/api/v1/quotas", map[string]any{"scope": "share", "subjectId": e.teamID, "limitBytes": 5000}, 200)
	e.admin.do("POST", "/api/v1/quotas/recount", nil, 202)
	deadline := time.Now().Add(5 * time.Second)
	for {
		o := e.admin.do("GET", "/api/v1/quotas", nil, 200)["overview"].(map[string]any)
		var used float64
		for _, s := range o["shares"].([]any) {
			if m := s.(map[string]any); m["id"] == e.teamID {
				used = m["usedBytes"].(float64)
			}
		}
		// The Team share is the backend root, so it holds the home folders too.
		if used >= 4000 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("share usage not counted: %v", o)
		}
		time.Sleep(50 * time.Millisecond)
	}
	if code, _ := e.upload(t, "/Team/more.bin", strings.Repeat("d", 6000), false); code != http.StatusInsufficientStorage {
		t.Fatalf("share quota not enforced: %d", code)
	}
	e.admin.do("PUT", "/api/v1/quotas", map[string]any{"scope": "share", "subjectId": e.teamID, "limitBytes": nil}, 200)
	if code, _ := e.upload(t, "/Team/more.bin", strings.Repeat("d", 6000), false); code != 201 {
		t.Fatalf("after removing share quota: %d", code)
	}
}

// fakeClamd answers INSTREAM requests: content containing "EICAR" is
// infected.
func fakeClamd(t *testing.T) string {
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
			go func(c net.Conn) {
				defer c.Close()
				cmd := make([]byte, 0, 16)
				b := make([]byte, 1)
				for {
					if _, err := c.Read(b); err != nil {
						return
					}
					if b[0] == 0 {
						break
					}
					cmd = append(cmd, b[0])
				}
				switch string(cmd) {
				case "zPING":
					c.Write([]byte("PONG\x00"))
				case "zVERSION":
					c.Write([]byte("ClamAV 1.4.0/fake\x00"))
				case "zINSTREAM":
					var data []byte
					for {
						var n uint32
						if err := binary.Read(c, binary.BigEndian, &n); err != nil {
							return
						}
						if n == 0 {
							break
						}
						buf := make([]byte, n)
						if _, err := io.ReadFull(c, buf); err != nil {
							return
						}
						data = append(data, buf...)
					}
					if strings.Contains(string(data), "EICAR") {
						c.Write([]byte("stream: Eicar-Test-Signature FOUND\x00"))
					} else {
						c.Write([]byte("stream: OK\x00"))
					}
				}
			}(c)
		}
	}()
	return "tcp://" + ln.Addr().String()
}

func TestVirusScan(t *testing.T) {
	e := protectSetup(t)
	addr := fakeClamd(t)
	res := e.admin.do("POST", "/api/v1/settings/protection/antivirus/test", map[string]string{"address": addr}, 200)
	if res["ok"] != true || res["eicarDetected"] != true {
		t.Fatalf("test: %v", res)
	}
	set := e.admin.do("GET", "/api/v1/settings/protection", nil, 200)
	av := set["antivirus"].(map[string]any)
	av["enabled"], av["address"] = true, addr
	e.admin.do("PUT", "/api/v1/settings/protection", set, 200)

	if code, body := e.upload(t, "/Team/clean.txt", "hello", false); code != 201 {
		t.Fatalf("clean: %d %s", code, body)
	}
	code, body := e.upload(t, "/Team/bad.exe", "X5O!P%@AP EICAR test", false)
	if code != http.StatusUnprocessableEntity || !strings.Contains(body, "Eicar-Test-Signature") {
		t.Fatalf("infected: %d %s", code, body)
	}
	if _, err := os.Stat(filepath.Join(e.root, "bad.exe")); !os.IsNotExist(err) {
		t.Fatalf("infected file left: %v", err)
	}
	q := e.admin.list("/api/v1/protection/bin?kind=quarantine")
	if len(q) != 1 || q[0].(map[string]any)["detail"] != "Eicar-Test-Signature" {
		t.Fatalf("quarantine: %v", q)
	}
	// Users never see the quarantine.
	if b := e.jan.do("GET", "/api/v1/files/trash", nil, 200); len(b["items"].([]any)) != 0 {
		t.Fatalf("quarantine visible: %v", b)
	}
	qid := q[0].(map[string]any)["id"].(string)
	e.jan.do("POST", "/api/v1/files/trash/restore", map[string]any{"ids": []string{qid}}, 403)
	// Release (false positive) puts it back.
	e.admin.do("POST", "/api/v1/protection/bin/restore", map[string]any{"ids": []string{qid}}, 200)
	if b, _ := os.ReadFile(filepath.Join(e.root, "bad.exe")); !strings.Contains(string(b), "EICAR") {
		t.Fatalf("not released: %q", b)
	}
	if fis, _ := os.ReadDir(filepath.Join(e.root, ".portwell", "quarantine")); len(fis) != 0 {
		t.Fatalf("quarantine not empty: %v", fis)
	}

	// clamd unreachable: allowed by default, blocked when configured.
	av["address"] = "tcp://127.0.0.1:1"
	e.admin.do("PUT", "/api/v1/settings/protection", set, 200)
	if code, _ := e.upload(t, "/Team/unscanned.txt", "x", false); code != 201 {
		t.Fatalf("allow on error: %d", code)
	}
	av["onError"] = "block"
	e.admin.do("PUT", "/api/v1/settings/protection", set, 200)
	if code, body := e.upload(t, "/Team/blocked.txt", "x", false); code != http.StatusUnprocessableEntity || !strings.Contains(body, "scan_failed") {
		t.Fatalf("block on error: %d %s", code, body)
	}
}

func TestUploadRequest(t *testing.T) {
	e := protectSetup(t)
	e.upload(t, "/Team/inbox/secret.txt", "private", false)
	// Upload requests need write access.
	l := e.jan.do("POST", "/api/v1/me/links", map[string]any{
		"path": "/Team/inbox", "kind": "request", "title": "Annual report photos", "message": "Please send the photos.",
		"requireName": true, "notify": true, "maxUploads": 2,
	}, 201)
	if l["kind"] != "request" || l["allowUpload"] != true {
		t.Fatalf("link: %v", l)
	}
	tok := l["token"].(string)
	pub := newClient(t, e.jan.ts)
	info := pub.do("GET", "/api/v1/public/links/"+tok, nil, 200)
	if info["kind"] != "request" || info["title"] != "Annual report photos" || info["requireName"] != true || info["uploadsLeft"].(float64) != 2 {
		t.Fatalf("info: %v", info)
	}
	// No listing or download.
	pub.do("GET", "/api/v1/public/links/"+tok+"/list", nil, 400)
	if code, _ := pub.raw("GET", "/api/v1/public/links/"+tok+"/download?path=/secret.txt", nil); code != 403 {
		t.Fatalf("download allowed: %d", code)
	}
	if code, _ := pub.raw("GET", "/api/v1/public/links/"+tok+"/zip", nil); code != 403 {
		t.Fatalf("zip allowed: %d", code)
	}
	// A name is required.
	if code, _ := pub.raw("PUT", "/api/v1/public/links/"+tok+"/upload?path=/a.jpg", strings.NewReader("img")); code != 400 {
		t.Fatalf("no name: %d", code)
	}
	up := func(name string) int {
		code, _ := pub.raw("PUT", "/api/v1/public/links/"+tok+"/upload?from=Chris&email=chris@example.org&path=/"+name, strings.NewReader("img"))
		return code
	}
	if up("secret.txt") != 201 || up("b.jpg") != 201 {
		t.Fatal("uploads failed")
	}
	// Never overwrites: the first upload got a new name.
	if b, _ := os.ReadFile(filepath.Join(e.root, "inbox", "secret.txt")); string(b) != "private" {
		t.Fatalf("overwritten: %q", b)
	}
	// Limit reached: the link is used up.
	if up("c.jpg") != 404 {
		t.Fatal("limit not enforced")
	}
	mine := e.jan.list("/api/v1/me/links")
	if m := mine[0].(map[string]any); m["uploads"].(float64) != 2 || m["expired"] != true {
		t.Fatalf("after uploads: %v", m)
	}
	// The admin can turn requests off.
	ls := e.admin.do("GET", "/api/v1/settings/links", nil, 200)
	if ls["allowRequests"] != true {
		t.Fatalf("default: %v", ls)
	}
	ls["allowRequests"] = false
	e.admin.do("PUT", "/api/v1/settings/links", ls, 200)
	e.jan.do("POST", "/api/v1/me/links", map[string]any{"path": "/Team/inbox", "kind": "request"}, 400)
}
