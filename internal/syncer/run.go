package syncer

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"hash"
	"io"
	"io/fs"
	"os"
	"path"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/spf13/afero"
	"golang.org/x/time/rate"

	"github.com/rhisijmuiden/portwell/internal/vfs"
)

// End is one side of a running job.
type End struct {
	FS     afero.Fs // rooted at the job's folder
	Traits vfs.Traits
	// Keep holds on to deleted and replaced files (nil = they are gone).
	Keep Keeper
	// Policy applies quotas, virus scanning and ownership (nil = none).
	Policy Policy
	Name   string // for messages, "NAS: /music"
	// NoDelete is set when the owner of the job may not delete here.
	NoDelete bool
	// Throttle holds up a transfer to (in) or from (out) this side until it
	// fits the bandwidth limits of the owner (nil = none).
	Throttle func(in, out int)
}

// Keeper keeps deleted and replaced files. It fails rather than lose one.
type Keeper interface {
	// Recycle moves a file to the recycle bin.
	Recycle(p string) error
	// Preserve moves a file that is about to be replaced to its versions.
	Preserve(p string) (*vfs.Preserved, error)
}

// Policy is what Portwell does with every file written to its storage.
type Policy interface {
	Allowance() int64 // bytes that may be added, -1 = no limit
	Written(p string, n int64) error
	Own(p string) // gives a new item its owner
	Removed()
}

// Item is one line of the audit log of a run.
type Item struct {
	At     time.Time
	Action string
	Side   Side
	Path   string
	Size   int64
	OK     bool
	Reason string
	Detail string
}

// Statuses of a run.
const (
	StatusRunning   = "running"
	StatusOK        = "ok"
	StatusPartial   = "partial" // some items failed
	StatusFailed    = "failed"
	StatusBlocked   = "blocked" // waits for approval
	StatusCancelled = "cancelled"
)

// Phases of a run.
const (
	PhaseConnect = "connect"
	PhaseScan    = "scan"
	PhaseCompare = "compare"
	PhaseCopy    = "copy"
	PhaseDelete  = "delete"
	PhaseFinish  = "finish"
)

// Progress is where a run is.
type Progress struct {
	Phase      string   `json:"phase"`
	Scanned    [2]int64 `json:"scanned"`
	Done       int64    `json:"done"`
	Total      int64    `json:"total"`
	BytesDone  int64    `json:"bytesDone"`
	BytesTotal int64    `json:"bytesTotal"`
	Current    string   `json:"current"`
}

// Result is the outcome of a run.
type Result struct {
	Status string `json:"status"`
	Error  string `json:"-"`
	// Reason and Side say why a run waits for approval.
	Reason string `json:"reason,omitempty"`
	Side   string `json:"side,omitempty"`
	// Planned is what the run meant to do, Done what it did.
	Planned Counts   `json:"planned"`
	Done    Counts   `json:"done"`
	Files   [2]int64 `json:"files"` // files on each side before the run
	Total   [2]int64 `json:"total"` // bytes on each side before the run
	Failed  int64    `json:"failed"`
	Skipped int64    `json:"skipped"`
	First   bool     `json:"first,omitempty"` // no earlier state

	// Open are the conflicts that wait for a choice.
	Open []*Op `json:"-"`
	// Finished is false when a run stopped before it looked at everything.
	Finished bool `json:"-"`
}

// Changes is the number of files and folders a run changed.
func (r *Result) Changes() int64 {
	c, n := r.Done, r.Done.Folders
	for _, s := range []Side{A, B} {
		n += c.Copies[s] + c.Updates[s] + c.Deletes[s]
	}
	return n
}

// Runner runs a job once.
type Runner struct {
	Config   *Config
	JobID    string
	Ends     [2]*End
	State    map[string]*State
	Choices  map[string]string
	Approval *Approval
	Preview  bool // plan only, change nothing

	// Save stores changes to the state (nil = forget the item).
	Save func(map[string]*State) error
	// Log stores lines of the audit log.
	Log func([]Item) error

	Workers int
	// MaxEntries is the most items on one side, MaxLines the most lines in
	// the audit log of this run (0 = the highest limits).
	MaxEntries int
	MaxLines   int
	Settle     time.Duration // how long a file must be left alone
	Stall      time.Duration // give up when nothing moves for this long

	mu       sync.Mutex
	res      Result
	progress Progress
	touched  atomic.Int64
	bytes    atomic.Int64
	pending  [2]atomic.Int64 // bytes being written, for quotas
	limiter  *rate.Limiter
	changes  map[string]*State
	items    []Item
	held     []heldState // written, but not yet at the provider
	flushed  time.Time
	fatal    error // stops the run
	streak   int   // failures in a row
	lines    int   // in the audit log
	skips    int   // lines about items left alone
	omitted  int64 // lines left out
	temp     string
}

type heldState struct {
	key string
	st  *State
}

const (
	maxStreak    = 50
	maxSkipLines = 2000    // items left alone that are listed for one run
	maxLines     = 500_000 // lines in the audit log of one run
	maxUserLines = 20_000  // the same for the jobs of users
)

func shortID(id string) string {
	h := sha256.Sum256([]byte(id))
	return hex.EncodeToString(h[:4])
}

