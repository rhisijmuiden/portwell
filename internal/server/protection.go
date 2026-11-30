package server

import (
	"context"
	"errors"
	"mime"
	"net/http"
	"path"
	"strings"
	"time"

	"github.com/rhisijmuiden/portwell/internal/safety"
	"github.com/rhisijmuiden/portwell/internal/store"
	"github.com/rhisijmuiden/portwell/internal/vfs"
)

// Recycle bin, file versions, quotas and virus scanning (internal/safety).

func (s *Server) safetyOff(w http.ResponseWriter) bool {
	if s.safety == nil {
		writeError(w, http.StatusServiceUnavailable, "unavailable", "File protection is not available.")
		return true
	}
	return false
}

// ---------------------------------------------------------------- settings

func (s *Server) handleGetProtection(w http.ResponseWriter, r *http.Request) {
	if s.safetyOff(w) {
		return
	}
	writeJSON(w, http.StatusOK, s.safety.Settings())
}

func (s *Server) handlePutProtection(w http.ResponseWriter, r *http.Request) {
	if s.safetyOff(w) {
		return
	}
	var set safety.Settings
	if !decodeJSON(w, r, &set) {
		return
	}
	set, err := s.safety.SaveSettings(r.Context(), set)
	if err != nil {
		badRequest(w, err.Error())
		return
	}
	s.auditWeb(r, nil, "settings_changed", true, "file protection")
	writeJSON(w, http.StatusOK, set)
}

func (s *Server) handleTestAntivirus(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Address string `json:"address"`
	}
	if !decodeJSON(w, r, &body) {
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 15*time.Second)
	defer cancel()
	c := safety.Clamd{Address: body.Address, Timeout: 15 * time.Second}
	ver, err := c.Ping(ctx)
	if err != nil {
		writeJSON(w, http.StatusOK, map[string]any{"ok": false, "error": err.Error()})
		return
	}
	// Prove detection works with the harmless EICAR test string.
	res, err := c.Scan(ctx, strings.NewReader(`X5O!P%@AP[4\PZX54(P^)7CC)7}$EICAR-STANDARD-ANTIVIRUS-TEST-FILE!$H+H*`))
	out := map[string]any{"ok": true, "version": ver, "eicarDetected": err == nil && res.Infected}
	if err != nil {
		out["scanError"] = err.Error()
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) handleProtectionStats(w http.ResponseWriter, r *http.Request) {
	if s.safetyOff(w) {
		return
	}
	st, err := s.safety.Stats(r.Context())
	if err != nil {
		storeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, st)
}

// ---------------------------------------------------------------- recycle bin

type idsBody struct {
	IDs []string `json:"ids"`
}

