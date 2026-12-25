package protocols

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jlaffaye/ftp"
	"github.com/pkg/sftp"
	"golang.org/x/crypto/ssh"

	"github.com/rhisijmuiden/portwell/internal/auth"
	"github.com/rhisijmuiden/portwell/internal/store"
)

type m365Env struct {
	*env
	linked   string
	accepted atomic.Bool // what Entra ID says
	strict   atomic.Bool
	logged   atomic.Int64
}

func setupM365(t *testing.T) *m365Env {
	e := &m365Env{env: setupEnv(t)}
	e.accepted.Store(true)
	a := e.deps.Auth
	a.CheckMicrosoft = func(context.Context, *store.User) error {
		if e.accepted.Load() {
			return nil
		}
		return errors.New("refused by Microsoft")
	}
	a.MicrosoftStrict = func(context.Context) bool { return e.strict.Load() }
	a.OnFailure = func(_, _, _, reason string) {
		if reason == "refused by Microsoft" {
			e.logged.Add(1)
		}
	}
	a.Codes = auth.NewSignInCodes()
	e.deps.MicrosoftSignIn = func() (bool, string) { return true, "https://files.example.com/connect" }
	plain, hash := auth.NewAppPassword()
	must(t, e.st.CreateAppPassword(context.Background(), &store.AppPassword{UserID: e.user.ID, Name: "linked", Hash: hash, Protocols: auth.AllProtocols, Linked: true}))
	e.linked = plain
	return e
}

func (e *m365Env) ftpLogin(t *testing.T, pw string) error {
	t.Helper()
	c, err := ftp.Dial(e.addr("ftp"), ftp.DialWithTimeout(5*time.Second))
	must(t, err)
	defer c.Quit()
	return c.Login("jan@example.com", pw)
}

// sshLogin signs in and returns what the server said.
func (e *m365Env) sshLogin(user string, m func(said *string) ssh.AuthMethod) (*ssh.Client, string, error) {
	var said string
	c, err := ssh.Dial("tcp", e.addr("sftp"), &ssh.ClientConfig{
		User: user, Auth: []ssh.AuthMethod{m(&said)}, HostKeyCallback: ssh.InsecureIgnoreHostKey(), Timeout: 5 * time.Second,
		BannerCallback: func(m string) error { said += m; return nil },
	})
	return c, said, err
}

func interactive(answer string) func(*string) ssh.AuthMethod {
	return func(said *string) ssh.AuthMethod {
		return ssh.KeyboardInteractive(func(_, instruction string, qs []string, echo []bool) ([]string, error) {
			if len(qs) == 0 {
				return nil, nil
			}
			*said += instruction + "|" + strings.Join(qs, "|")
			if len(qs) != 1 || echo[0] {
				return nil, errors.New("want one hidden prompt")
			}
			return []string{answer}, nil
		})
	}
}

func TestLinkedPasswordFTP(t *testing.T) {
	e := setupM365(t)
	must(t, e.ftpLogin(t, e.linked))
	e.accepted.Store(false)
	for i := 0; i < 12; i++ { // more than the brute-force limit
		err := e.ftpLogin(t, e.linked)
		if err == nil || !strings.Contains(err.Error(), "https://files.example.com/connect") {
			t.Fatalf("attempt %d: %v", i, err)
		}
	}
	if n := e.logged.Load(); n != 1 {
		t.Errorf("refusal logged %d times", n)
	}
	must(t, e.ftpLogin(t, e.appPw)) // an ordinary app password still works
	e.accepted.Store(true)
	must(t, e.ftpLogin(t, e.linked))
}

func TestLinkedPasswordWithoutMicrosoft(t *testing.T) {
	e := setupM365(t)
	e.deps.Auth.CheckMicrosoft = nil
	if e.ftpLogin(t, e.linked) == nil {
		t.Fatal("linked password worked without a Microsoft check")
	}
}

func TestStrictMode(t *testing.T) {
	e := setupM365(t)
	signer, pub := testKey(t)
	must(t, e.st.CreateSSHKey(context.Background(), &store.SSHKey{UserID: e.user.ID, Name: "k", PublicKey: string(ssh.MarshalAuthorizedKey(pub)), Fingerprint: ssh.FingerprintSHA256(pub)}))
	key := func(*string) ssh.AuthMethod { return ssh.PublicKeys(signer) }
	login := func() (string, error) {
		c, said, err := e.sshLogin("jan@example.com", key)
		if err == nil {
			c.Close()
		}
		return said, err
	}
	e.accepted.Store(false)
	if _, err := login(); err != nil {
		t.Fatalf("not strict: %v", err)
	}
	e.strict.Store(true)
	if said, err := login(); err == nil || !strings.Contains(said, "/connect") {
		t.Fatalf("strict key: %v, server said %q", err, said)
	}
	if e.ftpLogin(t, e.appPw) == nil {
		t.Fatal("strict: ordinary app password worked")
	}
	e.accepted.Store(true)
	if _, err := login(); err != nil {
		t.Fatal(err)
	}
	must(t, e.ftpLogin(t, e.appPw))
}

