package syncer

import (
	"fmt"
	"path"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/rhisijmuiden/portwell/internal/vfs"
)

// State is what a job remembers about one file or folder after it was
// synced. E holds what each side looked like; nil means it was deleted
// there and is kept on the other side on purpose.
type State struct {
	Dir bool      `json:"d,omitempty"`
	E   [2]*Entry `json:"e"`
	// Reject identifies a file the virus scanner refused, so it is not
	// copied again until it changes.
	Reject string `json:"r,omitempty"`
}

// OpKind is a kind of change.
type OpKind string

// The changes a run makes, which are also the actions in its audit log.
const (
	OpMkdir    OpKind = "mkdir"
	OpCopy     OpKind = "copy"      // new on the other side
	OpUpdate   OpKind = "update"    // replaces an older file
	OpKeepBoth OpKind = "keep_both" // changed on both sides, both are kept
	OpCompare  OpKind = "compare"   // same size, contents are compared first
	OpConflict OpKind = "conflict"  // waits for a choice
	OpDelete   OpKind = "delete"
	OpRmdir    OpKind = "rmdir"
)

// Op is one planned change on side To.
type Op struct {
	Kind OpKind
	Key  string
	To   Side
	Path string // on side To
	// Src is the file on the other side, Dst the one on To (nil when new).
	Src, Dst *Entry
	// Other is where a deleted item was on the other side; it must still be
	// gone there.
	Other string
	// Else is what happens when a compare finds different contents.
	Else *Op
}

func (o *Op) size() int64 {
	switch {
	case o.Src != nil && !o.Src.Dir:
		return o.Src.Size
	case o.Dst != nil && !o.Dst.Dir:
		return o.Dst.Size
	}
	return 0
}

// Plan is everything a run will do.
type Plan struct {
	Mkdirs    []*Op // parents first
	Compares  []*Op
	Copies    []*Op // copies, updates and keep-both
	Deletes   []*Op
	Rmdirs    []*Op // deepest first
	Conflicts []*Op
	Issues    []Issue
	// Records are changes to the state that need no work (nil = forget).
	Records map[string]*State

	Files [2]int64 // files on each side

	add func(*Op) // files the outcome of a compare
}

// planner decides what to do with every item, from what both sides look
// like now and what they looked like after the last run.
type planner struct {
	c       *Config
	scan    [2]*Scan
	traits  [2]vfs.Traits
	state   map[string]*State
	choices map[string]string // conflicts somebody decided: a, b or both
	locked  [2]bool           // sides where nothing may be deleted
	now     time.Time

	p       *Plan
	blocked map[string]bool
	alive   [2]map[string]bool // folders that hold something that stays
	needed  [2]map[string]bool // folders that must exist
	taken   map[string]bool    // names given to conflict copies
}

func makePlan(c *Config, a, b *Scan, ta, tb vfs.Traits, state map[string]*State, choices map[string]string, locked [2]bool, now time.Time) *Plan {
	pl := &planner{
		c: c, scan: [2]*Scan{a, b}, traits: [2]vfs.Traits{ta, tb}, state: state, choices: choices, locked: locked, now: now,
		p:       &Plan{Records: map[string]*State{}, Files: [2]int64{a.Files, b.Files}},
		blocked: map[string]bool{"/": false},
		alive:   [2]map[string]bool{{}, {}},
		needed:  [2]map[string]bool{{}, {}},
		taken:   map[string]bool{},
	}
	pl.p.add = pl.add
	pl.run()
	return pl.p
}

