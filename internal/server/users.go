package server

import (
	"errors"
	pmail "github.com/rhisijmuiden/portwell/internal/mail"
	"net/http"
	"regexp"
	"slices"
	"strings"
	"time"

	"golang.org/x/crypto/ssh"

	"github.com/rhisijmuiden/portwell/internal/auth"
	"github.com/rhisijmuiden/portwell/internal/store"
	"github.com/rhisijmuiden/portwell/internal/vfs"
)

func storeError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, store.ErrNotFound):
		writeError(w, http.StatusNotFound, "not_found", "Not found.")
	case errors.Is(err, store.ErrConflict):
		writeError(w, http.StatusConflict, "conflict", "That name is already in use.")
	case errors.Is(err, store.ErrInUse):
		writeError(w, http.StatusConflict, "in_use", "It is still in use.")
	default:
		writeError(w, http.StatusInternalServerError, "internal", err.Error())
	}
}

func badRequest(w http.ResponseWriter, msg string) {
	writeError(w, http.StatusBadRequest, "invalid", msg)
}

// ---------------------------------------------------------------- me

func (s *Server) me(w http.ResponseWriter, r *http.Request) *store.User {
	p := s.principal(r)
	if p.User == nil {
		writeError(w, http.StatusConflict, "token_session", "You are signed in with the admin token. Create a personal account to use this.")
		return nil
	}
	return p.User
}

func (s *Server) handleMe(w http.ResponseWriter, r *http.Request) {
	p := s.principal(r)
	if p.User == nil {
		writeJSON(w, http.StatusOK, map[string]any{"user": nil, "admin": true, "method": p.Method})
		return
	}
	groups, _ := s.store.UserGroups(r.Context(), p.User.ID)
	writeJSON(w, http.StatusOK, map[string]any{
		"user": p.User, "admin": p.Admin, "method": p.Method, "groups": groupRefs(groups),
		"hasPassword": p.User.HasPassword(),
	})
}

