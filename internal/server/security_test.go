package server

import (
	"context"
	"net/http/httptest"
	"testing"
	"testing/fstest"
	"time"

	"github.com/pquerna/otp"
	"github.com/pquerna/otp/totp"

	"github.com/rhisijmuiden/portwell/internal/config"
	"github.com/rhisijmuiden/portwell/internal/security"
	"github.com/rhisijmuiden/portwell/internal/store"
)

func setupServer(t *testing.T) (*Server, *httptest.Server, string) {
	dir := t.TempDir()
	st, err := store.Open(context.Background(), "sqlite", "", dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	token, _, err := EnsureBootstrapToken(context.Background(), st, dir)
	if err != nil {
		t.Fatal(err)
	}
	cfg := config.Default()
	cfg.DataDir = dir
	srv := newTestServer(t, cfg, st, fstest.MapFS{"index.html": {Data: []byte("<html>portwell</html>")}})
	ts := httptest.NewServer(srv.Handler())
	t.Cleanup(ts.Close)
	return srv, ts, token
}

func code(t *testing.T, secret string, at time.Time) string {
	t.Helper()
	c, err := totp.GenerateCodeCustom(secret, at, totp.ValidateOpts{Period: 30, Digits: otp.DigitsSix, Algorithm: otp.AlgorithmSHA1})
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func TestTwoFactorSignIn(t *testing.T) {
	_, ts, token := setupServer(t)
	admin := newClient(t, ts.URL)
	admin.do("POST", "/api/v1/auth/login", map[string]string{"token": token}, 200)
	u := admin.do("POST", "/api/v1/users", map[string]any{"username": "eva", "displayName": "Eva", "password": "Sterk-wachtwoord-1"}, 201)
	evaID := u["id"].(string)

	eva := newClient(t, ts.URL)
	if r := eva.do("POST", "/api/v1/auth/login/password", map[string]string{"username": "eva", "password": "Sterk-wachtwoord-1"}, 200); r["authenticated"] != true {
		t.Fatalf("plain login: %v", r)
	}
	st := eva.do("GET", "/api/v1/me/mfa", nil, 200)
	if st["available"] != true || st["enabled"] != false {
		t.Fatalf("mfa status: %v", st)
	}
	setup := eva.do("POST", "/api/v1/me/mfa/setup", map[string]any{}, 200)
	secret := setup["secret"].(string)
	if setup["qr"] == "" || setup["uri"] == "" {
		t.Fatalf("setup: %v", setup)
	}
	eva.do("POST", "/api/v1/me/mfa/enable", map[string]string{"code": "000000"}, 400)
	en := eva.do("POST", "/api/v1/me/mfa/enable", map[string]string{"code": code(t, secret, time.Now())}, 200)
	recovery := en["recoveryCodes"].([]any)
	if len(recovery) != 10 {
		t.Fatalf("recovery codes: %v", en)
	}
	eva.do("POST", "/api/v1/me/mfa/setup", map[string]any{}, 409)

	// Password alone no longer signs in.
	eva2 := newClient(t, ts.URL)
	r := eva2.do("POST", "/api/v1/auth/login/password", map[string]string{"username": "eva", "password": "Sterk-wachtwoord-1"}, 200)
	if r["mfa"] != "verify" || r["authenticated"] != false {
		t.Fatalf("challenge: %v", r)
	}
	if s := eva2.do("GET", "/api/v1/auth/session", nil, 200); s["authenticated"] == true {
		t.Fatal("session before second factor")
	}
	ticket := r["ticket"].(string)
	eva2.do("POST", "/api/v1/auth/login/mfa", map[string]string{"ticket": ticket, "code": "123456"}, 401)
	// The code used to enable is spent; a recovery code works once.
	done := eva2.do("POST", "/api/v1/auth/login/mfa", map[string]string{"ticket": ticket, "code": recovery[0].(string)}, 200)
	if done["authenticated"] != true || done["usedRecoveryCode"] != true || done["recoveryCodesLeft"].(float64) != 9 {
		t.Fatalf("recovery sign-in: %v", done)
	}
	eva2.do("POST", "/api/v1/auth/login/mfa", map[string]string{"ticket": ticket, "code": recovery[1].(string)}, 401) // ticket used

	eva3 := newClient(t, ts.URL)
	r = eva3.do("POST", "/api/v1/auth/login/password", map[string]string{"username": "eva", "password": "Sterk-wachtwoord-1"}, 200)
	eva3.do("POST", "/api/v1/auth/login/mfa", map[string]string{"ticket": r["ticket"].(string), "code": recovery[0].(string)}, 401) // used
	next := code(t, secret, time.Now().Add(30*time.Second))
	eva3.do("POST", "/api/v1/auth/login/mfa", map[string]string{"ticket": r["ticket"].(string), "code": next}, 200)
	// The same code cannot be replayed.
	eva4 := newClient(t, ts.URL)
	r = eva4.do("POST", "/api/v1/auth/login/password", map[string]string{"username": "eva", "password": "Sterk-wachtwoord-1"}, 200)
	eva4.do("POST", "/api/v1/auth/login/mfa", map[string]string{"ticket": r["ticket"].(string), "code": next}, 401)

	// The admin sees and resets it.
	if v := admin.do("GET", "/api/v1/users/"+evaID, nil, 200); v["mfa"] != true {
		t.Fatalf("user view: %v", v)
	}
	admin.do("DELETE", "/api/v1/users/"+evaID+"/mfa", nil, 200)
	if v := admin.do("GET", "/api/v1/users/"+evaID, nil, 200); v["mfa"] != false {
		t.Fatalf("after reset: %v", v)
	}
}

func TestTwoFactorPolicyForcesEnrolment(t *testing.T) {
	_, ts, token := setupServer(t)
	admin := newClient(t, ts.URL)
	admin.do("POST", "/api/v1/auth/login", map[string]string{"token": token}, 200)
	admin.do("POST", "/api/v1/users", map[string]any{"username": "jan", "displayName": "Jan", "password": "Sterk-wachtwoord-1"}, 201)
	sec := admin.do("GET", "/api/v1/security", nil, 200)
	set := sec["settings"].(map[string]any)
	set["twoFactor"] = map[string]any{"policy": "all"}
	admin.do("PUT", "/api/v1/security", set, 200)

	jan := newClient(t, ts.URL)
	r := jan.do("POST", "/api/v1/auth/login/password", map[string]string{"username": "jan", "password": "Sterk-wachtwoord-1"}, 200)
	if r["mfa"] != "enroll" {
		t.Fatalf("expected enrolment: %v", r)
	}
	ticket := r["ticket"].(string)
	jan.do("POST", "/api/v1/auth/login/mfa", map[string]string{"ticket": ticket, "code": "123456"}, 401) // wrong kind of ticket
	k := jan.do("POST", "/api/v1/auth/login/mfa/setup", map[string]string{"ticket": ticket}, 200)
	done := jan.do("POST", "/api/v1/auth/login/mfa/enroll", map[string]string{"ticket": ticket, "code": code(t, k["secret"].(string), time.Now())}, 200)
	if done["authenticated"] != true || len(done["recoveryCodes"].([]any)) != 10 {
		t.Fatalf("enrol: %v", done)
	}
	st := jan.do("GET", "/api/v1/me/mfa", nil, 200)
	if st["enabled"] != true || st["required"] != true {
		t.Fatalf("status: %v", st)
	}
	jan.do("POST", "/api/v1/me/mfa/disable", map[string]string{"code": "123456"}, 409)
}

func TestSecuritySettingsAndIPRules(t *testing.T) {
	srv, ts, token := setupServer(t)
	admin := newClient(t, ts.URL)
	admin.do("POST", "/api/v1/auth/login", map[string]string{"token": token}, 200)
	sec := admin.do("GET", "/api/v1/security", nil, 200)
	if sec["yourIp"] != "127.0.0.1" {
		t.Fatalf("your ip: %v", sec["yourIp"])
	}
	set := sec["settings"].(map[string]any)

	// Refuse rules that lock the administrator out.
	set["rules"] = []map[string]any{{"cidr": "127.0.0.1", "action": "deny", "protocols": []string{"web"}}}
	admin.do("PUT", "/api/v1/security", set, 400)
	set["rules"] = []map[string]any{{"cidr": "10.0.0.0/8", "action": "allow", "protocols": []string{"ftp"}}}
	set["allowlistOnly"] = []string{"web"}
	admin.do("PUT", "/api/v1/security", set, 400) // web has no allow rule
	set["allowlistOnly"] = []string{"ftp"}
	set["rules"] = []map[string]any{{"cidr": "nonsense", "action": "allow"}}
	admin.do("PUT", "/api/v1/security", set, 400)
	set["rules"] = []map[string]any{
		{"cidr": "10.0.0.0/8", "action": "allow", "protocols": []string{"ftp"}},
		{"cidr": "203.0.113.7", "action": "deny"},
	}
	set["bandwidth"] = map[string]any{"ftp": map[string]int{"upKBps": 512, "downKBps": 0}}
	out := admin.do("PUT", "/api/v1/security", set, 200)
	saved := out["settings"].(map[string]any)
	if len(saved["rules"].([]any)) != 2 || saved["bandwidth"].(map[string]any)["ftp"] == nil {
		t.Fatalf("saved: %v", saved)
	}
	if srv.guard.Allowed("ftp", "192.168.1.5") || !srv.guard.Allowed("ftp", "10.1.2.3") || srv.guard.Allowed("sftp", "203.0.113.7") || !srv.guard.Allowed("sftp", "8.8.8.8") {
		t.Fatal("guard does not follow the saved rules")
	}

	// A denied address gets 403 on the web UI, the health check stays up.
	cur := srv.guard.Settings()
	cur.Rules = append(cur.Rules, security.Rule{CIDR: "127.0.0.0/8", Action: "deny", Protocols: []string{"web"}})
	srv.guard.Apply(cur)
	admin.do("GET", "/api/v1/auth/session", nil, 403)
	admin.do("GET", "/api/v1/health", nil, 200)
}

func TestBruteForceBlockAndUnblock(t *testing.T) {
	_, ts, token := setupServer(t)
	admin := newClient(t, ts.URL)
	admin.do("POST", "/api/v1/auth/login", map[string]string{"token": token}, 200)
	set := admin.do("GET", "/api/v1/security", nil, 200)["settings"].(map[string]any)
	set["bruteForce"] = map[string]any{"enabled": true, "maxAttempts": 3, "windowMinutes": 5, "blockMinutes": 10, "protocols": []string{"web"}, "exempt": []string{}}
	admin.do("PUT", "/api/v1/security", set, 200)
	admin.do("POST", "/api/v1/users", map[string]any{"username": "kim", "displayName": "Kim", "password": "Sterk-wachtwoord-1"}, 201)

	kim := newClient(t, ts.URL)
	for range 3 {
		kim.do("POST", "/api/v1/auth/login/password", map[string]string{"username": "kim", "password": "fout"}, 401)
	}
	kim.do("POST", "/api/v1/auth/login/password", map[string]string{"username": "kim", "password": "Sterk-wachtwoord-1"}, 429)
	blocks := admin.do("GET", "/api/v1/security", nil, 200)["blocks"].([]any)
	if len(blocks) != 1 || blocks[0].(map[string]any)["user"] != "kim" {
		t.Fatalf("blocks: %v", blocks)
	}
	admin.do("POST", "/api/v1/security/unblock", map[string]string{"ip": "127.0.0.1", "user": "kim"}, 200)
	kim.do("POST", "/api/v1/auth/login/password", map[string]string{"username": "kim", "password": "Sterk-wachtwoord-1"}, 200)
}

func TestBandwidthEndpoints(t *testing.T) {
	_, ts, token := setupServer(t)
	admin := newClient(t, ts.URL)
	admin.do("POST", "/api/v1/auth/login", map[string]string{"token": token}, 200)
	g := admin.do("POST", "/api/v1/groups", map[string]any{"name": "Extern"}, 201)
	gid := g["id"].(string)
	u := admin.do("POST", "/api/v1/users", map[string]any{"username": "lotte", "displayName": "Lotte", "password": "Sterk-wachtwoord-1", "groupIds": []string{gid}}, 201)
	uid := u["id"].(string)

	if b := admin.do("GET", "/api/v1/users/"+uid+"/bandwidth", nil, 200); b["source"] != "none" {
		t.Fatalf("no limit: %v", b)
	}
	admin.do("PUT", "/api/v1/groups/"+gid+"/bandwidth", map[string]int{"upKBps": 100, "downKBps": 200}, 200)
	b := admin.do("GET", "/api/v1/users/"+uid+"/bandwidth", nil, 200)
	if b["source"] != "group" || b["effective"].(map[string]any)["downKBps"].(float64) != 200 {
		t.Fatalf("group limit: %v", b)
	}
	admin.do("PUT", "/api/v1/users/"+uid+"/bandwidth", map[string]int{"upKBps": -1}, 400)
	b = admin.do("PUT", "/api/v1/users/"+uid+"/bandwidth", map[string]int{"upKBps": 50, "downKBps": 0}, 200)
	if b["source"] != "user" || b["effective"].(map[string]any)["upKBps"].(float64) != 50 {
		t.Fatalf("user limit: %v", b)
	}
}
