package server

import (
	"context"
	"encoding/csv"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"golang.org/x/time/rate"

	"github.com/rhisijmuiden/portwell/internal/store"
	"github.com/rhisijmuiden/portwell/internal/syncer"
	"github.com/rhisijmuiden/portwell/internal/vfs"
)

// syncRecent is the number of runs a job shows at a glance.
const syncRecent = 20

type syncJobView struct {
	*store.SyncJob
	Config syncer.Config `json:"config"`
	// Own is true for a job the signed-in person may change.
	Own bool `json:"own"`
	// HoldReason is disabled, deleted or not_allowed for a job on hold.
	HoldReason string           `json:"holdReason,omitempty"`
	Labels     [2]string        `json:"labels"`
	Active     *syncer.Active   `json:"active,omitempty"`
	Recent     []*store.SyncRun `json:"recent"`
	Conflicts  int              `json:"conflicts"`
}

// syncOwner returns whose jobs the signed-in person makes: administrators
// make jobs of the server ("").
func syncOwner(p *principal) string {
	if p.Admin {
		return ""
	}
	return p.ID()
}

func (s *Server) canSync(r *http.Request) bool {
	p := s.principal(r)
	return p.Admin || (s.sync != nil && s.sync.Allowed(r.Context(), p.User))
}

// syncUser guards the sync API: administrators and users with the right to
// have sync jobs.
func (s *Server) syncUser(next http.HandlerFunc) http.HandlerFunc {
	return s.requireUser(func(w http.ResponseWriter, r *http.Request) {
		if s.sync == nil || !s.canSync(r) {
			writeError(w, http.StatusForbidden, "forbidden", "You are not allowed to use sync jobs.")
			return
		}
		if s.principal(r).Admin {
			s.lastBase.Store(s.baseURL(r))
		}
		next(w, r)
	})
}

// syncJob loads the job of a request. Users only find their own.
func (s *Server) syncJob(w http.ResponseWriter, r *http.Request, id string) *store.SyncJob {
	j, err := s.store.GetSyncJob(r.Context(), id)
	if p := s.principal(r); err == nil && !p.Admin && j.OwnerID != p.ID() {
		err = store.ErrNotFound
	}
	if err != nil {
		storeError(w, err)
		return nil
	}
	return j
}

// maskRemote hides the secrets of a server entered in a job.
func maskRemote(c *vfs.BackendConfig) {
	for _, f := range c.Secrets() {
		if *f != "" {
			*f = secretMask
		}
	}
}

var errPasswordAgain = errors.New("enter the password again: the address or account of the server changed")

// unmaskRemote fills in secrets the browser never got. They only go to the
// server and account they were entered for.
func unmaskRemote(in *syncer.Remote, old *syncer.Remote) error {
	if in == nil {
		return nil
	}
	masked := false
	for _, f := range in.Config.Secrets() {
		masked = masked || *f == secretMask
	}
	if !masked {
		return nil
	}
	if old == nil || old.Type != in.Type || !strings.EqualFold(strings.TrimSpace(old.Config.Host), strings.TrimSpace(in.Config.Host)) ||
		old.Config.Port != in.Config.Port || old.Config.Username != in.Config.Username ||
		old.Config.TLS != in.Config.TLS || old.Config.SkipTLSVerify != in.Config.SkipTLSVerify {
		return errPasswordAgain
	}
	kept := old.Config.Secrets()
	for i, f := range in.Config.Secrets() {
		if *f == secretMask {
			*f = *kept[i]
		}
	}
	return nil
}

