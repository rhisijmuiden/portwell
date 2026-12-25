package protocols

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io/fs"
	"net/http"
	"os"
	"strings"
	"sync"
	"time"

	"golang.org/x/net/webdav"

	"github.com/rhisijmuiden/portwell/internal/auth"
	"github.com/rhisijmuiden/portwell/internal/vfs"
)

// WebDAV serves the user's shares over HTTP(S) so they can be mapped as a
// drive in Windows Explorer or macOS Finder. It runs on the web port, so
// it works through the reverse proxy (Zoraxy) with its TLS certificate.
type WebDAV struct {
	deps   *Deps
	prefix string
	// ClientIP returns the client address (honours trusted proxies).
	ClientIP func(*http.Request) string

	mu       sync.Mutex
	sessions map[string]*davSession
	creds    map[string]credEntry
	locks    map[string]webdav.LockSystem
	stop     chan struct{}
}

type davSession struct {
	sess    *Session
	handler *webdav.Handler
	seen    time.Time
}

type credEntry struct {
	userID string
	method string
	// microsoft: the credentials depend on the Microsoft 365 sign-in.
	microsoft bool
	expires   time.Time
}

// davIdle ends a WebDAV presence after this period without requests.
const davIdle = 5 * time.Minute

// NewWebDAV returns the handler for prefix (e.g. "/dav").
func NewWebDAV(d *Deps, prefix string, clientIP func(*http.Request) string) *WebDAV {
	w := &WebDAV{
		deps: d, prefix: prefix, ClientIP: clientIP,
		sessions: map[string]*davSession{}, creds: map[string]credEntry{}, locks: map[string]webdav.LockSystem{},
		stop: make(chan struct{}),
	}
	go w.janitor()
	return w
}

// Prefix returns the URL path WebDAV is served under.
func (w *WebDAV) Prefix() string { return w.prefix }

// Close ends all WebDAV sessions.
func (w *WebDAV) Close() {
	close(w.stop)
	w.mu.Lock()
	defer w.mu.Unlock()
	for k, s := range w.sessions {
		s.sess.Close(w.deps)
		delete(w.sessions, k)
	}
}

func (w *WebDAV) janitor() {
	t := time.NewTicker(30 * time.Second)
	defer t.Stop()
	for {
		select {
		case <-w.stop:
			return
		case <-t.C:
		}
		w.mu.Lock()
		for k, s := range w.sessions {
			if time.Since(s.seen) > davIdle || w.deps.Presence.Get(s.sess.Conn.ID) == nil {
				s.sess.Close(w.deps)
				delete(w.sessions, k)
			}
		}
		for k, c := range w.creds {
			if time.Now().After(c.expires) {
				delete(w.creds, k)
			}
		}
		w.mu.Unlock()
	}
}

func challenge(rw http.ResponseWriter) {
	rw.Header().Set("WWW-Authenticate", `Basic realm="Portwell", charset="UTF-8"`)
	http.Error(rw, "Sign in with your user name and an app password.", http.StatusUnauthorized)
}

