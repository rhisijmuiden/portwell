// Package presence tracks every open connection (FTP, SFTP, SCP, WebDAV and
// the web file manager): who is connected, from where, and which folder
// they are in. The web UI uses it for live presence avatars.
package presence

import (
	"crypto/rand"
	"encoding/hex"
	"path"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

// Snapshot is the state of a connection at one moment.
type Snapshot struct {
	ID          string    `json:"id"`
	UserID      string    `json:"userId"`
	Username    string    `json:"username"`
	DisplayName string    `json:"displayName"`
	Protocol    string    `json:"protocol"` // ftp, ftps, sftp, scp, webdav, web
	RemoteAddr  string    `json:"remoteAddr"`
	Client      string    `json:"client,omitempty"`
	StartedAt   time.Time `json:"startedAt"`
	LastActive  time.Time `json:"lastActive"`
	Path        string    `json:"path"`
	BytesIn     int64     `json:"bytesIn"`
	BytesOut    int64     `json:"bytesOut"`
}

// Conn is one live connection.
type Conn struct {
	Snapshot

	r        *Registry
	in, out  atomic.Int64
	pathFn   func() string
	closeFn  func()
	lastSeen atomic.Int64
	// microsoft: see Info.Microsoft.
	microsoft bool
}

// Event is published when a connection opens, moves or closes.
type Event struct {
	Type string   `json:"type"` // join, move, leave
	Conn Snapshot `json:"conn"`
	From string   `json:"from,omitempty"`
}

// Registry holds the live connections.
type Registry struct {
	mu    sync.RWMutex
	conns map[string]*Conn
	subs  map[chan Event]struct{}
	stop  chan struct{}
	// totals counts every byte transferred since start, per protocol,
	// including connections that have closed (used for statistics).
	totals sync.Map // protocol -> *counter
}

type counter struct{ in, out atomic.Int64 }

// Traffic is the number of bytes moved by one protocol.
type Traffic struct{ In, Out int64 }

// Totals returns the bytes transferred since start, per protocol.
func (r *Registry) Totals() map[string]Traffic {
	out := map[string]Traffic{}
	r.totals.Range(func(k, v any) bool {
		c := v.(*counter)
		out[k.(string)] = Traffic{In: c.in.Load(), Out: c.out.Load()}
		return true
	})
	return out
}

func (r *Registry) count(protocol string, in, out int64) {
	v, ok := r.totals.Load(protocol)
	if !ok {
		v, _ = r.totals.LoadOrStore(protocol, &counter{})
	}
	c := v.(*counter)
	c.in.Add(in)
	c.out.Add(out)
}

// New starts a registry; Close stops its background poller.
func New() *Registry {
	r := &Registry{conns: map[string]*Conn{}, subs: map[chan Event]struct{}{}, stop: make(chan struct{})}
	go r.poll()
	return r
}

// Close stops the registry.
func (r *Registry) Close() { close(r.stop) }

// Info describes a new connection.
type Info struct {
	UserID, Username, DisplayName, Protocol, RemoteAddr, Client string
	// PathFn, when set, is polled for the current folder (FTP's CWD).
	PathFn func() string
	// CloseFn disconnects the client (admin "kick").
	CloseFn func()
	// Microsoft marks a connection that depends on the user's Microsoft
	// 365 sign-in.
	Microsoft bool
}

func newID() string {
	b := make([]byte, 8)
	rand.Read(b)
	return hex.EncodeToString(b)
}

// Add registers a connection.
func (r *Registry) Add(i Info) *Conn {
	now := time.Now().UTC()
	c := &Conn{
		Snapshot: Snapshot{
			ID: newID(), UserID: i.UserID, Username: i.Username, DisplayName: i.DisplayName,
			Protocol: i.Protocol, RemoteAddr: i.RemoteAddr, Client: i.Client,
			StartedAt: now, LastActive: now, Path: "/",
		},
		r: r, pathFn: i.PathFn, closeFn: i.CloseFn, microsoft: i.Microsoft,
	}
	c.lastSeen.Store(now.UnixNano())
	r.mu.Lock()
	r.conns[c.ID] = c
	r.mu.Unlock()
	r.publish(Event{Type: "join", Conn: c.snapshot()})
	return c
}

// Remove unregisters a connection.
func (r *Registry) Remove(c *Conn) {
	if c == nil {
		return
	}
	r.mu.Lock()
	_, ok := r.conns[c.ID]
	delete(r.conns, c.ID)
	r.mu.Unlock()
	if ok {
		r.publish(Event{Type: "leave", Conn: c.snapshot()})
	}
}

// SetPath records the folder a connection is in.
func (c *Conn) SetPath(p string) {
	if c == nil {
		return
	}
	p = cleanPath(p)
	c.touch()
	c.r.mu.Lock()
	from := c.Path
	if from == p {
		c.r.mu.Unlock()
		return
	}
	c.Path = p
	c.r.mu.Unlock()
	c.r.publish(Event{Type: "move", Conn: c.snapshot(), From: from})
}

// AddBytes counts transferred bytes.
func (c *Conn) AddBytes(in, out int64) {
	if c == nil {
		return
	}
	c.in.Add(in)
	c.out.Add(out)
	c.r.count(c.Protocol, in, out)
	c.touch()
}

func (c *Conn) touch() { c.lastSeen.Store(time.Now().UnixNano()) }

// Touch marks activity (web heartbeats).
func (c *Conn) Touch() {
	if c != nil {
		c.touch()
	}
}

// Idle returns the time since the last activity.
func (c *Conn) Idle() time.Duration { return time.Since(time.Unix(0, c.lastSeen.Load())) }

func (c *Conn) snapshot() Snapshot {
	c.r.mu.RLock()
	defer c.r.mu.RUnlock()
	return c.snapshotLocked()
}

func (c *Conn) snapshotLocked() Snapshot {
	s := c.Snapshot
	s.LastActive = time.Unix(0, c.lastSeen.Load()).UTC()
	s.BytesIn, s.BytesOut = c.in.Load(), c.out.Load()
	return s
}

// Get returns a live connection.
func (r *Registry) Get(id string) *Conn {
	r.mu.RLock()
	defer r.mu.RUnlock()
	return r.conns[id]
}

// List returns a snapshot of all connections, newest first.
func (r *Registry) List() []Snapshot {
	r.mu.RLock()
	out := make([]Snapshot, 0, len(r.conns))
	for _, c := range r.conns {
		out = append(out, c.snapshotLocked())
	}
	r.mu.RUnlock()
	sort.Slice(out, func(i, j int) bool { return out[i].StartedAt.After(out[j].StartedAt) })
	return out
}

// InFolder returns the connections whose current folder is dir (or,
// with recursive, inside it).
func (r *Registry) InFolder(dir string, recursive bool) []Snapshot {
	dir = cleanPath(dir)
	out := []Snapshot{}
	for _, c := range r.List() {
		if c.Path == dir || (recursive && (dir == "/" || strings.HasPrefix(c.Path, dir+"/"))) {
			out = append(out, c)
		}
	}
	return out
}

// Kick disconnects a connection.
func (r *Registry) Kick(id string) bool {
	c := r.Get(id)
	if c == nil {
		return false
	}
	if c.closeFn != nil {
		c.closeFn()
	}
	r.Remove(c)
	return true
}

// KickUser disconnects every connection of a user (disabled, deleted).
func (r *Registry) KickUser(userID string) {
	for _, c := range r.List() {
		if c.UserID == userID {
			r.Kick(c.ID)
		}
	}
}

// MicrosoftUsers returns the ids of users with connections that depend on
// their Microsoft 365 sign-in.
func (r *Registry) MicrosoftUsers() []string {
	r.mu.RLock()
	defer r.mu.RUnlock()
	seen := map[string]bool{}
	ids := []string{}
	for _, c := range r.conns {
		if c.microsoft && !seen[c.UserID] {
			seen[c.UserID] = true
			ids = append(ids, c.UserID)
		}
	}
	return ids
}

// KickMicrosoft closes the connections of a user that depend on their
// Microsoft 365 sign-in.
func (r *Registry) KickMicrosoft(userID string) {
	r.mu.RLock()
	var ids []string
	for id, c := range r.conns {
		if c.microsoft && c.UserID == userID {
			ids = append(ids, id)
		}
	}
	r.mu.RUnlock()
	for _, id := range ids {
		r.Kick(id)
	}
}

// Subscribe returns a channel of events; call cancel when done.
func (r *Registry) Subscribe() (<-chan Event, func()) {
	ch := make(chan Event, 64)
	r.mu.Lock()
	r.subs[ch] = struct{}{}
	r.mu.Unlock()
	return ch, func() {
		r.mu.Lock()
		if _, ok := r.subs[ch]; ok {
			delete(r.subs, ch)
			close(ch)
		}
		r.mu.Unlock()
	}
}

func (r *Registry) publish(e Event) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	for ch := range r.subs {
		select {
		case ch <- e:
		default: // slow subscriber: drop rather than block a transfer
		}
	}
}

