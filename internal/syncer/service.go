package syncer

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"path"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/rhisijmuiden/portwell/internal/audit"
	pmail "github.com/rhisijmuiden/portwell/internal/mail"
	"github.com/rhisijmuiden/portwell/internal/safety"
	"github.com/rhisijmuiden/portwell/internal/store"
	"github.com/rhisijmuiden/portwell/internal/vfs"
)

// Options are the components the service uses.
type Options struct {
	Store   *store.Store
	VFS     *vfs.Manager
	Safety  *safety.Service
	Audit   *audit.Log
	Mail    *pmail.Service
	Log     *slog.Logger
	BaseURL func() string
	// Settle is how long a file must be left alone before it is copied.
	Settle time.Duration
	// Throttle returns what holds up the transfers of a user (nil = none).
	Throttle func(userID string) func(in, out int)
	// Recheck is how often the rights of a user are checked during a run.
	Recheck time.Duration
	// Tick is how often the schedule is checked.
	Tick time.Duration
}

// Limits on runs at the same time.
const (
	maxServerRuns = 3
	maxUserRuns   = 3
	userDeadline  = 12 * time.Hour
	userTurn      = 2 * time.Hour // a user's run makes room for others after this
	userListing   = 100_000       // items in one folder on a user's own server
	minUserLog    = 30            // days the reports of users are kept
	maxUserLog    = 365
	userSkipDays  = 7 // days the lines about skipped items are kept
)

// Errors for the API.
var (
	ErrRunning = errors.New("this job is running already")
	ErrHeld    = errors.New("this job is on hold because the account of its owner cannot be used")
)

// Service runs the sync jobs.
type Service struct {
	o Options

	mu      sync.Mutex
	active  map[string]*activeRun // by job
	pending []request
	taken   map[string]request // taken from pending, about to run or to wait again
	closing bool
	wg      sync.WaitGroup
	kicks   sync.Mutex // one kick at a time
	owners  sync.Mutex // one check of the owners at a time
}

type request struct {
	jobID    string
	origin   string // auto, retry, manual, approved
	username string
	preview  bool
	server   bool // a job of the server, these go first
	approval *Approval
}

type activeRun struct {
	job     *store.SyncJob
	run     *store.SyncRun
	preview bool
	started time.Time
	places  []place
	runner  *Runner
	cancel  context.CancelFunc
	why     string // reason of a cancellation by Portwell itself
	again   bool   // made room for another run, comes back after it
}

// place is a folder on a system; id is the same for every way Portwell
// knows to reach that system.
type place struct{ id, path string }

func placeOf(typ string, c vfs.BackendConfig, p string) place {
	id, root := vfs.Identity(typ, c)
	return place{id, path.Join("/", root, p)}
}

func overlap(a, b []place) bool {
	for _, x := range a {
		for _, y := range b {
			if x.id == y.id && nested(x.path, y.path) {
				return true
			}
		}
	}
	return false
}

// New creates the service.
func New(o Options) *Service {
	if o.BaseURL == nil {
		o.BaseURL = func() string { return "" }
	}
	if o.Tick <= 0 {
		o.Tick = 15 * time.Second
	}
	if o.Recheck <= 0 {
		o.Recheck = 5 * time.Minute
	}
	return &Service{o: o, active: map[string]*activeRun{}, taken: map[string]request{}}
}

// ---------------------------------------------------------------- jobs

// Decode opens the configuration of a job, secrets included.
func (s *Service) Decode(j *store.SyncJob) (*Config, error) {
	var c Config
	if err := json.Unmarshal([]byte(j.Config), &c); err != nil {
		return nil, fmt.Errorf("sync job %s: %w", j.Name, err)
	}
	for _, e := range []*Endpoint{&c.A, &c.B} {
		if e.Remote != nil {
			raw, _ := json.Marshal(e.Remote.Config)
			open, err := s.o.VFS.DecodeConfig(&store.Backend{Name: e.Remote.Config.Host, Config: string(raw)})
			if err != nil {
				return nil, err
			}
			e.Remote.Config = open
		}
	}
	c.Normalize()
	return &c, nil
}

func (s *Service) seal(c Config) (string, error) {
	for _, e := range []*Endpoint{&c.A, &c.B} {
		if e.Remote != nil {
			r := *e.Remote
			r.Config = remoteConfig(r.Config)
			if err := json.Unmarshal([]byte(s.o.VFS.EncodeConfig(r.Config)), &r.Config); err != nil {
				return "", err
			}
			e.Remote = &r
		}
	}
	b, err := json.Marshal(c)
	return string(b), err
}

// Encode validates a configuration, stores it in the job and plans the next
// run. For a user's job it also checks what the user may do.
func (s *Service) Encode(ctx context.Context, j *store.SyncJob, c *Config) error {
	if err := c.Validate(); err != nil {
		return err
	}
	var owner *store.User
	if j.OwnerID != "" {
		u, err := s.o.Store.GetUser(ctx, j.OwnerID)
		if err != nil {
			return err
		}
		owner = u
		set := s.Settings(ctx)
		if c.Schedule.Mode == ScheduleMinutes && c.Schedule.Every < set.MinMinutes {
			return fmt.Errorf("jobs can run at most every %d minutes", set.MinMinutes)
		}
		if c.LogDays < minUserLog || c.LogDays > maxUserLog {
			return fmt.Errorf("keep the reports between %d and %d days", minUserLog, maxUserLog)
		}
		// What a user's job deletes or replaces can always come back, and
		// its mail goes to that user only.
		c.Recoverable = true
		c.Notify.Emails = []string{}
	}
	ends, places, err := s.resolve(ctx, c, owner)
	if err != nil {
		return err
	}
	for _, e := range ends {
		e.close()
	}
	if overlap(places[:1], places[1:]) {
		return errors.New("choose two separate folders: these are the same, or one is inside the other")
	}
	if j.Config, err = s.seal(*c); err != nil {
		return err
	}
	j.NextRunAt = nil
	if j.Enabled {
		j.NextRunAt = c.Schedule.Next(time.Now())
	}
	return nil
}