// ServeHTTP implements http.Handler.
func (w *WebDAV) ServeHTTP(rw http.ResponseWriter, r *http.Request) {
	if !w.deps.allowed(auth.ProtoWebDAV, w.ClientIP(r)) {
		http.Error(rw, "Access from your address is not allowed.", http.StatusForbidden)
		return
	}
	user, pass, ok := r.BasicAuth()
	if !ok {
		if r.Method == http.MethodOptions {
			davOptions(rw)
			return
		}
		challenge(rw)
		return
	}
	ip := w.ClientIP(r)
	ctx := r.Context()
	h := sha256.Sum256([]byte(strings.ToLower(user) + "\x00" + pass))
	credKey := hex.EncodeToString(h[:])

	w.mu.Lock()
	ce, cached := w.creds[credKey]
	w.mu.Unlock()
	if !cached || time.Now().After(ce.expires) {
		res, err := w.deps.Auth.Password(ctx, auth.ProtoWebDAV, user, pass, ip)
		if err != nil {
			if errors.Is(err, auth.ErrLocked) {
				http.Error(rw, err.Error(), http.StatusTooManyRequests)
				return
			}
			if errors.Is(err, auth.ErrReauth) {
				// Not 401: Windows would throw the stored password away and
				// ask for another one, while this one is still right.
				http.Error(rw, w.deps.reauthMessage(), http.StatusForbidden)
				return
			}
			challenge(rw)
			return
		}
		ce = credEntry{userID: res.User.ID, method: res.Method, microsoft: res.Microsoft, expires: time.Now().Add(2 * time.Minute)}
		w.mu.Lock()
		w.creds[credKey] = ce
		w.mu.Unlock()
	}

	sessKey := ce.userID + "|" + ip + "|" + r.UserAgent()
	if ce.microsoft {
		sessKey += "|microsoft"
	}
	w.mu.Lock()
	ds := w.sessions[sessKey]
	w.mu.Unlock()
	if ds == nil || w.deps.Presence.Get(ds.sess.Conn.ID) == nil {
		u, err := w.deps.Store.GetUser(ctx, ce.userID)
		if err != nil || u.Disabled {
			challenge(rw)
			return
		}
		sess, err := OpenSession(context.WithoutCancel(ctx), w.deps, u, SessionOptions{
			Protocol: "webdav", RemoteAddr: ip, Client: r.UserAgent(), Method: ce.method, Microsoft: ce.microsoft,
		})
		if err != nil {
			http.Error(rw, err.Error(), http.StatusInternalServerError)
			return
		}
		ds = &davSession{sess: sess, handler: &webdav.Handler{
			Prefix:     w.prefix,
			FileSystem: &davFS{fs: sess.Fs},
			LockSystem: w.lockSystem(u.ID),
			Logger: func(r *http.Request, err error) {
				if err != nil && !errors.Is(err, fs.ErrNotExist) {
					w.deps.Log.Debug("webdav", "method", r.Method, "path", r.URL.Path, "err", err)
				}
			},
		}}
		w.mu.Lock()
		if old := w.sessions[sessKey]; old != nil {
			old.sess.Close(w.deps)
		}
		w.sessions[sessKey] = ds
		w.mu.Unlock()
	}
	w.mu.Lock()
	ds.seen = time.Now()
	w.mu.Unlock()
	ds.sess.Conn.Touch()

	if r.Method == http.MethodOptions {
		rw.Header().Set("MS-Author-Via", "DAV")
	}
	ds.handler.ServeHTTP(rw, r)
}

func (w *WebDAV) lockSystem(userID string) webdav.LockSystem {
	w.mu.Lock()
	defer w.mu.Unlock()
	ls := w.locks[userID]
	if ls == nil {
		ls = webdav.NewMemLS()
		w.locks[userID] = ls
	}
	return ls
}

func davOptions(rw http.ResponseWriter) {
	h := rw.Header()
	h.Set("DAV", "1, 2")
	h.Set("MS-Author-Via", "DAV")
	h.Set("Allow", "OPTIONS, GET, HEAD, POST, PUT, DELETE, PROPFIND, PROPPATCH, MKCOL, COPY, MOVE, LOCK, UNLOCK")
	rw.WriteHeader(http.StatusOK)
}

// DAVOptions answers OPTIONS on "/" (Windows probes the server root).
func DAVOptions(rw http.ResponseWriter) { davOptions(rw) }

// davFS adapts the user's view to webdav.FileSystem.
type davFS struct{ fs *vfs.UserFs }

func (d *davFS) Mkdir(_ context.Context, name string, perm os.FileMode) error {
	return d.fs.Mkdir(name, perm)
}

func (d *davFS) OpenFile(_ context.Context, name string, flag int, perm os.FileMode) (webdav.File, error) {
	f, err := d.fs.OpenFile(name, flag, perm)
	if err != nil {
		return nil, err
	}
	return f, nil
}

func (d *davFS) RemoveAll(_ context.Context, name string) error { return d.fs.RemoveAll(name) }

func (d *davFS) Rename(_ context.Context, o, n string) error { return d.fs.Rename(o, n) }

func (d *davFS) Stat(_ context.Context, name string) (os.FileInfo, error) { return d.fs.Stat(name) }
