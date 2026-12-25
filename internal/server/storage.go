package server

import (
	"context"
	"errors"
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
}

func (s *Server) viewBackend(b *store.Backend, shares []*store.Share, status map[string]string) backendView {
	cfg, err := s.vfs.DecodeConfig(b)
	v := backendView{Backend: b, Config: cfg, Status: status[b.ID]}
	if err != nil {
		v.Status = err.Error()
	}
	if v.Config.Password != "" {
		v.Config.Password = secretMask
	}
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
		return errors.New("type must be local, smb, nfs or ftp")
	}
	in.Config.Host = strings.TrimSpace(in.Config.Host)
	return in.Config.Validate(in.Type)
}

func (s *Server) handleCreateBackend(w http.ResponseWriter, r *http.Request) {
	var in backendInput
	if !decodeJSON(w, r, &in) {
		return
	}
	if err := in.validate(); err != nil {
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
	if in.Config.Password == secretMask {
		old, err := s.vfs.DecodeConfig(b)
		if err != nil {
			storeError(w, err)
			return
		}
		in.Config.Password = old.Password
	}
	if err := in.validate(); err != nil {
		badRequest(w, err.Error())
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
	s.vfs.Invalidate(b.ID)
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
	if err := s.store.DeleteBackend(r.Context(), id); err != nil {
		if errors.Is(err, store.ErrInUse) {
			writeError(w, http.StatusConflict, "in_use", "Remove the shares on this storage first.")
			return
		}
		storeError(w, err)
		return
	}
	s.vfs.Invalidate(id)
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
	if in.Config.Password == secretMask && in.ID != "" {
		if b, err := s.store.GetBackend(r.Context(), in.ID); err == nil {
			if old, err := s.vfs.DecodeConfig(b); err == nil {
				in.Config.Password = old.Password
			}
		}
	}
	if in.Name == "" {
		in.Name = "test"
	}
	if err := in.validate(); err != nil {
		badRequest(w, err.Error())
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 30*time.Second)
	defer cancel()
	writeJSON(w, http.StatusOK, vfs.Test(ctx, in.Type, in.Config))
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
	ctx, cancel := context.WithTimeout(r.Context(), 30*time.Second)
	defer cancel()
	res := vfs.Test(ctx, b.Type, cfg)
	if res.OK {
		s.vfs.Invalidate(b.ID) // reconnect with a fresh session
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
