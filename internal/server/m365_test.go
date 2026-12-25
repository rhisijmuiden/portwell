package server

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/rhisijmuiden/portwell/internal/auth"
	"github.com/rhisijmuiden/portwell/internal/config"
	"github.com/rhisijmuiden/portwell/internal/store"
)

func TestMicrosoftFileAccessAPI(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	st, err := store.Open(ctx, "sqlite", "", dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	token, _, err := EnsureBootstrapToken(ctx, st, dir)
	if err != nil {
		t.Fatal(err)
	}
	cfg := config.Default()
	cfg.DataDir = dir
	srv := newTestServer(t, cfg, st, fstest.MapFS{"index.html": {Data: []byte("x")}})
	srv.auth.Codes = auth.NewSignInCodes()
	ts := httptest.NewServer(srv.Handler())
	t.Cleanup(ts.Close)

	signedIn := func(u *store.User) *client {
		c := newClient(t, ts.URL)
		id, err := srv.sessions.create(ctx, u.ID, "entra")
		if err != nil {
			t.Fatal(err)
		}
		req, _ := http.NewRequest("GET", ts.URL, nil)
		c.c.Jar.SetCookies(req.URL, []*http.Cookie{{Name: sessionCookie, Value: id, Path: "/"}})
		return c
	}
	cloud := &store.User{Username: "jan@example.com", Source: "entra", EntraOID: "oid"}
	local := &store.User{Username: "kees", Source: "local"}
	for _, u := range []*store.User{cloud, local} {
		if err := st.CreateUser(ctx, u); err != nil {
			t.Fatal(err)
		}
	}
	jan, kees, admin := signedIn(cloud), signedIn(local), newClient(t, ts.URL)
	admin.do("POST", "/api/v1/auth/login", map[string]string{"token": token}, 200)

	linked := map[string]any{"name": "Drive P", "linked": true}
	wantCode := func(c *client, path string, body any, code string) {
		t.Helper()
		if r := c.do("POST", path, body, http.StatusConflict); !strings.Contains(toJSON(r), code) {
			t.Fatalf("%s: want %s, got %v", path, code, r)
		}
	}
	// Off by default.
	if r := jan.do("GET", "/api/v1/me/m365", nil, 200); r["available"] != false || r["status"] != "none" || r["checkedAt"] != nil {
		t.Fatalf("off: %v", r)
	}
	wantCode(jan, "/api/v1/me/app-passwords", linked, "m365_unavailable")
	wantCode(jan, "/api/v1/me/sftp-code", nil, "m365_unavailable")

	set := map[string]any{"enabled": true, "tenantId": "11111111-1111-1111-1111-111111111111", "clientId": "22222222-2222-2222-2222-222222222222", "clientSecret": "topsecret", "fileAccess": true, "fileAccessStrict": true}
	jan.do("PUT", "/api/v1/settings/entra", set, http.StatusForbidden)
	r := admin.do("PUT", "/api/v1/settings/entra", set, 200)
	if r["fileAccess"] != true || r["fileAccessCheckMinutes"] != float64(60) || !strings.Contains(toJSON(r["permissions"]), "offline_access") {
		t.Fatalf("settings: %v", r)
	}

	if r := jan.do("GET", "/api/v1/me/m365", nil, 200); r["available"] != true || r["status"] != "none" || r["strict"] != true {
		t.Fatalf("not linked: %v", r)
	}
	wantCode(jan, "/api/v1/me/app-passwords", linked, "m365_signin_required")
	wantCode(jan, "/api/v1/me/sftp-code", nil, "m365_signin_required")

	if err := st.SaveEntraLink(ctx, cloud.ID, srv.box.Seal("very-secret-token")); err != nil {
		t.Fatal(err)
	}
	if r := jan.do("GET", "/api/v1/me/m365", nil, 200); r["status"] != "ok" || r["checkedAt"] == nil || strings.Contains(toJSON(r), "oken") {
		t.Fatalf("linked: %v", r)
	}
	if r := jan.do("POST", "/api/v1/me/app-passwords", linked, 201); r["appPassword"].(map[string]any)["linked"] != true {
		t.Fatalf("created: %v", r)
	}
	if l := jan.list("/api/v1/me/app-passwords"); len(l) != 1 || l[0].(map[string]any)["linked"] != true {
		t.Fatalf("list: %v", l)
	}
	one := jan.do("POST", "/api/v1/me/sftp-code", nil, 201)["code"].(string)
	two := jan.do("POST", "/api/v1/me/sftp-code", nil, 201)["code"].(string)
	if !regexp.MustCompile(`^[A-Z0-9]{4}-[A-Z0-9]{4}$`).MatchString(two) || one == two {
		t.Fatalf("codes %q %q", one, two)
	}
	srv.auth.CheckMicrosoft = srv.entra.Check
	if _, err := srv.auth.Password(ctx, auth.ProtoSFTP, cloud.Username, one, "10.0.0.1"); err == nil {
		t.Fatal("a replaced code still works")
	}
	if _, err := srv.auth.Password(ctx, auth.ProtoSFTP, cloud.Username, two, "10.0.0.1"); err != nil {
		t.Fatal(err)
	}

	// Local accounts and the admin token.
	for _, c := range []*client{kees, admin} {
		if r := c.do("GET", "/api/v1/me/m365", nil, 200); r["available"] != false {
			t.Fatalf("available for a non-Microsoft account: %v", r)
		}
	}
	wantCode(kees, "/api/v1/me/app-passwords", linked, "m365_unavailable")
}

func toJSON(v any) string {
	b, _ := json.Marshal(v)
	return string(b)
}

func TestSafeReturn(t *testing.T) {
	for in, want := range map[string]string{
		"/connect": "/connect", "/account?drive=1": "/account?drive=1", "": "/", "//evil.example": "/",
		"/\t/evil.example": "/", "/\n/evil.example": "/", "/\\evil.example": "/", "https://evil.example": "/",
	} {
		if got := safeReturn(in); got != want {
			t.Errorf("safeReturn(%q) = %q, want %q", in, got, want)
		}
	}
}