func (s *Server) handleMyTrash(w http.ResponseWriter, r *http.Request) {
	if s.safetyOff(w) {
		return
	}
	view, _, ok := s.webView(w, r)
	if !ok {
		return
	}
	items, err := s.safety.UserBin(r.Context(), view)
	if err != nil {
		storeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": items, "days": s.safety.Settings().Trash.Days, "enabled": s.safety.Settings().Trash.Enabled})
}

// binAction restores or purges entries; admins may act on any entry.
func (s *Server) binAction(w http.ResponseWriter, r *http.Request, admin, purge bool) {
	if s.safetyOff(w) {
		return
	}
	var body idsBody
	if !decodeJSON(w, r, &body) {
		return
	}
	var view *vfs.UserFs
	var u *store.User
	if !admin {
		var ok bool
		if view, u, ok = s.webView(w, r); !ok {
			return
		}
	}
	restored := []string{}
	for _, id := range body.IDs {
		it, err := s.store.GetBinItem(r.Context(), id)
		if err != nil {
			storeError(w, err)
			return
		}
		viewPath := it.Path
		if view != nil {
			if err := s.safety.CheckAccess(view, it, purge); err != nil {
				writeError(w, http.StatusForbidden, "forbidden", err.Error())
				return
			}
			viewPath = safety.ViewPath(view, it)
		}
		action := "restore"
		if purge {
			action = "purge"
			err = s.safety.Purge(r.Context(), it)
		} else {
			var dest string
			dest, err = s.safety.Restore(r.Context(), it)
			if err == nil {
				if view != nil {
					dest = safety.ViewPath(view, &store.BinItem{BackendID: it.BackendID, Path: dest})
				}
				restored = append(restored, dest)
			}
		}
		if it.Kind == store.BinQuarantine {
			action = "quarantine_" + map[bool]string{true: "delete", false: "release"}[purge]
		}
		s.auditWeb(r, u, action, err == nil, viewPath)
		if err != nil {
			fileError(w, err)
			return
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "restored": restored})
}

func (s *Server) handleMyTrashRestore(w http.ResponseWriter, r *http.Request) {
	s.binAction(w, r, false, false)
}
func (s *Server) handleMyTrashDelete(w http.ResponseWriter, r *http.Request) {
	s.binAction(w, r, false, true)
}
func (s *Server) handleBinRestore(w http.ResponseWriter, r *http.Request) {
	s.binAction(w, r, true, false)
}
func (s *Server) handleBinDelete(w http.ResponseWriter, r *http.Request) {
	s.binAction(w, r, true, true)
}

type adminBinItem struct {
	safety.BinView
	BackendName string `json:"backendName"`
}

func (s *Server) handleAllBin(w http.ResponseWriter, r *http.Request) {
	if s.safetyOff(w) {
		return
	}
	kind := r.URL.Query().Get("kind")
	if kind != store.BinQuarantine {
		kind = store.BinTrash
	}
	items, err := s.safety.AllBin(r.Context(), kind)
	if err != nil {
		storeError(w, err)
		return
	}
	names := map[string]string{}
	if bs, err := s.store.ListBackends(r.Context()); err == nil {
		for _, b := range bs {
			names[b.ID] = b.Name
		}
	}
	out := make([]adminBinItem, 0, len(items))
	for _, it := range items {
		out = append(out, adminBinItem{BinView: it, BackendName: names[it.BackendID]})
	}
	writeJSON(w, http.StatusOK, out)
}

// ---------------------------------------------------------------- versions

func (s *Server) handleVersions(w http.ResponseWriter, r *http.Request) {
	if s.safetyOff(w) {
		return
	}
	view, _, ok := s.webView(w, r)
	if !ok {
		return
	}
	p := vfs.Clean(r.URL.Query().Get("path"))
	list, err := s.safety.Versions(r.Context(), view, p)
	if err != nil {
		fileError(w, err)
		return
	}
	cur := map[string]any{}
	if fi, err := view.Stat(p); err == nil {
		cur["size"], cur["modTime"] = fi.Size(), fi.ModTime().UTC()
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"path": p, "versions": list, "current": cur,
		"canRestore": view.PermAt(p).Has(vfs.PermWrite | vfs.PermDelete),
		"enabled":    s.safety.Settings().Versions.Enabled,
		"keep":       s.safety.Settings().Versions.Keep, "days": s.safety.Settings().Versions.Days,
	})
}

