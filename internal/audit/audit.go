// Package audit writes the activity log asynchronously so file transfers
// never wait for the database.
package audit

import (
	"context"
	"log/slog"
	"sync"
	"time"

	"github.com/rhisijmuiden/portwell/internal/store"
)

// Log buffers events and writes them in batches.
type Log struct {
	st   *store.Store
	log  *slog.Logger
	ch   chan store.AuditEvent
	done chan struct{}
	// mu guards closed, so Add never sends on the closed channel when a
	// late connection finishes while the server shuts down.
	mu     sync.RWMutex
	closed bool
	// Retention removes older events (0 keeps everything).
	Retention time.Duration
	// OnEvent, when set, sees every event as it is added (alert rules).
	// It must not block. Set it before the first event is added.
	OnEvent func(store.AuditEvent)
}

// New starts the writer.
func New(st *store.Store, log *slog.Logger) *Log {
	l := &Log{st: st, log: log, ch: make(chan store.AuditEvent, 4096), done: make(chan struct{}), Retention: 180 * 24 * time.Hour}
	go l.run()
	return l
}

// Add queues an event; it is dropped (with a warning) if the queue is full.
func (l *Log) Add(e store.AuditEvent) {
	if l == nil {
		return
	}
	if e.At.IsZero() {
		e.At = time.Now().UTC()
	}
	if l.OnEvent != nil {
		l.OnEvent(e)
	}
	l.mu.RLock()
	defer l.mu.RUnlock()
	if l.closed {
		return
	}
	select {
	case l.ch <- e:
	default:
		l.log.Warn("activity log queue full, event dropped", "action", e.Action, "path", e.Path)
	}
}

// Close flushes pending events. Events added afterwards are dropped.
func (l *Log) Close() {
	l.mu.Lock()
	if l.closed {
		l.mu.Unlock()
		return
	}
	l.closed = true
	close(l.ch)
	l.mu.Unlock()
	<-l.done
}

func (l *Log) run() {
	defer close(l.done)
	tick := time.NewTicker(time.Second)
	prune := time.NewTicker(6 * time.Hour)
	defer tick.Stop()
	defer prune.Stop()
	var buf []store.AuditEvent
	flush := func() {
		if len(buf) == 0 {
			return
		}
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		if err := l.st.InsertAudit(ctx, buf); err != nil {
			l.log.Error("write activity log", "err", err)
		}
		cancel()
		buf = buf[:0]
	}
	for {
		select {
		case e, ok := <-l.ch:
			if !ok {
				flush()
				return
			}
			buf = append(buf, e)
			if len(buf) >= 200 {
				flush()
			}
		case <-tick.C:
			flush()
		case <-prune.C:
			if l.Retention > 0 {
				_ = l.st.PruneAudit(context.Background(), time.Now().Add(-l.Retention))
			}
		}
	}
}