// end is a side that is ready to use, but not connected yet.
type end struct {
	End
	place place
	open  func(context.Context) error // connects to a remote
	conns int                         // connections the system allows, 0 = plenty
	close func()
	bin   *remoteBin
}

// resolve finds both folders of a job and checks, for a user's job, that
// the user has the rights the job needs right now.
func (s *Service) resolve(ctx context.Context, c *Config, owner *store.User) (ends [2]*end, places []place, err error) {
	var view *vfs.UserFs
	if owner != nil {
		if view, err = s.o.VFS.View(ctx, owner); err != nil {
			return ends, nil, err
		}
	}
	for _, side := range []Side{A, B} {
		e := c.end(side)
		var x *end
		switch e.Kind {
		case KindRemote:
			x, err = s.remoteEnd(ctx, e, c, owner)
		case KindShare:
			if owner == nil {
				return ends, nil, errors.New("this folder belongs to a user, choose a folder on the storage")
			}
			x, err = s.shareEnd(ctx, view, owner, e, c, side)
		case KindStorage:
			if owner != nil {
				return ends, nil, errors.New("choose a folder you have access to")
			}
			x, err = s.storageEnd(ctx, e.BackendID, e.Path, nil, nil, "", c)
		}
		if err != nil {
			return ends, nil, err
		}
		ends[side] = x
		places = append(places, x.place)
	}
	if owner != nil && c.A.Kind == KindRemote && c.B.Kind == KindRemote {
		return ends, nil, errors.New("one of the two folders must be a folder in Portwell")
	}
	return ends, places, nil
}

func (s *Service) storageEnd(ctx context.Context, backendID, p string, user *store.User, m *vfs.Mount, rel string, c *Config) (*end, error) {
	b, err := s.o.Store.GetBackend(ctx, backendID)
	if errors.Is(err, store.ErrNotFound) {
		return nil, errors.New("the storage of this folder no longer exists")
	}
	if err != nil {
		return nil, err
	}
	p = vfs.Clean(p)
	if vfs.IsReserved(p) {
		return nil, errors.New("this folder is used by Portwell itself")
	}
	cfg, err := s.o.VFS.DecodeConfig(b)
	if err != nil {
		return nil, err
	}
	fsys := vfs.Sub(s.o.VFS.Storage(backendID), p)
	x := &end{close: func() {}, place: placeOf(b.Type, cfg, p)}
	x.FS, x.Name = fsys, b.Name+": "+p
	if m == nil {
		// A folder id without a quota: the quota of a share this folder is
		// in is counted again after the run.
		m = &vfs.Mount{Name: b.Name, ShareID: vfs.FolderSharePrefix + "sync", BackendID: backendID, Root: p, Fs: fsys}
	} else {
		x.Name = path.Join("/", m.Name, rel)
	}
	x.conns = conns(b.Type, cfg)
	st := &stored{svc: s.o.Safety, t: vfs.Target{User: user, Mount: m, Path: vfs.Clean(rel)}}
	x.Policy = st
	if c.Recoverable {
		x.Keep = st
	}
	x.open = func(ctx context.Context) error {
		be, err := s.o.VFS.Backend(ctx, backendID)
		if err != nil {
			return err
		}
		x.Traits = vfs.TraitsOf(be)
		return nil
	}
	return x, nil
}

func (s *Service) shareEnd(ctx context.Context, view *vfs.UserFs, u *store.User, e *Endpoint, c *Config, side Side) (*end, error) {
	t, ok := view.Target(e.Path)
	if !ok {
		return nil, fmt.Errorf("%s: you do not have access to this folder", e.Path)
	}
	need := []struct {
		p    vfs.Perm
		name string
	}{{vfs.PermList, "view"}, {vfs.PermDownload, "download"}}
	if side == B || c.Mode == ModeTwoWay {
		need = append(need, []struct {
			p    vfs.Perm
			name string
		}{{vfs.PermUpload, "upload"}, {vfs.PermMkdir, "create folders"}, {vfs.PermOverwrite, "replace files"}}...)
		if (c.Mode == ModeTwoWay && c.carries(side)) || c.Mode == ModeMirror {
			need = append(need, struct {
				p    vfs.Perm
				name string
			}{vfs.PermDelete, "delete"})
		}
	}
	noDelete := !t.Mount.Perm.Has(vfs.PermDelete)
	for _, n := range need {
		if !t.Mount.Perm.Has(n.p) {
			return nil, fmt.Errorf("%s: this job needs the right to %s in this folder", e.Path, n.name)
		}
	}
	e.Resolved = &Location{BackendID: t.Mount.BackendID, Path: t.BackendPath()}
	x, err := s.storageEnd(ctx, t.Mount.BackendID, t.BackendPath(), u, t.Mount, t.Path, c)
	if err != nil {
		return nil, err
	}
	x.NoDelete = noDelete
	if s.o.Throttle != nil {
		x.Throttle = s.o.Throttle(u.ID)
	}
	return x, nil
}

func (s *Service) remoteEnd(ctx context.Context, e *Endpoint, c *Config, owner *store.User) (*end, error) {
	cfg := e.Remote.Config
	set := s.Settings(ctx)
	if owner != nil {
		if !set.Remotes {
			return nil, errors.New("servers of your own are not allowed in sync jobs")
		}
		e.Remote.Guarded = true
	}
	cfg = remoteConfig(cfg)
	if e.Remote.Guarded {
		guardRemote(&cfg, set)
	}
	x := &end{close: func() {}, place: placeOf(e.Remote.Type, cfg, e.Path)}
	x.Name, x.conns = cfg.Host+": "+e.Path, conns(e.Remote.Type, cfg)
	x.open = func(ctx context.Context) error {
		b, err := s.openRemote(ctx, e.Remote.Type, cfg)
		if err != nil {
			return err
		}
		x.close = func() { go b.Close() }
		x.FS, x.Traits = vfs.Sub(b, e.Path), vfs.TraitsOf(b)
		if c.Recoverable {
			x.bin = &remoteBin{fs: x.FS, now: time.Now}
			x.Keep = x.bin
		}
		return nil
	}
	return x, nil
}