func (pl *planner) run() {
	pl.p.Issues = append(append(pl.p.Issues, pl.scan[A].Issues...), pl.scan[B].Issues...)
	keys := make([]string, 0, len(pl.scan[A].Entries))
	seen := map[string]bool{}
	collect := func(k string) {
		if !seen[k] {
			seen[k] = true
			keys = append(keys, k)
		}
	}
	for k, a := range pl.scan[A].Entries {
		collect(k)
		if b := pl.scan[B].Entries[k]; b != nil && a.Dir != b.Dir && !pl.isBlocked(k) {
			pl.blocked[k] = true
			pl.p.Issues = append(pl.p.Issues, Issue{Side: A, Path: a.Path, Reason: SkipType, Error: true})
		}
	}
	for k := range pl.scan[B].Entries {
		collect(k)
	}
	for k := range pl.state {
		collect(k)
	}
	sort.Strings(keys)

	// Whatever is unknown stays, and so do the folders around it.
	for s, sc := range pl.scan {
		for k := range sc.Blocked {
			mark(pl.alive[s], k)
		}
		for k := range sc.Kept {
			mark(pl.alive[s], k+"/.")
		}
	}

	var dirs []string
	for _, k := range keys {
		a, b := pl.scan[A].Entries[k], pl.scan[B].Entries[k]
		if pl.isBlocked(k) {
			for s, e := range [2]*Entry{a, b} {
				if e != nil {
					mark(pl.alive[s], k)
				}
			}
			continue
		}
		if a == nil && b == nil {
			pl.p.Records[k] = nil
			continue
		}
		if (a != nil && a.Dir) || (b != nil && b.Dir) {
			dirs = append(dirs, k)
			continue
		}
		pl.file(k, a, b)
	}
	// Deepest folders first: what happens to a folder depends on what is
	// left in it.
	sort.Slice(dirs, func(i, j int) bool {
		if di, dj := strings.Count(dirs[i], "/"), strings.Count(dirs[j], "/"); di != dj {
			return di > dj
		}
		return dirs[i] < dirs[j]
	})
	for _, k := range dirs {
		pl.folder(k, [2]*Entry{pl.scan[A].Entries[k], pl.scan[B].Entries[k]})
	}
	for _, s := range []Side{A, B} {
		for k := range pl.needed[s] {
			if k == "/" || pl.scan[s].Entries[k] != nil {
				continue
			}
			pl.p.Mkdirs = append(pl.p.Mkdirs, &Op{Kind: OpMkdir, Key: k, To: s, Path: pl.pathOn(s, k), Src: pl.scan[s.other()].Entries[k]})
		}
	}
	sort.Slice(pl.p.Mkdirs, func(i, j int) bool {
		x, y := pl.p.Mkdirs[i], pl.p.Mkdirs[j]
		if x.Key != y.Key {
			return x.Key < y.Key // a parent sorts before what is inside it
		}
		return x.To < y.To
	})
}

// isBlocked reports whether an item, or a folder it is in, must be left
// alone on both sides.
func (pl *planner) isBlocked(k string) bool {
	if v, ok := pl.blocked[k]; ok {
		return v
	}
	v := pl.scan[A].Blocked[k] != "" || pl.scan[B].Blocked[k] != "" || pl.isBlocked(path.Dir(k))
	pl.blocked[k] = v
	return v
}

// mark marks the folders above k.
func mark(m map[string]bool, k string) {
	for d := path.Dir(k); !m[d]; d = path.Dir(d) {
		m[d] = true
		if d == "/" {
			return
		}
	}
}

// pathOn returns where an item is, or will be, on side s. Folder names keep
// the spelling side s already uses.
func (pl *planner) pathOn(s Side, k string) string {
	if k == "/" {
		return "/"
	}
	if e := pl.scan[s].Entries[k]; e != nil {
		return e.Path
	}
	name := path.Base(k)
	if e := pl.scan[s.other()].Entries[k]; e != nil {
		name = path.Base(e.Path)
	}
	return path.Join(pl.pathOn(s, path.Dir(k)), name)
}

func signature(s Side, e *Entry) string {
	return s.String() + ":" + strconv.FormatInt(e.Size, 10) + ":" + strconv.FormatInt(e.MTime, 10)
}

const day = 24 * time.Hour

// unchanged compares a file with what the same side looked like earlier.
func unchanged(t vfs.Traits, was, is *Entry) bool {
	if was == nil || is == nil || was.Dir != is.Dir || was.Size != is.Size {
		return false
	}
	d := was.MTime - is.MTime
	if d < 0 {
		d = -d
	}
	if d <= 1 {
		return true
	}
	if t.CoarseTimes {
		// A listing shows minutes for new files and only the date for old
		// ones, so the same file can seem to lose its time of day.
		if d < time.Minute.Milliseconds() && (was.MTime%60000 == 0 || is.MTime%60000 == 0) {
			return true
		}
		if d < day.Milliseconds() && (was.MTime%day.Milliseconds() == 0 || is.MTime%day.Milliseconds() == 0) {
			return true
		}
	}
	return false
}

