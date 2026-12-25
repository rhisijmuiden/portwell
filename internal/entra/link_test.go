package entra

import (
	"context"
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"math/big"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/rhisijmuiden/portwell/internal/secret"
	"github.com/rhisijmuiden/portwell/internal/store"
)

const (
	tenant   = "11111111-1111-1111-1111-111111111111"
	clientID = "22222222-2222-2222-2222-222222222222"
)

// fakeEntra is a small Entra ID: discovery, keys and the token endpoint.
type fakeEntra struct {
	srv   *httptest.Server
	key   *rsa.PrivateKey
	calls atomic.Int64

	mu      sync.Mutex
	oid     string
	amr     []string
	refresh string // the refresh token that is valid now
	fail    string // OAuth error for refreshes
	status  int    // plain HTTP failure for refreshes
	form    url.Values
	during  func() // runs while a refresh is in progress
	n       int
}

func b64(b []byte) string { return base64.RawURLEncoding.EncodeToString(b) }

func (f *fakeEntra) idToken() string {
	claims, _ := json.Marshal(map[string]any{
		"iss": f.srv.URL + "/" + tenant + "/v2.0", "aud": clientID, "exp": time.Now().Add(time.Hour).Unix(),
		"oid": f.oid, "tid": tenant, "name": "Jan", "email": "jan@example.com", "nonce": "nonce", "amr": f.amr,
	})
	in := b64([]byte(`{"alg":"RS256","kid":"k"}`)) + "." + b64(claims)
	h := sha256.Sum256([]byte(in))
	sig, _ := rsa.SignPKCS1v15(rand.Reader, f.key, crypto.SHA256, h[:])
	return in + "." + b64(sig)
}

func newFake(t *testing.T) *fakeEntra {
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	f := &fakeEntra{key: key, oid: "oid-jan", amr: []string{"pwd", "mfa"}}
	mux := http.NewServeMux()
	send := func(w http.ResponseWriter, code int, v any) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(code)
		json.NewEncoder(w).Encode(v)
	}
	mux.HandleFunc("/"+tenant+"/v2.0/.well-known/openid-configuration", func(w http.ResponseWriter, r *http.Request) {
		send(w, 200, map[string]any{
			"issuer": f.srv.URL + "/" + tenant + "/v2.0", "authorization_endpoint": f.srv.URL + "/auth",
			"token_endpoint": f.srv.URL + "/" + tenant + "/oauth2/v2.0/token", "jwks_uri": f.srv.URL + "/keys",
			"id_token_signing_alg_values_supported": []string{"RS256"},
		})
	})
	mux.HandleFunc("/keys", func(w http.ResponseWriter, r *http.Request) {
		send(w, 200, map[string]any{"keys": []any{map[string]string{
			"kty": "RSA", "alg": "RS256", "use": "sig", "kid": "k", "n": b64(key.N.Bytes()), "e": b64(big.NewInt(int64(key.E)).Bytes()),
		}}})
	})
	mux.HandleFunc("/"+tenant+"/oauth2/v2.0/token", func(w http.ResponseWriter, r *http.Request) {
		r.ParseForm()
		f.mu.Lock()
		defer f.mu.Unlock()
		if r.Form.Get("grant_type") == "refresh_token" {
			f.calls.Add(1)
			f.form = r.Form
			if f.during != nil {
				f.during()
			}
			switch {
			case f.status != 0:
				http.Error(w, "down", f.status)
				return
			case f.fail != "":
				send(w, 400, map[string]string{"error": f.fail, "error_description": "AADSTS50057: The user account is disabled. Trace ID: x\r\nmore"})
				return
			case r.Form.Get("refresh_token") != f.refresh:
				send(w, 400, map[string]string{"error": "invalid_grant", "error_description": "unknown token"})
				return
			}
		}
		f.n++
		f.refresh = "refresh-" + string(rune('a'+f.n))
		send(w, 200, map[string]any{"access_token": "a", "token_type": "Bearer", "expires_in": 3600, "refresh_token": f.refresh, "id_token": f.idToken()})
	})
	f.srv = httptest.NewServer(mux)
	t.Cleanup(f.srv.Close)
	return f
}