// guardRemote applies the rules for a server that a user entered.
func guardRemote(cfg *vfs.BackendConfig, set Settings) {
	cfg.DialControl = dialControl(set.Networks)
	cfg.MaxListing = userListing
}

// remoteConfig keeps the fields a remote server uses.
func remoteConfig(c vfs.BackendConfig) vfs.BackendConfig {
	out := vfs.BackendConfig{
		Host: strings.TrimSpace(c.Host), Port: c.Port, Username: c.Username, Password: c.Password,
		TLS: c.TLS, SkipTLSVerify: c.SkipTLSVerify, MaxConnections: c.MaxConnections,
		PrivateKey: c.PrivateKey, KeyPassphrase: c.KeyPassphrase, HostKey: c.HostKey,
	}
	if out.MaxConnections <= 0 || out.MaxConnections > 8 {
		out.MaxConnections = 5
	}
	return out
}

// conns returns how many files can be open at the same time.
func conns(typ string, c vfs.BackendConfig) int {
	if typ != vfs.TypeFTP {
		return 0
	}
	if c.MaxConnections <= 0 {
		return 8
	}
	return c.MaxConnections
}

const defaultWorkers = 4

// pruneTime is how long clearing the recycle bin of a server may take.
const pruneTime = 10 * time.Minute

// workers returns how many files to copy at the same time. A copy between
// two folders of one FTP connection pool needs two connections.
func workers(ends [2]*end, places []place) (int, error) {
	n, need := defaultWorkers, 1
	if places[A].id == places[B].id {
		need = 2
	}
	for _, e := range ends {
		if e.conns == 0 {
			continue
		}
		if e.conns < need {
			return 0, fmt.Errorf("%s: allow at least %d connections to this server", e.Name, need)
		}
		n = min(n, e.conns/need)
	}
	return n, nil
}

const connectTimeout = time.Minute

var (
	errSignIn  = errors.New("the server refused the user name, password or key")
	errConnect = errors.New("no connection with this server. Check the address, the port and the kind of server")
)

// openRemote connects to a server from a job. For a server that a user
// entered the details of a failure stay in the log of Portwell: they would
// tell which addresses and ports can be reached from this server.
func (s *Service) openRemote(ctx context.Context, typ string, c vfs.BackendConfig) (vfs.Backend, error) {
	b, err := openTimeout(ctx, typ, c)
	var key *vfs.HostKeyError
	if err == nil || c.DialControl == nil || errors.Is(err, errInternal) || errors.As(err, &key) {
		return b, err
	}
	s.o.Log.Info("a server of a user could not be reached", "host", c.Host, "port", c.Port, "err", err)
	if vfs.IsSignInError(err) {
		return nil, errSignIn
	}
	return nil, errConnect
}

func openTimeout(ctx context.Context, typ string, c vfs.BackendConfig) (vfs.Backend, error) {
	type opened struct {
		b   vfs.Backend
		err error
	}
	ch := make(chan opened, 1)
	go func() {
		var o opened
		o.err = safely(func() (err error) { o.b, err = vfs.Open(typ, c); return err })
		ch <- o
	}()
	ctx, cancel := context.WithTimeout(ctx, connectTimeout)
	defer cancel()
	select {
	case o := <-ch:
		if o.err != nil && errors.Is(o.err, errInternal) {
			return nil, errInternal
		}
		return o.b, o.err
	case <-ctx.Done():
		go func() {
			if o := <-ch; o.b != nil {
				o.b.Close()
			}
		}()
		return nil, errors.New("no answer from this server")
	}
}

func stateKey(places []place) string {
	h := sha256.New()
	for _, p := range places {
		fmt.Fprintf(h, "%s\x00%s\x00", p.id, p.path)
	}
	return hex.EncodeToString(h.Sum(nil))
}

// stored applies Portwell's file protection to a side on its own storage.
type stored struct {
	svc *safety.Service
	t   vfs.Target
}

func (s *stored) at(p string) vfs.Target {
	t := s.t
	t.Path = path.Join("/", s.t.Path, p)
	return t
}

func (s *stored) Recycle(p string) error                    { return s.svc.Recycle(s.at(p)) }
func (s *stored) Preserve(p string) (*vfs.Preserved, error) { return s.svc.KeepVersion(s.at(p)) }
func (s *stored) Allowance() int64                          { return s.svc.Allowance(s.t) }
func (s *stored) Written(p string, n int64) error           { return s.svc.Written(s.at(p), n) }
func (s *stored) Removed()                                  { s.svc.Removed(s.t) }
func (s *stored) Own(p string) {
	if s.t.User != nil {
		vfs.Own(s.t.Mount, s.at(p).Path, s.t.User)
	}
}

// ---------------------------------------------------------------- remotes

// Entry of a folder on a remote server.
type RemoteDir struct {
	Name string `json:"name"`
}

// Browse lists the folders in dir on a server that was entered in a job.
// guarded applies the rules for users; they also apply to a server that a
// user entered earlier.
func (s *Service) Browse(ctx context.Context, r *Remote, dir string, guarded bool) ([]RemoteDir, error) {
	if !contains(RemoteTypes(), r.Type) {
		return nil, errors.New("choose the type of server")
	}
	cfg := remoteConfig(r.Config)
	if strings.ContainsFunc(cfg.Host+cfg.Username+cfg.Password+dir, isControl) {
		return nil, errors.New("the details contain characters that are not allowed")
	}
	set := s.Settings(ctx)
	if guarded && !set.Remotes {
		return nil, errors.New("servers of your own are not allowed in sync jobs")
	}
	if guarded || r.Guarded {
		guardRemote(&cfg, set)
	}
	b, err := s.openRemote(ctx, r.Type, cfg)
	if err != nil {
		return nil, err
	}
	defer func() { go b.Close() }()
	type listed struct {
		fis []fs.FileInfo
		err error
	}
	ch := make(chan listed, 1)
	go func() {
		var l listed
		l.err = safely(func() (err error) { l.fis, err = vfs.ReadDir(b, vfs.Clean(dir)); return err })
		ch <- l
	}()
	ctx, cancel := context.WithTimeout(ctx, connectTimeout)
	defer cancel()
	select {
	case l := <-ch:
		if l.err != nil {
			return nil, l.err
		}
		out := []RemoteDir{}
		for _, fi := range l.fis {
			if fi.IsDir() && !badName(fi.Name()) && !strings.EqualFold(fi.Name(), reservedName) {
				out = append(out, RemoteDir{fi.Name()})
			}
		}
		return out, nil
	case <-ctx.Done():
		return nil, errors.New("no answer from this server")
	}
}