func random() string {
	b := make([]byte, 6)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

// Progress returns where the run is.
func (r *Runner) Progress() Progress {
	r.mu.Lock()
	defer r.mu.Unlock()
	p := r.progress
	p.BytesDone = r.bytes.Load()
	return p
}

func (r *Runner) touch() { r.touched.Store(time.Now().UnixNano()) }

func (r *Runner) phase(name string, total, bytes int64) {
	r.touch()
	r.mu.Lock()
	r.progress.Phase, r.progress.Done, r.progress.Total, r.progress.BytesTotal, r.progress.Current = name, 0, total, bytes, ""
	r.mu.Unlock()
	r.bytes.Store(0)
}

// Run does the work. It returns when the run ended, was cancelled, or
// stopped moving because a system no longer answers.
func (r *Runner) Run(ctx context.Context) Result {
	if r.Workers <= 0 {
		r.Workers = 4
	}
	if r.Stall <= 0 {
		r.Stall = 10 * time.Minute
	}
	if r.Config.LimitKBps > 0 {
		n := r.Config.LimitKBps << 10
		r.limiter = rate.NewLimiter(rate.Limit(n), max(n, copyBuffer))
	}
	r.temp = tempPrefix + shortID(r.JobID) + "-"
	r.changes, r.flushed = map[string]*State{}, time.Now()
	r.touch()
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	done := make(chan struct{})
	go func() {
		defer close(done)
		defer func() {
			if v := recover(); v != nil {
				r.stop(fmt.Errorf("internal error: %v", v))
			}
		}()
		r.run(ctx)
	}()

	// File systems do not take a context: a call to a system that is gone
	// can hang. The goroutine is left behind then; it checks the context
	// before every change it makes.
	tick := time.NewTicker(max(r.Stall/20, time.Millisecond))
	defer tick.Stop()
	var deadline time.Time
wait:
	for {
		select {
		case <-done:
			break wait
		case <-tick.C:
			now := time.Now()
			switch {
			case !deadline.IsZero() && now.After(deadline):
				break wait
			case !deadline.IsZero():
			case ctx.Err() != nil:
				deadline = now.Add(min(r.Stall, 15*time.Second))
			case now.Sub(time.Unix(0, r.touched.Load())) > r.Stall:
				r.stop(fmt.Errorf("stopped: no answer for %s from %s or %s", r.Stall, r.Ends[A].Name, r.Ends[B].Name))
				cancel()
				deadline = now.Add(min(r.Stall, 15*time.Second))
			}
		}
	}
	r.mu.Lock()
	if r.omitted > 0 {
		r.items = append(r.items, Item{At: time.Now(), Action: "skip", OK: true, Reason: SkipMore, Detail: strconv.FormatInt(r.omitted, 10)})
		r.omitted = 0
	}
	r.mu.Unlock()
	r.flush(true)
	return r.result(ctx)
}

func (r *Runner) result(ctx context.Context) Result {
	r.mu.Lock()
	defer r.mu.Unlock()
	res := r.res
	switch {
	case r.fatal != nil:
		res.Status, res.Error = StatusFailed, r.fatal.Error()
	case ctx.Err() != nil:
		res.Status = StatusCancelled
	case res.Status != "":
	case res.Failed > 0:
		res.Status = StatusPartial
	default:
		res.Status = StatusOK
	}
	return res
}

// stop ends the run with an error; the first one counts.
func (r *Runner) stop(err error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.fatal == nil && err != nil {
		r.fatal = err
	}
}

func (r *Runner) stopped(ctx context.Context) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.fatal != nil || ctx.Err() != nil
}

// remember queues a change to the state.
func (r *Runner) remember(key string, st *State) {
	r.mu.Lock()
	r.changes[key] = st
	r.mu.Unlock()
	r.flush(false)
}