func (s *Server) viewSyncJob(r *http.Request, j *store.SyncJob, active map[string]syncer.Active, conflicts map[string]int, backends map[string]string) (syncJobView, error) {
	c, err := s.sync.Decode(j)
	if err != nil {
		return syncJobView{}, err
	}
	p := s.principal(r)
	v := syncJobView{SyncJob: j, Own: j.OwnerID == p.ID() || (p.Admin && j.OwnerID == ""), Conflicts: conflicts[j.ID]}
	for i, e := range []*syncer.Endpoint{&c.A, &c.B} {
		switch e.Kind {
		case syncer.KindRemote:
			v.Labels[i] = e.Remote.Config.Host + ": " + e.Path
			maskRemote(&e.Remote.Config)
		case syncer.KindStorage:
			v.Labels[i] = backends[e.BackendID] + ": " + e.Path
		default:
			v.Labels[i] = e.Path
			if !p.Admin {
				e.Resolved = nil // where a share is stored is not for users
			} else if e.Resolved != nil {
				v.Labels[i] = backends[e.Resolved.BackendID] + ": " + e.Resolved.Path
			}
		}
	}
	v.Config = *c
	if j.Held {
		v.HoldReason = s.sync.OwnerState(r.Context(), j.OwnerID)
	}
	if a, ok := active[j.ID]; ok {
		v.Active = &a
	}
	v.Recent, err = s.store.ListSyncRuns(r.Context(), store.SyncRunFilter{Owner: store.SyncAll, JobID: j.ID, Limit: syncRecent})
	return v, err
}

// backendNames is only used for administrators and the owner's own labels.
func (s *Server) backendNames(ctx context.Context) map[string]string {
	out := map[string]string{}
	if list, err := s.store.ListBackends(ctx); err == nil {
		for _, b := range list {
			out[b.ID] = b.Name
		}
	}
	return out
}

func (s *Server) writeSyncJob(w http.ResponseWriter, r *http.Request, code int, id string) {
	// Before the job: then a run that ends in between shows as running, not
	// as finished with figures from before it.
	active := s.sync.Active()
	j, err := s.store.GetSyncJob(r.Context(), id)
	if err != nil {
		storeError(w, err)
		return
	}
	n, _ := s.store.CountSyncConflicts(r.Context())
	v, err := s.viewSyncJob(r, j, active, n, s.backendNames(r.Context()))
	if err != nil {
		storeError(w, err)
		return
	}
	writeJSON(w, code, v)
}

type syncDay struct {
	Runs   int   `json:"runs"`
	Failed int   `json:"failed"`
	Files  int64 `json:"files"`
	Bytes  int64 `json:"bytes"`
}

func (s *Server) handleListSyncJobs(w http.ResponseWriter, r *http.Request) {
	p := s.principal(r)
	owner := p.ID()
	if p.Admin {
		owner = store.SyncAll
	}
	active := s.sync.Active() // before the jobs, see writeSyncJob
	jobs, err := s.store.ListSyncJobs(r.Context(), owner)
	if err != nil {
		storeError(w, err)
		return
	}
	backends := s.backendNames(r.Context())
	conflicts, err := s.store.CountSyncConflicts(r.Context())
	if err != nil {
		storeError(w, err)
		return
	}
	out := []syncJobView{}
	own := 0
	for _, j := range jobs {
		if j.OwnerID == p.ID() {
			own++
		}
		v, err := s.viewSyncJob(r, j, active, conflicts, backends)
		if err != nil {
			storeError(w, err)
			return
		}
		out = append(out, v)
	}
	runs, err := s.store.ListSyncRuns(r.Context(), store.SyncRunFilter{Owner: owner, Since: time.Now().Add(-24 * time.Hour)})
	if err != nil {
		storeError(w, err)
		return
	}
	var day syncDay
	for _, x := range runs {
		day.Runs++
		day.Files += x.Changes
		day.Bytes += x.Bytes
		if x.Status == syncer.StatusFailed || x.Status == syncer.StatusPartial {
			day.Failed++
		}
	}
	set := s.sync.Settings(r.Context())
	opt := map[string]any{"admin": p.Admin, "remotes": p.Admin || set.Remotes, "remoteTypes": syncer.RemoteTypes(), "defaultExclude": syncer.DefaultExclude}
	if p.Admin {
		opt["minMinutes"], opt["canCreate"] = 1, true
	} else {
		opt["minMinutes"], opt["canCreate"], opt["maxJobs"] = set.MinMinutes, own < set.MaxJobs, set.MaxJobs
	}
	writeJSON(w, http.StatusOK, map[string]any{"jobs": out, "day": day, "options": opt})
}

