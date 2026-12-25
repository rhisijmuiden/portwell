package server

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
)

type obj = map[string]any

func writeFile(t *testing.T, p, data string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(data), 0o644); err != nil {
		t.Fatal(err)
	}
}

func readFile(t *testing.T, p string) string {
	t.Helper()
	b, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func missing(p string) bool { _, err := os.Stat(p); return os.IsNotExist(err) }

// syncWait waits until a job has n runs and nothing is running, and returns
// the last one.
func syncWait(t *testing.T, c *client, id string, n int) obj {
	t.Helper()
	for range 400 {
		j := c.do("GET", "/api/v1/sync/jobs/"+id, nil, 200)
		recent := j["recent"].([]any)
		if j["active"] == nil && len(recent) >= n {
			if n == 0 {
				return j
			}
			run := recent[0].(obj)
			delete(j, "recent")
			run["job"] = j
			return run
		}
		time.Sleep(25 * time.Millisecond)
	}
	t.Fatalf("job %s did not finish", id)
	return nil
}

func storageEnd(id, p string) obj { return obj{"kind": "storage", "backendId": id, "path": p} }

func TestSyncServerJob(t *testing.T) {
	e := protectSetup(t)
	nas := filepath.Join(t.TempDir(), "nas")
	b := e.admin.do("POST", "/api/v1/storage/backends", obj{"name": "NAS", "type": "local", "config": obj{"path": nas}}, 201)
	nasID := b["id"].(string)
	writeFile(t, filepath.Join(e.root, "music/a.wav"), "one")
	writeFile(t, filepath.Join(nas, "music/b.wav"), "two")

	cfg := obj{"a": storageEnd(e.backendID, "/music"), "b": storageEnd(nasID, "/music"), "mode": "two_way", "deleteOnA": true, "deleteOnB": false, "recoverable": true}
	e.admin.do("POST", "/api/v1/sync/jobs", obj{"name": "Bad", "config": obj{"a": storageEnd(e.backendID, "/music"), "b": storageEnd(e.backendID, "/music/x")}}, 400)
	j := e.admin.do("POST", "/api/v1/sync/jobs", obj{"name": "Music", "enabled": true, "config": cfg}, 201)
	id := j["id"].(string)
	if j["ownerId"] != "" || j["labels"].([]any)[1] != "NAS: /music" {
		t.Fatalf("%v", j)
	}

	// A preview tells what would happen and changes nothing.
	e.admin.do("POST", "/api/v1/sync/jobs/"+id+"/run", obj{"preview": true}, 202)
	syncWait(t, e.admin, id, 0)
	pv := e.admin.do("GET", "/api/v1/sync/jobs/"+id+"/preview", nil, 200)
	if items := e.admin.list("/api/v1/sync/runs/" + pv["id"].(string) + "/items"); len(items) != 2 || !missing(filepath.Join(nas, "music/a.wav")) {
		t.Fatalf("preview: %v", items)
	}

	e.admin.do("POST", "/api/v1/sync/jobs/"+id+"/run", nil, 202)
	if run := syncWait(t, e.admin, id, 1); run["status"] != "ok" || run["changes"].(float64) != 2 {
		t.Fatalf("%v", run)
	}
	if readFile(t, filepath.Join(nas, "music/a.wav")) != "one" || readFile(t, filepath.Join(e.root, "music/b.wav")) != "two" {
		t.Fatal("not synced")
	}

	// Deleted on the server: the NAS keeps it. Deleted on the NAS: the
	// server moves it to the recycle bin.
	os.Remove(filepath.Join(e.root, "music/a.wav"))
	os.Remove(filepath.Join(nas, "music/b.wav"))
	e.admin.do("POST", "/api/v1/sync/jobs/"+id+"/run", nil, 202)
	run := syncWait(t, e.admin, id, 2)
	if run["status"] != "ok" || missing(filepath.Join(nas, "music/a.wav")) || !missing(filepath.Join(e.root, "music/a.wav")) || !missing(filepath.Join(e.root, "music/b.wav")) {
		t.Fatalf("%v", run)
	}
	bin := e.admin.list("/api/v1/protection/bin")
	if len(bin) != 1 || bin[0].(obj)["path"] != "/music/b.wav" {
		t.Fatalf("bin: %v", bin)
	}
	code, csv := e.admin.raw("GET", "/api/v1/sync/runs/"+run["id"].(string)+"/export", nil)
	if code != 200 || !strings.Contains(csv, "delete,a,/b.wav") {
		t.Fatalf("export %d %s", code, csv)
	}

	// Storage in use cannot be removed, and jan sees none of this.
	e.admin.do("DELETE", "/api/v1/storage/backends/"+nasID, nil, 409)
	e.jan.do("GET", "/api/v1/sync/jobs", nil, 403)
	e.admin.do("PUT", "/api/v1/sync/settings", obj{"access": "everyone"}, 200)
	if l := e.jan.do("GET", "/api/v1/sync/jobs", nil, 200); len(l["jobs"].([]any)) != 0 {
		t.Fatalf("%v", l)
	}
	for _, p := range []string{"/api/v1/sync/jobs/" + id, "/api/v1/sync/runs/" + run["id"].(string), "/api/v1/sync/runs/" + run["id"].(string) + "/items", "/api/v1/sync/jobs/" + id + "/preview", "/api/v1/sync/jobs/" + id + "/conflicts"} {
		if code, _ := e.jan.raw("GET", p, nil); code != 404 {
			t.Errorf("jan got %d on %s", code, p)
		}
	}
	for _, p := range []string{"/run", "/cancel"} {
		e.jan.do("POST", "/api/v1/sync/jobs/"+id+p, nil, 404)
	}
	e.jan.do("DELETE", "/api/v1/sync/jobs/"+id, nil, 404)
	e.jan.do("PUT", "/api/v1/sync/jobs/"+id+"/enabled", obj{"enabled": false}, 404)
	e.jan.do("POST", "/api/v1/sync/jobs/"+id+"/takeover", nil, 403)
	e.jan.do("GET", "/api/v1/sync/settings", nil, 403)
}

func shareEnd(p string) obj { return obj{"kind": "share", "path": p} }

func TestSyncUserJobHoldAndTakeOver(t *testing.T) {
	e := protectSetup(t)
	smtp := startSMTP(t)
	_, port, _ := net.SplitHostPort(smtp.ln.Addr().String())
	p, _ := strconv.Atoi(port)
	e.admin.do("PUT", "/api/v1/settings/mail", obj{"enabled": true, "host": "127.0.0.1", "port": p, "security": "none", "auth": "none", "fromAddress": "files@example.com", "language": "en"}, 200)
	e.admin.do("POST", "/api/v1/users", obj{"username": "boss", "email": "boss@example.com", "password": "Sterk-wachtwoord-1", "isAdmin": true}, 201)
	e.admin.do("POST", "/api/v1/shares", obj{"name": "Archive", "backendId": e.backendID, "path": "/archive",
		"grants": []obj{{"subjectType": "user", "subjectId": e.janID, "permissions": []string{"list", "download"}}}}, 201)
	set := obj{"access": "selected", "groups": []string{e.groupID}, "minMinutes": 15, "maxJobs": 2}
	e.admin.do("PUT", "/api/v1/sync/settings", set, 200)
	if s := e.jan.do("GET", "/api/v1/auth/session", nil, 200); s["sync"] != true {
		t.Fatalf("%v", s)
	}
	writeFile(t, filepath.Join(e.root, "home/jan/in/x.mp3"), "x")

	make := func(name string, a, b obj, extra obj) obj {
		c := obj{"a": a, "b": b, "mode": "two_way", "deleteOnA": true, "deleteOnB": true}
		for k, v := range extra {
			c[k] = v
		}
		return obj{"name": name, "enabled": true, "config": c}
	}
	bad := func(what string, in obj) {
		t.Helper()
		if code, body := e.jan.raw2("POST", "/api/v1/sync/jobs", in); code != 400 {
			t.Errorf("%s: %d %s", what, code, body)
		}
	}
	bad("storage", make("x", storageEnd(e.backendID, "/home"), shareEnd("/Home/out"), nil))
	bad("read only target", make("x", shareEnd("/Home/in"), shareEnd("/Archive"), nil))
	bad("no access", make("x", shareEnd("/Home/in"), shareEnd("/Secret"), nil))
	bad("escape", make("x", shareEnd("/Home/../../in"), shareEnd("/Home/in/x"), nil))
	bad("too often", make("x", shareEnd("/Home/in"), shareEnd("/Home/out"), obj{"schedule": obj{"mode": "minutes", "every": 1}}))
	bad("reserved", make("x", shareEnd("/Home/in"), shareEnd("/Team/.portwell"), nil))

	j := e.jan.do("POST", "/api/v1/sync/jobs", make("Radio", shareEnd("/Home/in"), shareEnd("/Home/out"), obj{"recoverable": false, "schedule": obj{"mode": "minutes", "every": 15}, "notify": obj{"on": "failure", "emails": []string{"victim@example.com"}}}), 201)
	id := j["id"].(string)
	c := j["config"].(obj)
	if j["ownerId"] != e.janID || c["recoverable"] != true || len(c["notify"].(obj)["emails"].([]any)) != 0 || c["a"].(obj)["resolved"] != nil {
		t.Fatalf("%v", j)
	}
	e.jan.do("POST", "/api/v1/sync/jobs/"+id+"/run", nil, 202)
	if run := syncWait(t, e.jan, id, 1); run["status"] != "ok" {
		t.Fatalf("%v", run)
	}
	if readFile(t, filepath.Join(e.root, "home/jan/out/x.mp3")) != "x" {
		t.Fatal("not synced")
	}
	e.jan.do("POST", "/api/v1/sync/jobs", make("Second", shareEnd("/Home/in"), shareEnd("/Home/other"), nil), 201)
	e.jan.do("POST", "/api/v1/sync/jobs", make("Third", shareEnd("/Home/in"), shareEnd("/Home/third"), nil), 409)

	// An administrator sees the job, but does not change it for jan.
	if v := e.admin.do("GET", "/api/v1/sync/jobs/"+id, nil, 200); v["own"] != false || v["labels"].([]any)[0] != "Disk: /home/jan/in" {
		t.Fatalf("%v", v)
	}
	e.admin.do("PUT", "/api/v1/sync/jobs/"+id, make("Mine", shareEnd("/Home/in"), shareEnd("/Home/out"), nil), 409)

	// The rights are checked at every run, not only when the job is made.
	grants := []obj{{"subjectType": "group", "subjectId": e.groupID, "permissions": []string{"list", "download"}}}
	var homeID string
	for _, s := range e.admin.list("/api/v1/shares") {
		if s.(obj)["name"] == "Home" {
			homeID = s.(obj)["id"].(string)
		}
	}
	e.admin.do("PUT", "/api/v1/shares/"+homeID+"/grants", grants, 200)
	writeFile(t, filepath.Join(e.root, "home/jan/in/y.mp3"), "y")
	e.jan.do("POST", "/api/v1/sync/jobs/"+id+"/run", nil, 202)
	if run := syncWait(t, e.jan, id, 2); run["status"] != "failed" || !missing(filepath.Join(e.root, "home/jan/out/y.mp3")) {
		t.Fatalf("%v", run)
	}
	grants[0]["permissions"] = nil
	e.admin.do("PUT", "/api/v1/shares/"+homeID+"/grants", grants, 200)

	// Disabling the account holds its jobs at once and tells the admins.
	jan := obj{"username": "jan", "email": "jan@example.com", "disabled": true}
	e.admin.do("PUT", "/api/v1/users/"+e.janID, jan, 200)
	v := e.admin.do("GET", "/api/v1/sync/jobs/"+id, nil, 200)
	if v["held"] != true || v["holdReason"] != "disabled" {
		t.Fatalf("%v", v)
	}
	e.admin.do("POST", "/api/v1/sync/jobs/"+id+"/run", nil, 409)
	smtp.wait(t, "boss@example.com", "Radio")

	jan["disabled"] = false
	e.admin.do("PUT", "/api/v1/users/"+e.janID, jan, 200)
	if v := e.admin.do("GET", "/api/v1/sync/jobs/"+id, nil, 200); v["held"] != false {
		t.Fatalf("still held: %v", v)
	}
	// A deleted account keeps its jobs too, until somebody takes them over.
	e.admin.do("DELETE", "/api/v1/users/"+e.janID, nil, 200)
	if v := e.admin.do("GET", "/api/v1/sync/jobs/"+id, nil, 200); v["held"] != true || v["holdReason"] != "deleted" {
		t.Fatalf("%v", v)
	}
	os.Remove(filepath.Join(e.root, "home/jan/out/x.mp3"))
	v = e.admin.do("POST", "/api/v1/sync/jobs/"+id+"/takeover", nil, 200)
	if v["held"] != false || v["ownerId"] != "" || v["ownerName"] != "admin-token" || v["config"].(obj)["a"].(obj)["path"] != "/home/jan/in" {
		t.Fatalf("%v", v)
	}
	e.admin.do("POST", "/api/v1/sync/jobs/"+id+"/run", nil, 202)
	// It still knows the file was there: this is a deletion, not a new file.
	if run := syncWait(t, e.admin, id, 3); run["status"] != "ok" || !missing(filepath.Join(e.root, "home/jan/in/x.mp3")) || missing(filepath.Join(e.root, "home/jan/out/y.mp3")) {
		t.Fatalf("%v", run)
	}
}

func (c *client) raw2(method, p string, body any) (int, string) {
	c.t.Helper()
	b, _ := json.Marshal(body)
	req, _ := http.NewRequest(method, c.ts+p, bytes.NewReader(b))
	req.Header.Set("Content-Type", "application/json")
	resp, err := c.c.Do(req)
	if err != nil {
		c.t.Fatal(err)
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, string(raw)
}

// wait waits for a mail that holds all of the given texts.
func (f *fakeSMTP) wait(t *testing.T, texts ...string) {
	t.Helper()
	for range 200 {
		f.mu.Lock()
		for _, m := range f.msgs {
			m = strings.ReplaceAll(m, "=\r\n", "")
			ok := true
			for _, x := range texts {
				ok = ok && strings.Contains(m, x)
			}
			if ok {
				f.mu.Unlock()
				return
			}
		}
		f.mu.Unlock()
		time.Sleep(25 * time.Millisecond)
	}
	t.Fatalf("no mail with %v", texts)
}

func (f *fakeSMTP) count() int { f.mu.Lock(); defer f.mu.Unlock(); return len(f.msgs) }

func TestSyncRetriesBeforeMail(t *testing.T) {
	e := protectSetup(t)
	smtp := startSMTP(t)
	_, port, _ := net.SplitHostPort(smtp.ln.Addr().String())
	p, _ := strconv.Atoi(port)
	e.admin.do("PUT", "/api/v1/settings/mail", obj{"enabled": true, "host": "127.0.0.1", "port": p, "security": "none", "auth": "none", "fromAddress": "files@example.com", "language": "en"}, 200)
	j := e.admin.do("POST", "/api/v1/sync/jobs", obj{"name": "Broken", "enabled": true, "config": obj{
		"a": storageEnd(e.backendID, "/nowhere"), "b": storageEnd(e.backendID, "/copy"), "mode": "backup", "retries": 2, "retryMinutes": 7,
		"schedule": obj{"mode": "daily", "time": "03:00"}, "notify": obj{"on": "failure", "emails": []string{"ops@example.com"}}}}, 201)
	id := j["id"].(string)
	for i := 1; i <= 4; i++ {
		e.admin.do("POST", "/api/v1/sync/jobs/"+id+"/run", nil, 202)
		run := syncWait(t, e.admin, id, i)
		job := run["job"].(obj)
		if run["status"] != "failed" || job["enabled"] != true || int(job["failures"].(float64)) != i {
			t.Fatalf("run %d: %v", i, run)
		}
		next, _ := time.Parse(time.RFC3339, job["nextRunAt"].(string))
		if soon := time.Until(next) < 8*time.Minute; soon != (i <= 2) && time.Now().Hour() != 2 {
			t.Fatalf("run %d: next %s", i, next)
		}
		if i == 3 {
			smtp.wait(t, "ops@example.com", "Broken")
		} else if want := map[int]int{1: 0, 2: 0, 4: 1}[i]; smtp.count() != want {
			t.Fatalf("run %d: %d mails", i, smtp.count())
		}
	}
	writeFile(t, filepath.Join(e.root, "nowhere/x"), "1")
	e.admin.do("POST", "/api/v1/sync/jobs/"+id+"/run", nil, 202)
	if run := syncWait(t, e.admin, id, 5); run["status"] != "ok" || run["job"].(obj)["failures"].(float64) != 0 {
		t.Fatalf("%v", run)
	}
	smtp.wait(t, "works again")
}

func TestSyncApproveAndConflict(t *testing.T) {
	e := protectSetup(t)
	a, b := filepath.Join(e.root, "a"), filepath.Join(e.root, "b")
	for i := range 40 {
		writeFile(t, filepath.Join(a, fmt.Sprintf("f%02d", i)), "x")
	}
	j := e.admin.do("POST", "/api/v1/sync/jobs", obj{"name": "Guarded", "enabled": true, "config": obj{
		"a": storageEnd(e.backendID, "/a"), "b": storageEnd(e.backendID, "/b"), "mode": "two_way", "deleteOnA": true, "deleteOnB": true, "conflict": "ask"}}, 201)
	id := j["id"].(string)
	run := func(n int, body any, want string) obj {
		t.Helper()
		e.admin.do("POST", "/api/v1/sync/jobs/"+id+"/run", body, 202)
		r := syncWait(t, e.admin, id, n)
		if r["status"] != want {
			t.Fatalf("run %d: %v", n, r)
		}
		return r
	}
	first := run(1, nil, "ok")
	e.admin.do("POST", "/api/v1/sync/jobs/"+id+"/run", obj{"approve": first["id"]}, 400)
	os.RemoveAll(a)
	os.MkdirAll(a, 0o755)
	r := run(2, nil, "blocked")
	if r["summary"].(obj)["reason"] != "empty" || missing(filepath.Join(b, "f00")) {
		t.Fatalf("%v", r)
	}
	run(3, obj{"approve": r["id"]}, "ok")
	if !missing(filepath.Join(b, "f00")) {
		t.Fatal("not deleted after approval")
	}

	writeFile(t, filepath.Join(a, "doc"), "base")
	run(4, nil, "ok")
	writeFile(t, filepath.Join(a, "doc"), "from a")
	writeFile(t, filepath.Join(b, "doc"), "from the other")
	run(5, nil, "ok")
	list := e.admin.list("/api/v1/sync/jobs/" + id + "/conflicts")
	if len(list) != 1 {
		t.Fatalf("%v", list)
	}
	e.admin.do("POST", "/api/v1/sync/jobs/"+id+"/conflicts", obj{"keys": []any{list[0].(obj)["key"]}, "choice": "b"}, 200)
	last := syncWait(t, e.admin, id, 6)
	if readFile(t, filepath.Join(a, "doc")) != "from the other" || len(e.admin.list("/api/v1/sync/jobs/"+id+"/conflicts")) != 0 {
		t.Fatalf("not resolved: %v %v", last, e.admin.list("/api/v1/sync/runs/"+last["id"].(string)+"/items"))
	}
}

func TestSyncRemoteGuard(t *testing.T) {
	e := protectSetup(t)
	e.admin.do("PUT", "/api/v1/sync/settings", obj{"access": "everyone"}, 200)
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	hit := make(chan struct{}, 10)
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			hit <- struct{}{}
			c.Close()
		}
	}()
	port := ln.Addr().(*net.TCPAddr).Port
	remote := func(host string) obj {
		return obj{"type": "ftp", "config": obj{"host": host, "port": port, "username": "dj", "password": "secret", "path": "/etc", "root": "/x"}}
	}
	for _, host := range []string{"127.0.0.1", "localhost", "[::1]", "::ffff:127.0.0.1", "0.0.0.0", "169.254.169.254", "10.1.2.3"} {
		code, body := e.jan.raw2("POST", "/api/v1/sync/remote/browse", obj{"remote": remote(host), "path": "/"})
		if code != 502 {
			t.Errorf("%s: %d %s", host, code, body)
		}
	}
	select {
	case <-hit:
		t.Fatal("connected to an internal address")
	default:
	}
	// Also when the job runs.
	cfg := obj{"a": obj{"kind": "remote", "path": "/", "remote": remote("127.0.0.1")}, "b": shareEnd("/Home/ftp"), "mode": "backup"}
	j := e.jan.do("POST", "/api/v1/sync/jobs", obj{"name": "FTP", "enabled": false, "config": cfg}, 201)
	id := j["id"].(string)
	rc := j["config"].(obj)["a"].(obj)["remote"].(obj)
	if rc["config"].(obj)["password"] != secretMask || rc["guarded"] != true {
		t.Fatalf("%v", rc)
	}
	e.jan.do("POST", "/api/v1/sync/jobs/"+id+"/run", nil, 202)
	if run := syncWait(t, e.jan, id, 1); run["status"] != "failed" || !strings.Contains(run["error"].(string), "inside the network") {
		t.Fatalf("%v", run)
	}
	// A saved password only goes to the server it was entered for.
	r2 := remote("evil.example.com")
	r2["config"].(obj)["password"] = secretMask
	cfg["a"].(obj)["remote"] = r2
	e.jan.do("PUT", "/api/v1/sync/jobs/"+id, obj{"name": "FTP", "config": cfg}, 400)
	e.jan.do("POST", "/api/v1/sync/remote/browse", obj{"jobId": id, "side": "a", "remote": r2, "path": "/"}, 400)
	// It stays guarded after an administrator takes the job over.
	v := e.admin.do("POST", "/api/v1/sync/jobs/"+id+"/takeover", nil, 200)
	if v["config"].(obj)["a"].(obj)["remote"].(obj)["guarded"] != true {
		t.Fatalf("%v", v)
	}
	// Also after the administrator saves it, as long as it is that server.
	acfg := v["config"].(obj)
	save := func(host string) bool {
		t.Helper()
		acfg["a"].(obj)["remote"] = remote(host)
		w := e.admin.do("PUT", "/api/v1/sync/jobs/"+id, obj{"name": "Mine", "config": acfg}, 200)
		return w["config"].(obj)["a"].(obj)["remote"].(obj)["guarded"] == true
	}
	if !save("127.0.0.1") {
		t.Fatal("the guard is gone after saving")
	}
	if code, body := e.admin.raw2("POST", "/api/v1/sync/remote/browse", obj{"jobId": id, "side": "a", "remote": remote("127.0.0.1"), "path": "/"}); code != 502 || !strings.Contains(body, "inside the network") {
		t.Fatalf("%d %s", code, body)
	}
	if save("files.example.com") {
		t.Fatal("a server the administrator entered is guarded")
	}
	// Once allowed, users can reach it.
	e.admin.do("PUT", "/api/v1/sync/settings", obj{"networks": []string{"127.0.0.0/8"}}, 200)
	if code, body := e.jan.raw2("POST", "/api/v1/sync/remote/browse", obj{"remote": remote("127.0.0.1"), "path": "/"}); code != 502 || !strings.Contains(body, "no connection with this server") {
		t.Fatalf("%d %s", code, body) // without what exactly went wrong
	}
	select {
	case <-hit:
	case <-time.After(3 * time.Second):
		t.Fatal("an allowed address was refused")
	}
	e.admin.do("PUT", "/api/v1/sync/settings", obj{"remotes": false}, 200)
	e.jan.do("POST", "/api/v1/sync/remote/browse", obj{"remote": remote("127.0.0.1"), "path": "/"}, 502)
}