func (s *Server) handleVersionDownload(w http.ResponseWriter, r *http.Request) {
	if s.safetyOff(w) {
		return
	}
	view, _, ok := s.webView(w, r)
	if !ok {
		return
	}
	p := vfs.Clean(r.URL.Query().Get("path"))
	f, v, err := s.safety.OpenVersion(r.Context(), view, p, r.PathValue("id"))
	if err != nil {
		fileError(w, err)
		return
	}
	defer f.Close()
	ext := path.Ext(p)
	name := strings.TrimSuffix(path.Base(p), ext) + " (" + v.ModTime.Local().Format("2006-01-02 1504") + ")" + ext
	h := w.Header()
	h.Set("Content-Security-Policy", "default-src 'none'; sandbox")
	h.Set("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{"filename": name}))
	h.Set("Cache-Control", "private, no-cache")
	http.ServeContent(w, r, name, v.ModTime, f)
}

func (s *Server) handleVersionRestore(w http.ResponseWriter, r *http.Request) {
	if s.safetyOff(w) {
		return
	}
	view, u, ok := s.webView(w, r)
	if !ok {
		return
	}
	var body struct {
		Path string `json:"path"`
	}
	if !decodeJSON(w, r, &body) {
		return
	}
	p := vfs.Clean(body.Path)
	err := s.safety.RestoreVersion(r.Context(), view, p, r.PathValue("id"))
	s.auditWeb(r, u, "version_restore", err == nil, p)
	if err != nil {
		fileError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

// ---------------------------------------------------------------- quotas

func (s *Server) handleMyQuota(w http.ResponseWriter, r *http.Request) {
	if s.safetyOff(w) {
		return
	}
	u := s.me(w, r)
	if u == nil {
		return
	}
	writeJSON(w, http.StatusOK, s.safety.UserQuota(u))
}

func (s *Server) handleQuotas(w http.ResponseWriter, r *http.Request) {
	if s.safetyOff(w) {
		return
	}
	o, err := s.safety.QuotaOverview(r.Context())
	if err != nil {
		storeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"overview": o, "warnPercent": s.safety.Settings().Quota.WarnPercent})
}

func (s *Server) handleSetQuota(w http.ResponseWriter, r *http.Request) {
	if s.safetyOff(w) {
		return
	}
	var body struct {
		Scope      string `json:"scope"`
		SubjectID  string `json:"subjectId"`
		LimitBytes *int64 `json:"limitBytes"` // null removes the quota
	}
	if !decodeJSON(w, r, &body) {
		return
	}
	ctx := r.Context()
	var name string
	switch body.Scope {
	case store.QuotaUser:
		u, err := s.store.GetUser(ctx, body.SubjectID)
		if err != nil {
			storeError(w, err)
			return
		}
		name = "user " + u.Username
	case store.QuotaGroup:
		g, err := s.store.GetGroup(ctx, body.SubjectID)
		if err != nil {
			storeError(w, err)
			return
		}
		name = "group " + g.Name
	case store.QuotaShare:
		sh, err := s.store.GetShare(ctx, body.SubjectID)
		if err != nil {
			storeError(w, err)
			return
		}
		name = "share " + sh.Name
	default:
		badRequest(w, "Scope must be user, group or share.")
		return
	}
	limit := int64(-1)
	if body.LimitBytes != nil {
		limit = *body.LimitBytes
		if limit < 0 || (limit == 0 && body.Scope != store.QuotaUser) {
			badRequest(w, "Enter a quota larger than 0.")
			return
		}
	}
	if err := s.store.SetQuota(ctx, body.Scope, body.SubjectID, limit); err != nil {
		storeError(w, err)
		return
	}
	_ = s.safety.InvalidateQuotas(ctx)
	s.auditWeb(r, nil, "quota_changed", true, name)
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (s *Server) handleRecountQuotas(w http.ResponseWriter, r *http.Request) {
	if s.safetyOff(w) {
		return
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(r.Context()), 10*time.Minute)
	go func() {
		defer cancel()
		s.safety.Recount(ctx)
	}()
	writeJSON(w, http.StatusAccepted, map[string]bool{"ok": true})
}

// fileSafetyError maps quota and virus errors; ok is false when err is
// not one of them.
func fileSafetyError(w http.ResponseWriter, err error) bool {
	var inf *vfs.InfectedError
	switch {
	case errors.Is(err, vfs.ErrQuotaExceeded):
		writeError(w, http.StatusInsufficientStorage, "quota_exceeded", vfs.ErrQuotaExceeded.Error())
	case errors.As(err, &inf):
		writeError(w, http.StatusUnprocessableEntity, "infected", inf.Error())
	case errors.Is(err, vfs.ErrScanFailed):
		writeError(w, http.StatusUnprocessableEntity, "scan_failed", vfs.ErrScanFailed.Error())
	case errors.Is(err, safety.ErrNoAccess):
		writeError(w, http.StatusForbidden, "forbidden", err.Error())
	default:
		return false
	}
	return true
}