func (s *Server) handleGetSyncJob(w http.ResponseWriter, r *http.Request) {
	if j := s.syncJob(w, r, r.PathValue("id")); j != nil {
		s.writeSyncJob(w, r, http.StatusOK, j.ID)
	}
}

type syncJobInput struct {
	Name    string        `json:"name"`
	Enabled bool          `json:"enabled"`
	Config  syncer.Config `json:"config"`
}

func (in *syncJobInput) check() error {
	in.Name = strings.TrimSpace(in.Name)
	if in.Name == "" || len(in.Name) > 100 || strings.ContainsAny(in.Name, "\r\n") {
		return errors.New("Enter a name for the sync job (at most 100 characters).")
	}
	return nil
}

func (s *Server) handleCreateSyncJob(w http.ResponseWriter, r *http.Request) {
	var in syncJobInput
	if !decodeJSON(w, r, &in) {
		return
	}
	if err := in.check(); err != nil {
		badRequest(w, err.Error())
		return
	}
	p := s.principal(r)
	j := &store.SyncJob{Name: in.Name, Enabled: in.Enabled, OwnerID: syncOwner(p), OwnerName: p.Name()}
	if j.OwnerID != "" {
		s.syncCreate.Lock() // so the limit holds for requests at the same time
		defer s.syncCreate.Unlock()
		list, err := s.store.ListSyncJobs(r.Context(), j.OwnerID)
		if err != nil {
			storeError(w, err)
			return
		}
		if limit := s.sync.Settings(r.Context()).MaxJobs; len(list) >= limit {
			writeError(w, http.StatusConflict, "limit", "You can have at most "+strconv.Itoa(limit)+" sync jobs.")
			return
		}
	}
	for _, e := range []*syncer.Endpoint{&in.Config.A, &in.Config.B} {
		e.Resolved = nil
		if e.Remote != nil {
			e.Remote.Guarded = false // the server decides
		}
		if err := unmaskRemote(e.Remote, nil); err != nil {
			badRequest(w, "Enter the password of the server.")
			return
		}
	}
	if err := s.sync.Encode(r.Context(), j, &in.Config); err != nil {
		badRequest(w, err.Error())
		return
	}
	if err := s.store.CreateSyncJob(r.Context(), j); err != nil {
		storeError(w, err)
		return
	}
	s.auditWeb(r, nil, "sync_job_created", true, syncDetail(j.Name, &in.Config))
	s.writeSyncJob(w, r, http.StatusCreated, j.ID)
}

// syncDetail also names the servers outside Portwell, so the activity log
// tells where data went after the job is gone.
func syncDetail(name string, c *syncer.Config) string {
	if r := c.Remotes(); r != "" {
		return name + " (" + r + ")"
	}
	return name
}

// guardedBefore reports whether the server is one that a user entered in
// this job: whoever controls its name could still point it at the network
// of Portwell.
func guardedBefore(r *syncer.Remote, old *syncer.Config) bool {
	for _, e := range []*syncer.Endpoint{&old.A, &old.B} {
		if e.Remote != nil && e.Remote.Guarded && strings.EqualFold(strings.TrimSpace(e.Remote.Config.Host), strings.TrimSpace(r.Config.Host)) {
			return true
		}
	}
	return false
}