// ---------------------------------------------------------------- schedule

// Run checks the schedule until ctx ends, and waits for running jobs to
// stop.
func (s *Service) Run(ctx context.Context) {
	if err := s.o.Store.FailRunningSyncs(ctx); err != nil {
		s.o.Log.Error("sync runs could not be cleaned up", "err", err)
	}
	tick := time.NewTicker(s.o.Tick)
	defer tick.Stop()
	var pruned time.Time
	for {
		s.CheckOwners(ctx)
		s.due(ctx)
		s.sendDigests(ctx)
		if time.Since(pruned) > time.Hour {
			pruned = time.Now()
			s.prune(ctx)
		}
		select {
		case <-ctx.Done():
			s.shutdown()
			return
		case <-tick.C:
		}
	}
}

func (s *Service) shutdown() {
	s.mu.Lock()
	s.closing, s.pending = true, nil
	for _, a := range s.active {
		a.why = "Portwell stopped"
		a.cancel()
	}
	s.mu.Unlock()
	done := make(chan struct{})
	go func() { s.wg.Wait(); close(done) }()
	select {
	case <-done:
	case <-time.After(10 * time.Second):
	}
}

// due queues the jobs whose time has come.
func (s *Service) due(ctx context.Context) {
	jobs, err := s.o.Store.ListSyncJobs(ctx, store.SyncAll)
	if err != nil {
		if ctx.Err() == nil {
			s.o.Log.Error("reading sync jobs failed", "err", err)
		}
		return
	}
	now := time.Now()
	for _, j := range jobs {
		if !j.Enabled || j.Held || j.NextRunAt == nil || j.NextRunAt.After(now) {
			continue
		}
		origin := "auto"
		if j.Failures > 0 {
			if c, err := s.Decode(j); err == nil && j.Failures <= c.Retries {
				origin = "retry"
			}
		}
		s.queue(request{jobID: j.ID, origin: origin, server: j.OwnerID == ""})
	}
	s.kick(ctx)
}

// queue adds a request, unless the job is running or waiting already.
func (s *Service) queue(r request) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.active[r.jobID] != nil || s.closing {
		return false
	}
	if t, ok := s.taken[r.jobID]; ok && (t.origin == r.origin && t.preview == r.preview || r.origin == "auto" || r.origin == "retry") {
		return true
	}
	for i, p := range s.pending {
		if p.jobID == r.jobID {
			if r.origin != "auto" && r.origin != "retry" {
				s.pending[i] = r // a person comes first
			}
			return true
		}
	}
	s.pending = append(s.pending, r)
	return true
}

// Start runs (or previews) a job now, or as soon as there is room.
// approve is a blocked run whose deletions and replacements are accepted.
func (s *Service) Start(ctx context.Context, jobID, username string, preview bool, approve *store.SyncRun) error {
	j, err := s.o.Store.GetSyncJob(ctx, jobID)
	if err != nil {
		return err
	}
	if j.Held {
		return ErrHeld
	}
	r := request{jobID: jobID, origin: "manual", username: username, preview: preview, server: j.OwnerID == ""}
	if approve != nil {
		var res Result
		if approve.JobID != jobID || json.Unmarshal(approve.Summary, &res) != nil {
			return store.ErrNotFound
		}
		r.origin, r.approval = "approved", &Approval{Deletes: res.Planned.Deletes, Replaces: res.Planned.Updates}
	}
	if !s.queue(r) {
		return ErrRunning
	}
	s.kick(context.WithoutCancel(ctx)) // the run outlives the request
	return nil
}

