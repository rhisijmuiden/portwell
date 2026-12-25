package server

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io/fs"
	"net/http"
	"path"
	"sort"
	"strings"
	"time"

	"github.com/rhisijmuiden/portwell/internal/auth"
	"github.com/rhisijmuiden/portwell/internal/store"
	"github.com/rhisijmuiden/portwell/internal/vfs"
)

// ---------------------------------------------------------------- settings

const linkSettingsKey = "links.settings"

// LinkSettings is the admin policy for sharing links.
type LinkSettings struct {
	Enabled         bool `json:"enabled"`
	AllowUpload     bool `json:"allowUpload"`     // file-drop links on folders
	AllowRequests   bool `json:"allowRequests"`   // upload request links
	RequirePassword bool `json:"requirePassword"` // every new link needs a password
	MaxDays         int  `json:"maxDays"`         // 0 = links may never expire
	DefaultDays     int  `json:"defaultDays"`     // pre-filled expiry in the UI
}

func defaultLinkSettings() LinkSettings {
	return LinkSettings{Enabled: true, AllowUpload: true, AllowRequests: true, MaxDays: 0, DefaultDays: 7}
}

func (s *Server) linkSettings(ctx context.Context) LinkSettings {
	set := defaultLinkSettings()
	if v, err := s.store.GetSetting(ctx, linkSettingsKey); err == nil {
		_ = json.Unmarshal([]byte(v), &set)
	}
	return set
}

func (s *Server) handleGetLinkSettings(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, s.linkSettings(r.Context()))
}

func (s *Server) handlePutLinkSettings(w http.ResponseWriter, r *http.Request) {
	var set LinkSettings
	if !decodeJSON(w, r, &set) {
		return
	}
	if set.MaxDays < 0 || set.MaxDays > 3650 || set.DefaultDays < 0 || set.DefaultDays > 3650 {
		badRequest(w, "Days must be between 0 and 3650.")
		return
	}
	if set.MaxDays > 0 && (set.DefaultDays == 0 || set.DefaultDays > set.MaxDays) {
		set.DefaultDays = set.MaxDays
	}
	b, _ := json.Marshal(set)
	if err := s.store.SetSetting(r.Context(), linkSettingsKey, string(b)); err != nil {
		storeError(w, err)
		return
	}
	s.auditWeb(r, nil, "settings_changed", true, "sharing links")
	writeJSON(w, http.StatusOK, set)
}

// ---------------------------------------------------------------- owner API

type linkView struct {
	*store.Link
	Name        string `json:"name"`
	Token       string `json:"token,omitempty"`
	URL         string `json:"url,omitempty"`
	HasPassword bool   `json:"hasPassword"`
	Expired     bool   `json:"expired"`
}

func (s *Server) viewLink(r *http.Request, l *store.Link) linkView {
	v := linkView{Link: l, Name: path.Base(l.Path), HasPassword: l.HasPassword(), Expired: l.Expired()}
	if l.Path == "/" {
		v.Name = "/"
	}
	if tok, err := s.box.Open(l.TokenSealed); err == nil && tok != "" {
		v.Token, v.URL = tok, s.baseURL(r)+"/s/"+tok
	}
	return v
}

func (s *Server) viewLinks(r *http.Request, list []*store.Link) []linkView {
	out := make([]linkView, 0, len(list))
	for _, l := range list {
		out = append(out, s.viewLink(r, l))
	}
	return out
}

func (s *Server) handleMyLinks(w http.ResponseWriter, r *http.Request) {
	u := s.me(w, r)
	if u == nil {
		return
	}
	list, err := s.store.ListLinks(r.Context(), u.ID)
	if err != nil {
		storeError(w, err)
		return
	}
	if p := r.URL.Query().Get("path"); p != "" {
		p = vfs.Clean(p)
		kept := list[:0]
		for _, l := range list {
			if l.Path == p {
				kept = append(kept, l)
			}
		}
		list = kept
	}
	writeJSON(w, http.StatusOK, s.viewLinks(r, list))
}