func (r *Runner) log(it Item) {
	it.At = time.Now()
	most := r.MaxLines
	if most <= 0 {
		most = maxLines
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.lines >= most || (it.Action == "skip" && r.skips >= maxSkipLines) {
		r.omitted++
		return
	}
	r.lines++
	if it.Action == "skip" {
		r.skips++
	}
	r.items = append(r.items, it)
}

// flush stores what was queued, now or when there is enough of it.
func (r *Runner) flush(now bool) {
	r.mu.Lock()
	if !now && len(r.changes)+len(r.items) < 500 && time.Since(r.flushed) < 3*time.Second {
		r.mu.Unlock()
		return
	}
	changes, items := r.changes, r.items
	r.changes, r.items, r.flushed = map[string]*State{}, nil, time.Now()
	r.mu.Unlock()
	if r.Save != nil && len(changes) > 0 && !r.Preview {
		if err := r.Save(changes); err != nil {
			r.stop(fmt.Errorf("saving what was synced: %w", err))
		}
	}
	if r.Log != nil && len(items) > 0 {
		if err := r.Log(items); err != nil {
			r.stop(fmt.Errorf("saving the audit log: %w", err))
		}
	}
}

func (r *Runner) run(ctx context.Context) {
	r.phase(PhaseConnect, 0, 0)
	if !r.prepare(ctx) {
		return
	}
	plan := r.plan(ctx)
	if plan == nil || r.stopped(ctx) {
		return
	}
	if r.Preview {
		r.preview(plan)
		return
	}
	for _, is := range plan.Issues {
		r.issue(is)
	}
	for k, st := range plan.Records {
		r.remember(k, st)
	}
	if len(plan.Compares) > 0 && !r.compareAll(ctx, plan) {
		return
	}
	reason, side := plan.guard(r.Config, r.Approval)
	n := plan.Counts()
	r.mu.Lock()
	r.res.Planned = n
	r.mu.Unlock()
	if reason != "" {
		r.mu.Lock()
		r.res.Status, r.res.Reason, r.res.Side = StatusBlocked, reason, side.String()
		r.mu.Unlock()
		return
	}
	if !r.fits(n) {
		return
	}
	var total int64
	for _, o := range plan.Copies {
		total += o.Src.Size
		if o.Kind == OpKeepBoth {
			total += o.Dst.Size
		}
	}
	r.phase(PhaseCopy, int64(len(plan.Mkdirs)+len(plan.Copies)), total)
	for _, o := range plan.Mkdirs {
		if r.stopped(ctx) {
			return
		}
		r.done(ctx, o, r.mkdir(ctx, o))
	}
	r.each(ctx, plan.Copies, r.copyOp)
	if !r.settleWrites(ctx) || r.stopped(ctx) {
		return
	}
	r.phase(PhaseDelete, int64(len(plan.Deletes)+len(plan.Rmdirs)), 0)
	for i, o := range append(plan.Deletes, plan.Rmdirs...) {
		if r.stopped(ctx) {
			return
		}
		if i%50 == 0 && !r.stillThere(o.To.other()) {
			return
		}
		r.done(ctx, o, r.delete(ctx, o))
	}
	if r.stopped(ctx) {
		return
	}
	r.phase(PhaseFinish, 0, 0)
	r.mu.Lock()
	r.res.Open, r.res.Finished = plan.Conflicts, true
	r.mu.Unlock()
}

// prepare checks both folders, and creates the one files go to.
func (r *Runner) prepare(ctx context.Context) bool {
	first := len(r.State) == 0
	r.mu.Lock()
	r.res.First = first
	r.mu.Unlock()
	for _, s := range []Side{A, B} {
		e := r.Ends[s]
		vfs.Refresh(e.FS, "/")
		ok, err := rootState(e.FS)
		if err != nil {
			r.stop(fmt.Errorf("%s: %w", e.Name, err))
			return false
		}
		r.touch()
		if ok || e.Traits.NoEmptyDirs {
			continue
		}
		switch {
		case !first:
			r.stop(fmt.Errorf("%s: this folder is gone. Create it again to go on, or check the connection", e.Name))
			return false
		case s == A && r.Config.Mode != ModeTwoWay:
			r.stop(fmt.Errorf("%s: this folder does not exist", e.Name))
			return false
		case r.Preview:
			continue
		}
		if err := e.FS.MkdirAll("/", 0o755); err != nil {
			r.stop(fmt.Errorf("%s: cannot create this folder: %w", e.Name, err))
			return false
		}
		if e.Policy != nil {
			e.Policy.Own("/")
		}
	}
	return ctx.Err() == nil
}

// writes reports whether the job changes files on a side.
func (r *Runner) writes(s Side) bool { return s == B || r.Config.Mode == ModeTwoWay }

// plan scans both sides and decides what to do.
func (r *Runner) plan(ctx context.Context) *Plan {
	r.phase(PhaseScan, 0, 0)
	// A small file on one side that shows up on the other means that both
	// folders are (partly) the same one, reached in two ways.
	var probes [2]string
	if !r.Preview {
		for _, s := range []Side{A, B} {
			if !r.writes(s) {
				continue
			}
			n := r.temp + random() + probeSuffix
			if err := afero.WriteFile(r.Ends[s].FS, "/"+n, []byte("Portwell sync"), 0o600); err != nil {
				r.stop(fmt.Errorf("%s: cannot write here: %w", r.Ends[s].Name, err))
				return nil
			}
			defer func(e *End) { _ = e.FS.Remove("/" + n) }(r.Ends[s])
			probes[s] = n
		}
	}
	m := newMatcher(r.Config.Exclude)
	var scans [2]*Scan
	var errs [2]error
	var wg sync.WaitGroup
	for _, s := range []Side{A, B} {
		wg.Add(1)
		go func() {
			defer wg.Done()
			e := r.Ends[s]
			if r.Preview {
				var ok bool
				if err := safely(func() (err error) { ok, err = rootState(e.FS); return err }); err == nil && !ok {
					scans[s] = newScan()
					return
				}
			}
			scans[s], errs[s] = scan(ctx, e.FS, scanOptions{
				max:  r.MaxEntries,
				side: s, exclude: m, temp: r.temp, probe: probes[s.other()], traits: e.Traits,
				windows: r.Ends[s.other()].Traits.WindowsNames && !e.Traits.WindowsNames,
				onEntries: func(n int) {
					r.touch()
					r.mu.Lock()
					r.progress.Scanned[s] = int64(n)
					r.mu.Unlock()
				},
			})
		}()
	}
	wg.Wait()
	for s, err := range errs {
		if err != nil {
			if ctx.Err() == nil {
				r.stop(fmt.Errorf("%s: %w", r.Ends[s].Name, err))
			}
			return nil
		}
	}
	if scans[A].Probe || scans[B].Probe {
		r.stop(errors.New("both folders are the same folder, or one is inside the other"))
		return nil
	}
	if !r.Preview {
		for s, sc := range scans {
			for _, p := range sc.Stale {
				if path.Base(p) != probes[s] {
					_ = r.Ends[s].FS.Remove(p)
				}
			}
		}
	}
	p := makePlan(r.Config, scans[A], scans[B], r.Ends[A].Traits, r.Ends[B].Traits, r.State, r.Choices, [2]bool{r.Ends[A].NoDelete, r.Ends[B].NoDelete}, time.Now())
	r.mu.Lock()
	r.res.Files = p.Files
	r.res.Total = [2]int64{scans[A].Bytes, scans[B].Bytes}
	r.res.Planned = p.Counts()
	r.mu.Unlock()
	return p
}

// preview writes the plan to the audit log.
func (r *Runner) preview(p *Plan) {
	reason, side := p.guard(r.Config, r.Approval)
	r.mu.Lock()
	if reason != "" {
		r.res.Reason, r.res.Side = reason, side.String()
	}
	r.res.Finished = true
	r.mu.Unlock()
	left := maxPreview
	for _, list := range [][]*Op{p.Deletes, p.Conflicts, p.Copies, p.Compares, p.Mkdirs, p.Rmdirs} {
		for _, o := range list {
			if left--; left < 0 {
				return
			}
			r.log(Item{Action: string(o.Kind), Side: o.To, Path: o.Path, Size: o.size(), OK: true})
		}
	}
	for _, is := range p.Issues {
		if left--; left < 0 {
			return
		}
		r.issue(is)
	}
}

const maxPreview = 5000

func (r *Runner) issue(is Issue) {
	r.mu.Lock()
	if is.Error {
		r.res.Failed++
	} else {
		r.res.Skipped++
	}
	r.mu.Unlock()
	r.log(Item{Action: "skip", Side: is.Side, Path: is.Path, OK: !is.Error, Reason: is.Reason, Detail: is.Detail})
}

// fits checks the free space on both sides, when they tell.
func (r *Runner) fits(n Counts) bool {
	for _, s := range []Side{A, B} {
		f, ok := r.Ends[s].FS.(vfs.Freer)
		if !ok || n.Bytes[s] == 0 {
			continue
		}
		if free, total, err := f.Free(); err == nil && total > 0 && free < n.Bytes[s] {
			r.stop(fmt.Errorf("%s: not enough free space, %s needed and %s free", r.Ends[s].Name, human(n.Bytes[s]), human(free)))
			return false
		}
	}
	return true
}

func human(n int64) string {
	units := []string{"B", "KB", "MB", "GB", "TB", "PB"}
	f, i := float64(n), 0
	for f >= 1024 && i < len(units)-1 {
		f, i = f/1024, i+1
	}
	if i == 0 {
		return fmt.Sprintf("%d B", n)
	}
	return fmt.Sprintf("%.1f %s", f, units[i])
}

// stillThere checks that a side answers and did not suddenly lose
// everything, before its missing files are taken for deleted ones.
func (r *Runner) stillThere(s Side) bool {
	e := r.Ends[s]
	r.mu.Lock()
	files := r.res.Files[s]
	r.mu.Unlock()
	ok, err := rootState(e.FS)
	if err == nil && !ok && !e.Traits.NoEmptyDirs {
		err = errors.New("this folder is gone")
	}
	if err == nil {
		var fis []fs.FileInfo
		if fis, err = vfs.ReadDir(e.FS, "/"); err == nil && len(fis) == 0 && files > 0 {
			err = errors.New("this folder is suddenly empty")
		}
	}
	if err != nil {
		r.stop(fmt.Errorf("%s: %w", e.Name, err))
		return false
	}
	return true
}

// each runs fn for every operation, several at a time.
func (r *Runner) each(ctx context.Context, ops []*Op, fn func(context.Context, *Op) error) {
	work := make(chan *Op)
	var wg sync.WaitGroup
	for range min(r.Workers, len(ops)) {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for o := range work {
				if !r.stopped(ctx) {
					err := safely(func() error { return fn(ctx, o) })
					if err = safely(func() error { r.done(ctx, o, err); return nil }); err != nil {
						r.stop(err)
					}
				}
			}
		}()
	}
	for _, o := range ops {
		work <- o
	}
	close(work)
	wg.Wait()
}