// kick starts the waiting jobs there is room for.
func (s *Service) kick(ctx context.Context) {
	s.kicks.Lock()
	defer s.kicks.Unlock()
	s.mu.Lock()
	list := s.pending
	s.pending = nil
	for _, r := range list {
		s.taken[r.jobID] = r
	}
	s.mu.Unlock()
	slices.SortStableFunc(list, func(a, b request) int {
		switch {
		case a.server == b.server:
			return 0
		case a.server:
			return -1
		}
		return 1
	})
	var wait []request
	for _, r := range list {
		if started := s.start(ctx, r); !started {
			wait = append(wait, r)
		}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	taken := s.taken
	s.taken = map[string]request{}
	if s.closing {
		return
	}
	for _, r := range wait {
		_, wanted := taken[r.jobID] // Cancel takes it out
		dup := !wanted || s.active[r.jobID] != nil
		for _, p := range s.pending {
			dup = dup || p.jobID == r.jobID
		}
		if !dup {
			s.pending = append(s.pending, r)
		}
	}
}

// start begins a run in the background. It returns false when the job has
// to wait for others.
func (s *Service) start(ctx context.Context, r request) bool {
	j, err := s.o.Store.GetSyncJob(ctx, r.jobID)
	if err != nil || j.Held {
		return true // deleted or put on hold in the meantime
	}
	if !j.Enabled && (r.origin == "auto" || r.origin == "retry") {
		return true // switched off in the meantime
	}
	var owner *store.User
	c, err := s.Decode(j)
	if err == nil && j.OwnerID != "" {
		if owner, err = s.o.Store.GetUser(ctx, j.OwnerID); err != nil || !s.Allowed(ctx, owner) {
			return true // CheckOwners puts it on hold
		}
	}
	var ends [2]*end
	var places []place
	if err == nil {
		ends, places, err = s.resolve(ctx, c, owner)
	}

	s.mu.Lock()
	if s.closing {
		s.mu.Unlock()
		return true
	}
	if _, wanted := s.taken[j.ID]; !wanted {
		s.mu.Unlock()
		return true // cancelled in the meantime
	}
	servers, users := 0, 0
	var inWay []*activeRun // runs of users that a job of the server can stop
	for _, a := range s.active {
		if a.job.ID == j.ID || overlap(a.places, places) || (j.OwnerID != "" && a.job.OwnerID == j.OwnerID) {
			if j.OwnerID != "" || a.job.OwnerID == "" || a.job.ID == j.ID {
				s.mu.Unlock()
				return false
			}
			inWay = append(inWay, a)
		}
		if a.job.OwnerID == "" {
			servers++
		} else {
			users++
		}
	}
	if (j.OwnerID == "" && servers >= maxServerRuns) || (j.OwnerID != "" && users >= maxUserRuns) {
		if j.OwnerID != "" {
			for _, a := range s.active {
				if a.job.OwnerID != "" && time.Since(a.started) > userTurn {
					a.yield("Stopped to give others a turn. This job continues after them")
					break
				}
			}
		}
		s.mu.Unlock()
		return false
	}
	if len(inWay) > 0 {
		for _, a := range inWay {
			a.yield("Stopped: a job of the server needs this folder. This job continues after it")
		}
		s.mu.Unlock()
		return false
	}
	rctx, cancel := context.WithCancel(context.Background())
	if owner != nil {
		rctx, cancel = context.WithTimeout(context.Background(), userDeadline)
	}
	run := &store.SyncRun{JobID: j.ID, OwnerID: j.OwnerID, JobName: j.Name, Kind: "run", Origin: r.origin, Username: r.username, Status: StatusRunning}
	if r.preview {
		run.Kind = "preview"
	}
	a := &activeRun{job: j, run: run, preview: r.preview, started: time.Now(), places: places, cancel: cancel}
	s.active[j.ID] = a
	s.wg.Add(1)
	s.mu.Unlock()

	forget := func() {
		cancel()
		s.mu.Lock()
		delete(s.active, j.ID)
		s.mu.Unlock()
		s.wg.Done()
	}
	// The job can have been changed, deleted or put on hold just before the
	// run was in the list, where Cancel looks.
	switch now, gerr := s.o.Store.GetSyncJob(ctx, j.ID); {
	case gerr != nil || now.Held || now.OwnerID != j.OwnerID:
		forget()
		return true
	case !now.UpdatedAt.Equal(j.UpdatedAt):
		forget()
		return false
	}
	if cerr := s.o.Store.CreateSyncRun(ctx, run); cerr != nil {
		s.o.Log.Error("sync run could not start", "job", j.Name, "err", cerr)
		forget()
		return true
	}
	if !r.preview {
		now := time.Now()
		_ = s.o.Store.SetSyncJobRun(ctx, j.ID, &now, s.next(j, c, now), j.Failures)
	}
	go func() {
		defer s.wg.Done()
		defer cancel()
		if owner != nil && err == nil {
			go s.recheck(rctx, j, places)
		}
		s.execute(rctx, a, r, c, owner, ends, places, err)
		s.mu.Lock()
		delete(s.active, j.ID)
		closing, again := s.closing, a.again
		s.mu.Unlock()
		if again {
			s.queue(r)
		}
		if !closing {
			s.kick(context.Background())
		}
	}()
	return true
}

// yield stops a user's run that has to make room; mu is held.
func (a *activeRun) yield(why string) {
	if a.why == "" {
		a.why, a.again = why, true
		a.cancel()
	}
}

// recheck stops a user's run when the rights it started with are gone.
func (s *Service) recheck(ctx context.Context, j *store.SyncJob, places []place) {
	tick := time.NewTicker(s.o.Recheck)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		}
		if why := s.revoked(ctx, j, places); why != "" && ctx.Err() == nil {
			s.Cancel(j.ID, "Stopped: "+why)
			return
		}
	}
}

func (s *Service) revoked(ctx context.Context, j *store.SyncJob, places []place) string {
	owner, err := s.o.Store.GetUser(ctx, j.OwnerID)
	if err != nil && !errors.Is(err, store.ErrNotFound) {
		return ""
	}
	if err != nil || !s.Allowed(ctx, owner) {
		return "the account of the owner cannot be used any more"
	}
	c, err := s.Decode(j)
	if err != nil {
		return ""
	}
	_, now, err := s.resolve(ctx, c, owner)
	switch {
	case err != nil:
		return err.Error()
	case !slices.Equal(now, places):
		return "a folder of this job is somewhere else now"
	}
	return ""
}

func (s *Service) next(j *store.SyncJob, c *Config, t time.Time) *time.Time {
	if !j.Enabled || c == nil {
		return nil
	}
	return c.Schedule.Next(t)
}

// execute does a run and records how it went.
func (s *Service) execute(ctx context.Context, a *activeRun, r request, c *Config, owner *store.User, ends [2]*end, places []place, err error) {
	bg := context.Background()
	var res Result
	if err == nil {
		res, err = s.do(ctx, a, r, c, owner, ends, places)
	}
	if err != nil {
		res.Status, res.Error = StatusFailed, err.Error()
	}
	s.mu.Lock()
	why := a.why
	s.mu.Unlock()
	switch {
	case why != "":
		res.Status, res.Error = StatusCancelled, why
	case errors.Is(ctx.Err(), context.DeadlineExceeded):
		res.Status, res.Error = StatusFailed, "stopped: this run took too long. The next run continues where it stopped"
	}
	prev := s.lastStatus(bg, a.job.ID, a.run.ID)
	a.run.Status, a.run.Error, a.run.Changes = res.Status, res.Error, res.Changes()
	a.run.Bytes = res.Done.Bytes[A] + res.Done.Bytes[B]
	a.run.Summary, _ = json.Marshal(res)
	if err := s.o.Store.FinishSyncRun(bg, a.run); err != nil {
		s.o.Log.Error("sync run could not be saved", "job", a.job.Name, "err", err)
	}
	if a.preview {
		return
	}
	if s.o.Safety != nil && owner == nil && res.Changes() > 0 {
		s.o.Safety.RecountSoon()
	}
	s.audited(a, c, res)
	s.settle(bg, a, c, owner, res, prev)
}

