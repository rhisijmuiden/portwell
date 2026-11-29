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

// visibleShares returns the share names a user may see presence in (nil
// means all, for admins).
func (s *Server) visibleShares(r *http.Request) map[string]bool {
	p := s.principal(r)
	if p.Admin || p.User == nil {
		return nil
	}
	list, err := s.vfs.UserAccess(r.Context(), p.User)
	out := map[string]bool{}
	if err != nil {
		return out
	}
	for _, a := range list {
		out[a.Share.Name] = true
	}
	return out
}

func visible(shares map[string]bool, p string) bool {
	if shares == nil {
		return true
	}
	name := strings.SplitN(strings.TrimPrefix(p, "/"), "/", 2)[0]
	return name == "" || shares[name]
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
	shares := s.visibleShares(r)
	if !visible(shares, p) {
		writeJSON(w, http.StatusOK, []publicConn{})
		return
	}
	out := []publicConn{}
	for _, c := range s.presence.InFolder(p, r.URL.Query().Get("recursive") == "1") {
		if visible(shares, c.Path) {
			out = append(out, toPublic(c))
		}
	}
	writeJSON(w, http.StatusOK, out)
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

// handlePresenceStream streams presence events (Server-Sent Events).
func (s *Server) handlePresenceStream(w http.ResponseWriter, r *http.Request) {
	fl, ok := w.(http.Flusher)
	if !ok {
		writeError(w, http.StatusInternalServerError, "no_stream", "Streaming is not supported.")
		return
	}
	shares := s.visibleShares(r)
	admin := s.principal(r).Admin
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
	snap := []any{}
	for _, c := range s.presence.List() {
		if !visible(shares, c.Path) {
			continue
		}
		if admin {
			snap = append(snap, c)
		} else {
			snap = append(snap, toPublic(c))
		}
	}
	send("snapshot", snap)
	ping := time.NewTicker(25 * time.Second)
	defer ping.Stop()
	for {
		select {
		case <-r.Context().Done():
			return
		case <-ping.C:
			fmt.Fprint(w, ": ping\n\n")
			fl.Flush()
		case e, ok := <-ch:
			if !ok {
				return
			}
			if !visible(shares, e.Conn.Path) && !visible(shares, e.From) {
				continue
			}
			if admin {
				send(e.Type, e)
			} else {
				send(e.Type, map[string]any{"type": e.Type, "conn": toPublic(e.Conn), "from": e.From})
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