// skipError leaves an item for the next run.
type skipError struct {
	side   Side
	reason string
	failed bool
}

func (e *skipError) Error() string { return e.reason }

// done records the outcome of an operation.
func (r *Runner) done(ctx context.Context, o *Op, err error) {
	r.touch()
	it := Item{Action: string(o.Kind), Side: o.To, Path: o.Path, Size: o.size(), OK: err == nil}
	var skip *skipError
	var infected *vfs.InfectedError
	switch {
	case err == nil:
		r.mu.Lock()
		r.streak = 0
		r.progress.Done++
		d := &r.res.Done
		switch o.Kind {
		case OpMkdir, OpRmdir:
			d.Folders++
		case OpCopy:
			d.Copies[o.To]++
			d.Bytes[o.To] += o.Src.Size
		case OpUpdate:
			d.Updates[o.To]++
			d.Bytes[o.To] += o.Src.Size
		case OpKeepBoth:
			d.Updates[o.To]++
			d.Copies[o.To.other()]++
			d.Bytes[o.To] += o.Src.Size
			d.Bytes[o.To.other()] += o.Dst.Size
		case OpDelete:
			d.Deletes[o.To]++
		}
		r.mu.Unlock()
		r.log(it)
		return
	case ctx.Err() != nil:
		return // cancelled halfway, the next run continues
	case errors.As(err, &skip):
		r.mu.Lock()
		r.progress.Done++
		r.mu.Unlock()
		p := o.Path
		if skip.side != o.To {
			p = o.Other
			if o.Src != nil {
				p = o.Src.Path
			}
		}
		r.issue(Issue{Side: skip.side, Path: p, Reason: skip.reason, Error: skip.failed})
		return
	case errors.As(err, &infected):
		it.Reason = SkipInfected
	}
	it.Detail = err.Error()
	r.mu.Lock()
	r.res.Failed++
	r.progress.Done++
	r.streak++
	streak := r.streak
	r.mu.Unlock()
	r.log(it)
	// One bad file is one bad file, but a system that went away fails
	// every file after this one too.
	for _, s := range []Side{A, B} {
		if _, rerr := rootState(r.Ends[s].FS); rerr != nil {
			r.stop(fmt.Errorf("%s: %w", r.Ends[s].Name, rerr))
			return
		}
	}
	if errors.Is(err, vfs.ErrQuotaExceeded) {
		r.stop(fmt.Errorf("%s: %w", r.Ends[o.To].Name, err))
		return
	}
	if streak >= maxStreak {
		r.stop(fmt.Errorf("stopped after %d failures in a row, the last one: %w", streak, err))
	}
}

