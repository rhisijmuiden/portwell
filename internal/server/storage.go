package server

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"path"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/rhisijmuiden/portwell/internal/store"
	"github.com/rhisijmuiden/portwell/internal/vfs"
)

const secretMask = "********"

type backendView struct {
	*store.Backend
	Config     vfs.BackendConfig `json:"config"`
	Status     string            `json:"status"`
	ShareCount int               `json:"shareCount"`
	// Files that are on their way to a cloud provider.
	PendingUploads int   `json:"pendingUploads"`
	PendingBytes   int64 `json:"pendingBytes"`
	FailingUploads int   `json:"failingUploads"`
}

func (s *Server) viewBackend(b *store.Backend, shares []*store.Share, status map[string]string) backendView {
	cfg, err := s.vfs.DecodeConfig(b)
	v := backendView{Backend: b, Config: cfg, Status: status[b.ID]}
	if err != nil {
		v.Status = err.Error()
	}
	for _, f := range v.Config.Secrets() {
		if *f != "" {
			*f = secretMask
		}
	}
	up := s.vfs.Uploads(b.ID)
	v.PendingUploads, v.PendingBytes, v.FailingUploads = up.Pending, up.Bytes, up.Failing
	if v.Status == "" {
		v.Status = "idle"
	}
	for _, sh := range shares {
		if sh.BackendID == b.ID {
			v.ShareCount++
		}
	}
	return v
}

func (s *Server) handleStorageTypes(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, vfs.Types)
}

