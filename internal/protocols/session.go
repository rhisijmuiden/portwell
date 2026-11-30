package protocols

import (
	"context"
	"log/slog"
	"net"
	"time"

	"github.com/pires/go-proxyproto"

	"github.com/rhisijmuiden/portwell/internal/audit"
	"github.com/rhisijmuiden/portwell/internal/auth"
	"github.com/rhisijmuiden/portwell/internal/bandwidth"
	"github.com/rhisijmuiden/portwell/internal/presence"
	"github.com/rhisijmuiden/portwell/internal/security"
	"github.com/rhisijmuiden/portwell/internal/store"
	"github.com/rhisijmuiden/portwell/internal/vfs"
)

// Deps are the services the protocol servers share.
type Deps struct {
	Auth     *auth.Authenticator
	VFS      *vfs.Manager
	Presence *presence.Registry
	Audit    *audit.Log
	Store    *store.Store
	Log      *slog.Logger
	DataDir  string
	// TrustedProxies may send PROXY protocol headers.
	TrustedProxies []*net.IPNet
	// Guard applies the IP access rules (nil: allow all).
	Guard *security.Guard
	// Bandwidth throttles transfers (nil: unlimited).
	Bandwidth *bandwidth.Manager
}

// allowed reports whether the address may use protocol.
func (d *Deps) allowed(protocol, remoteAddr string) bool {
	if d.Guard.Allowed(protocol, hostOnly(remoteAddr)) {
		return true
	}
	d.Log.Info("connection refused by IP access rules", "protocol", protocol, "remote", hostOnly(remoteAddr))
	return false
}

// Session is an authenticated protocol session.
type Session struct {
	User *store.User
	Fs   *vfs.UserFs
	Conn *presence.Conn
}

// SessionOptions describe a new session.
type SessionOptions struct {
	Protocol   string
	RemoteAddr string
	Client     string
	Method     string
	PathFn     func() string
	CloseFn    func()
}

// OpenSession builds the user's view and registers the connection.
func OpenSession(ctx context.Context, d *Deps, u *store.User, o SessionOptions) (*Session, error) {
	view, err := d.VFS.View(ctx, u)
	if err != nil {
		return nil, err
	}
	conn := d.Presence.Add(presence.Info{
		UserID: u.ID, Username: u.Username, DisplayName: u.DisplayName, Protocol: o.Protocol,
		RemoteAddr: o.RemoteAddr, Client: o.Client, PathFn: o.PathFn, CloseFn: o.CloseFn,
	})
	ip := hostOnly(o.RemoteAddr)
	view = view.WithHooks(vfs.Hooks{
		OnDir:    func(p string) { conn.SetPath(p) },
		OnBytes:  conn.AddBytes,
		Throttle: d.Bandwidth.Throttle(u.ID, security.Normalize(o.Protocol)),
		OnEvent: func(e vfs.Event) {
			ev := store.AuditEvent{
				UserID: u.ID, Username: u.Username, Protocol: o.Protocol, Action: e.Action,
				Path: e.Path, Target: e.Target, RemoteAddr: ip, Bytes: e.Bytes, OK: e.Err == nil,
			}
			if e.Err != nil {
				ev.Detail = e.Err.Error()
			}
			d.Audit.Add(ev)
		},
	})
	d.Audit.Add(store.AuditEvent{UserID: u.ID, Username: u.Username, Protocol: o.Protocol, Action: "login", RemoteAddr: ip, OK: true, Detail: o.Method})
	return &Session{User: u, Fs: view, Conn: conn}, nil
}

// Close unregisters the session.
func (s *Session) Close(d *Deps) {
	if s == nil {
		return
	}
	d.Presence.Remove(s.Conn)
}

func hostOnly(addr string) string {
	if h, _, err := net.SplitHostPort(addr); err == nil {
		return h
	}
	return addr
}

// listen opens a TCP listener, optionally accepting PROXY protocol headers
// from trusted proxies (Zoraxy stream proxy, HAProxy).
func listen(addr string, proxyProto bool, trusted []*net.IPNet) (net.Listener, error) {
	ln, err := net.Listen("tcp", addr)
	if err != nil || !proxyProto {
		return ln, err
	}
	return &proxyproto.Listener{
		Listener:          ln,
		ReadHeaderTimeout: 5 * time.Second,
		ConnPolicy: func(o proxyproto.ConnPolicyOptions) (proxyproto.Policy, error) {
			ip := hostOnly(o.Upstream.String())
			parsed := net.ParseIP(ip)
			for _, n := range trusted {
				if parsed != nil && n.Contains(parsed) {
					return proxyproto.USE, nil
				}
			}
			if len(trusted) == 0 && parsed != nil && (parsed.IsLoopback() || parsed.IsPrivate()) {
				return proxyproto.USE, nil // no list: trust local proxies
			}
			return proxyproto.IGNORE, nil
		},
	}, nil
}