type linkInput struct {
	Path         string     `json:"path"`
	Password     *string    `json:"password"` // nil keeps the current one, "" removes it
	ExpiresAt    *time.Time `json:"expiresAt"`
	MaxDownloads int        `json:"maxDownloads"`
	AllowUpload  bool       `json:"allowUpload"`

	// Upload requests.
	Kind        string `json:"kind"`
	Title       string `json:"title"`
	Message     string `json:"message"`
	Notify      bool   `json:"notify"`
	RequireName bool   `json:"requireName"`
	MaxUploads  int    `json:"maxUploads"`
}

// apply validates in against the policy and writes it to l.
func (in *linkInput) apply(set LinkSettings, l *store.Link) error {
	if in.MaxDownloads < 0 {
		return errors.New("The download limit cannot be negative.")
	}
	if in.ExpiresAt != nil && in.ExpiresAt.Before(time.Now()) {
		return errors.New("The expiry date must be in the future.")
	}
	if set.MaxDays > 0 {
		limit := time.Now().Add(time.Duration(set.MaxDays) * 24 * time.Hour)
		if in.ExpiresAt == nil || in.ExpiresAt.After(limit.Add(time.Minute)) {
			return errors.New("Links must expire within the maximum number of days the administrator set.")
		}
	}
	if l.IsRequest() {
		if !set.AllowRequests || !l.IsDir {
			return errors.New("Upload requests are only possible on folders, when the administrator allows them.")
		}
		if in.MaxUploads < 0 {
			return errors.New("The upload limit cannot be negative.")
		}
		in.Title, in.Message = strings.TrimSpace(in.Title), strings.TrimSpace(in.Message)
		if len(in.Title) > 200 || len(in.Message) > 4000 {
			return errors.New("The title or message is too long.")
		}
		l.Title, l.Message, l.Notify, l.RequireName, l.MaxUploads = in.Title, in.Message, in.Notify, in.RequireName, in.MaxUploads
		in.AllowUpload, in.MaxDownloads = true, 0
	} else if in.AllowUpload && (!set.AllowUpload || !l.IsDir) {
		return errors.New("Uploads are only possible on folder links, when the administrator allows them.")
	}
	if in.Password != nil {
		if *in.Password == "" {
			l.PasswordHash = ""
		} else {
			if len(*in.Password) < 4 {
				return errors.New("Use a password of at least 4 characters.")
			}
			h, err := auth.HashPassword(*in.Password)
			if err != nil {
				return err
			}
			l.PasswordHash = h
		}
	}
	if set.RequirePassword && l.PasswordHash == "" {
		return errors.New("The administrator requires a password on every link.")
	}
	l.ExpiresAt, l.MaxDownloads, l.AllowUpload = in.ExpiresAt, in.MaxDownloads, in.AllowUpload
	return nil
}

func (s *Server) handleCreateLink(w http.ResponseWriter, r *http.Request) {
	u := s.me(w, r)
	if u == nil {
		return
	}
	set := s.linkSettings(r.Context())
	if !set.Enabled {
		writeError(w, http.StatusForbidden, "links_disabled", "Sharing links are turned off by the administrator.")
		return
	}
	var in linkInput
	if !decodeJSON(w, r, &in) {
		return
	}
	view, err := s.vfs.View(r.Context(), u)
	if err != nil {
		storeError(w, err)
		return
	}
	p := vfs.Clean(in.Path)
	if p == "/" {
		badRequest(w, "Share a file or a folder inside a share.")
		return
	}
	fi, err := view.Stat(p)
	if err != nil {
		fileError(w, err)
		return
	}
	kind := store.LinkShare
	need := vfs.PermDownload
	if in.Kind == store.LinkRequest {
		kind, need = store.LinkRequest, vfs.PermUpload
	} else if fi.IsDir() {
		need |= vfs.PermList
	}
	if !view.PermAt(p).Has(need) {
		fileError(w, fs.ErrPermission)
		return
	}
	token := randomHex(16)
	l := &store.Link{TokenHash: hashToken(token), TokenSealed: s.box.Seal(token), UserID: u.ID, Username: u.Username, Path: p, IsDir: fi.IsDir(), Kind: kind}
	if err := in.apply(set, l); err != nil {
		badRequest(w, err.Error())
		return
	}
	if err := s.store.CreateLink(r.Context(), l); err != nil {
		storeError(w, err)
		return
	}
	s.auditWeb(r, u, map[bool]string{true: "upload_request_created", false: "link_created"}[l.IsRequest()], true, p)
	writeJSON(w, http.StatusCreated, s.viewLink(r, l))
}