func (r *Runner) current(p string) {
	r.touch()
	r.mu.Lock()
	r.progress.Current = p
	r.mu.Unlock()
}

// ---------------------------------------------------------------- compare

func (r *Runner) compareAll(ctx context.Context, p *Plan) bool {
	var total int64
	for _, o := range p.Compares {
		total += o.Src.Size
	}
	r.phase(PhaseCompare, int64(len(p.Compares)), total)
	var mu sync.Mutex
	r.each2(ctx, p.Compares, func(o *Op) {
		r.current(o.Path)
		same, err := r.compare(ctx, o)
		r.mu.Lock()
		r.progress.Done++
		r.mu.Unlock()
		if err != nil {
			r.mu.Lock()
			r.progress.Done--
			r.mu.Unlock()
			r.done(ctx, o, err)
			return
		}
		if same {
			r.remember(o.Key, &State{E: [2]*Entry{o.Src, o.Dst}})
			return
		}
		mu.Lock()
		p.add(o.Else)
		mu.Unlock()
	})
	return !r.stopped(ctx)
}

func (r *Runner) each2(ctx context.Context, ops []*Op, fn func(*Op)) {
	work := make(chan *Op)
	var wg sync.WaitGroup
	for range min(r.Workers, len(ops)) {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for o := range work {
				if !r.stopped(ctx) {
					if err := safely(func() error { fn(o); return nil }); err != nil {
						r.stop(err)
					}
				}
			}
		}()
	}
	for _, o := range ops {
		work <- o
	}
	close(work)
	wg.Wait()
}

// compare reads both files side by side and stops at the first difference.
func (r *Runner) compare(ctx context.Context, o *Op) (bool, error) {
	fa, err := r.Ends[A].FS.Open(o.Src.Path)
	if err != nil {
		return false, err
	}
	defer fa.Close()
	fb, err := r.Ends[B].FS.Open(o.Dst.Path)
	if err != nil {
		return false, err
	}
	defer fb.Close()
	ba, bb := make([]byte, copyBuffer), make([]byte, copyBuffer)
	var n int64
	for {
		if err := r.pace(ctx, copyBuffer); err != nil {
			return false, err
		}
		na, ea := io.ReadFull(fa, ba)
		nb, eb := io.ReadFull(fb, bb)
		r.touch()
		r.bytes.Add(int64(na))
		n += int64(na)
		if na != nb || string(ba[:na]) != string(bb[:nb]) {
			// A short read can be a broken connection, not a difference.
			if err := readErr(ea); err != nil {
				return false, err
			}
			return false, readErr(eb)
		}
		if ea != nil || eb != nil {
			if err := errors.Join(readErr(ea), readErr(eb)); err != nil {
				return false, err
			}
			break
		}
	}
	if n != o.Src.Size {
		return false, &skipError{side: A, reason: SkipMoved}
	}
	for s, e := range [2]*Entry{o.Src, o.Dst} {
		if fi, err := r.Ends[s].FS.Stat(e.Path); err != nil {
			return false, err
		} else if !unchanged(r.Ends[s].Traits, e, entryOf(e.Path, fi)) {
			return false, &skipError{side: Side(s), reason: SkipMoved}
		}
	}
	return true, nil
}

func readErr(err error) error {
	if err == nil || errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) {
		return nil
	}
	return err
}

func entryOf(p string, fi fs.FileInfo) *Entry {
	if fi.IsDir() {
		return &Entry{Path: p, Dir: true}
	}
	return &Entry{Path: p, Size: fi.Size(), MTime: fi.ModTime().UnixMilli()}
}

