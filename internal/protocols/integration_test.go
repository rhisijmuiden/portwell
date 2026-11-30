package protocols

import (
	"bytes"
	"context"
	"crypto/tls"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/jlaffaye/ftp"
	"github.com/pkg/sftp"
	"golang.org/x/crypto/ssh"

	"github.com/rhisijmuiden/portwell/internal/audit"
	"github.com/rhisijmuiden/portwell/internal/auth"
	"github.com/rhisijmuiden/portwell/internal/bandwidth"
	"github.com/rhisijmuiden/portwell/internal/presence"
	"github.com/rhisijmuiden/portwell/internal/safety"
	"github.com/rhisijmuiden/portwell/internal/secret"
	"github.com/rhisijmuiden/portwell/internal/security"
	"github.com/rhisijmuiden/portwell/internal/store"
	"github.com/rhisijmuiden/portwell/internal/vfs"
)

type env struct {
	mgr      *Manager
	deps     *Deps
	st       *store.Store
	user     *store.User
	appPw    string
	dataRoot string
	prot     *safety.Service
}

func setupEnv(t *testing.T) *env {
	t.Helper()
	ctx := context.Background()
	dir := t.TempDir()
	st, err := store.Open(ctx, "sqlite", "", dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	box, _ := secret.Load(dir)
	log := testLog()
	vm := vfs.NewManager(st, box, log)
	t.Cleanup(vm.Close)
	reg := presence.New()
	t.Cleanup(reg.Close)
	act := audit.New(st, log)
	t.Cleanup(act.Close)
	prot := safety.New(ctx, safety.Options{Store: st, VFS: vm, Audit: act, Log: log})
	vm.SetGuard(prot)

	root := filepath.Join(dir, "files")
	b := &store.Backend{Name: "disk", Type: vfs.TypeLocal, Enabled: true, Config: vm.EncodeConfig(vfs.BackendConfig{Path: root})}
	must(t, st.CreateBackend(ctx, b))
	team := &store.Share{Name: "Team", BackendID: b.ID, Path: "/team", Enabled: true}
	must(t, st.CreateShare(ctx, team))
	ro := &store.Share{Name: "Archive", BackendID: b.ID, Path: "/archive", Enabled: true}
	must(t, st.CreateShare(ctx, ro))
	os.MkdirAll(filepath.Join(root, "archive"), 0o755)
	os.WriteFile(filepath.Join(root, "archive", "old.txt"), []byte("history"), 0o644)
	home := &store.Share{Name: "Home", BackendID: b.ID, Path: "/home/{username}", Enabled: true}
	must(t, st.CreateShare(ctx, home))
	secretShare := &store.Share{Name: "Secret", BackendID: b.ID, Path: "/secret", Enabled: true}
	must(t, st.CreateShare(ctx, secretShare))

	g := &store.Group{Name: "Staff", DefaultPerms: "read,write,delete"}
	must(t, st.CreateGroup(ctx, g))
	u := &store.User{Username: "jan@example.com", Email: "jan@example.com", DisplayName: "Jan", Source: "entra"}
	must(t, st.CreateUser(ctx, u))
	must(t, st.SetManualMembers(ctx, g.ID, []string{u.ID}))
	readOnly := "read"
	must(t, st.SetShareGrants(ctx, team.ID, []store.Grant{{SubjectType: "group", SubjectID: g.ID}}))
	must(t, st.SetShareGrants(ctx, ro.ID, []store.Grant{{SubjectType: "group", SubjectID: g.ID, Perms: &readOnly}}))
	must(t, st.SetShareGrants(ctx, home.ID, []store.Grant{{SubjectType: "group", SubjectID: g.ID}}))

	plain, hash := auth.NewAppPassword()
	must(t, st.CreateAppPassword(ctx, &store.AppPassword{UserID: u.ID, Name: "test", Hash: hash, Protocols: auth.AllProtocols}))

	authn := &auth.Authenticator{Store: st, Limiter: auth.NewLimiter(), Log: log}
	d := &Deps{Auth: authn, VFS: vm, Presence: reg, Audit: act, Store: st, Log: log, DataDir: dir,
		Guard: security.NewGuard(security.Defaults()), Bandwidth: bandwidth.New(st)}
	m := NewManager(d, func(r *http.Request) string { return hostOnly(r.RemoteAddr) })
	set := Defaults(false)
	set.FTP.Listen, set.SFTP.Listen = "127.0.0.1:0", "127.0.0.1:0"
	set.FTP.PassivePortStart, set.FTP.PassivePortEnd = 52000, 52200
	set.FTP.ImplicitEnabled, set.FTP.ImplicitListen = true, "127.0.0.1:0"
	must(t, set.Validate())
	m.Apply(set)
	t.Cleanup(m.Stop)
	for _, s := range m.Status() {
		if s.Enabled && !s.Running {
			t.Fatalf("%s did not start: %s", s.Name, s.Error)
		}
	}
	return &env{mgr: m, deps: d, st: st, user: u, appPw: plain, dataRoot: root, prot: prot}
}

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func (e *env) addr(name string) string {
	for _, s := range e.mgr.Status() {
		if s.Name == name {
			return s.Addr
		}
	}
	return ""
}

func TestFTPAndFTPS(t *testing.T) {
	e := setupEnv(t)
	for _, mode := range []string{"plain", "explicit", "implicit"} {
		t.Run(mode, func(t *testing.T) {
			opts := []ftp.DialOption{ftp.DialWithTimeout(5 * time.Second)}
			addr := e.addr("ftp")
			tc := &tls.Config{InsecureSkipVerify: true}
			switch mode {
			case "explicit":
				opts = append(opts, ftp.DialWithExplicitTLS(tc))
			case "implicit":
				opts = append(opts, ftp.DialWithTLS(tc))
				addr = e.addr("ftps")
			}
			bad, err := ftp.Dial(addr, opts...)
			must(t, err)
			if err := bad.Login("jan@example.com", "wrong-password"); err == nil {
				t.Fatal("wrong password accepted")
			}
			bad.Quit()
			c, err := ftp.Dial(addr, opts...)
			must(t, err)
			defer c.Quit()
			must(t, c.Login("JAN@example.com", e.appPw))

			ents, err := c.List("/")
			must(t, err)
			names := []string{}
			for _, en := range ents {
				names = append(names, en.Name)
			}
			if got := strings.Join(names, ","); !strings.Contains(got, "Team") || !strings.Contains(got, "Archive") || strings.Contains(got, "Secret") {
				t.Fatalf("root listing: %s", got)
			}
			name := "/Team/hello-" + mode + ".txt"
			must(t, c.Stor(name, strings.NewReader("hello "+mode)))
			r, err := c.Retr(name)
			must(t, err)
			b, _ := io.ReadAll(r)
			r.Close()
			if string(b) != "hello "+mode {
				t.Fatalf("read back %q", b)
			}
			if err := c.Stor("/Archive/new.txt", strings.NewReader("x")); err == nil {
				t.Fatal("upload to read-only share succeeded")
			}
			if err := c.Stor("/Secret/x.txt", strings.NewReader("x")); err == nil {
				t.Fatal("upload to ungranted share succeeded")
			}
			must(t, c.ChangeDir("/Team"))
			time.Sleep(1500 * time.Millisecond) // presence polls the FTP working directory
			found := false
			for _, p := range e.deps.Presence.InFolder("/Team", false) {
				if p.Username == "jan@example.com" && strings.HasPrefix(p.Protocol, "ftp") {
					found = true
				}
			}
			if !found {
				t.Fatalf("presence not tracked: %+v", e.deps.Presence.List())
			}
			must(t, c.MakeDir("/Home/docs-"+mode))
			must(t, c.Delete(name))
		})
	}
	if _, err := os.Stat(filepath.Join(e.dataRoot, "home", "jan@example.com", "docs-plain")); err != nil {
		t.Fatalf("personal folder not created: %v", err)
	}
}

func sshClient(t *testing.T, e *env, auth ...ssh.AuthMethod) *ssh.Client {
	c, err := ssh.Dial("tcp", e.addr("sftp"), &ssh.ClientConfig{
		User: "jan@example.com", Auth: auth, HostKeyCallback: ssh.InsecureIgnoreHostKey(), Timeout: 5 * time.Second,
	})
	must(t, err)
	t.Cleanup(func() { c.Close() })
	return c
}

func TestSFTPAndSCP(t *testing.T) {
	e := setupEnv(t)
	// SSH key sign-in.
	signer, pub := testKey(t)
	must(t, e.st.CreateSSHKey(context.Background(), &store.SSHKey{UserID: e.user.ID, Name: "k", PublicKey: string(ssh.MarshalAuthorizedKey(pub)), Fingerprint: ssh.FingerprintSHA256(pub)}))

	for name, method := range map[string]ssh.AuthMethod{"password": ssh.Password(e.appPw), "key": ssh.PublicKeys(signer)} {
		t.Run(name, func(t *testing.T) {
			c := sshClient(t, e, method)
			sc, err := sftp.NewClient(c)
			must(t, err)
			defer sc.Close()
			big := bytes.Repeat([]byte("portwell"), 512*1024) // 4 MiB, pipelined writes
			f, err := sc.Create("/Team/big-" + name + ".bin")
			must(t, err)
			_, err = f.ReadFrom(bytes.NewReader(big))
			must(t, err)
			must(t, f.Close())
			got, err := sc.Open("/Team/big-" + name + ".bin")
			must(t, err)
			b, _ := io.ReadAll(got)
			got.Close()
			if !bytes.Equal(b, big) {
				t.Fatalf("roundtrip mismatch: %d bytes", len(b))
			}
			must(t, sc.Rename("/Team/big-"+name+".bin", "/Home/moved-"+name+".bin"))
			if _, err := sc.Stat("/Home/moved-" + name + ".bin"); err != nil {
				t.Fatal(err)
			}
			if err := sc.Remove("/Archive/old.txt"); err == nil {
				t.Fatal("delete in read-only share succeeded")
			}
			ents, err := sc.ReadDir("/")
			must(t, err)
			if len(ents) != 3 {
				t.Fatalf("want 3 shares, got %d", len(ents))
			}
		})
	}

	t.Run("scp", func(t *testing.T) {
		c := sshClient(t, e, ssh.Password(e.appPw))
		// Upload with the legacy scp protocol (scp -t).
		sess, err := c.NewSession()
		must(t, err)
		in, _ := sess.StdinPipe()
		out, _ := sess.StdoutPipe()
		must(t, sess.Start("scp -t /Team"))
		ack := func() {
			b := make([]byte, 1)
			if _, err := io.ReadFull(out, b); err != nil || b[0] != 0 {
				t.Fatalf("scp ack: %v %v", b, err)
			}
		}
		ack()
		data := "scp payload"
		fmt.Fprintf(in, "C0644 %d scp.txt\n", len(data))
		ack()
		io.WriteString(in, data)
		in.Write([]byte{0})
		ack()
		in.Close()
		sess.Wait()
		b, err := os.ReadFile(filepath.Join(e.dataRoot, "team", "scp.txt"))
		if err != nil || string(b) != data {
			t.Fatalf("scp upload: %q %v", b, err)
		}

		// Download (scp -f).
		sess, err = c.NewSession()
		must(t, err)
		in, _ = sess.StdinPipe()
		r, _ := sess.StdoutPipe()
		must(t, sess.Start("scp -f /Team/scp.txt"))
		in.Write([]byte{0})
		var hdr string
		buf := make([]byte, 1)
		for {
			if _, err := r.Read(buf); err != nil {
				t.Fatal(err)
			}
			if buf[0] == '\n' {
				break
			}
			hdr += string(buf)
		}
		if hdr != fmt.Sprintf("C0644 %d scp.txt", len(data)) {
			t.Fatalf("header %q", hdr)
		}
		in.Write([]byte{0})
		body := make([]byte, len(data)+1)
		io.ReadFull(r, body)
		in.Write([]byte{0})
		in.Close()
		sess.Wait()
		if string(body[:len(data)]) != data {
			t.Fatalf("scp download %q", body)
		}
	})
}

func testKey(t *testing.T) (ssh.Signer, ssh.PublicKey) {
	keys, err := hostKeys(t.TempDir())
	must(t, err)
	return keys[0], keys[0].PublicKey()
}

func TestWebDAV(t *testing.T) {
	e := setupEnv(t)
	dav := e.mgr.WebDAV()
	ts := httptest.NewServer(dav)
	defer ts.Close()
	do := func(method, p, body string, hdr ...string) *http.Response {
		req, _ := http.NewRequest(method, ts.URL+p, strings.NewReader(body))
		req.SetBasicAuth("jan@example.com", e.appPw)
		for i := 0; i+1 < len(hdr); i += 2 {
			req.Header.Set(hdr[i], hdr[i+1])
		}
		resp, err := http.DefaultClient.Do(req)
		must(t, err)
		return resp
	}
	req, _ := http.NewRequest("PROPFIND", ts.URL+"/dav/", nil)
	if resp, _ := http.DefaultClient.Do(req); resp.StatusCode != http.StatusUnauthorized || resp.Header.Get("WWW-Authenticate") == "" {
		t.Fatalf("no auth challenge: %d", resp.StatusCode)
	}
	resp := do("PROPFIND", "/dav/", "", "Depth", "1")
	b, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != 207 || !strings.Contains(string(b), "/dav/Team/") {
		t.Fatalf("propfind %d: %s", resp.StatusCode, b)
	}
	if resp := do("PUT", "/dav/Team/report.docx", "doc"); resp.StatusCode != http.StatusCreated {
		t.Fatalf("put: %d", resp.StatusCode)
	}
	if resp := do("MKCOL", "/dav/Team/sub", ""); resp.StatusCode != http.StatusCreated {
		t.Fatalf("mkcol: %d", resp.StatusCode)
	}
	if resp := do("MOVE", "/dav/Team/report.docx", "", "Destination", ts.URL+"/dav/Team/sub/report.docx"); resp.StatusCode != http.StatusCreated {
		t.Fatalf("move: %d", resp.StatusCode)
	}
	resp = do("GET", "/dav/Team/sub/report.docx", "")
	b, _ = io.ReadAll(resp.Body)
	if string(b) != "doc" {
		t.Fatalf("get: %q", b)
	}
	if resp := do("PUT", "/dav/Archive/x.txt", "x"); resp.StatusCode < 400 {
		t.Fatalf("put to read-only share: %d", resp.StatusCode)
	}
	if resp := do("COPY", "/dav/Team/sub/report.docx", "", "Destination", ts.URL+"/dav/Home/report.docx"); resp.StatusCode != http.StatusCreated {
		t.Fatalf("copy across shares: %d", resp.StatusCode)
	}
	if n := len(e.deps.Presence.List()); n != 1 {
		t.Fatalf("want one webdav presence, got %d", n)
	}
}

func TestBruteForceLock(t *testing.T) {
	e := setupEnv(t)
	ctx := context.Background()
	for i := 0; i < 8; i++ {
		e.deps.Auth.Password(ctx, auth.ProtoFTP, "jan@example.com", "nope", "10.0.0.9")
	}
	if _, err := e.deps.Auth.Password(ctx, auth.ProtoFTP, "jan@example.com", e.appPw, "10.0.0.9"); err != auth.ErrLocked {
		t.Fatalf("want lock, got %v", err)
	}
	if _, err := e.deps.Auth.Password(ctx, auth.ProtoFTP, "jan@example.com", e.appPw, "10.0.0.10"); err != nil {
		t.Fatalf("other address blocked: %v", err)
	}
}

func testLog() *slog.Logger {
	if os.Getenv("PORTWELL_TEST_LOG") != "" {
		return slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: slog.LevelDebug}))
	}
	return slog.New(slog.NewTextHandler(io.Discard, nil))
}