// equal reports whether two files that were never synced can be taken for
// the same one without reading them.
func (pl *planner) equal(a, b *Entry) bool {
	if pl.traits[A].NoModTimes || pl.traits[B].NoModTimes {
		return false
	}
	return a.Size == b.Size && a.MTime-b.MTime <= 2000 && b.MTime-a.MTime <= 2000
}

func (pl *planner) record(k string, a, b *Entry) {
	dir := (a != nil && a.Dir) || (b != nil && b.Dir)
	if st := pl.state[k]; st != nil && st.Dir == dir && st.Reject == "" && same(st.E[A], a) && same(st.E[B], b) {
		return
	}
	pl.p.Records[k] = &State{Dir: dir, E: [2]*Entry{a, b}}
}

func same(x, y *Entry) bool {
	if x == nil || y == nil {
		return x == y
	}
	return *x == *y
}

func (pl *planner) copyOp(k string, to Side) *Op {
	src, dst := pl.scan[to.other()].Entries[k], pl.scan[to].Entries[k]
	op := &Op{Kind: OpCopy, Key: k, To: to, Path: pl.pathOn(to, k), Src: src, Dst: dst}
	if dst != nil {
		op.Kind = OpUpdate
	}
	return op
}

func (pl *planner) copy(k string, to Side) {
	op := pl.copyOp(k, to)
	pl.stay(k)
	if st := pl.state[k]; st != nil && st.Reject != "" && st.Reject == signature(to.other(), op.Src) {
		pl.p.Issues = append(pl.p.Issues, Issue{Side: to.other(), Path: op.Src.Path, Reason: SkipInfected, Error: true})
		return
	}
	mark(pl.needed[to], k)
	mark(pl.alive[to], k)
	pl.p.Copies = append(pl.p.Copies, op)
}

// stay marks the folders around the copies of an item that remain.
func (pl *planner) stay(k string) {
	for _, s := range []Side{A, B} {
		if pl.scan[s].Entries[k] != nil {
			mark(pl.alive[s], k)
		}
	}
}

func (pl *planner) remove(k string, from Side) {
	pl.p.Deletes = append(pl.p.Deletes, &Op{Kind: OpDelete, Key: k, To: from, Path: pl.pathOn(from, k), Other: pl.pathOn(from.other(), k), Dst: pl.scan[from].Entries[k]})
}

// compare reads both files before deciding: equal contents need no work.
func (pl *planner) compare(k string, otherwise *Op) {
	pl.stay(k)
	a, b := pl.scan[A].Entries[k], pl.scan[B].Entries[k]
	pl.p.Compares = append(pl.p.Compares, &Op{Kind: OpCompare, Key: k, To: B, Path: b.Path, Src: a, Dst: b, Else: otherwise})
}

func (pl *planner) file(k string, a, b *Entry) {
	st := pl.state[k]
	if st == nil || st.Dir {
		st = &State{}
	}
	e := [2]*Entry{a, b}
	known := st.E[A] != nil || st.E[B] != nil
	var changed [2]bool
	for s := range e {
		changed[s] = e[s] != nil && !unchanged(pl.traits[s], st.E[s], e[s])
	}

	if a == nil || b == nil {
		pl.oneSided(k, e, st, known, changed)
		return
	}

	// On both sides.
	pl.stay(k)
	if st.E[A] != nil && st.E[B] != nil {
		if !changed[A] && !changed[B] {
			return
		}
		switch pl.c.Mode {
		case ModeTwoWay:
			if !changed[B] {
				pl.copy(k, B)
				return
			}
			if !changed[A] {
				pl.copy(k, A)
				return
			}
		case ModeBackup:
			if !changed[A] {
				return // only the backup changed; it is replaced when A changes
			}
		}
	}
	if !known && pl.equal(a, b) {
		pl.record(k, a, b)
		return
	}
	var op *Op
	if pl.c.Mode == ModeTwoWay {
		op = pl.conflict(k)
	} else {
		op = pl.copyOp(k, B)
	}
	if a.Size == b.Size {
		pl.compare(k, op)
		return
	}
	pl.add(op)
}

// add files an operation in the right list.
func (pl *planner) add(op *Op) {
	switch op.Kind {
	case OpConflict:
		pl.p.Conflicts = append(pl.p.Conflicts, op)
	case OpKeepBoth:
		pl.p.Copies = append(pl.p.Copies, op)
	default:
		pl.copy(op.Key, op.To)
	}
}