// lastStatus returns how the run before this one ended.
func (s *Service) lastStatus(ctx context.Context, jobID, runID string) string {
	runs, err := s.o.Store.ListSyncRuns(ctx, store.SyncRunFilter{Owner: store.SyncAll, JobID: jobID, Limit: 2})
	if err != nil {
		return ""
	}
	for _, r := range runs {
		if r.ID != runID {
			return r.Status
		}
	}
	return ""
}

// do connects to both sides and runs the engine.
func (s *Service) do(ctx context.Context, a *activeRun, r request, c *Config, owner *store.User, ends [2]*end, places []place) (Result, error) {
	bg := context.Background()
	j := a.job
	for _, e := range ends {
		if err := e.open(ctx); err != nil {
			return Result{}, fmt.Errorf("%s: %w", e.Name, err)
		}
		defer func() { e.close() }()
	}
	if owner != nil && !a.preview && s.moved(j, c) {
		// Remember where the folders are, for an administrator who takes
		// the job over later.
		if sealed, err := s.seal(*c); err == nil {
			_ = s.o.Store.SetSyncJobConfig(bg, j.ID, j.Config, sealed)
		}
	}
	key := stateKey(places)
	if key != j.StateKey && !a.preview {
		// Another folder than last time: nothing it lacks was deleted.
		if err := s.o.Store.ResetSyncState(bg, j.ID, key); err != nil {
			return Result{}, err
		}
	}
	state := map[string]*State{}
	choices := map[string]string{}
	found := map[string]time.Time{}
	if key == j.StateKey {
		raw, err := s.o.Store.LoadSyncState(bg, j.ID)
		if err != nil {
			return Result{}, err
		}
		for k, v := range raw {
			var st State
			if err := json.Unmarshal([]byte(v), &st); err != nil {
				return Result{}, fmt.Errorf("the memory of this job is damaged: %w", err)
			}
			state[k] = &st
		}
		open, err := s.o.Store.ListSyncConflicts(bg, j.ID)
		if err != nil {
			return Result{}, err
		}
		for _, o := range open {
			found[o.Key] = o.FoundAt
			if o.Resolution != "" {
				choices[o.Key] = o.Resolution
			}
		}
	}
	n, err := workers(ends, places)
	if err != nil {
		return Result{}, err
	}
	seq := 0
	var logMu sync.Mutex
	most, lines := 0, 0
	if owner != nil {
		most, lines = maxUserEntries, maxUserLines
	}
	run := &Runner{
		MaxEntries: most, MaxLines: lines,
		Config: c, JobID: j.ID, Ends: [2]*End{&ends[A].End, &ends[B].End}, State: state, Choices: choices,
		Approval: r.approval, Preview: a.preview, Settle: s.o.Settle, Workers: n,
		Save: func(ch map[string]*State) error {
			out := make(map[string]string, len(ch))
			for k, st := range ch {
				if st == nil {
					out[k] = ""
					continue
				}
				b, err := json.Marshal(st)
				if err != nil {
					return err
				}
				out[k] = string(b)
			}
			return s.o.Store.SaveSyncState(bg, j.ID, out)
		},
		Log: func(items []Item) error {
			logMu.Lock()
			defer logMu.Unlock()
			out := make([]store.SyncItem, len(items))
			for i, it := range items {
				seq++
				out[i] = store.SyncItem{Seq: seq, At: it.At, Action: it.Action, Side: it.Side.String(), Path: it.Path, Size: it.Size, OK: it.OK, Reason: it.Reason, Detail: it.Detail}
			}
			return s.o.Store.AddSyncItems(bg, a.run.ID, out)
		},
	}
	s.mu.Lock()
	a.runner = run
	s.mu.Unlock()
	res := run.Run(ctx)
	if res.Finished && !a.preview {
		list := []*store.SyncConflict{}
		for _, o := range res.Open {
			at, ok := found[o.Key]
			if !ok {
				at = time.Now()
			}
			d := ConflictData{Path: o.Path}
			d.Files[o.To.other()], d.Files[o.To] = o.Src, o.Dst
			data, _ := json.Marshal(d)
			list = append(list, &store.SyncConflict{Key: o.Key, Data: data, FoundAt: at})
		}
		if err := s.o.Store.ReplaceSyncConflicts(bg, j.ID, list); err != nil {
			return res, err
		}
		for _, e := range ends {
			if e.bin != nil {
				// Closing the connection afterwards ends what still goes on.
				done := make(chan struct{})
				go func() {
					defer close(done)
					_ = safely(func() error { e.bin.prune(); return nil })
				}()
				select {
				case <-done:
				case <-ctx.Done():
				case <-time.After(pruneTime):
				}
			}
		}
	}
	return res, nil
}

// moved reports whether the folders of a job are elsewhere on the storage
// than when it was saved.
func (s *Service) moved(j *store.SyncJob, c *Config) bool {
	var old Config
	if json.Unmarshal([]byte(j.Config), &old) != nil {
		return false
	}
	for _, side := range []Side{A, B} {
		x, y := old.end(side).Resolved, c.end(side).Resolved
		if (x == nil) != (y == nil) || (x != nil && *x != *y) {
			return true
		}
	}
	return false
}

// ConflictData is what is known about a conflict; a missing file was
// deleted on that side.
type ConflictData struct {
	Path  string    `json:"path"`
	Files [2]*Entry `json:"files"`
}

