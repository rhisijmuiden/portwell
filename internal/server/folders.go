package server

import (
	"errors"
	"fmt"
	"net/http"
	"strings"

	"github.com/rhisijmuiden/portwell/internal/store"
	"github.com/rhisijmuiden/portwell/internal/vfs"
)

// folderView is a personal folder as the admin UI shows it.
type folderView struct {
	ID          string   `json:"id"`
	Name        string   `json:"name"`
	BackendID   string   `json:"backendId"`
	BackendName string   `json:"backendName"`
	BackendType string   `json:"backendType"`
	Path        string   `json:"path"`
	Permissions []string `json:"permissions"`
}

type folderInput struct {
	ID          string   `json:"id"`
	Name        string   `json:"name"`
	BackendID   string   `json:"backendId"`
	Path        string   `json:"path"`
	Permissions []string `json:"permissions"`
}

func (s *Server) folderViews(r *http.Request, userID string) ([]folderView, error) {
	fs, err := s.store.UserFolders(r.Context(), userID)
	if err != nil {
		return nil, err
	}
	bs, err := s.store.ListBackends(r.Context())
	if err != nil {
		return nil, err
	}
	byID := map[string]*store.Backend{}
	for _, b := range bs {
		byID[b.ID] = b
	}
	out := make([]folderView, 0, len(fs))
	for _, f := range fs {
		v := folderView{ID: f.ID, Name: f.Name, BackendID: f.BackendID, Path: f.Path, Permissions: vfs.ParsePerm(f.Perms).Strings()}
		if b := byID[f.BackendID]; b != nil {
			v.BackendName, v.BackendType = b.Name, b.Type
		}
		out = append(out, v)
	}
	return out, nil
}

func (s *Server) handleUserFolders(w http.ResponseWriter, r *http.Request) {
	u, err := s.store.GetUser(r.Context(), r.PathValue("id"))
	if err != nil {
		storeError(w, err)
		return
	}
	out, err := s.folderViews(r, u.ID)
	if err != nil {
		storeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, out)
}

// handleSetUserFolders replaces a user's personal folders. Folders that are
// new or point somewhere else are created on their storage first, so the
// admin sees right away when a path cannot be made.
func (s *Server) handleSetUserFolders(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	u, err := s.store.GetUser(ctx, r.PathValue("id"))
	if err != nil {
		storeError(w, err)
		return
	}
	var in []folderInput
	if !decodeJSON(w, r, &in) {
		return
	}
	old, err := s.store.UserFolders(ctx, u.ID)
	if err != nil {
		storeError(w, err)
		return
	}
	oldByID := map[string]*store.UserFolder{}
	for _, f := range old {
		oldByID[f.ID] = f
	}
	shares, err := s.store.ListShares(ctx)
	if err != nil {
		storeError(w, err)
		return
	}
	shareNames := map[string]bool{}
	for _, sh := range shares {
		shareNames[strings.ToLower(sh.Name)] = true
	}

	seen := map[string]bool{}
	out := make([]*store.UserFolder, 0, len(in))
	for _, f := range in {
		nf, err := s.validFolder(r, f)
		if err != nil {
			badRequest(w, err.Error())
			return
		}
		key := strings.ToLower(nf.Name)
		if seen[key] {
			badRequest(w, fmt.Sprintf("The folder name %q is used twice.", nf.Name))
			return
		}
		seen[key] = true
		if shareNames[key] {
			badRequest(w, fmt.Sprintf("%q is already the name of a share. Choose another folder name.", nf.Name))
			return
		}
		if o := oldByID[f.ID]; o != nil {
			nf.ID = o.ID
		}
		out = append(out, nf)
	}
	for _, f := range out {
		if o := oldByID[f.ID]; o != nil && o.BackendID == f.BackendID && o.Path == f.Path {
			continue
		}
		if err := s.vfs.EnsureFolder(ctx, f.BackendID, f.Path); err != nil {
			writeError(w, http.StatusBadGateway, "folder_create_failed", fmt.Sprintf("Could not create %s for folder %q: %v", f.Path, f.Name, err))
			return
		}
	}
	if err := s.store.SetUserFolders(ctx, u.ID, out); err != nil {
		storeError(w, err)
		return
	}
	s.auditWeb(r, nil, "user_folders_changed", true, u.Username)
	views, err := s.folderViews(r, u.ID)
	if err != nil {
		storeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, views)
}