// ---------------------------------------------------------------- changes

const copyBuffer = 256 << 10

// pace waits for the speed limit of the job.
func (r *Runner) pace(ctx context.Context, n int) error {
	if r.limiter == nil {
		return ctx.Err()
	}
	r.touch()
	return r.limiter.WaitN(ctx, n)
}

func (r *Runner) mkdir(ctx context.Context, o *Op) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	r.current(o.Path)
	e := r.Ends[o.To]
	if err := e.FS.MkdirAll(o.Path, 0o755); err != nil {
		return err
	}
	if e.Policy != nil {
		e.Policy.Own(o.Path)
	}
	st := &State{Dir: true}
	st.E[o.To] = &Entry{Path: o.Path, Dir: true}
	st.E[o.To.other()] = o.Src
	if o.Src != nil {
		r.remember(o.Key, st)
	}
	return nil
}

func (r *Runner) copyOp(ctx context.Context, o *Op) error {
	r.current(o.Path)
	if o.Kind != OpKeepBoth {
		return r.copyFile(ctx, o.Key, o.To, o.Src, o.Dst, o.Path)
	}
	// Changed on both sides. The older file (on side To) gets another
	// name first; whatever goes wrong after that, both files exist.
	loser := o.To
	e := r.Ends[loser]
	if err := r.expect(loser, o.Dst.Path, o.Dst); err != nil {
		return err
	}
	for s, end := range r.Ends {
		if _, err := end.FS.Stat(o.Path); !errors.Is(err, fs.ErrNotExist) {
			if err != nil {
				return err
			}
			return &skipError{side: Side(s), reason: SkipMoved}
		}
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := e.FS.Rename(o.Dst.Path, o.Path); err != nil {
		return err
	}
	fi, err := e.FS.Stat(o.Path)
	if err != nil {
		return err
	}
	if err := r.copyFile(ctx, keyOf(o.Path), loser.other(), entryOf(o.Path, fi), nil, path.Join(path.Dir(o.Src.Path), path.Base(o.Path))); err != nil {
		return err
	}
	return r.copyFile(ctx, o.Key, loser, o.Src, nil, o.Dst.Path)
}

// expect checks that a file is still as it was scanned (want nil = absent).
func (r *Runner) expect(s Side, p string, want *Entry) error {
	fi, err := r.Ends[s].FS.Stat(p)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		if want == nil {
			return nil
		}
		return &skipError{side: s, reason: SkipMoved}
	case err != nil:
		return err
	case want == nil || !unchanged(r.Ends[s].Traits, want, entryOf(p, fi)):
		return &skipError{side: s, reason: SkipMoved}
	}
	return nil
}

// source looks at the file to copy right before copying it, and waits a
// moment when somebody seems to be writing it.
func (r *Runner) source(ctx context.Context, s Side, p string) (*Entry, error) {
	e := r.Ends[s]
	stat := func() (*Entry, error) {
		fi, err := e.FS.Stat(p)
		if errors.Is(err, fs.ErrNotExist) || (err == nil && !fi.Mode().IsRegular() && !e.Traits.ReparseFiles) {
			return nil, &skipError{side: s, reason: SkipMoved}
		}
		if err != nil {
			return nil, err
		}
		if fi.IsDir() {
			return nil, &skipError{side: s, reason: SkipMoved}
		}
		return entryOf(p, fi), nil
	}
	cur, err := stat()
	if err != nil || r.Settle <= 0 {
		return cur, err
	}
	if age := time.Since(time.UnixMilli(cur.MTime)); age < -time.Minute || age >= r.Settle {
		return cur, nil
	}
	select {
	case <-ctx.Done():
		return nil, ctx.Err()
	case <-time.After(r.Settle):
	}
	again, err := stat()
	if err != nil {
		return nil, err
	}
	if again.Size != cur.Size || again.MTime != cur.MTime {
		return nil, &skipError{side: s, reason: SkipChanging}
	}
	return again, nil
}

