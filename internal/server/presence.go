package server

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/rhisijmuiden/portwell/internal/presence"
	"github.com/rhisijmuiden/portwell/internal/vfs"
)

// presenceScope decides which connections a user may see in the file
// manager: everyone in shared folders, but in personal (home) shares only
// themselves, since the same share name points to a different folder for
// every user.
type presenceScope struct {
	all    bool
	me     string
	shares map[string]bool // share name (lower case) -> personal
}

func (s *Server) presenceScope(r *http.Request) presenceScope {
	p := s.principal(r)
	if p == nil || p.User == nil {
		return presenceScope{all: true}
	}
	sc := presenceScope{me: p.User.ID, shares: map[string]bool{}}
	list, err := s.vfs.UserAccess(r.Context(), p.User)
	if err != nil {
		return sc
	}
	for _, a := range list {
		_, personal := vfs.ExpandSharePath(a.Share.Path, p.User)
		sc.shares[strings.ToLower(a.Share.Name)] = personal
	}
	return sc
}

// sees reports whether a connection in folder p is visible.
func (sc presenceScope) sees(userID, p string) bool {
	if sc.all {
		return true
	}
	name := strings.SplitN(strings.TrimPrefix(vfs.Clean(p), "/"), "/", 2)[0]
	if name == "" {
		return true
	}
	personal, ok := sc.shares[strings.ToLower(name)]
	if !ok {
		return false
	}
	return !personal || userID == sc.me
}

func (sc presenceScope) filter(list []presence.Snapshot) []publicConn {
	out := []publicConn{}
	for _, c := range list {
		if sc.sees(c.UserID, c.Path) {
			out = append(out, toPublic(c))
		}
	}
	return out
}

// publicConn hides connection details from non-admins.
type publicConn struct {
	ID          string    `json:"id"`
	UserID      string    `json:"userId"`
	Username    string    `json:"username"`
	DisplayName string    `json:"displayName"`
	Protocol    string    `json:"protocol"`
	Path        string    `json:"path"`
	LastActive  time.Time `json:"lastActive"`
}

func toPublic(c presence.Snapshot) publicConn {
	return publicConn{ID: c.ID, UserID: c.UserID, Username: c.Username, DisplayName: c.DisplayName, Protocol: c.Protocol, Path: c.Path, LastActive: c.LastActive}
}

// handlePresence lists who is in a folder (?path=, &recursive=1).
func (s *Server) handlePresence(w http.ResponseWriter, r *http.Request) {
	p := vfs.Clean(r.URL.Query().Get("path"))
	writeJSON(w, http.StatusOK, s.presenceScope(r).filter(s.presence.InFolder(p, r.URL.Query().Get("recursive") == "1")))
}

// handlePresenceHeartbeat keeps the browser's presence alive and records
// the folder it shows.
func (s *Server) handlePresenceHeartbeat(w http.ResponseWriter, r *http.Request) {
	p := s.principal(r)
	if p.User == nil {
		writeJSON(w, http.StatusOK, map[string]bool{"ok": false})
		return
	}
	var body struct {
		Path string `json:"path"`
	}
	_ = decodeOptionalJSON(r, &body)
	c := s.web.get(r, p)
	if body.Path != "" {
		c.SetPath(body.Path)
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "id": c.ID, "timeoutSeconds": int(presence.WebTimeout.Seconds())})
}

// handlePresenceStream streams presence events (Server-Sent Events) for
// the file manager. Everyone, admins included, sees what their own view
// allows; the admin Connections page uses /connections instead.
func (s *Server) handlePresenceStream(w http.ResponseWriter, r *http.Request) {
	fl, ok := w.(http.Flusher)
	if !ok {
		writeError(w, http.StatusInternalServerError, "no_stream", "Streaming is not supported.")
		return
	}
	sc := s.presenceScope(r)
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("X-Accel-Buffering", "no") // keep proxies from buffering
	ch, cancel := s.presence.Subscribe()
	defer cancel()

	send := func(event string, v any) {
		b, _ := json.Marshal(v)
		fmt.Fprintf(w, "event: %s\ndata: %s\n\n", event, b)
		fl.Flush()
	}
	send("snapshot", sc.filter(s.presence.List()))
	ping := time.NewTicker(25 * time.Second)
	defer ping.Stop()
	refresh := time.NewTicker(time.Minute) // shares or grants may change
	defer refresh.Stop()
	for {
		select {
		case <-r.Context().Done():
			return
		case <-ping.C:
			fmt.Fprint(w, ": ping\n\n")
			fl.Flush()
		case <-refresh.C:
			sc = s.presenceScope(r)
		case e, ok := <-ch:
			if !ok {
				return
			}
			now, before := sc.sees(e.Conn.UserID, e.Conn.Path), e.From != "" && sc.sees(e.Conn.UserID, e.From)
			switch {
			case now:
				send(e.Type, map[string]any{"type": e.Type, "conn": toPublic(e.Conn), "from": e.From})
			case before || e.Type == "leave":
				// Moved somewhere this user cannot see: report it as leaving.
				c := toPublic(e.Conn)
				c.Path = ""
				send("leave", map[string]any{"type": "leave", "conn": c})
			}
		}
	}
}

func (s *Server) handleConnections(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, s.presence.List())
}

func (s *Server) handleKick(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	c := s.presence.Get(id)
	if c == nil || !s.presence.Kick(id) {
		writeError(w, http.StatusNotFound, "not_found", "Connection not found.")
		return
	}
	s.auditWeb(r, nil, "connection_closed", true, c.Username+" "+c.Protocol)
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (s *Server) handleActivity(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	limit, _ := strconv.Atoi(q.Get("limit"))
	var before time.Time
	if b := q.Get("before"); b != "" {
		before, _ = time.Parse(time.RFC3339Nano, b)
	}
	list, err := s.store.ListAudit(r.Context(), limit, before, q.Get("user"))
	if err != nil {
		storeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, list)
}

func (s *Server) handleOverview(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	users, _ := s.store.ListUsers(ctx)
	groups, _ := s.store.ListGroups(ctx)
	shares, _ := s.store.ListShares(ctx)
	backends, _ := s.store.ListBackends(ctx)
	conns := s.presence.List()
	byProto := map[string]int{}
	for _, c := range conns {
		byProto[c.Protocol]++
	}
	var protos any = []any{}
	if s.protocols != nil {
		protos = s.protocols.Status()
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"users": len(users), "groups": len(groups), "shares": len(shares), "backends": len(backends),
		"connections": len(conns), "connectionsByProtocol": byProto, "protocols": protos,
	})
}