// ownLink loads a link the caller may manage (their own; admins: any).
func (s *Server) ownLink(w http.ResponseWriter, r *http.Request) *store.Link {
	l, err := s.store.GetLink(r.Context(), r.PathValue("id"))
	if err != nil {
		storeError(w, err)
		return nil
	}
	p := s.principal(r)
	if !p.Admin && l.UserID != p.ID() {
		writeError(w, http.StatusNotFound, "not_found", "Link not found.")
		return nil
	}
	return l
}

func (s *Server) handleUpdateLink(w http.ResponseWriter, r *http.Request) {
	l := s.ownLink(w, r)
	if l == nil {
		return
	}
	var in linkInput
	if !decodeJSON(w, r, &in) {
		return
	}
	if err := in.apply(s.linkSettings(r.Context()), l); err != nil {
		badRequest(w, err.Error())
		return
	}
	if err := s.store.UpdateLink(r.Context(), l); err != nil {
		storeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, s.viewLink(r, l))
}

func (s *Server) handleDeleteLink(w http.ResponseWriter, r *http.Request) {
	l := s.ownLink(w, r)
	if l == nil {
		return
	}
	if err := s.store.DeleteLink(r.Context(), l.ID); err != nil {
		storeError(w, err)
		return
	}
	s.auditWeb(r, nil, "link_deleted", true, l.Username+": "+l.Path)
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (s *Server) handleAllLinks(w http.ResponseWriter, r *http.Request) {
	list, err := s.store.ListLinks(r.Context(), "")
	if err != nil {
		storeError(w, err)
		return
	}
	out := s.viewLinks(r, list)
	sort.SliceStable(out, func(i, j int) bool { return !out[i].Expired && out[j].Expired })
	writeJSON(w, http.StatusOK, out)
}

// ---------------------------------------------------------------- public API

// publicLink resolves a token to its link and the owner's file view, and
// checks the password cookie. It writes the error itself.
type openLink struct {
	link  *store.Link
	owner *store.User
	view  *vfs.UserFs
}

func (s *Server) openLink(w http.ResponseWriter, r *http.Request, needUnlock bool) *openLink {
	gone := func() {
		writeError(w, http.StatusNotFound, "link_not_found", "This link does not exist or has expired.")
	}
	if !s.linkSettings(r.Context()).Enabled {
		gone()
		return nil
	}
	l, err := s.store.GetLinkByToken(r.Context(), hashToken(r.PathValue("token")))
	if err != nil || l.Expired() {
		gone()
		return nil
	}
	owner, err := s.store.GetUser(r.Context(), l.UserID)
	if err != nil || owner.Disabled {
		gone()
		return nil
	}
	if needUnlock && l.HasPassword() && !s.linkUnlocked(r, l) {
		writeError(w, http.StatusUnauthorized, "link_locked", "Enter the password for this link.")
		return nil
	}
	view, err := s.vfs.View(r.Context(), owner)
	if err != nil {
		gone()
		return nil
	}
	ip := s.clientIP(r)
	view = view.WithHooks(vfs.Hooks{OnEvent: func(e vfs.Event) {
		ev := store.AuditEvent{UserID: owner.ID, Username: owner.Username, Protocol: "link", Action: e.Action, Path: e.Path, Target: e.Target, RemoteAddr: ip, Bytes: e.Bytes, OK: e.Err == nil}
		if e.Err != nil {
			ev.Detail = e.Err.Error()
		}
		s.audit.Add(ev)
	}})
	need := vfs.PermDownload
	if l.IsRequest() {
		need = vfs.PermUpload
	}
	if _, err := view.Stat(l.Path); err != nil || !view.PermAt(l.Path).Has(need) {
		gone()
		return nil
	}
	return &openLink{link: l, owner: owner, view: view}
}

// resolve maps a path inside a folder link to the owner's view.
func (o *openLink) resolve(sub string) string {
	if !o.link.IsDir {
		return o.link.Path
	}
	return path.Join(o.link.Path, vfs.Clean(sub))
}

func linkCookie(l *store.Link) string { return "pwl_" + l.ID[:16] }

func (s *Server) linkSig(l *store.Link) string {
	return base64.RawURLEncoding.EncodeToString(s.box.Sign([]byte("link:" + l.ID + ":" + l.PasswordHash)))
}

func (s *Server) linkUnlocked(r *http.Request, l *store.Link) bool {
	c, err := r.Cookie(linkCookie(l))
	return err == nil && c.Value == s.linkSig(l)
}

func (s *Server) handlePublicLink(w http.ResponseWriter, r *http.Request) {
	o := s.openLink(w, r, false)
	if o == nil {
		return
	}
	_ = s.store.TouchLink(r.Context(), o.link.ID)
	fi, _ := o.view.Stat(o.link.Path)
	name := o.owner.DisplayName
	if name == "" {
		name = o.owner.Username
	}
	out := map[string]any{
		"name": path.Base(o.link.Path), "isDir": o.link.IsDir, "owner": name,
		"hasPassword": o.link.HasPassword(), "unlocked": !o.link.HasPassword() || s.linkUnlocked(r, o.link),
		"allowUpload": o.link.AllowUpload && o.view.PermAt(o.link.Path).Has(vfs.PermUpload),
		"expiresAt":   o.link.ExpiresAt,
		"kind":        o.link.Kind,
	}
	if o.link.IsRequest() {
		out["title"], out["message"], out["requireName"] = o.link.Title, o.link.Message, o.link.RequireName
		out["allowUpload"] = s.linkSettings(r.Context()).AllowRequests
		if o.link.MaxUploads > 0 {
			out["uploadsLeft"] = o.link.MaxUploads - o.link.Uploads
		}
	}
	if fi != nil && !fi.IsDir() {
		out["size"], out["modTime"] = fi.Size(), fi.ModTime().UTC()
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) handlePublicUnlock(w http.ResponseWriter, r *http.Request) {
	o := s.openLink(w, r, false)
	if o == nil {
		return
	}
	var body struct {
		Password string `json:"password"`
	}
	if !decodeJSON(w, r, &body) {
		return
	}
	ip, key := s.clientIP(r), "link:"+o.link.ID
	if s.auth != nil && s.auth.Limiter.Blocked("web", ip, key) {
		writeError(w, http.StatusTooManyRequests, "locked", auth.ErrLocked.Error())
		return
	}
	if !o.link.HasPassword() || !auth.VerifyPassword(o.link.PasswordHash, body.Password) {
		if s.auth != nil {
			s.auth.Limiter.Fail("web", ip, key)
		}
		time.Sleep(300 * time.Millisecond)
		writeError(w, http.StatusUnauthorized, "wrong_password", "The password is not correct.")
		return
	}
	http.SetCookie(w, &http.Cookie{
		Name: linkCookie(o.link), Value: s.linkSig(o.link), Path: "/api/v1/public/links/",
		HttpOnly: true, Secure: s.isHTTPS(r), SameSite: http.SameSiteStrictMode, MaxAge: 12 * 3600,
	})
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (s *Server) handlePublicList(w http.ResponseWriter, r *http.Request) {
	o := s.openLink(w, r, true)
	if o == nil {
		return
	}
	if !o.link.IsDir || o.link.IsRequest() {
		badRequest(w, "This link cannot be listed.")
		return
	}
	sub := vfs.Clean(r.URL.Query().Get("path"))
	fis, err := o.view.ReadDir(o.resolve(sub))
	if err != nil {
		fileError(w, err)
		return
	}
	entries := make([]fileEntry, 0, len(fis))
	for _, fi := range fis {
		entries = append(entries, toEntry(path.Join(sub, fi.Name()), fi))
	}
	sort.Slice(entries, func(i, j int) bool {
		if entries[i].IsDir != entries[j].IsDir {
			return entries[i].IsDir
		}
		return strings.ToLower(entries[i].Name) < strings.ToLower(entries[j].Name)
	})
	writeJSON(w, http.StatusOK, map[string]any{"path": sub, "entries": entries})
}

func (s *Server) handlePublicDownload(w http.ResponseWriter, r *http.Request) {
	o := s.openLink(w, r, true)
	if o == nil {
		return
	}
	if o.link.IsRequest() {
		writeError(w, http.StatusForbidden, "forbidden", "Files cannot be downloaded through an upload request.")
		return
	}
	inline := r.URL.Query().Get("inline") == "1"
	p := o.resolve(r.URL.Query().Get("path"))
	if serveFile(w, r, o.view, p, inline) && !inline && r.Header.Get("Range") == "" {
		_ = s.store.CountLinkDownload(r.Context(), o.link.ID)
	}
}

func (s *Server) handlePublicZip(w http.ResponseWriter, r *http.Request) {
	o := s.openLink(w, r, true)
	if o == nil {
		return
	}
	if o.link.IsRequest() {
		writeError(w, http.StatusForbidden, "forbidden", "Files cannot be downloaded through an upload request.")
		return
	}
	p := o.resolve(r.URL.Query().Get("path"))
	if _, err := o.view.Stat(p); err != nil {
		fileError(w, err)
		return
	}
	_ = s.store.CountLinkDownload(r.Context(), o.link.ID)
	writeZip(r.Context(), w, o.view, []string{p}, zipName([]string{p}))
}

// handlePublicUpload stores a file in a file-drop folder link. Existing
// files are never overwritten: the new file gets a numbered name.
func (s *Server) handlePublicUpload(w http.ResponseWriter, r *http.Request) {
	o := s.openLink(w, r, true)
	if o == nil {
		return
	}
	set := s.linkSettings(r.Context())
	allowed := o.link.AllowUpload && set.AllowUpload
	if o.link.IsRequest() {
		allowed = set.AllowRequests
	}
	if !allowed || !o.link.IsDir {
		writeError(w, http.StatusForbidden, "forbidden", "Uploads are not allowed on this link.")
		return
	}
	from := strings.TrimSpace(r.URL.Query().Get("from"))
	email := strings.TrimSpace(r.URL.Query().Get("email"))
	if len(from) > 120 || len(email) > 200 {
		badRequest(w, "The name or e-mail address is too long.")
		return
	}
	if o.link.IsRequest() && o.link.RequireName && from == "" {
		badRequest(w, "Enter your name before uploading.")
		return
	}
	rel := vfs.Clean(r.URL.Query().Get("path"))
	if rel == "/" {
		badRequest(w, "Give the file a name.")
		return
	}
	p := o.resolve(rel)
	if d := path.Dir(p); d != o.link.Path {
		_ = o.view.MkdirAll(d, 0o755)
	}
	p = uniqueName(o.view, p)
	n, err := s.writeUpload(o.view, p, false, r.Body)
	if err != nil {
		fileError(w, err)
		return
	}
	if o.link.IsRequest() {
		_ = s.store.CountLinkUpload(r.Context(), o.link.ID)
		if o.link.Notify {
			s.uploads.add(o.link, o.owner, path.Base(p), n, from, email)
		}
	}
	writeJSON(w, http.StatusCreated, map[string]any{"name": path.Base(p), "size": n})
}