// copyFile copies a file to side to, complete or not at all.
func (r *Runner) copyFile(ctx context.Context, key string, to Side, from, old *Entry, dest string) (err error) {
	src, dst := r.Ends[to.other()], r.Ends[to]
	cur, err := r.source(ctx, to.other(), from.Path)
	if err != nil {
		return err
	}
	if err := r.expect(to, dest, old); err != nil {
		return err
	}
	if dst.Policy != nil {
		grow := cur.Size
		if old != nil {
			grow -= old.Size
		}
		pending := r.pending[to].Add(max(grow, 0))
		defer r.pending[to].Add(-max(grow, 0))
		if left := dst.Policy.Allowance(); left >= 0 && grow > 0 && pending > left {
			return vfs.ErrQuotaExceeded
		}
	}

	in, err := src.FS.Open(from.Path)
	if err != nil {
		return err
	}
	defer in.Close()

	tmp := path.Join(path.Dir(dest), r.temp+random())
	aside := &vfs.Preserved{Undo: func() {}}
	if dst.Traits.AtomicWrite {
		// The file appears when it is complete, so it can be written in
		// place once the old one is out of the way.
		tmp = dest
		if aside, err = r.moveAside(ctx, to, dest, old); err != nil {
			return err
		}
	}
	sum, err := r.write(ctx, in, src, dst, tmp, cur)
	in.Close() // an FTP connection carries one file at a time
	if err != nil {
		_ = dst.FS.Remove(tmp)
		aside.Undo()
		if errors.Is(err, errGrew) {
			return &skipError{side: to.other(), reason: SkipChanging}
		}
		return err
	}
	if again, serr := src.FS.Stat(from.Path); serr != nil || !unchanged(src.Traits, cur, entryOf(from.Path, again)) {
		_ = dst.FS.Remove(tmp)
		aside.Undo()
		if serr != nil && !errors.Is(serr, fs.ErrNotExist) {
			return serr
		}
		return &skipError{side: to.other(), reason: SkipChanging}
	}
	if r.Config.Verify {
		if err := r.verify(ctx, dst, tmp, sum); err != nil {
			_ = dst.FS.Remove(tmp)
			aside.Undo()
			return err
		}
	}
	if !dst.Traits.NoModTimes {
		t := time.UnixMilli(cur.MTime)
		_ = dst.FS.Chtimes(tmp, t, t)
	}
	if !dst.Traits.AtomicWrite {
		if err := r.expect(to, dest, old); err != nil {
			_ = dst.FS.Remove(tmp)
			return err
		}
		if aside, err = r.moveAside(ctx, to, dest, old); err != nil {
			_ = dst.FS.Remove(tmp)
			return err
		}
		if err := dst.FS.Rename(tmp, dest); err != nil {
			_ = dst.FS.Remove(tmp)
			aside.Undo()
			return err
		}
	}
	if dst.Policy != nil {
		if aside.Replaced == nil || aside.Replaced() {
			dst.Policy.Own(dest)
		}
		if err := dst.Policy.Written(dest, cur.Size); err != nil {
			_ = dst.FS.Remove(dest)
			aside.Undo()
			var infected *vfs.InfectedError
			if errors.As(err, &infected) {
				st := &State{Reject: signature(to.other(), cur)}
				if was := r.State[key]; was != nil && !was.Dir {
					st.E = was.E
				}
				r.remember(key, st)
			}
			return err
		}
	}
	fi, err := dst.FS.Stat(dest)
	if err != nil {
		return err
	}
	if fi.Size() != cur.Size {
		return fmt.Errorf("the copy has %d bytes instead of %d", fi.Size(), cur.Size)
	}
	st := &State{}
	st.E[to.other()], st.E[to] = cur, entryOf(dest, fi)
	r.discardAside(to, dest)
	if dst.Traits.WriteBack {
		r.mu.Lock()
		r.held = append(r.held, heldState{key, st})
		r.mu.Unlock()
		return nil
	}
	r.remember(key, st)
	return nil
}

var errGrew = errors.New("the file grew while it was copied")

// write copies in to a new file and returns the hash of what it wrote.
func (r *Runner) write(ctx context.Context, in io.Reader, src, dst *End, p string, want *Entry) (sum []byte, err error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	out, err := dst.FS.OpenFile(p, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o644)
	if err != nil {
		return nil, err
	}
	var h hash.Hash
	if r.Config.Verify {
		h = sha256.New()
	}
	buf := make([]byte, copyBuffer)
	var n int64
	var early error
	for early == nil {
		if early = r.pace(ctx, copyBuffer); early != nil {
			break
		}
		m, rerr := in.Read(buf)
		if m > 0 {
			n += int64(m)
			if n > want.Size {
				early = errGrew
				break
			}
			if src.Throttle != nil {
				src.Throttle(0, m)
			}
			if dst.Throttle != nil {
				dst.Throttle(m, 0)
			}
			if _, early = out.Write(buf[:m]); early != nil {
				break
			}
			if h != nil {
				h.Write(buf[:m])
			}
			r.touch()
			r.bytes.Add(int64(m))
		}
		if errors.Is(rerr, io.EOF) {
			break
		}
		early = rerr
	}
	if early == nil && n != want.Size {
		early = fmt.Errorf("read %d bytes instead of %d", n, want.Size)
	}
	if cerr := out.Close(); early == nil {
		early = cerr
	}
	if early != nil {
		return nil, early
	}
	fi, err := dst.FS.Stat(p)
	if err != nil {
		return nil, err
	}
	if fi.Size() != n {
		return nil, fmt.Errorf("the copy has %d bytes instead of %d", fi.Size(), n)
	}
	if h != nil {
		sum = h.Sum(nil)
	}
	return sum, nil
}

func (r *Runner) verify(ctx context.Context, e *End, p string, want []byte) error {
	f, err := e.FS.Open(p)
	if err != nil {
		return err
	}
	defer f.Close()
	h := sha256.New()
	buf := make([]byte, copyBuffer)
	for {
		if err := r.pace(ctx, copyBuffer); err != nil {
			return err
		}
		n, err := f.Read(buf)
		h.Write(buf[:n])
		r.touch()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return err
		}
	}
	if string(h.Sum(nil)) != string(want) {
		return errors.New("the copy differs from the original")
	}
	return nil
}

func (r *Runner) asideName(p string) string {
	return path.Join(path.Dir(p), r.temp+"old-"+shortID(p))
}