// oneSided handles a file that exists on one side only.
func (pl *planner) oneSided(k string, e [2]*Entry, st *State, known bool, changed [2]bool) {
	has := A
	if e[A] == nil {
		has = B
	}
	gone := has.other()
	switch pl.c.Mode {
	case ModeMirror:
		if has == A {
			pl.copy(k, B)
		} else {
			pl.remove(k, B)
		}
		return
	case ModeBackup:
		pl.stay(k)
		if has == A {
			pl.copy(k, B)
		} else {
			pl.record(k, nil, e[B])
		}
		return
	}
	switch {
	case !known, st.E[has] == nil:
		pl.copy(k, gone) // new
	case changed[has] && st.E[gone] == nil:
		pl.copy(k, gone) // kept after a deletion, and changed since
	case st.E[gone] == nil:
		pl.stay(k) // kept on purpose
	case changed[has]:
		// Deleted here and changed there: the change wins, unless somebody
		// wants to decide.
		choice := pl.choices[k]
		if choice == gone.String() && pl.locked[has] {
			choice = "" // the choice is still to be made
		}
		if choice == "" && pl.c.Conflict == ConflictAsk {
			pl.stay(k)
			pl.p.Conflicts = append(pl.p.Conflicts, &Op{Kind: OpConflict, Key: k, To: gone, Path: e[has].Path, Src: e[has]})
			return
		}
		if choice == gone.String() {
			pl.remove(k, has)
			return
		}
		pl.copy(k, gone)
	case pl.c.carries(has):
		pl.remove(k, has)
	default:
		pl.stay(k)
		kept := [2]*Entry{}
		kept[has] = e[has]
		pl.record(k, kept[A], kept[B])
	}
}

// conflict decides about a file that changed on both sides.
func (pl *planner) conflict(k string) *Op {
	a, b := pl.scan[A].Entries[k], pl.scan[B].Entries[k]
	newest := A
	if b.MTime > a.MTime {
		newest = B
	}
	rule := pl.c.Conflict
	if c := pl.choices[k]; c != "" {
		rule = c
		if c == "both" {
			rule = ConflictKeepBoth
		}
	}
	switch rule {
	case ConflictA:
		return pl.copyOp(k, B)
	case ConflictB:
		return pl.copyOp(k, A)
	case ConflictNewest:
		return pl.copyOp(k, newest.other())
	case ConflictAsk:
		return &Op{Kind: OpConflict, Key: k, To: B, Path: a.Path, Src: a, Dst: b}
	}
	// The older file gets another name; To is the side it is on.
	loser := newest.other()
	old := pl.scan[loser].Entries[k]
	return &Op{Kind: OpKeepBoth, Key: k, To: loser, Path: pl.conflictName(old), Src: pl.scan[newest].Entries[k], Dst: old}
}

// conflictName finds a free name for a second copy of a file.
func (pl *planner) conflictName(e *Entry) string {
	dir, base := path.Split(e.Path)
	ext := path.Ext(base)
	if ext == base {
		ext = ""
	}
	stem := strings.TrimSuffix(base, ext)
	stamp := time.UnixMilli(e.MTime)
	if stamp.Year() < 1980 {
		stamp = pl.now
	}
	for i := 1; ; i++ {
		n := fmt.Sprintf("%s (conflict %s)%s", stem, stamp.Format("2006-01-02 1504"), ext)
		if i > 1 {
			n = fmt.Sprintf("%s (conflict %s, %d)%s", stem, stamp.Format("2006-01-02 1504"), i, ext)
		}
		p := path.Join(dir, n)
		k := keyOf(p)
		if pl.scan[A].Entries[k] == nil && pl.scan[B].Entries[k] == nil && pl.scan[A].Blocked[k] == "" && pl.scan[B].Blocked[k] == "" && !pl.taken[k] {
			pl.taken[k] = true
			return p
		}
	}
}