func TestSyncDigest(t *testing.T) {
	e := protectSetup(t)
	e.admin.do("PUT", "/api/v1/sync/settings", obj{"access": "everyone"}, 200)
	d := e.jan.do("GET", "/api/v1/sync/digest", nil, 200)
	if d["every"] != "off" || d["email"] != "jan@example.com" {
		t.Fatalf("%v", d)
	}
	d = e.jan.do("PUT", "/api/v1/sync/digest", obj{"every": "daily", "time": "07:30", "all": true}, 200)
	if d["every"] != "daily" || d["all"] != false {
		t.Fatalf("%v", d)
	}
	e.jan.do("PUT", "/api/v1/sync/digest", obj{"every": "daily", "time": "25:00"}, 400)
	e.admin.do("PUT", "/api/v1/sync/digest", obj{"every": "daily"}, 400) // token sign-in has no address
}

// Rights that end during a run stop it.
func TestSyncStopsWhenRightsEnd(t *testing.T) {
	e := protectSetup(t)
	e.admin.do("PUT", "/api/v1/sync/settings", obj{"access": "everyone"}, 200)
	sh := e.admin.do("POST", "/api/v1/shares", obj{"name": "Music", "backendId": e.backendID, "path": "/music",
		"grants": []obj{{"subjectType": "user", "subjectId": e.janID, "permissions": []string{"list", "download"}}}}, 201)
	writeFile(t, filepath.Join(e.root, "music/long.wav"), strings.Repeat("x", 3<<20))
	j := e.jan.do("POST", "/api/v1/sync/jobs", obj{"name": "Copy", "enabled": false, "config": obj{"a": shareEnd("/Music"), "b": shareEnd("/Home/music"), "mode": "backup", "limitKBps": 64}}, 201)
	id := j["id"].(string)
	e.jan.do("POST", "/api/v1/sync/jobs/"+id+"/run", nil, 202)
	time.Sleep(300 * time.Millisecond)
	e.admin.do("DELETE", "/api/v1/shares/"+sh["id"].(string), nil, 200)
	if run := syncWait(t, e.jan, id, 1); run["status"] != "cancelled" || !strings.Contains(run["error"].(string), "Stopped") {
		t.Fatalf("%v", run)
	}
}