// moveAside makes room for a replacement.
func (r *Runner) moveAside(ctx context.Context, s Side, p string, old *Entry) (*vfs.Preserved, error) {
	none := &vfs.Preserved{Undo: func() {}}
	if err := ctx.Err(); err != nil {
		return none, err
	}
	if old == nil {
		return none, nil
	}
	e := r.Ends[s]
	if e.Keep != nil {
		kept, err := e.Keep.Preserve(old.Path)
		if err != nil {
			return none, fmt.Errorf("keeping the earlier version: %w", err)
		}
		return kept, nil
	}
	aside := r.asideName(p)
	_ = e.FS.Remove(aside)
	if err := e.FS.Rename(old.Path, aside); err != nil {
		return none, err
	}
	return &vfs.Preserved{
		Undo: func() { _ = e.FS.Rename(aside, old.Path) },
		Replaced: func() bool {
			own, _ := vfs.CopyAccess(e.FS, aside, p)
			return own
		},
	}, nil
}

// discardAside removes the old file after a replacement succeeded.
func (r *Runner) discardAside(s Side, p string) {
	if e := r.Ends[s]; e.Keep == nil {
		_ = e.FS.Remove(r.asideName(p))
	}
}

// settleWrites waits until cloud storage has received every file, and only
// then remembers them as synced.
func (r *Runner) settleWrites(ctx context.Context) bool {
	if len(r.held) == 0 {
		return true
	}
	stop := make(chan struct{})
	defer close(stop)
	go func() { // a long upload is not a hanging system
		t := time.NewTicker(max(r.Stall/10, time.Millisecond))
		defer t.Stop()
		for {
			select {
			case <-stop:
				return
			case <-t.C:
				r.touch()
			}
		}
	}()
	for _, s := range []Side{A, B} {
		e := r.Ends[s]
		if !e.Traits.WriteBack {
			continue
		}
		if err := vfs.Flush(ctx, e.FS); err != nil {
			if ctx.Err() == nil {
				r.stop(fmt.Errorf("%s: sending files to the storage failed: %w", e.Name, err))
			}
			return false
		}
	}
	for _, h := range r.held {
		ok := true
		for s, e := range r.Ends {
			if !e.Traits.WriteBack {
				continue
			}
			fi, err := e.FS.Stat(h.st.E[s].Path)
			if err != nil || fi.Size() != h.st.E[s].Size {
				ok = false // the next run compares them
				break
			}
			h.st.E[s] = entryOf(h.st.E[s].Path, fi)
		}
		if ok {
			r.remember(h.key, h.st)
		}
	}
	r.held = nil
	return true
}

func (r *Runner) delete(ctx context.Context, o *Op) error {
	r.current(o.Path)
	e, other := r.Ends[o.To], r.Ends[o.To.other()]
	if _, err := other.FS.Stat(o.Other); !errors.Is(err, fs.ErrNotExist) {
		if err != nil {
			return err
		}
		return &skipError{side: o.To.other(), reason: SkipMoved}
	}
	if o.Kind == OpRmdir {
		fis, err := vfs.ReadDirLinks(e.FS, o.Path)
		if errors.Is(err, fs.ErrNotExist) {
			r.remember(o.Key, nil)
			return nil
		}
		if err != nil {
			return err
		}
		if len(fis) > 0 {
			return &skipError{side: o.To, reason: SkipNotEmpty}
		}
	} else if err := r.expect(o.To, o.Path, o.Dst); err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	var err error
	if o.Kind == OpDelete && e.Keep != nil {
		err = e.Keep.Recycle(o.Path)
	} else {
		err = e.FS.Remove(o.Path)
	}
	if err != nil {
		return err
	}
	if e.Policy != nil {
		e.Policy.Removed()
	}
	r.remember(o.Key, nil)
	return nil
}

// ---------------------------------------------------------------- remotes

// remoteBin keeps deleted and replaced files on a server that is not part
// of Portwell, in a folder next to the synced files.
type remoteBin struct {
	fs  afero.Fs
	now func() time.Time
}

const (
	remoteTrash = "/" + reservedName + "/trash"
	remoteDays  = 30
)

func (b *remoteBin) move(p string) (string, error) {
	dir := path.Join(remoteTrash, b.now().Format("2006-01-02"), random())
	if err := b.fs.MkdirAll(dir, 0o750); err != nil {
		return "", err
	}
	to := path.Join(dir, path.Base(p))
	return to, b.fs.Rename(p, to)
}

func (b *remoteBin) Recycle(p string) error {
	_, err := b.move(p)
	return err
}

func (b *remoteBin) Preserve(p string) (*vfs.Preserved, error) {
	to, err := b.move(p)
	if err != nil {
		return nil, err
	}
	return &vfs.Preserved{
		Undo:     func() { _ = b.fs.Rename(to, p) },
		Replaced: func() bool { return false },
	}, nil
}

// prune removes what was deleted long ago.
func (b *remoteBin) prune() {
	fis, err := vfs.ReadDir(b.fs, remoteTrash)
	if err != nil {
		return
	}
	for _, fi := range fis {
		t, err := time.Parse("2006-01-02", fi.Name())
		if err == nil && fi.IsDir() && !strings.Contains(fi.Name(), "/") && b.now().Sub(t) > remoteDays*day {
			_ = b.fs.RemoveAll(path.Join(remoteTrash, fi.Name()))
		}
	}
}