type linkEnv struct {
	*Service
	f   *fakeEntra
	ctx context.Context
	db  *sql.DB
}

func setupLink(t *testing.T, change func(*Settings)) *linkEnv {
	ctx := context.Background()
	dir := t.TempDir()
	st, err := store.Open(ctx, "sqlite", "", dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	db, err := sql.Open("sqlite", "file:"+filepath.Join(dir, "portwell.db")+"?_pragma=busy_timeout(5000)")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	box, err := secret.Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	f := newFake(t)
	s := New(st, box, slog.New(slog.NewTextHandler(io.Discard, nil)))
	s.authority = f.srv.URL
	set := Settings{Enabled: true, TenantID: tenant, ClientID: clientID, ClientSecret: "s", AutoProvision: true, FileAccess: true}
	if change != nil {
		change(&set)
	}
	if err := s.Save(ctx, set); err != nil {
		t.Fatal(err)
	}
	return &linkEnv{s, f, ctx, db}
}

func (e *linkEnv) callback() (*store.User, error) {
	return e.Callback(e.ctx, "http://x/cb", "code", Flow{Nonce: "nonce", Verifier: "v"})
}

func (e *linkEnv) signIn(t *testing.T) *store.User {
	t.Helper()
	u, err := e.callback()
	if err != nil {
		t.Fatal(err)
	}
	return u
}

// age makes the last good check older.
func (e *linkEnv) age(t *testing.T, u *store.User, d time.Duration) {
	t.Helper()
	if _, err := e.db.Exec(`UPDATE entra_links SET checked_at = ? WHERE user_id = ?`, time.Now().UTC().Add(-d), u.ID); err != nil {
		t.Fatal(err)
	}
}

func (e *linkEnv) token(t *testing.T, u *store.User) string {
	t.Helper()
	l, err := e.st.GetEntraLink(e.ctx, u.ID)
	if err != nil {
		t.Fatal(err)
	}
	if l.RefreshToken == "" {
		return ""
	}
	if !secret.IsSealed(l.RefreshToken) {
		t.Fatal("refresh token is stored in the clear")
	}
	p, err := e.box.Open(l.RefreshToken)
	if err != nil {
		t.Fatal(err)
	}
	return p
}

func TestSettingsDefaultsAndRange(t *testing.T) {
	e := setupLink(t, nil)
	set, err := e.Load(e.ctx)
	if err != nil || set.FileAccessCheckMinutes != 60 {
		t.Fatalf("interval %d, %v", set.FileAccessCheckMinutes, err)
	}
	for _, bad := range []int{-1, 4, 1441} {
		set.FileAccessCheckMinutes = bad
		if e.Save(e.ctx, set) == nil {
			t.Errorf("interval %d accepted", bad)
		}
	}
}

func TestOfflineAccessOnlyWithFileAccess(t *testing.T) {
	for _, on := range []bool{true, false} {
		e := setupLink(t, func(s *Settings) { s.FileAccess = on })
		u, err := e.AuthURL(e.ctx, "http://x/cb", Flow{State: "s", Nonce: "n", Verifier: "v"})
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(u, "offline_access") != on {
			t.Errorf("file access %v: %s", on, u)
		}
		usr := e.signIn(t)
		if _, err := e.st.GetEntraLink(e.ctx, usr.ID); (err == nil) != on {
			t.Errorf("file access %v: link %v", on, err)
		}
	}
}

func TestNoLinkWithoutMFA(t *testing.T) {
	e := setupLink(t, func(s *Settings) { s.RequireMFA = true })
	u := e.signIn(t)
	before := e.token(t, u)
	e.f.amr = []string{"pwd"}
	if _, err := e.callback(); !errors.Is(err, ErrMFARequired) {
		t.Fatalf("want ErrMFARequired, got %v", err)
	}
	if e.token(t, u) != before {
		t.Fatal("token of a refused sign-in was stored")
	}
}

func TestCheckRotatesAndRunsOnce(t *testing.T) {
	e := setupLink(t, nil)
	u := e.signIn(t)
	first := e.token(t, u)
	if err := e.Check(e.ctx, u); err != nil || e.f.calls.Load() != 0 {
		t.Fatalf("fresh link: %v, %d calls", err, e.f.calls.Load())
	}
	e.age(t, u, 2*time.Hour)
	var wg sync.WaitGroup
	for i := 0; i < 20; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if err := e.Check(e.ctx, u); err != nil {
				t.Error(err)
			}
		}()
	}
	wg.Wait()
	if n := e.f.calls.Load(); n != 1 {
		t.Fatalf("%d refreshes, want 1", n)
	}
	if got := e.token(t, u); got == first || got != e.f.refresh {
		t.Fatalf("rotated token not stored: %q", got)
	}
	if e.f.form.Get("client_secret") != "s" || e.f.form.Get("refresh_token") != first {
		t.Fatal("unexpected refresh request")
	}
}