// settle plans the next run and sends mail when that is needed. A job that
// fails is never switched off: it is tried again a few times, then a mail
// goes out, and it goes on with its schedule.
func (s *Service) settle(ctx context.Context, a *activeRun, c *Config, owner *store.User, res Result, prev string) {
	j, err := s.o.Store.GetSyncJob(ctx, a.job.ID)
	if err != nil {
		return // deleted while it ran
	}
	now := time.Now()
	if c == nil {
		c = &Config{}
		c.Normalize()
	}
	next := s.next(j, c, now)
	failures := j.Failures
	event := ""
	switch res.Status {
	case StatusFailed, StatusPartial:
		failures++
		switch {
		case !j.Enabled:
			failures = 0 // started by hand, the person is looking at it
		case failures <= c.Retries:
			wait := c.RetryMinutes
			if owner != nil {
				wait = max(wait, s.Settings(ctx).MinMinutes)
			}
			retry := now.Add(time.Duration(wait) * time.Minute)
			if next == nil || retry.Before(*next) {
				next = &retry
			}
		case failures == c.Retries+1:
			event = "failed"
		}
	case StatusBlocked:
		failures = 0
		if prev != StatusBlocked {
			event = "blocked"
		}
	case StatusOK:
		if failures > c.Retries {
			event = "recovered"
		}
		failures = 0
		if event == "" && len(res.Open) > 0 && int64(len(res.Open)) == res.Planned.Conflict && s.newConflicts(ctx, j.ID, a.started) {
			event = "conflicts"
		}
	}
	// The job may have been changed while it ran; then its new schedule
	// stands.
	if j.UpdatedAt.Equal(a.job.UpdatedAt) {
		if err := s.o.Store.SetSyncJobRun(ctx, j.ID, nil, next, failures); err != nil {
			s.o.Log.Error("sync job could not be planned", "job", j.Name, "err", err)
		}
	}
	if event == "" && c.Notify.On == "always" && res.Status == StatusOK {
		event = "done"
	}
	if event != "" && c.Notify.On != "never" && j.Enabled {
		s.report(a, c, owner, res, event)
	}
}

func (s *Service) newConflicts(ctx context.Context, jobID string, since time.Time) bool {
	list, err := s.o.Store.ListSyncConflicts(ctx, jobID)
	if err != nil {
		return false
	}
	for _, c := range list {
		if !c.FoundAt.Before(since.Add(-time.Second)) {
			return true
		}
	}
	return false
}

func (s *Service) prune(ctx context.Context) {
	jobs, err := s.o.Store.ListSyncJobs(ctx, store.SyncAll)
	if err != nil {
		return
	}
	now := time.Now()
	for _, j := range jobs {
		days := 90
		if c, err := s.Decode(j); err == nil {
			days = c.LogDays
		}
		if err := s.o.Store.PruneSyncRuns(ctx, j.ID, now.AddDate(0, 0, -days), now.AddDate(0, 0, -7)); err != nil {
			s.o.Log.Warn("old sync runs could not be removed", "job", j.Name, "err", err)
		}
		if j.OwnerID != "" {
			if err := s.o.Store.PruneSyncSkips(ctx, j.ID, now.AddDate(0, 0, -userSkipDays)); err != nil {
				s.o.Log.Warn("old lines of sync reports could not be removed", "job", j.Name, "err", err)
			}
		}
	}
	_ = s.o.Store.PruneSyncRuns(ctx, "", now.AddDate(0, 0, -90), now.AddDate(0, 0, -7))
}

// ---------------------------------------------------------------- control

// Active is the state of a job that runs or waits.
type Active struct {
	RunID     string     `json:"runId,omitempty"`
	Preview   bool       `json:"preview"`
	Waiting   bool       `json:"waiting"`
	StartedAt *time.Time `json:"startedAt,omitempty"`
	Progress  *Progress  `json:"progress,omitempty"`
}

// Active returns the jobs that run or wait, by job.
func (s *Service) Active() map[string]Active {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := map[string]Active{}
	for id, p := range s.taken {
		out[id] = Active{Waiting: true, Preview: p.preview}
	}
	for _, p := range s.pending {
		out[p.jobID] = Active{Waiting: true, Preview: p.preview}
	}
	for id, a := range s.active {
		started := a.started
		v := Active{RunID: a.run.ID, Preview: a.preview, StartedAt: &started}
		if a.runner != nil {
			p := a.runner.Progress()
			v.Progress = &p
		} else {
			v.Progress = &Progress{Phase: PhaseConnect}
		}
		out[id] = v
	}
	return out
}

// Cancel stops a job that runs or waits.
func (s *Service) Cancel(jobID, why string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for i, p := range s.pending {
		if p.jobID == jobID {
			s.pending = append(s.pending[:i:i], s.pending[i+1:]...)
			break
		}
	}
	delete(s.taken, jobID)
	if a := s.active[jobID]; a != nil {
		a.why, a.again = why, false
		a.cancel()
	}
}

// Uses reports whether a job uses a storage backend.
func (s *Service) Uses(ctx context.Context, backendID string) (string, bool) {
	jobs, err := s.o.Store.ListSyncJobs(ctx, store.SyncAll)
	if err != nil {
		return "", false
	}
	for _, j := range jobs {
		var c Config
		if json.Unmarshal([]byte(j.Config), &c) != nil {
			continue
		}
		if c.A.BackendID == backendID || c.B.BackendID == backendID {
			return j.Name, true
		}
	}
	return "", false
}

// ---------------------------------------------------------------- owners

// CheckOwners puts the jobs of accounts that are disabled, deleted or no
// longer allowed to sync on hold, and releases them when that changes back.
func (s *Service) CheckOwners(ctx context.Context) {
	s.owners.Lock()
	defer s.owners.Unlock()
	jobs, err := s.o.Store.ListSyncJobs(ctx, store.SyncAll)
	if err != nil {
		return
	}
	set := s.Settings(ctx)
	type verdict struct{ ok, known bool }
	seen := map[string]verdict{}
	held := map[string][]*store.SyncJob{}
	for _, j := range jobs {
		if j.OwnerID == "" {
			continue
		}
		v, done := seen[j.OwnerID]
		if !done {
			u, err := s.o.Store.GetUser(ctx, j.OwnerID)
			switch {
			case err == nil:
				v = verdict{!u.Disabled && s.allowed(ctx, set, u), true}
			case errors.Is(err, store.ErrNotFound):
				v = verdict{false, true}
			}
			seen[j.OwnerID] = v
		}
		if !v.known || v.ok == !j.Held {
			continue
		}
		if err := s.o.Store.HoldSyncJob(ctx, j.ID, !v.ok); err != nil {
			continue
		}
		action := "sync_released"
		if !v.ok {
			s.Cancel(j.ID, "Stopped: the account of the owner cannot be used any more")
			held[j.OwnerID] = append(held[j.OwnerID], j)
			action = "sync_held"
		}
		s.event(j, action, true, j.Name)
	}
	for _, list := range held {
		s.reportHeld(ctx, list)
	}
}

