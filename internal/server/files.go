package server

import (
	"errors"
	"io"
	"io/fs"
	"mime"
	"net/http"
	"os"
	"path"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/spf13/afero"

	"github.com/rhisijmuiden/portwell/internal/presence"
	"github.com/rhisijmuiden/portwell/internal/store"
	"github.com/rhisijmuiden/portwell/internal/vfs"
)

// webPresence keeps one presence entry per signed-in browser session.
type webPresence struct {
	s     *Server
	mu    sync.Mutex
	conns map[string]*presence.Conn
}

func newWebPresence(s *Server) *webPresence {
	return &webPresence{s: s, conns: map[string]*presence.Conn{}}
}

func (wp *webPresence) get(r *http.Request, p *principal) *presence.Conn {
	wp.mu.Lock()
	defer wp.mu.Unlock()
	c := wp.conns[p.SessionID]
	if c != nil && wp.s.presence.Get(c.ID) != nil {
		c.Touch()
		return c
	}
	c = wp.s.presence.Add(presence.Info{
		UserID: p.User.ID, Username: p.User.Username, DisplayName: p.User.DisplayName,
		Protocol: "web", RemoteAddr: wp.s.clientIP(r), Client: r.UserAgent(),
	})
	wp.conns[p.SessionID] = c
	return c
}

func (wp *webPresence) drop(sessionID string) {
	wp.mu.Lock()
	c := wp.conns[sessionID]
	delete(wp.conns, sessionID)
	wp.mu.Unlock()
	wp.s.presence.Remove(c)
}

// webView builds the caller's file view with activity tracking.
func (s *Server) webView(w http.ResponseWriter, r *http.Request) (*vfs.UserFs, *store.User, bool) {
	u := s.me(w, r)
	if u == nil {
		return nil, nil, false
	}
	view, err := s.vfs.View(r.Context(), u)
	if err != nil {
		storeError(w, err)
		return nil, nil, false
	}
	conn := s.web.get(r, s.principal(r))
	ip := s.clientIP(r)
	return view.WithHooks(vfs.Hooks{
		OnBytes:  conn.AddBytes,
		Throttle: s.bandwidth.Throttle(u.ID, "web"),
		OnEvent: func(e vfs.Event) {
			ev := store.AuditEvent{UserID: u.ID, Username: u.Username, Protocol: "web", Action: e.Action, Path: e.Path, Target: e.Target, RemoteAddr: ip, Bytes: e.Bytes, OK: e.Err == nil}
			if e.Err != nil {
				ev.Detail = e.Err.Error()
			}
			s.audit.Add(ev)
		},
	}), u, true
}

func fileError(w http.ResponseWriter, err error) {
	if fileSafetyError(w, err) {
		return
	}
	switch {
	case errors.Is(err, fs.ErrNotExist):
		writeError(w, http.StatusNotFound, "not_found", "File or folder not found.")
	case errors.Is(err, fs.ErrPermission):
		writeError(w, http.StatusForbidden, "forbidden", "You do not have permission for this.")
	case errors.Is(err, fs.ErrExist):
		writeError(w, http.StatusConflict, "exists", "A file or folder with that name already exists.")
	default:
		writeError(w, http.StatusBadGateway, "storage_error", err.Error())
	}
}

type fileEntry struct {
	Name    string    `json:"name"`
	Path    string    `json:"path"`
	IsDir   bool      `json:"isDir"`
	Size    int64     `json:"size"`
	ModTime time.Time `json:"modTime"`
	Type    string    `json:"type,omitempty"`
}

func (s *Server) handleFilesList(w http.ResponseWriter, r *http.Request) {
	view, _, ok := s.webView(w, r)
	if !ok {
		return
	}
	p := vfs.Clean(r.URL.Query().Get("path"))
	fis, err := view.ReadDir(p)
	if err != nil {
		fileError(w, err)
		return
	}
	s.web.get(r, s.principal(r)).SetPath(p)
	entries := make([]fileEntry, 0, len(fis))
	for _, fi := range fis {
		e := fileEntry{Name: fi.Name(), Path: path.Join(p, fi.Name()), IsDir: fi.IsDir(), ModTime: fi.ModTime().UTC()}
		if !e.IsDir {
			e.Size, e.Type = fi.Size(), mime.TypeByExtension(path.Ext(fi.Name()))
		}
		entries = append(entries, e)
	}
	sort.Slice(entries, func(i, j int) bool {
		if entries[i].IsDir != entries[j].IsDir {
			return entries[i].IsDir
		}
		return strings.ToLower(entries[i].Name) < strings.ToLower(entries[j].Name)
	})
	writeJSON(w, http.StatusOK, map[string]any{
		"path": p, "permissions": view.PermAt(p).Strings(), "entries": entries,
		"presence": s.presenceScope(r).filter(s.presence.InFolder(p, false)),
	})
}