func TestSFTPSignInCode(t *testing.T) {
	e := setupM365(t)
	const me = "jan@example.com"
	code, _ := e.deps.Auth.Codes.Issue(e.user.ID)
	if e.ftpLogin(t, code) == nil {
		t.Fatal("code worked on FTP")
	}
	c, said, err := e.sshLogin(me, interactive(strings.ToLower(code)))
	must(t, err)
	if !strings.Contains(said, "https://files.example.com/connect") || !strings.Contains(said, "Password") {
		t.Fatalf("prompt: %q", said)
	}
	sc := waitConn(t, e, c)
	if ids := e.deps.Presence.MicrosoftUsers(); len(ids) != 1 || ids[0] != e.user.ID {
		t.Fatalf("microsoft users %v", ids)
	}
	e.deps.Presence.KickMicrosoft(e.user.ID)
	if err := sc.Wait(); err == nil {
		t.Fatal("connection was not closed")
	}
	if _, _, err := e.sshLogin(me, interactive(code)); err == nil {
		t.Fatal("code worked twice")
	}
	// Unknown users see the same prompt.
	_, other, err := e.sshLogin("nobody@example.com", interactive("x"))
	if err == nil || !strings.HasPrefix(other, said) {
		t.Fatalf("other prompt: %q, %v", other, err)
	}
	// Entra ID is asked when the code is used.
	code, _ = e.deps.Auth.Codes.Issue(e.user.ID)
	e.accepted.Store(false)
	if _, said, err := e.sshLogin(me, interactive(code)); err == nil || !strings.Contains(said, "Sign in with Microsoft again") {
		t.Fatalf("refused user: %v %q", err, said)
	}
	e.accepted.Store(true)
	// A disabled account can't use a code either.
	code, _ = e.deps.Auth.Codes.Issue(e.user.ID)
	e.user.Disabled = true
	must(t, e.st.UpdateUser(context.Background(), e.user))
	if _, _, err := e.sshLogin(me, interactive(code)); err == nil {
		t.Fatal("disabled user signed in")
	}
}

// waitConn opens an SFTP channel so the connection is registered.
func waitConn(t *testing.T, e *m365Env, c *ssh.Client) *ssh.Session {
	t.Helper()
	s, err := c.NewSession()
	must(t, err)
	must(t, s.RequestSubsystem("sftp"))
	for i := 0; i < 100 && len(e.deps.Presence.MicrosoftUsers()) == 0; i++ {
		time.Sleep(20 * time.Millisecond)
	}
	return s
}

func TestWebDAVMicrosoft(t *testing.T) {
	e := setupM365(t)
	dav := e.mgr.WebDAV()
	ts := httptest.NewServer(dav)
	defer ts.Close()
	get := func() *http.Response {
		req, _ := http.NewRequest("PROPFIND", ts.URL+"/dav/", nil)
		req.Header.Set("Depth", "1")
		req.SetBasicAuth("jan@example.com", e.linked)
		resp, err := http.DefaultClient.Do(req)
		must(t, err)
		resp.Body.Close()
		return resp
	}
	if r := get(); r.StatusCode != 207 {
		t.Fatalf("linked password: %d", r.StatusCode)
	}
	e.accepted.Store(false)
	dav.mu.Lock()
	for k, c := range dav.creds {
		if left := time.Until(c.expires); left > 2*time.Minute {
			t.Errorf("credentials cached for %s", left)
		}
		c.expires = time.Now()
		dav.creds[k] = c
	}
	dav.mu.Unlock()
	for i := 0; i < 12; i++ {
		if r := get(); r.StatusCode != http.StatusForbidden || r.Header.Get("WWW-Authenticate") != "" {
			t.Fatalf("refused: %d", r.StatusCode)
		}
	}
	e.accepted.Store(true)
	if r := get(); r.StatusCode != 207 {
		t.Fatalf("after signing in again: %d", r.StatusCode)
	}
}

// An SSH connection without an open channel is not registered, so the
// background check can't close it: every new channel must ask again.
func TestSSHChannelAfterRefusal(t *testing.T) {
	e := setupM365(t)
	c, _, err := e.sshLogin("jan@example.com", func(*string) ssh.AuthMethod { return ssh.Password(e.linked) })
	must(t, err)
	defer c.Close()
	list := func() error {
		sc, err := sftp.NewClient(c)
		if err != nil {
			return err
		}
		defer sc.Close()
		_, err = sc.ReadDir("/")
		return err
	}
	scp := func() string {
		s, err := c.NewSession()
		must(t, err)
		defer s.Close()
		s.Stdin = strings.NewReader("\x00\x00\x00\x00")
		out, _ := s.Output("scp -f /Archive/old.txt")
		return string(out)
	}
	must(t, list())
	if out := scp(); !strings.Contains(out, "history") {
		t.Fatalf("scp: %q", out)
	}
	e.accepted.Store(false)
	if list() == nil {
		t.Error("SFTP channel opened after Microsoft refused the user")
	}
	if out := scp(); strings.Contains(out, "history") {
		t.Error("SCP worked after Microsoft refused the user")
	}
	e.accepted.Store(true)
	must(t, list())
}
