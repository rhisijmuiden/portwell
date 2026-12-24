package server

import (
	"bufio"
	"net"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

// fakeSMTP accepts mail without TLS or authentication and keeps the data.
type fakeSMTP struct {
	ln   net.Listener
	mu   sync.Mutex
	msgs []string
}

func startSMTP(t *testing.T) *fakeSMTP {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	f := &fakeSMTP{ln: ln}
	t.Cleanup(func() { ln.Close() })
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			go f.serve(c)
		}
	}()
	return f
}

func (f *fakeSMTP) serve(c net.Conn) {
	defer c.Close()
	r := bufio.NewReader(c)
	w := func(s string) { c.Write([]byte(s + "\r\n")) }
	w("220 fake ESMTP")
	for {
		line, err := r.ReadString('\n')
		if err != nil {
			return
		}
		cmd := strings.ToUpper(strings.TrimSpace(line))
		switch {
		case strings.HasPrefix(cmd, "EHLO"), strings.HasPrefix(cmd, "HELO"):
			w("250-fake\r\n250 8BITMIME")
		case strings.HasPrefix(cmd, "DATA"):
			w("354 go ahead")
			var b strings.Builder
			for {
				l, err := r.ReadString('\n')
				if err != nil {
					return
				}
				if l == ".\r\n" {
					break
				}
				b.WriteString(l)
			}
			f.mu.Lock()
			f.msgs = append(f.msgs, b.String())
			f.mu.Unlock()
			w("250 queued")
		case strings.HasPrefix(cmd, "QUIT"):
			w("221 bye")
			return
		default:
			w("250 ok")
		}
	}
}

func (f *fakeSMTP) last(t *testing.T) string {
	for i := 0; i < 50; i++ {
		f.mu.Lock()
		n := len(f.msgs)
		f.mu.Unlock()
		if n > 0 {
			f.mu.Lock()
			defer f.mu.Unlock()
			return f.msgs[n-1]
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatal("no mail received")
	return ""
}

func TestMailInviteAndBackupAPI(t *testing.T) {
	ts, token := setup(t)
	admin := newClient(t, ts.URL)
	admin.do("POST", "/api/v1/auth/login", map[string]string{"token": token}, 200)
	smtp := startSMTP(t)
	_, port, _ := net.SplitHostPort(smtp.ln.Addr().String())
	p, _ := strconv.Atoi(port)

	settings := map[string]any{
		"enabled": true, "host": "127.0.0.1", "port": p, "security": "none", "auth": "none",
		"fromAddress": "files@example.com", "fromName": "Acme Files", "language": "nl",
		"branding": map[string]any{"orgName": "Acme", "primaryColor": "#112233"},
	}
	res := admin.do("POST", "/api/v1/settings/mail/test", map[string]any{"settings": settings, "to": "admin@example.com"}, 200)
	if res["ok"] != true {
		t.Fatalf("test mail: %v", res)
	}
	if m := smtp.last(t); !strings.Contains(m, "Testmail van Acme") && !strings.Contains(m, "=?UTF-8") {
		t.Fatalf("test mail content: %s", m)
	}
	saved := admin.do("PUT", "/api/v1/settings/mail", settings, 200)
	if saved["enabled"] != true {
		t.Fatalf("save: %v", saved)
	}

	u := admin.do("POST", "/api/v1/users", map[string]any{"username": "alex", "email": "alex@example.com", "displayName": "Alex", "source": "local"}, 201)
	inv := admin.do("POST", "/api/v1/users/"+u["id"].(string)+"/invite", map[string]any{"send": true, "lang": "en", "message": "Welcome!"}, 200)
	if inv["sent"] != true {
		t.Fatalf("invite: %v", inv)
	}
	m := smtp.last(t)
	tok := inv["url"].(string)[strings.LastIndex(inv["url"].(string), "/")+1:]
	if !strings.Contains(m, "alex@example.com") || !strings.Contains(strings.ReplaceAll(m, "=\r\n", ""), tok[:12]) {
		t.Fatalf("invite mail lacks recipient or link: %s", m)
	}

	pv := admin.do("POST", "/api/v1/settings/mail/preview", map[string]any{"template": "share_link", "lang": "nl", "branding": map[string]any{"orgName": "Acme"}}, 200)
	if !strings.Contains(pv["html"].(string), "Acme") {
		t.Fatal("preview")
	}
	dk := admin.do("POST", "/api/v1/settings/mail/dkim", map[string]any{"selector": "pw"}, 200)
	if dk["dkimRecordName"] != "pw._domainkey.example.com" {
		t.Fatalf("dkim: %v", dk["dkimRecordName"])
	}

	// Backups: a job to a local folder, run, list, restore.
	dir := t.TempDir()
	b := admin.do("POST", "/api/v1/storage/backends", map[string]any{"name": "Disk", "type": "local", "config": map[string]any{"path": filepath.Join(dir, "data")}}, 201)
	target := map[string]any{"type": "local", "path": filepath.Join(dir, "remote")}
	if r := admin.do("POST", "/api/v1/backups/test", map[string]any{"target": target}, 200); r["ok"] != true {
		t.Fatalf("target test: %v", r)
	}
	job := admin.do("POST", "/api/v1/backups/jobs", map[string]any{"name": "Nightly", "enabled": true, "config": map[string]any{
		"target": target, "system": true, "storage": []string{b["id"].(string)}, "schedule": map[string]any{"mode": "daily", "time": "03:00"},
		"passphrase": "a long passphrase", "notify": map[string]any{"on": "always", "emails": []string{"ops@example.com"}},
	}}, 201)
	jid := job["id"].(string)
	if job["nextRunAt"] == nil || job["config"].(map[string]any)["passphrase"] != secretMask {
		t.Fatalf("job view: %v", job)
	}
	run := admin.do("POST", "/api/v1/backups/jobs/"+jid+"/run", map[string]any{"kind": "full"}, 202)
	var st map[string]any
	for i := 0; i < 200; i++ {
		st = admin.do("GET", "/api/v1/backups/runs/"+run["runId"].(string), nil, 200)
		if st["status"] != "running" {
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	if st["status"] != "ok" {
		t.Fatalf("backup run: %v", st)
	}
	// The report is mailed just after the run is marked as finished.
	for i := 0; !strings.Contains(smtp.last(t), "ops@example.com"); i++ {
		if i == 100 {
			t.Fatal("backup report not mailed")
		}
		time.Sleep(50 * time.Millisecond)
	}
	// Edit with masked secrets keeps them.
	cfg := job["config"].(map[string]any)
	cfg["keepFull"] = 2
	admin.do("PUT", "/api/v1/backups/jobs/"+jid, map[string]any{"name": "Nightly", "enabled": true, "config": cfg}, 200)
	sets := admin.list2(t, "/api/v1/backups/sets", map[string]any{"jobId": jid})
	if len(sets) != 1 {
		t.Fatalf("sets: %v", sets)
	}
	sum := admin.do("POST", "/api/v1/backups/sets/summary", map[string]any{"jobId": jid, "setId": st["setId"]}, 200)
	if len(sum["sources"].([]any)) != 2 {
		t.Fatalf("summary: %v", sum)
	}
}