func (s *Server) handleFilesDownload(w http.ResponseWriter, r *http.Request) {
	view, _, ok := s.webView(w, r)
	if !ok {
		return
	}
	serveFile(w, r, view, vfs.Clean(r.URL.Query().Get("path")), r.URL.Query().Get("inline") == "1")
}

// serveFile sends one file, as a download or inline for previews.
func serveFile(w http.ResponseWriter, r *http.Request, view afero.Fs, p string, inline bool) bool {
	f, err := view.Open(p)
	if err != nil {
		fileError(w, err)
		return false
	}
	defer f.Close()
	fi, err := f.Stat()
	if err != nil {
		fileError(w, err)
		return false
	}
	if fi.IsDir() {
		writeError(w, http.StatusBadRequest, "is_dir", "Folders cannot be downloaded directly.")
		return false
	}
	disp := "attachment"
	h := w.Header()
	if inline {
		disp = "inline"
		ct := mime.TypeByExtension(path.Ext(p))
		if strings.HasPrefix(ct, "application/pdf") {
			// The browser's PDF viewer does not run in a sandbox; PDF
			// scripts stay inside the viewer. Allow framing by the UI.
			h.Set("Content-Security-Policy", "default-src 'none'; frame-ancestors 'self'; object-src 'self'")
			h.Set("X-Frame-Options", "SAMEORIGIN")
		} else {
			h.Set("Content-Security-Policy", "default-src 'none'; img-src 'self' data:; media-src 'self'; style-src 'unsafe-inline'; sandbox; frame-ancestors 'self'")
			h.Set("X-Frame-Options", "SAMEORIGIN")
		}
		if ct == "" || isActiveType(ct) {
			// Never let an uploaded HTML or SVG file run as a page.
			h.Set("Content-Type", "text/plain; charset=utf-8")
		}
	} else {
		h.Set("Content-Security-Policy", "default-src 'none'; sandbox")
	}
	h.Set("Content-Disposition", mime.FormatMediaType(disp, map[string]string{"filename": path.Base(p)}))
	h.Set("Cache-Control", "private, no-cache")
	http.ServeContent(w, r, path.Base(p), fi.ModTime(), f)
	return true
}

// isActiveType reports content types a browser would execute.
func isActiveType(ct string) bool {
	ct = strings.ToLower(ct)
	for _, t := range []string{"text/html", "application/xhtml", "image/svg", "text/xml", "application/xml", "text/javascript", "application/javascript"} {
		if strings.HasPrefix(ct, t) {
			return true
		}
	}
	return false
}

func (s *Server) writeUpload(view *vfs.UserFs, p string, overwrite bool, body io.Reader) (int64, error) {
	flag := os.O_WRONLY | os.O_CREATE | os.O_TRUNC
	if !overwrite {
		flag |= os.O_EXCL
		if _, err := view.Stat(p); err == nil {
			return 0, fs.ErrExist
		}
	}
	f, err := view.OpenFile(p, flag, 0o644)
	if err != nil {
		return 0, err
	}
	n, err := io.Copy(f, body)
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		_ = view.Discard(p) // a failed upload never goes to the recycle bin
	}
	return n, err
}

