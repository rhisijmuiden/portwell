package bandwidth

import (
	"context"
	"testing"
	"time"

	"github.com/rhisijmuiden/portwell/internal/store"
)

func TestEffectiveAndThrottle(t *testing.T) {
	ctx := context.Background()
	st, err := store.Open(ctx, "sqlite", "", t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	u := &store.User{Username: "a", DisplayName: "A", Source: "local"}
	if err := st.CreateUser(ctx, u); err != nil {
		t.Fatal(err)
	}
	g1, g2 := &store.Group{Name: "g1"}, &store.Group{Name: "g2"}
	for _, g := range []*store.Group{g1, g2} {
		if err := st.CreateGroup(ctx, g); err != nil {
			t.Fatal(err)
		}
		if err := st.SetManualMembers(ctx, g.ID, []string{u.ID}); err != nil {
			t.Fatal(err)
		}
	}
	if b, src, _ := Effective(ctx, st, u.ID); src != SourceNone || !b.IsZero() {
		t.Fatalf("none: %v %s", b, src)
	}
	st.SetGroupBandwidth(ctx, g1.ID, store.Bandwidth{UpKBps: 100, DownKBps: 100})
	st.SetGroupBandwidth(ctx, g2.ID, store.Bandwidth{UpKBps: 300})
	b, src, _ := Effective(ctx, st, u.ID)
	if src != SourceGroup || b.UpKBps != 300 || b.DownKBps != 0 {
		t.Fatalf("groups: %v %s", b, src)
	}
	st.SetUserBandwidth(ctx, u.ID, store.Bandwidth{DownKBps: 64})
	b, src, _ = Effective(ctx, st, u.ID)
	if src != SourceUser || b.DownKBps != 64 || b.UpKBps != 0 {
		t.Fatalf("user: %v %s", b, src)
	}

	m := New(st)
	throttle := m.Throttle(u.ID, "ftp")
	start := time.Now()
	throttle(0, 64*1024) // first burst is free
	throttle(0, 64*1024) // then one second at 64 KiB/s
	if d := time.Since(start); d < 800*time.Millisecond || d > 3*time.Second {
		t.Fatalf("download throttle took %v", d)
	}
	start = time.Now()
	throttle(1<<20, 0) // upload is not limited
	if d := time.Since(start); d > 200*time.Millisecond {
		t.Fatalf("upload throttled: %v", d)
	}
	m.SetProtocolLimits(map[string]store.Bandwidth{"ftp": {UpKBps: 32}})
	start = time.Now()
	throttle(32*1024, 0)
	throttle(32*1024, 0)
	if d := time.Since(start); d < 800*time.Millisecond {
		t.Fatalf("protocol limit not applied: %v", d)
	}
	var nilM *Manager
	if nilM.Throttle("x", "ftp") != nil {
		t.Fatal("nil manager")
	}
}