func TestCheckRefusedUntilNextSignIn(t *testing.T) {
	for _, code := range []string{"invalid_grant", "interaction_required", "login_required", "consent_required"} {
		e := setupLink(t, nil)
		u := e.signIn(t)
		e.age(t, u, 2*time.Hour)
		e.f.fail = code
		if err := e.Check(e.ctx, u); !errors.Is(err, ErrSignInAgain) || strings.Contains(err.Error(), "Trace") {
			t.Fatalf("%s: %v", code, err)
		}
		if st, _ := e.LinkStatus(e.ctx, u); st.Status != "reauth" || e.token(t, u) != "" {
			t.Fatalf("%s: status %+v", code, st)
		}
		_ = e.Check(e.ctx, u)
		if n := e.f.calls.Load(); n != 1 {
			t.Fatalf("%s: asked %d times", code, n)
		}
		e.f.fail = ""
		e.signIn(t)
		if err := e.Check(e.ctx, u); err != nil {
			t.Fatalf("%s: after signing in again: %v", code, err)
		}
	}
}

// A user signs in again while their old token is being checked: the new
// sign-in must win, whatever the answer about the old one is.
func TestNewerSignInWins(t *testing.T) {
	e := setupLink(t, nil)
	u := e.signIn(t)
	e.age(t, u, 2*time.Hour)
	e.f.fail = "invalid_grant"
	e.f.during = func() {
		if err := e.st.SaveEntraLink(e.ctx, u.ID, e.box.Seal("newer")); err != nil {
			t.Error(err)
		}
	}
	if err := e.Check(e.ctx, u); err != nil {
		t.Fatal(err)
	}
	if e.token(t, u) != "newer" {
		t.Fatal("the newer sign-in was lost")
	}
	e.age(t, u, 2*time.Hour)
	e.f.fail, e.f.refresh = "", "newer"
	e.f.during = func() { _ = e.st.SaveEntraLink(e.ctx, u.ID, e.box.Seal("newest")) }
	if err := e.Check(e.ctx, u); err != nil {
		t.Fatal(err)
	}
	if e.token(t, u) != "newest" {
		t.Fatal("rotation replaced the newer sign-in")
	}
}