func (s *Server) handleListBackends(w http.ResponseWriter, r *http.Request) {
	bs, err := s.store.ListBackends(r.Context())
	if err != nil {
		storeError(w, err)
		return
	}
	shares, _ := s.store.ListShares(r.Context())
	status := s.vfs.Status()
	out := make([]backendView, 0, len(bs))
	for _, b := range bs {
		out = append(out, s.viewBackend(b, shares, status))
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) handleGetBackend(w http.ResponseWriter, r *http.Request) {
	b, err := s.store.GetBackend(r.Context(), r.PathValue("id"))
	if err != nil {
		storeError(w, err)
		return
	}
	shares, _ := s.store.ListShares(r.Context())
	writeJSON(w, http.StatusOK, s.viewBackend(b, shares, s.vfs.Status()))
}

type backendInput struct {
	Name    string            `json:"name"`
	Type    string            `json:"type"`
	Enabled *bool             `json:"enabled"`
	Config  vfs.BackendConfig `json:"config"`
}

func (in *backendInput) validate() error {
	in.Name = strings.TrimSpace(in.Name)
	if in.Name == "" || len(in.Name) > 80 {
		return errors.New("name is required (max 80 characters)")
	}
	if !slices.Contains(vfs.Types, in.Type) {
		return errors.New("type must be one of " + strings.Join(vfs.Types, ", "))
	}
	c := &in.Config
	for _, f := range []*string{&c.Host, &c.HostKey, &c.DriveUser, &c.SiteURL, &c.Library, &c.TenantID, &c.ClientID,
		&c.Endpoint, &c.Region, &c.Bucket, &c.AccessKey, &c.Account, &c.Container, &c.SharedDrive, &c.Impersonate, &c.FolderID, &c.AppKey, &c.URL} {
		*f = strings.TrimSpace(*f)
	}
	return in.Config.Validate(in.Type)
}

// secretsFrom replaces masked secrets by the stored ones of old (nil for a
// new backend) and opens a sealed Dropbox token.
func (s *Server) secretsFrom(c *vfs.BackendConfig, old *store.Backend) error {
	var kept vfs.BackendConfig
	if old != nil {
		var err error
		if kept, err = s.vfs.DecodeConfig(old); err != nil {
			return err
		}
	}
	from := kept.Secrets()
	for i, f := range c.Secrets() {
		if *f == secretMask {
			*f = *from[i]
		}
	}
	return s.vfs.Unseal(c)
}

// needsHostKey refuses to save an SSH server nobody verified.
func (in *backendInput) needsHostKey() error {
	if in.Type == vfs.TypeSFTP && !strings.HasPrefix(in.Config.HostKey, "SHA256:") {
		return errors.New("test the connection and trust the host key of the server first")
	}
	return nil
}

// uploadsPending answers 409 while files still have to reach the provider,
// unless the administrator chose to drop them.
func (s *Server) uploadsPending(w http.ResponseWriter, r *http.Request, id string) bool {
	if r.URL.Query().Get("force") == "1" {
		return false
	}
	n := s.vfs.Uploads(id).Pending
	if n > 0 {
		writeError(w, http.StatusConflict, "uploads_pending", fmt.Sprintf("%d files are still on their way to this storage. Wait until they are uploaded.", n))
	}
	return n > 0
}

func (s *Server) handleCreateBackend(w http.ResponseWriter, r *http.Request) {
	var in backendInput
	if !decodeJSON(w, r, &in) {
		return
	}
	if err := s.secretsFrom(&in.Config, nil); err != nil {
		badRequest(w, err.Error())
		return
	}
	if err := errors.Join(in.validate(), in.needsHostKey()); err != nil {
		badRequest(w, err.Error())
		return
	}
	b := &store.Backend{Name: in.Name, Type: in.Type, Enabled: in.Enabled == nil || *in.Enabled, Config: s.vfs.EncodeConfig(in.Config)}
	if err := s.store.CreateBackend(r.Context(), b); err != nil {
		storeError(w, err)
		return
	}
	s.auditWeb(r, nil, "storage_created", true, b.Name)
	writeJSON(w, http.StatusCreated, s.viewBackend(b, nil, nil))
}

func (s *Server) handleUpdateBackend(w http.ResponseWriter, r *http.Request) {
	b, err := s.store.GetBackend(r.Context(), r.PathValue("id"))
	if err != nil {
		storeError(w, err)
		return
	}
	var in backendInput
	if !decodeJSON(w, r, &in) {
		return
	}
	if err := s.secretsFrom(&in.Config, b); err != nil {
		storeError(w, err)
		return
	}
	if err := errors.Join(in.validate(), in.needsHostKey()); err != nil {
		badRequest(w, err.Error())
		return
	}
	old, err := s.vfs.DecodeConfig(b)
	moved := err == nil && !vfs.SamePlace(b.Type, old, in.Type, in.Config)
	if moved && s.uploadsPending(w, r, b.ID) {
		return
	}
	b.Name, b.Type, b.Config = in.Name, in.Type, s.vfs.EncodeConfig(in.Config)
	if in.Enabled != nil {
		b.Enabled = *in.Enabled
	}
	if err := s.store.UpdateBackend(r.Context(), b); err != nil {
		storeError(w, err)
		return
	}
	if moved && r.URL.Query().Get("force") == "1" {
		s.vfs.Forget(b.ID) // drops the files that wait for the old place
	} else {
		s.vfs.Invalidate(b.ID)
	}
	s.auditWeb(r, nil, "storage_updated", true, b.Name)
	shares, _ := s.store.ListShares(r.Context())
	writeJSON(w, http.StatusOK, s.viewBackend(b, shares, nil))
}

func (s *Server) handleDeleteBackend(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if s.sync != nil {
		if name, used := s.sync.Uses(r.Context(), id); used {
			writeError(w, http.StatusConflict, "in_use", "Remove or change the sync job "+strconv.Quote(name)+" first: it uses this storage.")
			return
		}
	}
	if s.uploadsPending(w, r, id) {
		return
	}
	if err := s.store.DeleteBackend(r.Context(), id); err != nil {
		if errors.Is(err, store.ErrInUse) {
			writeError(w, http.StatusConflict, "in_use", "Remove the shares on this storage first.")
			return
		}
		storeError(w, err)
		return
	}
	s.vfs.Forget(id)
	s.auditWeb(r, nil, "storage_deleted", true, id)
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (s *Server) handleTestBackend(w http.ResponseWriter, r *http.Request) {
	var in struct {
		backendInput
		ID string `json:"id"`
	}
	if !decodeJSON(w, r, &in) {
		return
	}
	var old *store.Backend
	if in.ID != "" {
		old, _ = s.store.GetBackend(r.Context(), in.ID)
	}
	if err := s.secretsFrom(&in.Config, old); err != nil {
		badRequest(w, err.Error())
		return
	}
	if in.Name == "" {
		in.Name = "test"
	}
	if err := in.validate(); err != nil {
		badRequest(w, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, s.testBackend(r.Context(), in.Type, in.Config))
}

func (s *Server) testBackend(ctx context.Context, typ string, cfg vfs.BackendConfig) vfs.TestResult {
	ctx, cancel := context.WithTimeout(ctx, 45*time.Second)
	defer cancel()
	cfg, err := s.vfs.Prepare(ctx, typ, cfg)
	if err != nil {
		return vfs.TestResult{Error: err.Error()}
	}
	return vfs.Test(ctx, typ, cfg)
}

// handleDropboxToken exchanges the code an administrator got from Dropbox.
// The token goes back sealed, so the browser never holds a usable one.
func (s *Server) handleDropboxToken(w http.ResponseWriter, r *http.Request) {
	var in struct {
		AppKey    string `json:"appKey"`
		AppSecret string `json:"appSecret"`
		Code      string `json:"code"`
		ID        string `json:"id"`
	}
	if !decodeJSON(w, r, &in) {
		return
	}
	cfg := vfs.BackendConfig{CloudConfig: vfs.CloudConfig{AppSecret: in.AppSecret}}
	var old *store.Backend
	if in.ID != "" {
		old, _ = s.store.GetBackend(r.Context(), in.ID)
	}
	if err := s.secretsFrom(&cfg, old); err != nil {
		badRequest(w, err.Error())
		return
	}
	if strings.TrimSpace(in.AppKey) == "" || cfg.AppSecret == "" || strings.TrimSpace(in.Code) == "" {
		badRequest(w, "app key, app secret and code are required")
		return
	}
	tok, err := vfs.DropboxToken(r.Context(), strings.TrimSpace(in.AppKey), cfg.AppSecret, in.Code)
	if err != nil {
		badRequest(w, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"token": s.vfs.Seal(tok)})
}

func (s *Server) handleTestSavedBackend(w http.ResponseWriter, r *http.Request) {
	b, err := s.store.GetBackend(r.Context(), r.PathValue("id"))
	if err != nil {
		storeError(w, err)
		return
	}
	cfg, err := s.vfs.DecodeConfig(b)
	if err != nil {
		storeError(w, err)
		return
	}
	res := s.testBackend(r.Context(), b.Type, cfg)
	if res.OK {
		if !vfs.IsCloud(b.Type) {
			s.vfs.Invalidate(b.ID) // reconnect with a fresh session
		} else if s.vfs.Status()[b.ID] != "connected" {
			s.vfs.Invalidate(b.ID) // forget the failed attempt
		}
	}
	writeJSON(w, http.StatusOK, res)
}

// handleBrowseBackend lists folders on a backend (to pick a share path).
func (s *Server) handleBrowseBackend(w http.ResponseWriter, r *http.Request) {
	b, err := s.vfs.Backend(r.Context(), r.PathValue("id"))
	if err != nil {
		writeError(w, http.StatusBadGateway, "storage_unavailable", err.Error())
		return
	}
	p := vfs.Clean(r.URL.Query().Get("path"))
	fis, err := vfs.ReadDir(b, p)
	if err != nil {
		writeError(w, http.StatusBadGateway, "browse_failed", err.Error())
		return
	}
	dirs := []string{}
	for _, fi := range fis {
		if fi.IsDir() {
			dirs = append(dirs, fi.Name())
		}
	}
	sort.Strings(dirs)
	writeJSON(w, http.StatusOK, map[string]any{"path": p, "parent": path.Dir(p), "folders": dirs})
}

// ---------------------------------------------------------------- shares

type grantView struct {
	SubjectType string   `json:"subjectType"`
	SubjectID   string   `json:"subjectId"`
	SubjectName string   `json:"subjectName"`
	Permissions []string `json:"permissions"` // null: group default
	Effective   []string `json:"effective"`
}

type shareView struct {
	*store.Share
	BackendName string      `json:"backendName"`
	BackendType string      `json:"backendType"`
	Personal    bool        `json:"personal"`
	Grants      []grantView `json:"grants"`
	Online      int         `json:"online"`
}

func (s *Server) shareViews(r *http.Request, shares []*store.Share) ([]shareView, error) {
	ctx := r.Context()
	backends, err := s.store.ListBackends(ctx)
	if err != nil {
		return nil, err
	}
	users, err := s.store.ListUsers(ctx)
	if err != nil {
		return nil, err
	}
	groups, err := s.store.ListGroups(ctx)
	if err != nil {
		return nil, err
	}
	grants, err := s.store.AllGrants(ctx)
	if err != nil {
		return nil, err
	}
	bName, bType := map[string]string{}, map[string]string{}
	for _, b := range backends {
		bName[b.ID], bType[b.ID] = b.Name, b.Type
	}
	uName := map[string]string{}
	for _, u := range users {
		uName[u.ID] = u.Username
	}
	gByID := map[string]*store.Group{}
	for _, g := range groups {
		gByID[g.ID] = g
	}
	conns := s.presence.List()
	out := make([]shareView, 0, len(shares))
	for _, sh := range shares {
		v := shareView{Share: sh, BackendName: bName[sh.BackendID], BackendType: bType[sh.BackendID], Grants: []grantView{},
			Personal: strings.Contains(sh.Path, "{username}") || strings.Contains(sh.Path, "{userid}")}
		for _, g := range grants {
			if g.ShareID != sh.ID {
				continue
			}
			gv := grantView{SubjectType: g.SubjectType, SubjectID: g.SubjectID}
			if g.Perms != nil {
				gv.Permissions = vfs.ParsePerm(*g.Perms).Strings()
				gv.Effective = gv.Permissions
			}
			if g.SubjectType == "user" {
				gv.SubjectName = uName[g.SubjectID]
				if g.Perms == nil {
					gv.Effective = vfs.PermReadOnly.Strings()
				}
			} else if grp := gByID[g.SubjectID]; grp != nil {
				gv.SubjectName = grp.Name
				if g.Perms == nil {
					gv.Effective = vfs.ParsePerm(grp.DefaultPerms).Strings()
				}
			}
			v.Grants = append(v.Grants, gv)
		}
		for _, c := range conns {
			if c.Path == "/"+sh.Name || strings.HasPrefix(c.Path, "/"+sh.Name+"/") {
				v.Online++
			}
		}
		out = append(out, v)
	}
	return out, nil
}

func (s *Server) handleListShares(w http.ResponseWriter, r *http.Request) {
	shares, err := s.store.ListShares(r.Context())
	if err != nil {
		storeError(w, err)
		return
	}
	out, err := s.shareViews(r, shares)
	if err != nil {
		storeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) handleGetShare(w http.ResponseWriter, r *http.Request) {
	sh, err := s.store.GetShare(r.Context(), r.PathValue("id"))
	if err != nil {
		storeError(w, err)
		return
	}
	out, err := s.shareViews(r, []*store.Share{sh})
	if err != nil {
		storeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, out[0])
}

type shareInput struct {
	Name        string        `json:"name"`
	BackendID   string        `json:"backendId"`
	Path        string        `json:"path"`
	Description string        `json:"description"`
	Enabled     *bool         `json:"enabled"`
	Grants      *[]grantInput `json:"grants"`
}

type grantInput struct {
	SubjectType string    `json:"subjectType"`
	SubjectID   string    `json:"subjectId"`
	Permissions *[]string `json:"permissions"`
}

func validShareName(n string) error {
	if n == "" || len(n) > 64 || n == "." || n == ".." || strings.ContainsAny(n, `/\:*?"<>|`) || strings.TrimSpace(n) != n {
		return errors.New(`share names are 1-64 characters without / \ : * ? " < > |`)
	}
	return nil
}

func (s *Server) applyShareInput(r *http.Request, sh *store.Share, in shareInput) error {
	in.Name = strings.TrimSpace(in.Name)
	if err := validShareName(in.Name); err != nil {
		return err
	}
	if _, err := s.store.GetBackend(r.Context(), in.BackendID); err != nil {
		return errors.New("choose an existing storage backend")
	}
	if in.Path == "" {
		in.Path = "/"
	}
	sh.Name, sh.BackendID, sh.Path, sh.Description = in.Name, in.BackendID, vfs.Clean(in.Path), strings.TrimSpace(in.Description)
	if strings.Contains(in.Path, "{") { // keep placeholders readable
		sh.Path = "/" + strings.Trim(strings.ReplaceAll(in.Path, "\\", "/"), "/")
	}
	if in.Enabled != nil {
		sh.Enabled = *in.Enabled
	}
	return nil
}

func toGrants(shareID string, in []grantInput) ([]store.Grant, error) {
	out := []store.Grant{}
	for _, g := range in {
		if g.SubjectType != "user" && g.SubjectType != "group" {
			return nil, errors.New("subjectType must be user or group")
		}
		gr := store.Grant{ShareID: shareID, SubjectType: g.SubjectType, SubjectID: g.SubjectID}
		if g.Permissions != nil {
			p := vfs.ParsePerm(strings.Join(*g.Permissions, ",")).String()
			gr.Perms = &p
		} else if g.SubjectType == "user" {
			p := vfs.PermReadOnly.String()
			gr.Perms = &p
		}
		out = append(out, gr)
	}
	return out, nil
}

func (s *Server) handleCreateShare(w http.ResponseWriter, r *http.Request) {
	var in shareInput
	if !decodeJSON(w, r, &in) {
		return
	}
	sh := &store.Share{Enabled: true}
	if err := s.applyShareInput(r, sh, in); err != nil {
		badRequest(w, err.Error())
		return
	}
	if err := s.store.CreateShare(r.Context(), sh); err != nil {
		storeError(w, err)
		return
	}
	if in.Grants != nil {
		gs, err := toGrants(sh.ID, *in.Grants)
		if err != nil {
			badRequest(w, err.Error())
			return
		}
		if err := s.store.SetShareGrants(r.Context(), sh.ID, gs); err != nil {
			storeError(w, err)
			return
		}
	}
	s.auditWeb(r, nil, "share_created", true, sh.Name)
	out, _ := s.shareViews(r, []*store.Share{sh})
	writeJSON(w, http.StatusCreated, out[0])
}

func (s *Server) handleUpdateShare(w http.ResponseWriter, r *http.Request) {
	sh, err := s.store.GetShare(r.Context(), r.PathValue("id"))
	if err != nil {
		storeError(w, err)
		return
	}
	var in shareInput
	if !decodeJSON(w, r, &in) {
		return
	}
	if err := s.applyShareInput(r, sh, in); err != nil {
		badRequest(w, err.Error())
		return
	}
	if err := s.store.UpdateShare(r.Context(), sh); err != nil {
		storeError(w, err)
		return
	}
	if in.Grants != nil {
		gs, err := toGrants(sh.ID, *in.Grants)
		if err != nil {
			badRequest(w, err.Error())
			return
		}
		if err := s.store.SetShareGrants(r.Context(), sh.ID, gs); err != nil {
			storeError(w, err)
			return
		}
	}
	s.auditWeb(r, nil, "share_updated", true, sh.Name)
	out, _ := s.shareViews(r, []*store.Share{sh})
	writeJSON(w, http.StatusOK, out[0])
}

func (s *Server) handleDeleteShare(w http.ResponseWriter, r *http.Request) {
	sh, err := s.store.GetShare(r.Context(), r.PathValue("id"))
	if err != nil {
		storeError(w, err)
		return
	}
	if err := s.store.DeleteShare(r.Context(), sh.ID); err != nil {
		storeError(w, err)
		return
	}
	s.auditWeb(r, nil, "share_deleted", true, sh.Name)
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (s *Server) handleSetGrants(w http.ResponseWriter, r *http.Request) {
	sh, err := s.store.GetShare(r.Context(), r.PathValue("id"))
	if err != nil {
		storeError(w, err)
		return
	}
	var in []grantInput
	if !decodeJSON(w, r, &in) {
		return
	}
	gs, err := toGrants(sh.ID, in)
	if err != nil {
		badRequest(w, err.Error())
		return
	}
	if err := s.store.SetShareGrants(r.Context(), sh.ID, gs); err != nil {
		storeError(w, err)
		return
	}
	s.auditWeb(r, nil, "share_access_changed", true, sh.Name)
	out, _ := s.shareViews(r, []*store.Share{sh})
	writeJSON(w, http.StatusOK, out[0])
}