// MayResolve checks the choice of which file to keep. Choosing a side where
// the file is gone deletes it on the other, which takes the right to delete.
func (s *Service) MayResolve(ctx context.Context, j *store.SyncJob, keys []string, choice string) error {
	if j.OwnerID == "" || choice == "both" {
		return nil
	}
	owner, err := s.o.Store.GetUser(ctx, j.OwnerID)
	if err != nil {
		return err
	}
	c, err := s.Decode(j)
	if err != nil {
		return err
	}
	ends, _, err := s.resolve(ctx, c, owner)
	if err != nil {
		return err
	}
	keep := A
	if choice == B.String() {
		keep = B
	}
	if !ends[keep.other()].NoDelete {
		return nil
	}
	list, err := s.o.Store.ListSyncConflicts(ctx, j.ID)
	if err != nil {
		return err
	}
	for _, x := range list {
		var d ConflictData
		if contains(keys, x.Key) && (json.Unmarshal(x.Data, &d) != nil || d.Files[keep] == nil) {
			return fmt.Errorf("%s: choosing this side deletes the file on the other, and you do not have the right to delete there", d.Path)
		}
	}
	return nil
}

// Remotes names the servers outside Portwell that a job uses.
func (c *Config) Remotes() string {
	out := []string{}
	for _, e := range []*Endpoint{&c.A, &c.B} {
		if e.Remote != nil {
			out = append(out, e.Remote.Type+"://"+e.Remote.Config.Host+path.Join("/", e.Path))
		}
	}
	return strings.Join(out, ", ")
}

// OwnerState says why the jobs of a user are on hold ("" = they are not).
func (s *Service) OwnerState(ctx context.Context, ownerID string) string {
	u, err := s.o.Store.GetUser(ctx, ownerID)
	switch {
	case errors.Is(err, store.ErrNotFound):
		return "deleted"
	case err != nil:
		return ""
	case u.Disabled:
		return "disabled"
	case !s.Allowed(ctx, u):
		return "not_allowed"
	}
	return ""
}

// TakeOver makes a user's job a job of the server. It keeps what the job
// remembers, so nothing is copied again.
func (s *Service) TakeOver(ctx context.Context, jobID, by string) error {
	s.mu.Lock()
	running := s.active[jobID] != nil
	s.mu.Unlock()
	if running {
		return ErrRunning
	}
	j, err := s.o.Store.GetSyncJob(ctx, jobID)
	if err != nil {
		return err
	}
	if j.OwnerID == "" {
		return errors.New("this is a job of the server already")
	}
	c, err := s.Decode(j)
	if err != nil {
		return err
	}
	for _, e := range []*Endpoint{&c.A, &c.B} {
		if e.Kind != KindShare {
			continue
		}
		if e.Resolved == nil {
			return errors.New("the folder of this job on the storage is not known, create a new job instead")
		}
		*e = Endpoint{Kind: KindStorage, BackendID: e.Resolved.BackendID, Path: e.Resolved.Path}
	}
	_, places, err := s.resolve(ctx, c, nil)
	if err != nil {
		return err
	}
	sealed, err := s.seal(*c)
	if err != nil {
		return err
	}
	key := j.StateKey
	if key != "" {
		key = stateKey(places)
	}
	if key != j.StateKey {
		key = "" // the folder moved since the last run; start afresh
	}
	if err := s.o.Store.TakeOverSyncJob(ctx, j.ID, sealed, key, by); err != nil {
		return err
	}
	if j.Enabled {
		return s.o.Store.SetSyncJobRun(ctx, j.ID, nil, c.Schedule.Next(time.Now()), 0)
	}
	return nil
}

// event adds a line to the activity log.
func (s *Service) event(j *store.SyncJob, action string, ok bool, detail string) {
	if s.o.Audit == nil {
		return
	}
	e := store.AuditEvent{UserID: j.OwnerID, Username: j.OwnerName, Protocol: "sync", Action: action, Path: j.Name, OK: ok, Detail: detail}
	s.o.Audit.Add(e)
}

func (s *Service) audited(a *activeRun, c *Config, res Result) {
	if res.Status == StatusOK && res.Changes() == 0 {
		return // a run that found nothing to do is in the job's own history
	}
	d := res.Done
	detail := fmt.Sprintf("%s: %d copied, %d updated, %d deleted, %d failed", res.Status,
		d.Copies[A]+d.Copies[B], d.Updates[A]+d.Updates[B], d.Deletes[A]+d.Deletes[B], res.Failed)
	if res.Error != "" {
		detail += ": " + res.Error
	}
	if c != nil && c.Remotes() != "" {
		detail += " (" + c.Remotes() + ")"
	}
	if s.o.Audit != nil {
		s.o.Audit.Add(store.AuditEvent{UserID: a.job.OwnerID, Username: a.job.OwnerName, Protocol: "sync", Action: "sync_run", Path: a.job.Name, Bytes: a.run.Bytes, OK: res.Status == StatusOK, Detail: detail})
	}
	if res.Status == StatusOK {
		s.o.Log.Info("sync completed", "job", a.job.Name, "changes", res.Changes(), "bytes", a.run.Bytes)
	} else {
		s.o.Log.Warn("sync did not complete", "job", a.job.Name, "status", res.Status, "err", res.Error, "failed", res.Failed)
	}
}
