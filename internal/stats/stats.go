// Package stats keeps the traffic history for the statistics dashboard.
// Every few seconds it reads the byte counters of the presence registry
// and the number of open connections, and once a minute it adds them to
// hourly buckets in the database.
package stats

import (
	"context"
	"log/slog"
	"sync"
	"time"

	"github.com/rhisijmuiden/portwell/internal/presence"
	"github.com/rhisijmuiden/portwell/internal/store"
)

// Retention is how long hourly traffic is kept.
const Retention = 400 * 24 * time.Hour

// Source is what the collector reads (implemented by *presence.Registry).
type Source interface {
	Totals() map[string]presence.Traffic
	List() []presence.Snapshot
}

// Rate is the current throughput in bytes per second.
type Rate struct {
	In  float64 `json:"in"`
	Out float64 `json:"out"`
}

// Collector samples traffic.
type Collector struct {
	st  *store.Store
	src Source
	log *slog.Logger
	// Interval between samples (default 5s); Flush is how often the
	// pending samples are written (default 1 minute).
	Interval, Flush time.Duration

	mu      sync.Mutex
	last    map[string]presence.Traffic
	lastAt  time.Time
	rate    Rate
	pending map[string]*store.TrafficSample // protocol -> current hour
}

// New creates a collector.
func New(st *store.Store, src Source, log *slog.Logger) *Collector {
	return &Collector{st: st, src: src, log: log, Interval: 5 * time.Second, Flush: time.Minute, pending: map[string]*store.TrafficSample{}}
}

// Rate returns the throughput measured over the last interval.
func (c *Collector) Rate() Rate {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.rate
}

// Pending returns the samples not yet written (so the dashboard includes
// the last minute).
func (c *Collector) Pending() []store.TrafficSample {
	c.mu.Lock()
	defer c.mu.Unlock()
	out := make([]store.TrafficSample, 0, len(c.pending))
	for _, s := range c.pending {
		out = append(out, *s)
	}
	return out
}

// Sample reads the counters once.
func (c *Collector) Sample(now time.Time) {
	totals := c.src.Totals()
	conns := map[string]int{}
	for _, s := range c.src.List() {
		conns[s.Protocol]++
	}
	hour := now.UTC().Truncate(time.Hour)
	c.mu.Lock()
	defer c.mu.Unlock()
	var din, dout int64
	get := func(p string) *store.TrafficSample {
		s := c.pending[p]
		if s == nil || !s.Bucket.Equal(hour) {
			if s != nil && !s.Bucket.Equal(hour) {
				// The hour changed before the flush: keep the old bucket
				// under a separate key so it is still written.
				c.pending[p+"@"+s.Bucket.Format(time.RFC3339)] = s
			}
			s = &store.TrafficSample{Bucket: hour, Protocol: p}
			c.pending[p] = s
		}
		return s
	}
	for p, t := range totals {
		prev := c.last[p]
		in, out := t.In-prev.In, t.Out-prev.Out
		if in < 0 || out < 0 { // counters reset (should not happen)
			in, out = t.In, t.Out
		}
		din += in
		dout += out
		if in == 0 && out == 0 && conns[p] == 0 {
			continue
		}
		s := get(p)
		s.BytesIn += in
		s.BytesOut += out
	}
	for p, n := range conns {
		s := get(p)
		if n > s.PeakConns {
			s.PeakConns = n
		}
	}
	if !c.lastAt.IsZero() {
		if secs := now.Sub(c.lastAt).Seconds(); secs > 0 {
			c.rate = Rate{In: float64(din) / secs, Out: float64(dout) / secs}
		}
	}
	c.last, c.lastAt = totals, now
}

// Write stores the pending samples.
func (c *Collector) Write(ctx context.Context) error {
	c.mu.Lock()
	list := make([]store.TrafficSample, 0, len(c.pending))
	for _, s := range c.pending {
		list = append(list, *s)
	}
	c.pending = map[string]*store.TrafficSample{}
	c.mu.Unlock()
	if err := c.st.AddTraffic(ctx, list); err != nil {
		// Put them back so the next flush retries.
		c.mu.Lock()
		for _, s := range list {
			s := s
			key := s.Protocol + "@" + s.Bucket.Format(time.RFC3339)
			if cur, ok := c.pending[key]; ok {
				cur.BytesIn += s.BytesIn
				cur.BytesOut += s.BytesOut
				cur.PeakConns = max(cur.PeakConns, s.PeakConns)
			} else {
				c.pending[key] = &s
			}
		}
		c.mu.Unlock()
		return err
	}
	return nil
}

// Run samples until ctx ends, then writes what is left.
func (c *Collector) Run(ctx context.Context) {
	c.Sample(time.Now())
	sample := time.NewTicker(c.Interval)
	flush := time.NewTicker(c.Flush)
	prune := time.NewTicker(12 * time.Hour)
	defer sample.Stop()
	defer flush.Stop()
	defer prune.Stop()
	for {
		select {
		case <-ctx.Done():
			c.Sample(time.Now())
			wctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			if err := c.Write(wctx); err != nil {
				c.log.Warn("write traffic statistics", "err", err)
			}
			cancel()
			return
		case now := <-sample.C:
			c.Sample(now)
		case <-flush.C:
			if err := c.Write(ctx); err != nil {
				c.log.Warn("write traffic statistics", "err", err)
			}
		case <-prune.C:
			_ = c.st.PruneTraffic(ctx, time.Now().Add(-Retention))
		}
	}
}