func (s *Server) handleMePassword(w http.ResponseWriter, r *http.Request) {
	u := s.me(w, r)
	if u == nil {
		return
	}
	var body struct {
		Current string `json:"current"`
		New     string `json:"new"`
	}
	if !decodeJSON(w, r, &body) {
		return
	}
	if u.Source != "local" {
		badRequest(w, "Microsoft 365 accounts sign in with Microsoft; use app passwords for FTP, SFTP and WebDAV.")
		return
	}
	if u.HasPassword() && !auth.VerifyPassword(u.PasswordHash, body.Current) {
		writeError(w, http.StatusForbidden, "wrong_password", "The current password is not correct.")
		return
	}
	if err := auth.CheckPassword(body.New); err != nil {
		badRequest(w, err.Error())
		return
	}
	h, err := auth.HashPassword(body.New)
	if err != nil {
		storeError(w, err)
		return
	}
	if err := s.store.SetPasswordHash(r.Context(), u.ID, h); err != nil {
		storeError(w, err)
		return
	}
	s.auditWeb(r, u, "password_changed", true, "")
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (s *Server) handleListAppPasswords(w http.ResponseWriter, r *http.Request) {
	u := s.me(w, r)
	if u == nil {
		return
	}
	list, err := s.store.ListAppPasswords(r.Context(), u.ID)
	if err != nil {
		storeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, list)
}

func (s *Server) handleCreateAppPassword(w http.ResponseWriter, r *http.Request) {
	u := s.me(w, r)
	if u == nil {
		return
	}
	var body struct {
		Name      string     `json:"name"`
		Protocols []string   `json:"protocols"`
		ExpiresAt *time.Time `json:"expiresAt"`
		Linked    bool       `json:"linked"`
	}
	if !decodeJSON(w, r, &body) {
		return
	}
	body.Name = strings.TrimSpace(body.Name)
	if body.Name == "" || len(body.Name) > 80 {
		badRequest(w, "Give the app password a name (for example \"FileZilla on my laptop\").")
		return
	}
	if len(body.Protocols) == 0 {
		body.Protocols = auth.AllProtocols
	}
	for _, p := range body.Protocols {
		if !slices.Contains(auth.AllProtocols, p) {
			badRequest(w, "Protocols must be ftp, sftp and/or webdav.")
			return
		}
	}
	if existing, _ := s.store.ListAppPasswords(r.Context(), u.ID); len(existing) >= 50 {
		badRequest(w, "You have reached the limit of 50 app passwords.")
		return
	}
	if body.Linked && !s.requireMicrosoft(w, r, u) {
		return
	}
	plain, hash := auth.NewAppPassword()
	ap := &store.AppPassword{UserID: u.ID, Name: body.Name, Hash: hash, Protocols: body.Protocols, ExpiresAt: body.ExpiresAt, Linked: body.Linked}
	if err := s.store.CreateAppPassword(r.Context(), ap); err != nil {
		storeError(w, err)
		return
	}
	detail := body.Name
	if body.Linked {
		detail += " (Microsoft 365)"
	}
	s.auditWeb(r, u, "app_password_created", true, detail)
	writeJSON(w, http.StatusCreated, map[string]any{"appPassword": ap, "password": plain, "username": u.Username})
}

func (s *Server) handleDeleteAppPassword(w http.ResponseWriter, r *http.Request) {
	u := s.me(w, r)
	if u == nil {
		return
	}
	if err := s.store.DeleteAppPassword(r.Context(), u.ID, r.PathValue("id")); err != nil {
		storeError(w, err)
		return
	}
	s.auditWeb(r, u, "app_password_deleted", true, "")
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (s *Server) handleListSSHKeys(w http.ResponseWriter, r *http.Request) {
	u := s.me(w, r)
	if u == nil {
		return
	}
	list, err := s.store.ListSSHKeys(r.Context(), u.ID)
	if err != nil {
		storeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, list)
}

func (s *Server) handleCreateSSHKey(w http.ResponseWriter, r *http.Request) {
	u := s.me(w, r)
	if u == nil {
		return
	}
	var body struct {
		Name      string `json:"name"`
		PublicKey string `json:"publicKey"`
	}
	if !decodeJSON(w, r, &body) {
		return
	}
	key, comment, err := auth.ParseAuthorizedKey(body.PublicKey)
	if err != nil {
		badRequest(w, err.Error())
		return
	}
	name := strings.TrimSpace(body.Name)
	if name == "" {
		name = comment
	}
	if name == "" {
		name = key.Type()
	}
	k := &store.SSHKey{
		UserID: u.ID, Name: name, Fingerprint: ssh.FingerprintSHA256(key),
		PublicKey: strings.TrimSpace(string(ssh.MarshalAuthorizedKey(key))),
	}
	if err := s.store.CreateSSHKey(r.Context(), k); err != nil {
		if errors.Is(err, store.ErrConflict) {
			writeError(w, http.StatusConflict, "conflict", "This key is already added.")
			return
		}
		storeError(w, err)
		return
	}
	s.auditWeb(r, u, "ssh_key_added", true, k.Fingerprint)
	writeJSON(w, http.StatusCreated, k)
}

func (s *Server) handleDeleteSSHKey(w http.ResponseWriter, r *http.Request) {
	u := s.me(w, r)
	if u == nil {
		return
	}
	if err := s.store.DeleteSSHKey(r.Context(), u.ID, r.PathValue("id")); err != nil {
		storeError(w, err)
		return
	}
	s.auditWeb(r, u, "ssh_key_deleted", true, "")
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

// shareAccess is a share with the caller's permissions.
type shareAccess struct {
	ID          string   `json:"id"`
	Name        string   `json:"name"`
	Description string   `json:"description"`
	Permissions []string `json:"permissions"`
	Source      string   `json:"source"`           // folder | user | group
	Groups      []string `json:"groups,omitempty"` // when Source is group
}

func toShareAccess(list []vfs.Access) []shareAccess {
	out := []shareAccess{}
	for _, a := range list {
		out = append(out, shareAccess{ID: a.Share.ID, Name: a.Share.Name, Description: a.Share.Description, Permissions: a.Perm.Strings(), Source: a.Source, Groups: a.Groups})
	}
	return out
}

func (s *Server) handleMyShares(w http.ResponseWriter, r *http.Request) {
	u := s.me(w, r)
	if u == nil {
		return
	}
	list, err := s.vfs.UserAccess(r.Context(), u)
	if err != nil {
		storeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, toShareAccess(list))
}

func (s *Server) handleMyActivity(w http.ResponseWriter, r *http.Request) {
	u := s.me(w, r)
	if u == nil {
		return
	}
	list, err := s.store.ListAudit(r.Context(), 50, time.Time{}, u.ID)
	if err != nil {
		storeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, list)
}

// ---------------------------------------------------------------- users (admin)

type groupRef struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

func groupRefs(gs []*store.Group) []groupRef {
	out := []groupRef{}
	for _, g := range gs {
		out = append(out, groupRef{ID: g.ID, Name: g.Name})
	}
	return out
}

type userView struct {
	*store.User
	HasPassword    bool       `json:"hasPassword"`
	EffectiveAdmin bool       `json:"effectiveAdmin"`
	Groups         []groupRef `json:"groups"`
	Online         int        `json:"online"`
	MFA            bool       `json:"mfa"`
}

func (s *Server) userView(r *http.Request, u *store.User) userView {
	gs, _ := s.store.UserGroups(r.Context(), u.ID)
	v := userView{User: u, HasPassword: u.HasPassword(), Groups: groupRefs(gs), EffectiveAdmin: u.IsAdmin, MFA: s.store.MFAEnabled(r.Context(), u.ID)}
	for _, g := range gs {
		v.EffectiveAdmin = v.EffectiveAdmin || g.IsAdmin
	}
	for _, c := range s.presence.List() {
		if c.UserID == u.ID {
			v.Online++
		}
	}
	return v
}

func (s *Server) handleListUsers(w http.ResponseWriter, r *http.Request) {
	users, err := s.store.ListUsers(r.Context())
	if err != nil {
		storeError(w, err)
		return
	}
	out := make([]userView, 0, len(users))
	for _, u := range users {
		out = append(out, s.userView(r, u))
	}
	writeJSON(w, http.StatusOK, out)
}

var usernameRe = regexp.MustCompile(`^[a-z0-9][a-z0-9._@+-]{0,127}$`)

type userInput struct {
	Username    string   `json:"username"`
	Email       string   `json:"email"`
	DisplayName string   `json:"displayName"`
	Source      string   `json:"source"`
	IsAdmin     bool     `json:"isAdmin"`
	Disabled    bool     `json:"disabled"`
	Password    string   `json:"password"`
	GroupIDs    []string `json:"groupIds"`
	// WindowsAccount is left unchanged when absent.
	WindowsAccount *string `json:"windowsAccount"`
}

// windowsAccount returns the account to store: the full name of a changed
// one, or the current one. ok is false when a response was written.
func (in *userInput) windowsAccount(w http.ResponseWriter, current string) (account string, ok bool) {
	if in.WindowsAccount == nil {
		return current, true
	}
	name := strings.TrimSpace(*in.WindowsAccount)
	if name == "" || strings.EqualFold(name, current) {
		return name, true
	}
	account, err := vfs.ResolveAccount(name)
	switch {
	case errors.Is(err, errors.ErrUnsupported):
		badRequest(w, "Windows accounts can only be used when Portwell runs on Windows.")
	case errors.Is(err, vfs.ErrNoAccount):
		badRequest(w, "There is no Windows user \""+name+"\" on this server or its domain. Use DOMAIN\\name or name@domain.")
	case err != nil:
		badRequest(w, err.Error())
	default:
		return account, true
	}
	return "", false
}

func (in *userInput) normalise() error {
	in.Username = strings.ToLower(strings.TrimSpace(in.Username))
	in.Email = strings.ToLower(strings.TrimSpace(in.Email))
	in.DisplayName = strings.TrimSpace(in.DisplayName)
	if in.Source == "" {
		in.Source = "local"
	}
	if in.Source != "local" && in.Source != "entra" {
		return errors.New("source must be local or entra")
	}
	if !usernameRe.MatchString(in.Username) {
		return errors.New("user names use letters, digits and . _ @ + - (Microsoft 365 users: their e-mail address)")
	}
	if in.Source == "entra" && !strings.Contains(in.Username, "@") {
		return errors.New("Microsoft 365 users must use their e-mail address as user name")
	}
	if in.Email == "" && strings.Contains(in.Username, "@") {
		in.Email = in.Username
	}
	return nil
}

func (s *Server) handleCreateUser(w http.ResponseWriter, r *http.Request) {
	var in userInput
	if !decodeJSON(w, r, &in) {
		return
	}
	if err := in.normalise(); err != nil {
		badRequest(w, err.Error())
		return
	}
	u := &store.User{Username: in.Username, Email: in.Email, DisplayName: in.DisplayName, Source: in.Source, IsAdmin: in.IsAdmin, Disabled: in.Disabled}
	var ok bool
	if u.WindowsAccount, ok = in.windowsAccount(w, ""); !ok {
		return
	}
	if in.Password != "" {
		if in.Source != "local" {
			badRequest(w, "Microsoft 365 users have no local password.")
			return
		}
		if err := auth.CheckPassword(in.Password); err != nil {
			badRequest(w, err.Error())
			return
		}
		h, err := auth.HashPassword(in.Password)
		if err != nil {
			storeError(w, err)
			return
		}
		u.PasswordHash = h
	}
	if err := s.store.CreateUser(r.Context(), u); err != nil {
		storeError(w, err)
		return
	}
	for _, gid := range in.GroupIDs {
		s.addManualMember(r, gid, u.ID)
	}
	s.auditWeb(r, nil, "user_created", true, u.Username)
	writeJSON(w, http.StatusCreated, s.userView(r, u))
}

func (s *Server) addManualMember(r *http.Request, groupID, userID string) {
	members, err := s.store.GroupMembers(r.Context(), groupID)
	if err != nil {
		return
	}
	ids := []string{userID}
	for _, m := range members {
		if m.Source == "manual" {
			ids = append(ids, m.UserID)
		}
	}
	_ = s.store.SetManualMembers(r.Context(), groupID, ids)
}

func (s *Server) handleGetUser(w http.ResponseWriter, r *http.Request) {
	u, err := s.store.GetUser(r.Context(), r.PathValue("id"))
	if err != nil {
		storeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, s.userView(r, u))
}

func (s *Server) handleUpdateUser(w http.ResponseWriter, r *http.Request) {
	u, err := s.store.GetUser(r.Context(), r.PathValue("id"))
	if err != nil {
		storeError(w, err)
		return
	}
	var in userInput
	if !decodeJSON(w, r, &in) {
		return
	}
	if err := in.normalise(); err != nil {
		badRequest(w, err.Error())
		return
	}
	p := s.principal(r)
	if p.User != nil && p.User.ID == u.ID && (in.Disabled || (!in.IsAdmin && u.IsAdmin && !s.adminViaGroup(r, u))) {
		badRequest(w, "You cannot disable yourself or remove your own admin rights.")
		return
	}
	account, ok := in.windowsAccount(w, u.WindowsAccount)
	if !ok {
		return
	}
	u.WindowsAccount = account
	wasDisabled := u.Disabled
	u.Username, u.Email, u.DisplayName, u.IsAdmin, u.Disabled = in.Username, in.Email, in.DisplayName, in.IsAdmin, in.Disabled
	if in.Source != u.Source {
		u.Source = in.Source
		if in.Source == "local" {
			u.EntraOID = ""
		}
	}
	if err := s.store.UpdateUser(r.Context(), u); err != nil {
		storeError(w, err)
		return
	}
	if in.GroupIDs != nil {
		s.setUserManualGroups(r, u.ID, in.GroupIDs)
	}
	if u.Disabled && !wasDisabled {
		_ = s.store.DeleteUserSessions(r.Context(), u.ID)
		s.presence.KickUser(u.ID)
	}
	s.checkSyncOwners(r)
	s.auditWeb(r, nil, "user_updated", true, u.Username)
	writeJSON(w, http.StatusOK, s.userView(r, u))
}

// checkSyncOwners puts the sync jobs of an account on hold as soon as it is
// disabled or deleted.
func (s *Server) checkSyncOwners(r *http.Request) {
	if s.sync != nil {
		s.sync.CheckOwners(r.Context())
	}
}

func (s *Server) adminViaGroup(r *http.Request, u *store.User) bool {
	gs, _ := s.store.UserGroups(r.Context(), u.ID)
	for _, g := range gs {
		if g.IsAdmin {
			return true
		}
	}
	return false
}

// setUserManualGroups makes the user a manual member of exactly groupIDs.
func (s *Server) setUserManualGroups(r *http.Request, userID string, groupIDs []string) {
	groups, err := s.store.ListGroups(r.Context())
	if err != nil {
		return
	}
	for _, g := range groups {
		members, err := s.store.GroupMembers(r.Context(), g.ID)
		if err != nil {
			continue
		}
		want := slices.Contains(groupIDs, g.ID)
		var ids []string
		has := false
		for _, m := range members {
			if m.Source != "manual" {
				continue
			}
			if m.UserID == userID {
				has = true
				if !want {
					continue
				}
			}
			ids = append(ids, m.UserID)
		}
		if want && !has {
			ids = append(ids, userID)
		}
		if want != has {
			_ = s.store.SetManualMembers(r.Context(), g.ID, ids)
		}
	}
}

func (s *Server) handleDeleteUser(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if p := s.principal(r); p.User != nil && p.User.ID == id {
		badRequest(w, "You cannot delete your own account.")
		return
	}
	u, err := s.store.GetUser(r.Context(), id)
	if err != nil {
		storeError(w, err)
		return
	}
	s.presence.KickUser(id)
	if err := s.store.DeleteUser(r.Context(), id); err != nil {
		storeError(w, err)
		return
	}
	s.checkSyncOwners(r)
	s.auditWeb(r, nil, "user_deleted", true, u.Username)
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (s *Server) handleSetUserPassword(w http.ResponseWriter, r *http.Request) {
	u, err := s.store.GetUser(r.Context(), r.PathValue("id"))
	if err != nil {
		storeError(w, err)
		return
	}
	var body struct {
		Password string `json:"password"`
	}
	if !decodeJSON(w, r, &body) {
		return
	}
	if u.Source != "local" {
		badRequest(w, "Microsoft 365 users have no local password.")
		return
	}
	hash := ""
	if body.Password != "" {
		if err := auth.CheckPassword(body.Password); err != nil {
			badRequest(w, err.Error())
			return
		}
		if hash, err = auth.HashPassword(body.Password); err != nil {
			storeError(w, err)
			return
		}
	}
	if err := s.store.SetPasswordHash(r.Context(), u.ID, hash); err != nil {
		storeError(w, err)
		return
	}
	_ = s.store.DeleteUserSessions(r.Context(), u.ID)
	s.auditWeb(r, nil, "user_password_set", true, u.Username)
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

// handleCreateInvite creates a one-time link to set a password and, when
// asked, mails it to the user (the password itself is never mailed).
func (s *Server) handleCreateInvite(w http.ResponseWriter, r *http.Request) {
	u, err := s.store.GetUser(r.Context(), r.PathValue("id"))
	if err != nil {
		storeError(w, err)
		return
	}
	var body struct {
		Hours   int    `json:"hours"`
		Send    bool   `json:"send"`
		Lang    string `json:"lang"`
		Message string `json:"message"`
		Purpose string `json:"purpose"` // invite | reset
	}
	_ = decodeOptionalJSON(r, &body)
	reply := func(res map[string]any, tpl, url string, exp time.Time) {
		if body.Send {
			if err := s.sendInvite(r, u, tpl, url, exp, body.Lang, body.Message); err != nil {
				res["sent"], res["mailError"] = false, err.Error()
			} else {
				res["sent"] = true
				s.auditWeb(r, nil, "invite_mailed", true, u.Username+" <"+u.Email+">")
			}
		}
		writeJSON(w, http.StatusOK, res)
	}
	if u.Source != "local" {
		url := s.baseURL(r) + "/"
		reply(map[string]any{"url": url, "kind": "entra", "expiresAt": nil}, pmail.TplInviteEntra, url, time.Time{})
		return
	}
	if body.Hours <= 0 || body.Hours > 24*14 {
		body.Hours = 72
	}
	token := randomHex(24)
	exp := time.Now().Add(time.Duration(body.Hours) * time.Hour)
	if err := s.store.CreateInvite(r.Context(), hashToken(token), u.ID, exp); err != nil {
		storeError(w, err)
		return
	}
	s.auditWeb(r, nil, "invite_created", true, u.Username)
	url := s.baseURL(r) + "/invite/" + token
	tpl := pmail.TplInvite
	if body.Purpose == "reset" {
		tpl = pmail.TplPasswordLink
	}
	reply(map[string]any{"url": url, "kind": "password", "expiresAt": exp.UTC()}, tpl, url, exp)
}

func (s *Server) handleInviteInfo(w http.ResponseWriter, r *http.Request) {
	uid, err := s.store.InviteUser(r.Context(), hashToken(r.PathValue("token")))
	if err != nil {
		writeError(w, http.StatusNotFound, "invite_invalid", "This invitation link is invalid or has expired.")
		return
	}
	u, err := s.store.GetUser(r.Context(), uid)
	if err != nil {
		writeError(w, http.StatusNotFound, "invite_invalid", "This invitation link is invalid or has expired.")
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"username": u.Username, "displayName": u.DisplayName})
}

func (s *Server) handleInviteAccept(w http.ResponseWriter, r *http.Request) {
	th := hashToken(r.PathValue("token"))
	uid, err := s.store.InviteUser(r.Context(), th)
	if err != nil {
		writeError(w, http.StatusNotFound, "invite_invalid", "This invitation link is invalid or has expired.")
		return
	}
	var body struct {
		Password string `json:"password"`
	}
	if !decodeJSON(w, r, &body) {
		return
	}
	if err := auth.CheckPassword(body.Password); err != nil {
		badRequest(w, err.Error())
		return
	}
	h, err := auth.HashPassword(body.Password)
	if err != nil {
		storeError(w, err)
		return
	}
	if err := s.store.SetPasswordHash(r.Context(), uid, h); err != nil {
		storeError(w, err)
		return
	}
	_ = s.store.DeleteInvite(r.Context(), th)
	u, err := s.store.GetUser(r.Context(), uid)
	if err != nil || u.Disabled {
		writeJSON(w, http.StatusOK, map[string]bool{"authenticated": false})
		return
	}
	s.auditWeb(r, u, "invite_accepted", true, "")
	s.finishPasswordStep(w, r, u, "invitation")
}

func (s *Server) handleUserCredentials(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	aps, err := s.store.ListAppPasswords(r.Context(), id)
	if err != nil {
		storeError(w, err)
		return
	}
	keys, err := s.store.ListSSHKeys(r.Context(), id)
	if err != nil {
		storeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"appPasswords": aps, "sshKeys": keys})
}

func (s *Server) handleAdminDeleteAppPassword(w http.ResponseWriter, r *http.Request) {
	if err := s.store.DeleteAppPassword(r.Context(), r.PathValue("id"), r.PathValue("pid")); err != nil {
		storeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (s *Server) handleAdminDeleteSSHKey(w http.ResponseWriter, r *http.Request) {
	if err := s.store.DeleteSSHKey(r.Context(), r.PathValue("id"), r.PathValue("kid")); err != nil {
		storeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (s *Server) handleUserAccess(w http.ResponseWriter, r *http.Request) {
	u, err := s.store.GetUser(r.Context(), r.PathValue("id"))
	if err != nil {
		storeError(w, err)
		return
	}
	list, err := s.vfs.UserAccess(r.Context(), u)
	if err != nil {
		storeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, toShareAccess(list))
}

// ---------------------------------------------------------------- groups

type groupInput struct {
	Name         string   `json:"name"`
	Description  string   `json:"description"`
	EntraGroupID string   `json:"entraGroupId"`
	IsAdmin      bool     `json:"isAdmin"`
	DefaultPerms []string `json:"defaultPerms"`
}

func (in *groupInput) toGroup(g *store.Group) error {
	in.Name = strings.TrimSpace(in.Name)
	if in.Name == "" || len(in.Name) > 80 {
		return errors.New("name is required (max 80 characters)")
	}
	perm := vfs.ParsePerm(strings.Join(in.DefaultPerms, ","))
	g.Name, g.Description, g.EntraGroupID, g.IsAdmin = in.Name, strings.TrimSpace(in.Description), strings.TrimSpace(in.EntraGroupID), in.IsAdmin
	g.DefaultPerms = perm.String()
	return nil
}

type groupView struct {
	*store.Group
	DefaultPermissions []string       `json:"defaultPermissions"`
	Members            []store.Member `json:"members,omitempty"`
}

func viewGroup(g *store.Group) groupView {
	return groupView{Group: g, DefaultPermissions: vfs.ParsePerm(g.DefaultPerms).Strings()}
}

func (s *Server) handleListGroups(w http.ResponseWriter, r *http.Request) {
	gs, err := s.store.ListGroups(r.Context())
	if err != nil {
		storeError(w, err)
		return
	}
	out := make([]groupView, 0, len(gs))
	for _, g := range gs {
		out = append(out, viewGroup(g))
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) handleGetGroup(w http.ResponseWriter, r *http.Request) {
	g, err := s.store.GetGroup(r.Context(), r.PathValue("id"))
	if err != nil {
		storeError(w, err)
		return
	}
	v := viewGroup(g)
	if v.Members, err = s.store.GroupMembers(r.Context(), g.ID); err != nil {
		storeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, v)
}

func (s *Server) handleCreateGroup(w http.ResponseWriter, r *http.Request) {
	var in groupInput
	if !decodeJSON(w, r, &in) {
		return
	}
	g := &store.Group{}
	if err := in.toGroup(g); err != nil {
		badRequest(w, err.Error())
		return
	}
	if err := s.store.CreateGroup(r.Context(), g); err != nil {
		storeError(w, err)
		return
	}
	s.auditWeb(r, nil, "group_created", true, g.Name)
	writeJSON(w, http.StatusCreated, viewGroup(g))
}

func (s *Server) handleUpdateGroup(w http.ResponseWriter, r *http.Request) {
	g, err := s.store.GetGroup(r.Context(), r.PathValue("id"))
	if err != nil {
		storeError(w, err)
		return
	}
	var in groupInput
	if !decodeJSON(w, r, &in) {
		return
	}
	if err := in.toGroup(g); err != nil {
		badRequest(w, err.Error())
		return
	}
	if err := s.store.UpdateGroup(r.Context(), g); err != nil {
		storeError(w, err)
		return
	}
	s.auditWeb(r, nil, "group_updated", true, g.Name)
	writeJSON(w, http.StatusOK, viewGroup(g))
}

func (s *Server) handleDeleteGroup(w http.ResponseWriter, r *http.Request) {
	g, err := s.store.GetGroup(r.Context(), r.PathValue("id"))
	if err != nil {
		storeError(w, err)
		return
	}
	if err := s.store.DeleteGroup(r.Context(), g.ID); err != nil {
		storeError(w, err)
		return
	}
	s.auditWeb(r, nil, "group_deleted", true, g.Name)
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (s *Server) handleSetGroupMembers(w http.ResponseWriter, r *http.Request) {
	var body struct {
		UserIDs []string `json:"userIds"`
	}
	if !decodeJSON(w, r, &body) {
		return
	}
	id := r.PathValue("id")
	if _, err := s.store.GetGroup(r.Context(), id); err != nil {
		storeError(w, err)
		return
	}
	if err := s.store.SetManualMembers(r.Context(), id, body.UserIDs); err != nil {
		storeError(w, err)
		return
	}
	members, _ := s.store.GroupMembers(r.Context(), id)
	writeJSON(w, http.StatusOK, members)
}