func (s *Server) validFolder(r *http.Request, in folderInput) (*store.UserFolder, error) {
	name := strings.TrimSpace(in.Name)
	if err := validShareName(name); err != nil {
		return nil, errors.New(strings.Replace(err.Error(), "share names", "folder names", 1))
	}
	if _, err := s.store.GetBackend(r.Context(), in.BackendID); err != nil {
		return nil, fmt.Errorf("choose an existing storage backend for folder %q", name)
	}
	p := strings.TrimSpace(in.Path)
	if p == "" || strings.Contains(p, "{") {
		return nil, fmt.Errorf("enter the path of folder %q on its storage", name)
	}
	for _, part := range strings.Split(strings.ReplaceAll(p, "\\", "/"), "/") {
		if part == ".." {
			return nil, fmt.Errorf("the path of folder %q may not contain ..", name)
		}
	}
	perm := vfs.ParsePerm(strings.Join(in.Permissions, ","))
	if !perm.Has(vfs.PermList) {
		return nil, fmt.Errorf("folder %q needs at least the list permission", name)
	}
	return &store.UserFolder{ID: in.ID, Name: name, BackendID: in.BackendID, Path: vfs.Clean(p), Perms: perm.String()}, nil
}

// userGrantView is a share permission set directly for one user.
type userGrantView struct {
	ShareID     string   `json:"shareId"`
	ShareName   string   `json:"shareName"`
	Permissions []string `json:"permissions"`
}

type userGrantInput struct {
	ShareID     string   `json:"shareId"`
	Permissions []string `json:"permissions"`
}

func (s *Server) userGrantViews(r *http.Request, userID string) ([]userGrantView, error) {
	gs, err := s.store.UserGrants(r.Context(), userID)
	if err != nil {
		return nil, err
	}
	shares, err := s.store.ListShares(r.Context())
	if err != nil {
		return nil, err
	}
	names := map[string]string{}
	for _, sh := range shares {
		names[sh.ID] = sh.Name
	}
	out := make([]userGrantView, 0, len(gs))
	for _, g := range gs {
		p := vfs.PermReadOnly
		if g.Perms != nil {
			p = vfs.ParsePerm(*g.Perms)
		}
		out = append(out, userGrantView{ShareID: g.ShareID, ShareName: names[g.ShareID], Permissions: p.Strings()})
	}
	return out, nil
}

func (s *Server) handleUserGrants(w http.ResponseWriter, r *http.Request) {
	u, err := s.store.GetUser(r.Context(), r.PathValue("id"))
	if err != nil {
		storeError(w, err)
		return
	}
	out, err := s.userGrantViews(r, u.ID)
	if err != nil {
		storeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, out)
}

// handleSetUserGrants replaces the share permissions set directly for a
// user. They replace what the user gets through groups on those shares; an
// empty list takes the share away from the user.
func (s *Server) handleSetUserGrants(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	u, err := s.store.GetUser(ctx, r.PathValue("id"))
	if err != nil {
		storeError(w, err)
		return
	}
	var in []userGrantInput
	if !decodeJSON(w, r, &in) {
		return
	}
	shares, err := s.store.ListShares(ctx)
	if err != nil {
		storeError(w, err)
		return
	}
	known := map[string]bool{}
	for _, sh := range shares {
		known[sh.ID] = true
	}
	seen := map[string]bool{}
	gs := make([]store.Grant, 0, len(in))
	for _, g := range in {
		if !known[g.ShareID] {
			badRequest(w, "Unknown share.")
			return
		}
		if seen[g.ShareID] {
			badRequest(w, "A share is listed twice.")
			return
		}
		seen[g.ShareID] = true
		p := vfs.ParsePerm(strings.Join(g.Permissions, ",")).String()
		gs = append(gs, store.Grant{ShareID: g.ShareID, SubjectType: "user", SubjectID: u.ID, Perms: &p})
	}
	if err := s.store.SetUserGrants(ctx, u.ID, gs); err != nil {
		storeError(w, err)
		return
	}
	s.auditWeb(r, nil, "user_grants_changed", true, u.Username)
	out, err := s.userGrantViews(r, u.ID)
	if err != nil {
		storeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, out)
}