// poll follows PathFn connections and expires idle web sessions.
func (r *Registry) poll() {
	t := time.NewTicker(time.Second)
	defer t.Stop()
	for {
		select {
		case <-r.stop:
			return
		case <-t.C:
		}
		r.mu.RLock()
		var follow, expired []*Conn
		for _, c := range r.conns {
			if c.pathFn != nil {
				follow = append(follow, c)
			}
			if c.Protocol == "web" && c.Idle() > WebTimeout {
				expired = append(expired, c)
			}
		}
		r.mu.RUnlock()
		for _, c := range follow {
			c.SetPathQuiet(c.pathFn())
		}
		for _, c := range expired {
			r.Remove(c)
		}
	}
}

// SetPathQuiet updates the folder without counting it as activity.
func (c *Conn) SetPathQuiet(p string) {
	p = cleanPath(p)
	c.r.mu.Lock()
	from := c.Path
	if from == p {
		c.r.mu.Unlock()
		return
	}
	c.Path = p
	c.r.mu.Unlock()
	c.touch()
	c.r.publish(Event{Type: "move", Conn: c.snapshot(), From: from})
}

// WebTimeout ends a web presence that stopped sending heartbeats.
const WebTimeout = 70 * time.Second

func cleanPath(p string) string {
	if p == "" {
		return "/"
	}
	return path.Clean("/" + strings.ReplaceAll(p, "\\", "/"))
}