func (s *Server) handleUpdateSyncJob(w http.ResponseWriter, r *http.Request) {
	j := s.syncJob(w, r, r.PathValue("id"))
	if j == nil {
		return
	}
	if j.OwnerID != "" && j.OwnerID != s.principal(r).ID() {
		writeError(w, http.StatusConflict, "not_owner", "This job belongs to a user. Take it over to change it.")
		return
	}
	var in syncJobInput
	if !decodeJSON(w, r, &in) {
		return
	}
	if err := in.check(); err != nil {
		badRequest(w, err.Error())
		return
	}
	old, err := s.sync.Decode(j)
	if err != nil {
		storeError(w, err)
		return
	}
	for _, x := range [][2]*syncer.Endpoint{{&in.Config.A, &old.A}, {&in.Config.B, &old.B}} {
		x[0].Resolved = nil
		if x[0].Remote == nil {
			continue
		}
		in := x[0].Remote
		// The sides can have been swapped.
		err := unmaskRemote(x[0].Remote, x[1].Remote)
		if err != nil {
			other := old.A.Remote
			if x[1] == &old.A {
				other = old.B.Remote
			}
			err = unmaskRemote(x[0].Remote, other)
		}
		if err != nil {
			badRequest(w, err.Error())
			return
		}
		in.Guarded = guardedBefore(in, old)
	}
	j.Name, j.Enabled = in.Name, in.Enabled
	if err := s.sync.Encode(r.Context(), j, &in.Config); err != nil {
		badRequest(w, err.Error())
		return
	}
	if err := s.store.UpdateSyncJob(r.Context(), j); err != nil {
		storeError(w, err)
		return
	}
	s.sync.Cancel(j.ID, "Stopped: the job was changed")
	s.auditWeb(r, nil, "sync_job_changed", true, syncDetail(j.Name, &in.Config))
	s.writeSyncJob(w, r, http.StatusOK, j.ID)
}

// handleEnableSyncJob switches a job on or off.
func (s *Server) handleEnableSyncJob(w http.ResponseWriter, r *http.Request) {
	j := s.syncJob(w, r, r.PathValue("id"))
	if j == nil {
		return
	}
	var in struct {
		Enabled bool `json:"enabled"`
	}
	if !decodeJSON(w, r, &in) {
		return
	}
	c, err := s.sync.Decode(j)
	if err != nil {
		storeError(w, err)
		return
	}
	j.Enabled, j.NextRunAt = in.Enabled, nil
	if in.Enabled {
		j.NextRunAt = c.Schedule.Next(time.Now())
	}
	if err := s.store.UpdateSyncJob(r.Context(), j); err != nil {
		storeError(w, err)
		return
	}
	action := "sync_job_enabled"
	if !in.Enabled {
		action = "sync_job_disabled"
		s.sync.Cancel(j.ID, "Stopped: the job was switched off")
	}
	s.auditWeb(r, nil, action, true, j.Name)
	s.writeSyncJob(w, r, http.StatusOK, j.ID)
}

func (s *Server) handleDeleteSyncJob(w http.ResponseWriter, r *http.Request) {
	j := s.syncJob(w, r, r.PathValue("id"))
	if j == nil {
		return
	}
	if err := s.store.DeleteSyncJob(r.Context(), j.ID); err != nil {
		storeError(w, err)
		return
	}
	s.sync.Cancel(j.ID, "Stopped: the job was deleted")
	s.auditWeb(r, nil, "sync_job_deleted", true, j.Name)
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func syncError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, syncer.ErrRunning):
		writeError(w, http.StatusConflict, "busy", "This job is running already.")
	case errors.Is(err, syncer.ErrHeld):
		writeError(w, http.StatusConflict, "held", "This job is on hold.")
	case errors.Is(err, store.ErrNotFound):
		storeError(w, err)
	default:
		badRequest(w, err.Error())
	}
}

