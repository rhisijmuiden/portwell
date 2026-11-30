package alerts

import (
	"context"
	"io"
	"log/slog"
	"sync"
	"testing"
	"time"

	"github.com/rhisijmuiden/portwell/internal/mail"
	"github.com/rhisijmuiden/portwell/internal/store"
)

func TestMatch(t *testing.T) {
	c := Config{Paths: []string{"Projects\\Contracts\\", "/Teams/*/Finance"}, Actions: []string{"Upload", "delete"}, Recipients: []string{"a@example.com"}}
	c.Normalize()
	if err := c.Validate(); err != nil {
		t.Fatal(err)
	}
	cases := []struct {
		e    store.AuditEvent
		want bool
	}{
		{store.AuditEvent{Action: "upload", Path: "/projects/contracts/a.pdf", OK: true}, true},
		{store.AuditEvent{Action: "upload", Path: "/Projects/Contracts", OK: true}, true},
		{store.AuditEvent{Action: "upload", Path: "/Projects/Contracts2/a.pdf", OK: true}, false},
		{store.AuditEvent{Action: "download", Path: "/Projects/Contracts/a.pdf", OK: true}, false},
		{store.AuditEvent{Action: "delete", Path: "/Teams/Sales/Finance/q1.xlsx", OK: true}, true},
		{store.AuditEvent{Action: "delete", Path: "/Teams/Sales/HR/q1.xlsx", OK: true}, false},
		{store.AuditEvent{Action: "upload", Path: "/tmp/x", Target: "/Projects/Contracts/x", OK: true}, true},
		{store.AuditEvent{Action: "login", OK: false}, false},
	}
	for i, tc := range cases {
		if got := c.Match(tc.e); got != tc.want {
			t.Errorf("case %d %+v: got %v", i, tc.e, got)
		}
	}
	f := Config{Actions: []string{"login"}, OnlyFailures: true, Users: []string{"Alex"}}
	f.Normalize()
	if f.Match(store.AuditEvent{Action: "login", Username: "alex", OK: true}) || !f.Match(store.AuditEvent{Action: "login", Username: "ALEX", OK: false}) {
		t.Fatal("failure filter")
	}
	if (&Config{Threshold: 3}).Validate() == nil {
		t.Fatal("no recipients accepted")
	}
	bad := Config{Recipients: []string{"x@example.com"}, Threshold: 3}
	bad.Normalize()
	if bad.Validate() == nil {
		t.Fatal("threshold without window accepted")
	}
}

type fakeMailer struct {
	mu   sync.Mutex
	msgs []mail.Message
}

func (f *fakeMailer) Send(_ context.Context, m mail.Message) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.msgs = append(f.msgs, m)
	return nil
}

func TestEngineDigestAndThreshold(t *testing.T) {
	ctx := context.Background()
	st, err := store.Open(ctx, "sqlite", "", t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	add := func(name string, c Config) Rule {
		c.Normalize()
		rec := ToStore(Rule{Name: name, Enabled: true, Config: c})
		if err := st.CreateAlertRule(ctx, &rec); err != nil {
			t.Fatal(err)
		}
		return FromStore(rec)
	}
	folder := add("Folder", Config{Paths: []string{"/Docs"}, Recipients: []string{"ops@example.com"}, WindowMinutes: 5})
	add("Brute force", Config{Actions: []string{"login"}, OnlyFailures: true, Recipients: []string{"sec@example.com"}, WindowMinutes: 10, Threshold: 3})

	fm := &fakeMailer{}
	en := New(st, fm, slog.New(slog.NewTextHandler(io.Discard, nil)), func() string { return "https://files.example.com/" })
	clock := time.Date(2026, 11, 30, 12, 0, 0, 0, time.UTC)
	en.now = func() time.Time { return clock }
	en.load(ctx)

	for i := 0; i < 40; i++ {
		en.handle(store.AuditEvent{At: clock, Action: "upload", Path: "/Docs/f.txt", Username: "alex", OK: true})
	}
	en.handle(store.AuditEvent{At: clock, Action: "login", Username: "x", OK: false})
	en.handle(store.AuditEvent{At: clock, Action: "login", Username: "x", OK: false})

	en.flush(ctx, false)
	if len(fm.msgs) != 0 {
		t.Fatal("sent before the window passed")
	}
	clock = clock.Add(11 * time.Minute)
	en.flush(ctx, false)
	if len(fm.msgs) != 1 {
		t.Fatalf("want one digest (threshold not reached for logins), got %d", len(fm.msgs))
	}
	d := fm.msgs[0].Data.(mail.AlertData)
	if d.Count != 40 || len(d.Events) != MaxListed || !d.Truncated || d.URL != "https://files.example.com/activity" || fm.msgs[0].To[0] != "ops@example.com" {
		t.Fatalf("digest: %+v", d)
	}
	got, _ := st.GetAlertRule(ctx, folder.ID)
	if got.FiredCount != 1 || got.LastFiredAt == nil {
		t.Fatalf("fired not recorded: %+v", got)
	}
	// The mail renders in both languages.
	for _, lang := range []string{"en", "nl"} {
		r, err := mail.Render(mail.Branding{OrgName: "Acme"}, "", mail.TplAlert, lang, d)
		if err != nil || r.Subject == "" || len(r.Text) < 100 {
			t.Fatalf("render %s: %v %q", lang, err, r.Subject)
		}
	}
}