// handleFilesUpload stores the raw request body at ?path= (resumable
// clients and drag & drop of single files).
func (s *Server) handleFilesUpload(w http.ResponseWriter, r *http.Request) {
	view, _, ok := s.webView(w, r)
	if !ok {
		return
	}
	p := vfs.Clean(r.URL.Query().Get("path"))
	// Folder drops send "a/b/c.txt": create the folders on the way.
	if d := path.Dir(p); strings.Count(d, "/") > 1 {
		if _, err := view.Stat(d); err != nil {
			_ = view.MkdirAll(d, 0o755)
		}
	}
	if r.URL.Query().Get("rename") == "1" {
		p = uniqueName(view, p) // "keep both"
	}
	n, err := s.writeUpload(view, p, r.URL.Query().Get("overwrite") == "1", r.Body)
	if err != nil {
		fileError(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, map[string]any{"path": p, "name": path.Base(p), "size": n})
}

// handleFilesUploadMultipart stores every "file" part in the folder ?path=.
func (s *Server) handleFilesUploadMultipart(w http.ResponseWriter, r *http.Request) {
	view, _, ok := s.webView(w, r)
	if !ok {
		return
	}
	dir := vfs.Clean(r.URL.Query().Get("path"))
	overwrite := r.URL.Query().Get("overwrite") == "1"
	mr, err := r.MultipartReader()
	if err != nil {
		badRequest(w, "Send multipart/form-data with one or more \"file\" fields.")
		return
	}
	type result struct {
		Name  string `json:"name"`
		Path  string `json:"path"`
		Size  int64  `json:"size"`
		Error string `json:"error,omitempty"`
	}
	var out []result
	for {
		part, err := mr.NextPart()
		if err == io.EOF {
			break
		}
		if err != nil {
			badRequest(w, err.Error())
			return
		}
		if part.FormName() != "file" || part.FileName() == "" {
			part.Close()
			continue
		}
		// Keep folder structure from directory drops ("a/b/c.txt").
		rel := vfs.Clean(part.FileName())
		p := path.Join(dir, rel)
		if d := path.Dir(rel); d != "/" {
			_ = view.MkdirAll(path.Join(dir, d), 0o755)
		}
		n, err := s.writeUpload(view, p, overwrite, part)
		res := result{Name: path.Base(p), Path: p, Size: n}
		if err != nil {
			res.Error = err.Error()
		}
		out = append(out, res)
		part.Close()
	}
	writeJSON(w, http.StatusOK, map[string]any{"files": out})
}

func (s *Server) handleFilesMkdir(w http.ResponseWriter, r *http.Request) {
	view, _, ok := s.webView(w, r)
	if !ok {
		return
	}
	var body struct {
		Path string `json:"path"`
	}
	if !decodeJSON(w, r, &body) {
		return
	}
	if err := view.Mkdir(vfs.Clean(body.Path), 0o755); err != nil {
		fileError(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, map[string]string{"path": vfs.Clean(body.Path)})
}

type moveBody struct {
	From []string `json:"from"`
	To   string   `json:"to"`
}

// handleFilesMove moves items into the folder "to", or renames a single
// item when "to" does not exist.
func (s *Server) handleFilesMove(w http.ResponseWriter, r *http.Request) { s.moveOrCopy(w, r, false) }

func (s *Server) handleFilesCopy(w http.ResponseWriter, r *http.Request) { s.moveOrCopy(w, r, true) }

func (s *Server) moveOrCopy(w http.ResponseWriter, r *http.Request, copy bool) {
	view, _, ok := s.webView(w, r)
	if !ok {
		return
	}
	var body moveBody
	if !decodeJSON(w, r, &body) {
		return
	}
	if len(body.From) == 0 || body.To == "" {
		badRequest(w, "from and to are required.")
		return
	}
	to := vfs.Clean(body.To)
	fi, err := view.Stat(to)
	intoDir := err == nil && fi.IsDir()
	if !intoDir && len(body.From) > 1 {
		badRequest(w, "Moving several items needs an existing target folder.")
		return
	}
	for _, f := range body.From {
		src := vfs.Clean(f)
		dst := to
		if intoDir {
			dst = path.Join(to, path.Base(src))
		}
		if dst == src || strings.HasPrefix(dst, src+"/") {
			badRequest(w, "A folder cannot be moved into itself.")
			return
		}
		if copy {
			err = view.Copy(src, dst)
		} else {
			if _, err := view.Stat(dst); err == nil {
				fileError(w, fs.ErrExist)
				return
			}
			err = view.Rename(src, dst)
		}
		if err != nil {
			fileError(w, err)
			return
		}
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (s *Server) handleFilesDelete(w http.ResponseWriter, r *http.Request) {
	view, _, ok := s.webView(w, r)
	if !ok {
		return
	}
	var body struct {
		Paths []string `json:"paths"`
	}
	if !decodeJSON(w, r, &body) {
		return
	}
	for _, p := range body.Paths {
		if err := view.RemoveAll(vfs.Clean(p)); err != nil {
			fileError(w, err)
			return
		}
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}