func (pl *planner) folder(k string, e [2]*Entry) {
	if e[A] != nil && e[B] != nil {
		pl.record(k, e[A], e[B])
		pl.stay(k)
		return
	}
	has := A
	if e[A] == nil {
		has = B
	}
	gone := has.other()
	st := pl.state[k]
	if st == nil || !st.Dir {
		st = &State{}
	}
	if pl.needed[gone][k] {
		pl.stay(k)
		return // created because something goes in it
	}
	create := func() {
		pl.stay(k)
		pl.needed[gone][k] = true
		mark(pl.needed[gone], k)
		mark(pl.alive[gone], k)
	}
	drop := func() {
		if pl.alive[has][k] {
			pl.stay(k)
			return
		}
		pl.p.Rmdirs = append(pl.p.Rmdirs, &Op{Kind: OpRmdir, Key: k, To: has, Path: e[has].Path, Other: pl.pathOn(gone, k), Dst: e[has]})
	}
	switch pl.c.Mode {
	case ModeBackup, ModeMirror:
		switch {
		case has == A && pl.traits[B].NoEmptyDirs:
			pl.stay(k)
		case has == A:
			create()
		case pl.c.Mode == ModeMirror && !pl.traits[A].NoEmptyDirs:
			drop()
		default:
			pl.stay(k)
		}
		return
	}
	switch {
	case pl.traits[gone].NoEmptyDirs:
		pl.stay(k) // a folder without files cannot exist there
	case st.E[A] == nil && st.E[B] == nil, st.E[has] == nil:
		create() // new
	case st.E[gone] == nil:
		pl.stay(k) // kept on purpose
	case pl.c.carries(has):
		drop()
	default:
		pl.stay(k)
		kept := [2]*Entry{}
		kept[has] = e[has]
		pl.record(k, kept[A], kept[B])
	}
}

// ---------------------------------------------------------------- guard

// Counts sums up what a plan does per side.
type Counts struct {
	Copies   [2]int64 `json:"copies"`
	Updates  [2]int64 `json:"updates"`
	Deletes  [2]int64 `json:"deletes"`
	Bytes    [2]int64 `json:"bytes"`
	Compares int64    `json:"compares"`
	Conflict int64    `json:"conflicts"`
	Folders  int64    `json:"folders"`
}

// Counts sums up the plan.
func (p *Plan) Counts() Counts {
	var c Counts
	for _, o := range p.Copies {
		switch o.Kind {
		case OpUpdate:
			c.Updates[o.To]++
			c.Bytes[o.To] += o.Src.Size
		case OpKeepBoth:
			c.Updates[o.To]++
			c.Copies[o.To.other()]++
			c.Bytes[o.To] += o.Src.Size
			c.Bytes[o.To.other()] += o.Dst.Size
		default:
			c.Copies[o.To]++
			c.Bytes[o.To] += o.Src.Size
		}
	}
	for _, o := range p.Deletes {
		c.Deletes[o.To]++
	}
	c.Compares, c.Conflict = int64(len(p.Compares)), int64(len(p.Conflicts))
	c.Folders = int64(len(p.Mkdirs) + len(p.Rmdirs))
	return c
}

// Approval is how much somebody agreed to delete and replace.
type Approval struct {
	Deletes  [2]int64 `json:"deletes"`
	Replaces [2]int64 `json:"replaces"`
}

// Reasons to stop a run before it changes anything.
const (
	BlockEmpty    = "empty"    // one side is empty, the other would be emptied
	BlockDeletes  = "deletes"  // too many files would be deleted
	BlockReplaces = "replaces" // too many files would be replaced
)

// guard returns why a plan may not run without approval ("" = go ahead).
func (p *Plan) guard(c *Config, ok *Approval) (reason string, side Side) {
	n := p.Counts()
	for _, s := range []Side{A, B} {
		if ok != nil && n.Deletes[s] <= ok.Deletes[s] && n.Updates[s] <= ok.Replaces[s] {
			continue
		}
		over := func(v, least int64) bool {
			return v >= least && v*100 > int64(c.GuardPercent)*p.Files[s]
		}
		emptied := int64(1)
		if c.Recoverable {
			emptied = 5 // a handful of files can come back from the recycle bin
		}
		switch {
		case p.Files[s.other()] == 0 && n.Deletes[s] >= emptied:
			return BlockEmpty, s.other()
		case c.GuardPercent < 100 && over(n.Deletes[s], 10):
			return BlockDeletes, s
		case c.GuardPercent < 100 && over(n.Updates[s], 50):
			return BlockReplaces, s
		}
	}
	return "", A
}