// A job of the server does not wait for the run of a user.
func TestSyncServerJobGoesFirst(t *testing.T) {
	e := protectSetup(t)
	e.admin.do("PUT", "/api/v1/sync/settings", obj{"access": "everyone"}, 200)
	writeFile(t, filepath.Join(e.root, "home/jan/in/long.wav"), strings.Repeat("x", 3<<20))
	j := e.jan.do("POST", "/api/v1/sync/jobs", obj{"name": "Slow", "enabled": false, "config": obj{"a": shareEnd("/Home/in"), "b": shareEnd("/Home/out"), "mode": "backup", "limitKBps": 64}}, 201)
	id := j["id"].(string)
	e.jan.do("POST", "/api/v1/sync/jobs/"+id+"/run", nil, 202)
	time.Sleep(200 * time.Millisecond)
	k := e.admin.do("POST", "/api/v1/sync/jobs", obj{"name": "Server", "enabled": false, "config": obj{"a": storageEnd(e.backendID, "/home"), "b": storageEnd(e.backendID, "/copy"), "mode": "backup"}}, 201)
	kid := k["id"].(string)
	e.admin.do("POST", "/api/v1/sync/jobs/"+kid+"/run", nil, 202)
	if run := syncWait(t, e.admin, kid, 1); run["status"] != "ok" {
		t.Fatalf("%v", run)
	}
	runs := e.jan.list("/api/v1/sync/runs?job=" + id)
	first := runs[len(runs)-1].(obj)
	if first["status"] != "cancelled" || !strings.Contains(first["error"].(string), "job of the server") {
		t.Fatalf("%v", first)
	}
	for end := time.Now().Add(5 * time.Second); len(e.jan.list("/api/v1/sync/runs?job="+id)) < 2; time.Sleep(50 * time.Millisecond) {
		if time.Now().After(end) {
			t.Fatal("the job of the user did not come back")
		}
	}
	e.jan.do("DELETE", "/api/v1/sync/jobs/"+id, nil, 200)
}