// handleRunSyncJob starts a run; with approve, the id of a blocked run, it
// may do what that run wanted to do.
func (s *Server) handleRunSyncJob(w http.ResponseWriter, r *http.Request) {
	j := s.syncJob(w, r, r.PathValue("id"))
	if j == nil {
		return
	}
	var body struct {
		Approve string `json:"approve"`
		Preview bool   `json:"preview"`
	}
	_ = decodeOptionalJSON(r, &body)
	var approve *store.SyncRun
	if body.Approve != "" {
		run, err := s.store.GetSyncRun(r.Context(), body.Approve)
		if err != nil || run.JobID != j.ID || run.Status != syncer.StatusBlocked {
			badRequest(w, "There is nothing to approve in this run.")
			return
		}
		approve = run
	}
	if err := s.sync.Start(r.Context(), j.ID, s.principal(r).Name(), body.Preview, approve); err != nil {
		syncError(w, err)
		return
	}
	switch {
	case approve != nil:
		s.auditWeb(r, nil, "sync_approved", true, j.Name)
	case !body.Preview:
		s.auditWeb(r, nil, "sync_started", true, j.Name)
	}
	s.writeSyncJob(w, r, http.StatusAccepted, j.ID)
}

func (s *Server) handleCancelSyncJob(w http.ResponseWriter, r *http.Request) {
	j := s.syncJob(w, r, r.PathValue("id"))
	if j == nil {
		return
	}
	s.sync.Cancel(j.ID, "Stopped by "+s.principal(r).Name())
	s.auditWeb(r, nil, "sync_cancelled", true, j.Name)
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (s *Server) handleTakeOverSyncJob(w http.ResponseWriter, r *http.Request) {
	j := s.syncJob(w, r, r.PathValue("id"))
	if j == nil {
		return
	}
	if err := s.sync.TakeOver(r.Context(), j.ID, s.principal(r).Name()); err != nil {
		syncError(w, err)
		return
	}
	s.auditWeb(r, nil, "sync_taken_over", true, j.Name+" (was "+j.OwnerName+")")
	s.writeSyncJob(w, r, http.StatusOK, j.ID)
}

// ---------------------------------------------------------------- reports

func (s *Server) handleListSyncRuns(w http.ResponseWriter, r *http.Request) {
	p, q := s.principal(r), r.URL.Query()
	f := store.SyncRunFilter{Owner: p.ID(), JobID: q.Get("job"), ChangesOnly: q.Get("changes") == "1", Limit: 100}
	if p.Admin {
		f.Owner = store.SyncAll
	}
	if n, err := strconv.Atoi(q.Get("limit")); err == nil && n > 0 && n <= 500 {
		f.Limit = n
	}
	runs, err := s.store.ListSyncRuns(r.Context(), f)
	if err != nil {
		storeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, runs)
}

// syncRun loads the run of a request; the job's rules apply.
func (s *Server) syncRun(w http.ResponseWriter, r *http.Request) *store.SyncRun {
	run, err := s.store.GetSyncRun(r.Context(), r.PathValue("id"))
	if p := s.principal(r); err == nil && !p.Admin && run.OwnerID != p.ID() {
		err = store.ErrNotFound
	}
	if err != nil {
		storeError(w, err)
		return nil
	}
	return run
}

func (s *Server) handleGetSyncRun(w http.ResponseWriter, r *http.Request) {
	if run := s.syncRun(w, r); run != nil {
		writeJSON(w, http.StatusOK, run)
	}
}

// handleSyncPreview returns the last preview of a job.
func (s *Server) handleSyncPreview(w http.ResponseWriter, r *http.Request) {
	j := s.syncJob(w, r, r.PathValue("id"))
	if j == nil {
		return
	}
	run, err := s.store.LastSyncPreview(r.Context(), j.ID)
	if err != nil {
		storeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, run)
}

func syncItemFilter(r *http.Request) store.SyncItemFilter {
	q := r.URL.Query()
	f := store.SyncItemFilter{Action: q.Get("action"), Query: strings.TrimSpace(q.Get("q"))}
	f.After, _ = strconv.Atoi(q.Get("after"))
	f.Limit, _ = strconv.Atoi(q.Get("limit"))
	return f
}

func (s *Server) handleSyncItems(w http.ResponseWriter, r *http.Request) {
	run := s.syncRun(w, r)
	if run == nil {
		return
	}
	items, err := s.store.ListSyncItems(r.Context(), run.ID, syncItemFilter(r))
	if err != nil {
		storeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, items)
}

func (s *Server) handleSyncExport(w http.ResponseWriter, r *http.Request) {
	run := s.syncRun(w, r)
	if run == nil {
		return
	}
	w.Header().Set("Content-Type", "text/csv; charset=utf-8")
	w.Header().Set("Content-Disposition", `attachment; filename="portwell-sync-`+run.StartedAt.Local().Format("2006-01-02-1504")+`.csv"`)
	cw := csv.NewWriter(w)
	cw.Write([]string{"time", "action", "side", "path", "bytes", "ok", "reason", "detail"})
	f := syncItemFilter(r)
	f.After, f.Limit = 0, 1000
	for {
		items, err := s.store.ListSyncItems(r.Context(), run.ID, f)
		if err != nil {
			s.log.Warn("sync export stopped", "err", err)
			break
		}
		for _, i := range items {
			cw.Write([]string{i.At.UTC().Format(time.RFC3339), i.Action, i.Side, csvSafe(i.Path), strconv.FormatInt(i.Size, 10), strconv.FormatBool(i.OK), i.Reason, csvSafe(i.Detail)})
			f.After = i.Seq
		}
		if len(items) < f.Limit || cw.Error() != nil {
			break
		}
	}
	cw.Flush()
}

// ---------------------------------------------------------------- conflicts

func (s *Server) handleSyncConflicts(w http.ResponseWriter, r *http.Request) {
	j := s.syncJob(w, r, r.PathValue("id"))
	if j == nil {
		return
	}
	list, err := s.store.ListSyncConflicts(r.Context(), j.ID)
	if err != nil {
		storeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, list)
}

func (s *Server) handleResolveSync(w http.ResponseWriter, r *http.Request) {
	j := s.syncJob(w, r, r.PathValue("id"))
	if j == nil {
		return
	}
	var in struct {
		Keys   []string `json:"keys"`
		Choice string   `json:"choice"` // a, b or both
	}
	if !decodeJSON(w, r, &in) {
		return
	}
	if in.Choice != "a" && in.Choice != "b" && in.Choice != "both" {
		badRequest(w, "Choose which version to keep.")
		return
	}
	if err := s.sync.MayResolve(r.Context(), j, in.Keys, in.Choice); err != nil {
		badRequest(w, err.Error())
		return
	}
	for _, k := range in.Keys {
		if err := s.store.ResolveSyncConflict(r.Context(), j.ID, k, in.Choice); err != nil && !errors.Is(err, store.ErrNotFound) {
			storeError(w, err)
			return
		}
	}
	s.auditWeb(r, nil, "sync_resolved", true, j.Name+": "+strconv.Itoa(len(in.Keys))+" ("+in.Choice+")")
	// The next run carries it out; do that now when possible.
	if err := s.sync.Start(r.Context(), j.ID, s.principal(r).Name(), false, nil); err != nil && !errors.Is(err, syncer.ErrRunning) {
		syncError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

// ---------------------------------------------------------------- remotes

// remoteLimits slows down people who try out many servers.
type remoteLimits struct {
	mu sync.Mutex
	m  map[string]*rate.Limiter
}

func (l *remoteLimits) allow(id string) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.m == nil || len(l.m) > 10000 {
		l.m = map[string]*rate.Limiter{}
	}
	x := l.m[id]
	if x == nil {
		x = rate.NewLimiter(rate.Every(3*time.Second), 15)
		l.m[id] = x
	}
	return x.Allow()
}

// handleBrowseRemote connects to a server that is being entered in a job
// and lists its folders.
func (s *Server) handleBrowseRemote(w http.ResponseWriter, r *http.Request) {
	var in struct {
		JobID  string         `json:"jobId"`
		Side   string         `json:"side"`
		Remote *syncer.Remote `json:"remote"`
		Path   string         `json:"path"`
	}
	if !decodeJSON(w, r, &in) {
		return
	}
	if in.Remote == nil {
		badRequest(w, "Enter the details of the server.")
		return
	}
	p := s.principal(r)
	guarded := !p.Admin
	var old *syncer.Remote
	var jobConfig *syncer.Config
	if in.JobID != "" {
		j := s.syncJob(w, r, in.JobID)
		if j == nil {
			return
		}
		if j.OwnerID != "" && j.OwnerID != p.ID() {
			badRequest(w, "This job belongs to a user.")
			return
		}
		guarded = guarded || j.OwnerID != ""
		c, err := s.sync.Decode(j)
		if err != nil {
			storeError(w, err)
			return
		}
		jobConfig = c
		if old = c.A.Remote; in.Side == "b" {
			old = c.B.Remote
		}
	}
	if err := unmaskRemote(in.Remote, old); err != nil {
		badRequest(w, err.Error())
		return
	}
	in.Remote.Guarded = jobConfig != nil && guardedBefore(in.Remote, jobConfig)
	if guarded && !s.remotes.allow(p.ID()) {
		writeError(w, http.StatusTooManyRequests, "slow_down", "Too many attempts. Wait a moment and try again.")
		return
	}
	dirs, err := s.sync.Browse(r.Context(), in.Remote, in.Path, guarded)
	var key *vfs.HostKeyError
	if errors.As(err, &key) {
		// The person has to compare the fingerprint before anything is sent.
		writeJSON(w, http.StatusConflict, map[string]any{"error": "host_key", "message": key.Error(), "hostKey": key.Got, "changed": key.Want != ""})
		return
	}
	if err != nil {
		writeError(w, http.StatusBadGateway, "remote_failed", err.Error())
		return
	}
	writeJSON(w, http.StatusOK, dirs)
}

// ---------------------------------------------------------------- settings

func (s *Server) handleGetSyncSettings(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, s.sync.Settings(r.Context()))
}

func (s *Server) handlePutSyncSettings(w http.ResponseWriter, r *http.Request) {
	in := s.sync.Settings(r.Context())
	if !decodeJSON(w, r, &in) {
		return
	}
	if err := s.sync.SaveSettings(r.Context(), &in); err != nil {
		badRequest(w, err.Error())
		return
	}
	s.auditWeb(r, nil, "sync_settings_changed", true, in.Access)
	writeJSON(w, http.StatusOK, in)
}

type digestView struct {
	syncer.Digest
	Email string `json:"email"`
	Mail  bool   `json:"mail"` // the mail server is set up
}

func (s *Server) handleGetSyncDigest(w http.ResponseWriter, r *http.Request) {
	u := s.principal(r).User
	if u == nil {
		writeJSON(w, http.StatusOK, nil) // signed in with the admin token
		return
	}
	d, err := s.sync.Digest(r.Context(), u.ID)
	if err != nil {
		storeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, digestView{Digest: d, Email: u.Email, Mail: s.mail.Enabled(r.Context())})
}

func (s *Server) handlePutSyncDigest(w http.ResponseWriter, r *http.Request) {
	p := s.principal(r)
	if p.User == nil {
		badRequest(w, "Sign in with your own account to get status mails.")
		return
	}
	var d syncer.Digest
	if !decodeJSON(w, r, &d) {
		return
	}
	d.All = d.All && p.Admin
	if d.Every != "off" && !strings.Contains(p.User.Email, "@") {
		badRequest(w, "Your account has no e-mail address.")
		return
	}
	if err := s.sync.SaveDigest(r.Context(), p.User.ID, &d); err != nil {
		badRequest(w, err.Error())
		return
	}
	s.handleGetSyncDigest(w, r)
}