func TestOutageGrace(t *testing.T) {
	for _, tc := range []struct {
		name   string
		status int
		fail   string
	}{{"down", 503, ""}, {"bad app secret", 0, "invalid_client"}} {
		t.Run(tc.name, func(t *testing.T) {
			e := setupLink(t, nil)
			u := e.signIn(t)
			e.f.status, e.f.fail = tc.status, tc.fail
			e.age(t, u, 23*time.Hour)
			for i := 0; i < 3; i++ {
				if err := e.Check(e.ctx, u); err != nil {
					t.Fatal(err)
				}
			}
			if n := e.f.calls.Load(); n != 1 {
				t.Fatalf("asked %d times within a minute", n)
			}
			e.age(t, u, 25*time.Hour)
			if err := e.Check(e.ctx, u); !errors.Is(err, ErrSignInAgain) {
				t.Fatalf("after 25 hours: %v", err)
			}
			if l, _ := e.st.GetEntraLink(e.ctx, u.ID); l.Status != "ok" || e.token(t, u) == "" {
				t.Fatal("an outage must not drop the link")
			}
			e.f.status, e.f.fail = 0, ""
			e.setCheckFailed(u.ID, false)
			if err := e.Check(e.ctx, u); err != nil {
				t.Fatalf("after the outage: %v", err)
			}
		})
	}
}

func TestOtherAccountRefused(t *testing.T) {
	e := setupLink(t, nil)
	u := e.signIn(t)
	e.age(t, u, 2*time.Hour)
	e.f.oid = "oid-somebody-else"
	if err := e.Check(e.ctx, u); !errors.Is(err, ErrSignInAgain) {
		t.Fatal(err)
	}
}

func TestSettingsChangeDropsLinks(t *testing.T) {
	for name, change := range map[string]func(*Settings){
		"off":       func(s *Settings) { s.FileAccess = false },
		"entra off": func(s *Settings) { s.Enabled = false },
		"mfa":       func(s *Settings) { s.RequireMFA = true },
		"domains":   func(s *Settings) { s.AllowedDomains = []string{"example.org"} },
		"client":    func(s *Settings) { s.ClientID = tenant },
	} {
		e := setupLink(t, nil)
		u := e.signIn(t)
		set, _ := e.Load(e.ctx)
		change(&set)
		if err := e.Save(e.ctx, set); err != nil {
			t.Fatal(err)
		}
		if e.token(t, u) != "" || !errors.Is(e.Check(e.ctx, u), ErrSignInAgain) {
			t.Errorf("%s: link still works", name)
		}
	}
	e := setupLink(t, nil)
	u := e.signIn(t)
	set, _ := e.Load(e.ctx)
	set.FileAccessStrict, set.SyncIntervalMinutes = true, 5
	if err := e.Save(e.ctx, set); err != nil || e.Check(e.ctx, u) != nil {
		t.Errorf("an unrelated change broke the link: %v", err)
	}
}

func TestLocalAndUnlinkedUsers(t *testing.T) {
	e := setupLink(t, nil)
	local := &store.User{Username: "kees", Source: "local"}
	cloud := &store.User{Username: "an@example.com", Source: "entra", EntraOID: "an"}
	for _, u := range []*store.User{local, cloud} {
		if err := e.st.CreateUser(e.ctx, u); err != nil {
			t.Fatal(err)
		}
		if err := e.Check(e.ctx, u); !errors.Is(err, ErrSignInAgain) {
			t.Errorf("%s: %v", u.Username, err)
		}
	}
	if st, _ := e.LinkStatus(e.ctx, local); st.Available || st.Status != "none" {
		t.Errorf("local: %+v", st)
	}
	if st, _ := e.LinkStatus(e.ctx, cloud); !st.Available || st.Status != "none" {
		t.Errorf("cloud: %+v", st)
	}
}

func TestCheckConnectionsKicks(t *testing.T) {
	e := setupLink(t, nil)
	u := e.signIn(t)
	var kicked []string
	kick := func(id string) { kicked = append(kicked, id) }
	e.checkConnections(e.ctx, []string{u.ID, "gone"}, kick)
	if len(kicked) != 0 {
		t.Fatal("kicked a good user")
	}
	e.age(t, u, 2*time.Hour)
	e.f.fail = "invalid_grant"
	e.checkConnections(e.ctx, []string{u.ID}, kick)
	if len(kicked) != 1 || kicked[0] != u.ID {
		t.Fatalf("kicked %v", kicked)
	}
}
