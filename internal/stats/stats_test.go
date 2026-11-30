package stats

import (
	"context"
	"io"
	"log/slog"
	"testing"
	"time"

	"github.com/rhisijmuiden/portwell/internal/presence"
	"github.com/rhisijmuiden/portwell/internal/store"
)

func TestCollector(t *testing.T) {
	ctx := context.Background()
	st, err := store.Open(ctx, "sqlite", "", t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	reg := presence.New()
	defer reg.Close()
	c := New(st, reg, slog.New(slog.NewTextHandler(io.Discard, nil)))
	t0 := time.Date(2026, 11, 30, 10, 59, 50, 0, time.UTC)
	c.Sample(t0)

	conn := reg.Add(presence.Info{Username: "alex", Protocol: "sftp"})
	conn.AddBytes(1000, 0)
	c.Sample(t0.Add(5 * time.Second))
	if r := c.Rate(); r.In != 200 {
		t.Fatalf("rate: %+v", r)
	}
	// Crosses the hour; the connection closes but its bytes still count.
	conn.AddBytes(0, 500)
	reg.Remove(conn)
	c.Sample(t0.Add(15 * time.Second))
	if err := c.Write(ctx); err != nil {
		t.Fatal(err)
	}
	list, err := st.ListTraffic(ctx, t0.Add(-time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	if len(list) != 2 || list[0].BytesIn != 1000 || list[0].PeakConns != 1 || list[1].BytesOut != 500 {
		t.Fatalf("buckets: %+v", list)
	}
	// Adding to an existing bucket sums.
	if err := st.AddTraffic(ctx, []store.TrafficSample{{Bucket: list[0].Bucket, Protocol: "sftp", BytesIn: 5, PeakConns: 3}}); err != nil {
		t.Fatal(err)
	}
	list, _ = st.ListTraffic(ctx, t0.Add(-time.Hour))
	if list[0].BytesIn != 1005 || list[0].PeakConns != 3 {
		t.Fatalf("upsert: %+v", list[0])
	}
}
