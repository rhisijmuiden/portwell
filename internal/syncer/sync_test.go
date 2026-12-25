package syncer

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io/fs"
	mrand "math/rand/v2"
	"net/netip"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/spf13/afero"

	"github.com/rhisijmuiden/portwell/internal/vfs"
)

// bed is a job between two folders on disk.
type bed struct {
	t     *testing.T
	dir   [2]string
	c     *Config
	state map[string]*State
	wrap  [2]func(afero.Fs) afero.Fs
	tr    [2]vfs.Traits
	log   []Item
	keep  bool
	pick  map[string]string
	ok    *Approval
	tune  func(*Runner)
}

func newBed(t *testing.T, mode string) *bed {
	c := &Config{Mode: mode, DeleteOnA: true, DeleteOnB: true, Recoverable: true, GuardPercent: 100}
	c.Normalize()
	return &bed{t: t, dir: [2]string{t.TempDir(), t.TempDir()}, c: c, state: map[string]*State{}, keep: true}
}

func (b *bed) file(s Side, p string) string { return filepath.Join(b.dir[s], filepath.FromSlash(p)) }

var stamp = time.Now().Add(-1000 * time.Hour).Truncate(time.Second)

func (b *bed) put(s Side, p, data string) {
	b.t.Helper()
	f := b.file(s, p)
	if err := os.MkdirAll(filepath.Dir(f), 0o755); err != nil {
		b.t.Fatal(err)
	}
	if err := os.WriteFile(f, []byte(data), 0o644); err != nil {
		b.t.Fatal(err)
	}
	stamp = stamp.Add(10 * time.Second)
	if err := os.Chtimes(f, stamp, stamp); err != nil {
		b.t.Fatal(err)
	}
}

func (b *bed) rm(s Side, p string) {
	b.t.Helper()
	if err := os.RemoveAll(b.file(s, p)); err != nil {
		b.t.Fatal(err)
	}
}

func (b *bed) runner() *Runner {
	r := &Runner{Config: b.c, JobID: "job", State: b.state, Choices: b.pick, Approval: b.ok, Stall: 20 * time.Second}
	for s := range r.Ends {
		var f afero.Fs = afero.NewBasePathFs(afero.NewOsFs(), b.dir[s])
		if b.wrap[s] != nil {
			f = b.wrap[s](f)
		}
		r.Ends[s] = &End{FS: f, Traits: b.tr[s], Name: Side(s).String()}
		if b.keep {
			r.Ends[s].Keep = &remoteBin{fs: f, now: time.Now}
		}
	}
	next := map[string]*State{}
	for k, v := range b.state {
		next[k] = v
	}
	r.Save = func(ch map[string]*State) error {
		for k, v := range ch {
			if v == nil {
				delete(next, k)
			} else {
				next[k] = v
			}
		}
		return nil
	}
	b.log = nil
	r.Log = func(it []Item) error { b.log = append(b.log, it...); return nil }
	if b.tune != nil {
		b.tune(r)
	}
	b.state = next
	return r
}

func (b *bed) run() Result {
	b.t.Helper()
	return b.runner().Run(context.Background())
}

func (b *bed) must() Result {
	b.t.Helper()
	res := b.run()
	if res.Status != StatusOK {
		b.t.Fatalf("status %s: %s %+v\n%+v", res.Status, res.Error, res, b.log)
	}
	return res
}

// idle checks that another run has nothing to do.
func (b *bed) idle() {
	b.t.Helper()
	if res := b.must(); res.Changes() != 0 || res.Planned.Compares != 0 {
		b.t.Fatalf("a second run is not idle: %+v\n%+v", res.Done, b.log)
	}
}

// tree lists the files of a side as "path=content", folders as "path/".
func (b *bed) tree(s Side) string {
	var out []string
	_ = filepath.WalkDir(b.dir[s], func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			b.t.Fatal(err)
		}
		rel, _ := filepath.Rel(b.dir[s], p)
		if rel == "." {
			return nil
		}
		if d.Name() == reservedName {
			return filepath.SkipDir
		}
		if d.IsDir() {
			out = append(out, filepath.ToSlash(rel)+"/")
			return nil
		}
		data, _ := os.ReadFile(p)
		out = append(out, filepath.ToSlash(rel)+"="+string(data))
		return nil
	})
	sort.Strings(out)
	return strings.Join(out, " ")
}

func (b *bed) want(s Side, tree string) {
	b.t.Helper()
	if got := b.tree(s); got != tree {
		b.t.Fatalf("side %s:\n got %s\nwant %s", s, got, tree)
	}
}

func (b *bed) both(tree string) { b.t.Helper(); b.want(A, tree); b.want(B, tree) }

func TestTwoWay(t *testing.T) {
	b := newBed(t, ModeTwoWay)
	b.put(A, "a.txt", "1")
	b.put(A, "dir/x.txt", "x")
	b.put(B, "b.txt", "2")
	os.MkdirAll(b.file(B, "empty/deep"), 0o755)
	b.must()
	b.both("a.txt=1 b.txt=2 dir/ dir/x.txt=x empty/ empty/deep/")
	b.idle()

	b.put(A, "a.txt", "changed on a")
	b.put(B, "b.txt", "changed on b")
	b.rm(B, "dir")
	b.rm(A, "empty")
	b.must()
	b.both("a.txt=changed on a b.txt=changed on b")
	b.idle()
}

func TestDeletesNotCarried(t *testing.T) {
	b := newBed(t, ModeTwoWay)
	b.c.DeleteOnB = false // B keeps what is deleted on A
	b.put(A, "d/keep.txt", "1")
	b.put(A, "gone.txt", "2")
	b.must()
	b.rm(A, "d")
	b.rm(B, "gone.txt")
	b.must()
	b.want(A, "")
	b.want(B, "d/ d/keep.txt=1")
	b.idle()
	b.idle() // the kept file does not come back
	b.want(A, "")

	// It does come back when it changes, or when A gets it again.
	b.put(B, "d/keep.txt", "1b")
	b.must()
	b.both("d/ d/keep.txt=1b")
	b.idle()
}

func TestDeleteVersusChange(t *testing.T) {
	b := newBed(t, ModeTwoWay)
	b.put(A, "d/x.txt", "1")
	b.put(A, "d/y.txt", "1")
	b.must()
	b.rm(A, "d")
	b.put(B, "d/x.txt", "newer")
	b.must()
	b.both("d/ d/x.txt=newer")
	b.idle()
}

func TestMirrorAndBackup(t *testing.T) {
	for _, mode := range []string{ModeMirror, ModeBackup} {
		b := newBed(t, mode)
		b.put(A, "x.txt", "1")
		b.put(B, "extra/e.txt", "e")
		b.must()
		if mode == ModeMirror {
			b.both("x.txt=1")
		} else {
			b.want(B, "extra/ extra/e.txt=e x.txt=1")
			b.want(A, "x.txt=1")
		}
		b.idle()
		b.put(B, "x.txt", "touched")
		b.must()
		if mode == ModeMirror {
			b.both("x.txt=1")
		}
		b.rm(B, "x.txt")
		b.must()
		if !strings.Contains(b.tree(B), "x.txt=1") {
			t.Fatal("not restored on B")
		}
		b.rm(A, "x.txt")
		b.must()
		b.want(A, "")
		if got := strings.Contains(b.tree(B), "x.txt"); got != (mode == ModeBackup) {
			t.Fatalf("%s: x.txt on B: %v", mode, got)
		}
		b.idle()
	}
}

func TestConflicts(t *testing.T) {
	setup := func(rule string) *bed {
		b := newBed(t, ModeTwoWay)
		b.c.Conflict = rule
		b.put(A, "x.txt", "base")
		b.must()
		b.put(A, "x.txt", "from a")
		b.put(B, "x.txt", "from bb") // newest
		return b
	}
	b := setup(ConflictKeepBoth)
	b.must()
	if b.tree(A) != b.tree(B) || !strings.Contains(b.tree(A), "x.txt=from bb") || !strings.Contains(b.tree(A), ").txt=from a") {
		t.Fatalf("a %s\nb %s", b.tree(A), b.tree(B))
	}
	b.idle()
	for rule, want := range map[string]string{ConflictNewest: "from bb", ConflictA: "from a", ConflictB: "from bb"} {
		b := setup(rule)
		b.must()
		b.both("x.txt=" + want)
		b.idle()
	}
	b = setup(ConflictAsk)
	if res := b.must(); len(res.Open) != 1 || res.Changes() != 0 {
		t.Fatalf("%+v", res)
	}
	b.want(A, "x.txt=from a")
	b.pick = map[string]string{"/x.txt": "a"}
	b.must()
	b.both("x.txt=from a")

	// Same contents with another time are no conflict.
	b = setup(ConflictAsk)
	b.put(A, "x.txt", "equal")
	b.put(B, "x.txt", "equal")
	if res := b.must(); len(res.Open) != 0 || res.Changes() != 0 {
		t.Fatalf("%+v", res)
	}
	b.idle()
	// Same size, other contents.
	b.put(A, "x.txt", "equaL")
	b.put(B, "x.txt", "equAl")
	if res := b.must(); len(res.Open) != 1 {
		t.Fatalf("%+v", res)
	}
}

func TestFirstRunNeverDeletes(t *testing.T) {
	b := newBed(t, ModeTwoWay)
	b.put(A, "a.txt", "1")
	b.put(B, "same.txt", "old")
	b.put(A, "same.txt", "newer one")
	b.must()
	for _, s := range []Side{A, B} {
		if tr := b.tree(s); !strings.Contains(tr, "a.txt=1") || !strings.Contains(tr, "=old") || !strings.Contains(tr, "same.txt=newer one") {
			t.Fatal(tr)
		}
	}
}

func TestGuards(t *testing.T) {
	b := newBed(t, ModeTwoWay)
	b.c.GuardPercent = 25
	for i := range 40 {
		b.put(A, fmt.Sprintf("f%d", i), "x")
	}
	b.must()
	// One side lost everything: an empty mount, not a clean-up.
	saved := b.dir[A]
	b.dir[A] = t.TempDir()
	res := b.run()
	if res.Status != StatusBlocked || res.Reason != BlockEmpty || res.Side != "a" || res.Changes() != 0 {
		t.Fatalf("%+v", res)
	}
	// The folder itself is gone.
	b.dir[A] = filepath.Join(b.dir[A], "nothing")
	if res := b.run(); res.Status != StatusFailed || !strings.Contains(res.Error, "gone") {
		t.Fatalf("%+v", res)
	}
	if _, err := os.Stat(b.dir[A]); err == nil {
		t.Fatal("the folder was created")
	}
	b.dir[A] = saved
	b.idle()
	for i := range 11 {
		b.rm(A, fmt.Sprintf("f%d", i))
	}
	if res := b.run(); res.Status != StatusBlocked || res.Reason != BlockDeletes || res.Side != "b" {
		t.Fatalf("%+v", res)
	}
	b.ok = &Approval{Deletes: [2]int64{0, 10}}
	if res := b.run(); res.Status != StatusBlocked {
		t.Fatal("approval for fewer files was accepted")
	}
	b.ok = &Approval{Deletes: [2]int64{0, 11}}
	if res := b.must(); res.Done.Deletes[B] != 11 {
		t.Fatalf("%+v", res)
	}
	b.ok = nil
	b.idle()
}

func TestExcludeCaseAndNames(t *testing.T) {
	b := newBed(t, ModeTwoWay)
	b.c.Exclude = append([]string{"cache/*", "private"}, DefaultExclude...)
	b.tr[B] = vfs.Traits{WindowsNames: true}
	b.put(A, "Thumbs.db", "x")
	b.put(A, "cache/1", "x")
	b.put(A, "Private/2", "x")
	b.put(A, "a:b.txt", "x")
	b.put(A, "ok.txt", "x")
	b.put(A, "Dup.txt", "1")
	b.put(A, "dup.txt", "2")
	b.put(A, "bad\\name", "x")
	b.put(A, "Mixed/One.txt", "1")
	b.put(B, "mixed/Two.txt", "2")
	os.Symlink("/etc/passwd", b.file(A, "link"))
	os.Symlink("/etc", b.file(A, "linkdir"))
	res := b.must()
	b.want(B, "cache/ mixed/ mixed/One.txt=1 mixed/Two.txt=2 ok.txt=x")
	if res.Skipped != 5 {
		t.Fatalf("skipped %d %+v", res.Skipped, b.log)
	}
	b.idle()
	// A folder with something excluded in it is not removed.
	b.rm(B, "cache")
	b.must()
	if _, err := os.Stat(b.file(A, "cache/1")); err != nil {
		t.Fatal("excluded file lost")
	}
}

func TestTypeMismatchIsLeftAlone(t *testing.T) {
	b := newBed(t, ModeMirror)
	b.put(A, "x", "file")
	b.put(B, "x/inside.txt", "1")
	b.put(A, "y", "1")
	if res := b.run(); res.Status != StatusPartial || res.Failed != 1 {
		t.Fatalf("%+v", res)
	}
	b.want(B, "x/ x/inside.txt=1 y=1")
}

func TestSameFolder(t *testing.T) {
	b := newBed(t, ModeTwoWay)
	b.dir[B] = b.file(A, "sub")
	b.put(A, "1", "1")
	b.put(B, "2", "2")
	if res := b.run(); res.Status != StatusFailed || !strings.Contains(res.Error, "inside the other") {
		t.Fatalf("%+v", res)
	}
	b.want(A, "1=1 sub/ sub/2=2")
}

func TestPreviewChangesNothing(t *testing.T) {
	b := newBed(t, ModeMirror)
	b.dir[B] = filepath.Join(b.dir[B], "new")
	b.put(A, "x.txt", "1")
	b.tune = func(r *Runner) { r.Preview = true }
	res := b.must()
	if res.Planned.Copies[B] != 1 || len(b.log) != 1 || len(b.state) != 0 {
		t.Fatalf("%+v %+v", res, b.log)
	}
	if _, err := os.Stat(b.dir[B]); err == nil {
		t.Fatal("folder created")
	}
	b.want(A, "x.txt=1")
}

// faulty fails operations at random, or when told to.
type faulty struct {
	afero.Fs
	mu    sync.Mutex
	rnd   *mrand.Rand
	rate  float64
	block chan struct{}
}

var errFault = errors.New("injected fault")

func (f *faulty) fail() error {
	if f.block != nil {
		<-f.block
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.rnd.Float64() < f.rate {
		return errFault
	}
	return nil
}
func (f *faulty) Rename(a, b string) error {
	if err := f.fail(); err != nil {
		return err
	}
	return f.Fs.Rename(a, b)
}
func (f *faulty) Remove(a string) error {
	if err := f.fail(); err != nil {
		return err
	}
	return f.Fs.Remove(a)
}
func (f *faulty) MkdirAll(a string, m os.FileMode) error {
	if err := f.fail(); err != nil {
		return err
	}
	return f.Fs.MkdirAll(a, m)
}
func (f *faulty) OpenFile(a string, fl int, m os.FileMode) (afero.File, error) {
	if err := f.fail(); err != nil && !strings.HasSuffix(a, probeSuffix) {
		return nil, err
	}
	file, err := f.Fs.OpenFile(a, fl, m)
	if err != nil {
		return nil, err
	}
	return &faultyFile{File: file, f: f}, nil
}
func (f *faulty) Open(a string) (afero.File, error) { return f.OpenFile(a, os.O_RDONLY, 0) }

type faultyFile struct {
	afero.File
	f *faulty
}

func (f *faultyFile) Write(p []byte) (int, error) {
	if err := f.f.fail(); err != nil {
		n, _ := f.File.Write(p[:len(p)/2])
		return n, err
	}
	return f.File.Write(p)
}

// TestNothingGetsLost makes random changes on both sides, with random
// failures and cancelled runs in between. Afterwards both sides are the
// same, and the last version written of every file is still somewhere.
func TestNothingGetsLost(t *testing.T) {
	rounds := 60
	if testing.Short() {
		rounds = 10
	}
	if n, err := strconv.Atoi(os.Getenv("PORTWELL_TEST_SYNC_ROUNDS")); err == nil {
		rounds = n
	}
	for seed := range rounds {
		t.Run(fmt.Sprint(seed), func(t *testing.T) {
			t.Parallel()
			rnd := mrand.New(mrand.NewPCG(uint64(seed), 7))
			b := newBed(t, ModeTwoWay)
			b.c.Verify = seed%3 == 0
			b.keep = seed%5 != 0
			b.tr[B].AtomicWrite = seed%4 == 0
			faults := &faulty{rnd: mrand.New(mrand.NewPCG(uint64(seed), 8))}
			b.wrap[seed%2] = func(f afero.Fs) afero.Fs { faults.Fs = f; return faults }
			clock := time.Now().Add(-10000 * time.Hour).Truncate(time.Second)
			n := 0
			names := []string{"a", "b", "d/a", "d/b", "d/e/c", "f/a", "f/g/h/a"}
			written := map[string]string{} // content → path, still current when synced
			for range 12 {
				for range rnd.IntN(6) {
					s := Side(rnd.IntN(2))
					p := names[rnd.IntN(len(names))]
					f := b.file(s, p)
					switch rnd.IntN(4) {
					case 0:
						if data, err := os.ReadFile(f); err == nil {
							delete(written, string(data)) // deleted on purpose
							os.Remove(f)
						}
					case 1:
						d := filepath.Dir(f)
						if d != b.dir[s] {
							filepath.WalkDir(d, func(p string, e fs.DirEntry, err error) error {
								if err == nil && !e.IsDir() {
									data, _ := os.ReadFile(p)
									delete(written, string(data))
								}
								return nil
							})
							os.RemoveAll(d)
						}
					default:
						if data, err := os.ReadFile(f); err == nil {
							delete(written, string(data)) // replaced on purpose
						}
						n++
						data := fmt.Sprintf("v%d%s", n, strings.Repeat("x", rnd.IntN(3)))
						os.MkdirAll(filepath.Dir(f), 0o755)
						os.WriteFile(f, []byte(data), 0o644)
						clock = clock.Add(time.Duration(3+rnd.IntN(5)) * time.Second)
						os.Chtimes(f, clock, clock)
						written[data] = p
					}
				}
				faults.mu.Lock()
				faults.rate = []float64{0, 0.02, 0.2}[rnd.IntN(3)]
				faults.mu.Unlock()
				r := b.runner()
				ctx, cancel := context.WithCancel(context.Background())
				if rnd.IntN(4) == 0 {
					wait := time.Duration(rnd.IntN(3000)) * time.Microsecond
					go func() { time.Sleep(wait); cancel() }()
				}
				r.Run(ctx)
				cancel()
			}
			faults.mu.Lock()
			faults.rate = 0
			faults.mu.Unlock()
			// When everything on one side was deleted, the run asks first.
			if res := b.runner().Run(context.Background()); res.Status == StatusBlocked {
				r := b.runner()
				r.Approval = &Approval{Deletes: res.Planned.Deletes, Replaces: res.Planned.Updates}
				r.Run(context.Background())
			}
			b.must()
			b.must()
			if b.tree(A) != b.tree(B) {
				t.Fatalf("not the same:\na %s\nb %s", b.tree(A), b.tree(B))
			}
			b.idle()
			if tr := b.tree(A); strings.Contains(tr, tempPrefix) {
				t.Fatalf("temporary files left: %s", tr)
			}
			tree := " " + b.tree(A) + " "
			for data, p := range written {
				if !strings.Contains(tree, "="+data+" ") {
					t.Errorf("%s of %s is gone from both sides:%s", data, p, tree)
				}
			}
		})
	}
}

func TestStall(t *testing.T) {
	b := newBed(t, ModeTwoWay)
	b.put(A, "x", "1")
	block := make(chan struct{})
	b.wrap[B] = func(f afero.Fs) afero.Fs {
		return &faulty{Fs: f, rnd: mrand.New(mrand.NewPCG(1, 1)), block: block}
	}
	b.tune = func(r *Runner) { r.Stall = 200 * time.Millisecond }
	res := b.run()
	close(block)
	if res.Status != StatusFailed || !strings.Contains(res.Error, "no answer") {
		t.Fatalf("%+v", res)
	}
	time.Sleep(100 * time.Millisecond)
	if strings.Contains(b.tree(B), "x=") {
		t.Fatal("the abandoned run went on")
	}
}

// policy is a Policy with a quota and a virus.
type testPolicy struct {
	left  int64
	virus string
	fs    afero.Fs
}

func (p *testPolicy) Allowance() int64 { return p.left }
func (p *testPolicy) Own(string)       {}
func (p *testPolicy) Removed()         {}
func (p *testPolicy) Written(n string, _ int64) error {
	if data, _ := afero.ReadFile(p.fs, n); p.virus != "" && bytes.Contains(data, []byte(p.virus)) {
		_ = p.fs.Remove(n)
		return &vfs.InfectedError{Signature: "Test"}
	}
	return nil
}

func TestPolicy(t *testing.T) {
	b := newBed(t, ModeTwoWay)
	b.put(A, "x.txt", "fine")
	b.must()
	left := int64(-1)
	b.tune = func(r *Runner) { r.Ends[B].Policy = &testPolicy{left: left, virus: "EICAR", fs: r.Ends[B].FS} }
	b.put(A, "x.txt", "EICAR here")
	if res := b.run(); res.Status != StatusPartial {
		t.Fatalf("%+v", res)
	}
	b.want(B, "x.txt=fine") // the clean version is back
	if res := b.run(); res.Failed != 1 || b.log[0].Reason != SkipInfected {
		t.Fatalf("tried again: %+v %+v", res, b.log)
	}
	b.put(A, "x.txt", "clean")
	b.must()
	b.both("x.txt=clean")
	left = 3
	b.put(A, "big.txt", "12345")
	if res := b.run(); res.Status != StatusFailed || !strings.Contains(res.Error, "quota") {
		t.Fatalf("%+v", res)
	}
	b.want(B, "x.txt=clean")
}

func TestCoarseTimes(t *testing.T) {
	ftp := vfs.Traits{CoarseTimes: true}
	noon := time.Date(2026, 3, 1, 12, 34, 56, 0, time.UTC)
	e := func(t time.Time) *Entry { return &Entry{Path: "/x", Size: 1, MTime: t.UnixMilli()} }
	midnight, minute := noon.Truncate(24*time.Hour), noon.Truncate(time.Minute)
	if !unchanged(ftp, e(noon), e(midnight)) || !unchanged(ftp, e(minute), e(noon)) || !unchanged(ftp, e(minute), e(midnight)) {
		t.Error("a rounded time counts as a change")
	}
	if unchanged(ftp, e(noon), e(noon.Add(time.Hour))) || unchanged(vfs.Traits{}, e(noon), e(midnight)) || unchanged(ftp, e(noon), e(midnight.Add(-24*time.Hour))) {
		t.Error("a change was missed")
	}
}

func TestWindowsNames(t *testing.T) {
	for _, n := range []string{"a:b", "con", "NUL.txt", "com1", "end.", "end ", "what?"} {
		if !windowsRefuses(n) {
			t.Errorf("%q accepted", n)
		}
	}
	for _, n := range []string{"console.txt", ".hidden", "com10", "a b.txt", "ünï"} {
		if windowsRefuses(n) {
			t.Errorf("%q refused", n)
		}
	}
	for _, n := range []string{"a\nb", `a\b`, "..", "\xff"} {
		if !badName(n) {
			t.Errorf("%q accepted", n)
		}
	}
}

func TestValidate(t *testing.T) {
	good := func() *Config {
		return &Config{A: Endpoint{Kind: KindStorage, BackendID: "1", Path: "/a"}, B: Endpoint{Kind: KindRemote, Path: "/b", Remote: &Remote{Type: "ftp", Config: vfs.BackendConfig{Host: "h"}}}}
	}
	if err := good().Validate(); err != nil {
		t.Fatal(err)
	}
	for name, f := range map[string]func(*Config){
		"local remote": func(c *Config) { c.B.Remote.Type = "local"; c.B.Remote.Config.Path = "/etc" },
		"injection":    func(c *Config) { c.B.Remote.Config.Username = "a\r\nDELE x" },
		"reserved":     func(c *Config) { c.A.Path = "/.portwell/trash" },
		"control":      func(c *Config) { c.A.Path = "/a\nb" },
		"pattern":      func(c *Config) { c.Exclude = []string{"[a"} },
		"mail":         func(c *Config) { c.Notify.Emails = []string{"nobody"} },
	} {
		c := good()
		f(c)
		if c.Validate() == nil {
			t.Errorf("%s accepted", name)
		}
	}
	if !nested("/a", "/a/b") || !nested("/", "/x") || nested("/a", "/ab") || !nested("/A", "/a") {
		t.Error("nested")
	}
}

// A user without the right to delete cannot do so by choosing the side
// where the file is gone.
func TestConflictWithoutDeleteRight(t *testing.T) {
	b := newBed(t, ModeTwoWay)
	b.c.Conflict = ConflictAsk
	b.tune = func(r *Runner) { r.Ends[A].NoDelete = true }
	b.put(A, "f", "one")
	b.must()
	b.put(A, "f", "changed")
	b.rm(B, "f")
	res := b.must()
	if len(res.Open) != 1 {
		t.Fatalf("%+v", res)
	}
	b.pick = map[string]string{res.Open[0].Key: "b"}
	if res = b.must(); len(res.Open) != 1 || !exists(b.file(A, "f")) {
		t.Fatalf("deleted without the right: %+v", res)
	}
	b.tune = nil
	if b.must(); exists(b.file(A, "f")) {
		t.Fatal("the choice was not carried out")
	}
}

func exists(p string) bool { _, err := os.Stat(p); return err == nil }

func TestLimits(t *testing.T) {
	b := newBed(t, ModeTwoWay)
	for i := range 50 {
		b.put(A, fmt.Sprintf("f%d", i), "x")
	}
	b.tune = func(r *Runner) { r.MaxLines = 10 }
	b.must()
	if last := b.log[len(b.log)-1]; len(b.log) != 11 || last.Reason != SkipMore || last.Detail != "40" {
		t.Fatalf("%d lines, last %+v", len(b.log), last)
	}
	// Items that are left alone count as well.
	b = newBed(t, ModeTwoWay)
	for i := range 50 {
		if err := os.Symlink("x", b.file(A, fmt.Sprintf("l%d", i))); err != nil {
			t.Skip("no symbolic links here")
		}
	}
	b.tune = func(r *Runner) { r.MaxEntries = 40 }
	if res := b.run(); res.Status != StatusFailed || !strings.Contains(res.Error, "too many files") {
		t.Fatalf("%+v", res)
	}
}

type panicking struct{ afero.Fs }

func (panicking) Open(string) (afero.File, error) { panic("slice bounds out of range") }

func TestPanicIsAFailure(t *testing.T) {
	b := newBed(t, ModeTwoWay)
	b.put(A, "f", "x")
	b.wrap[A] = func(f afero.Fs) afero.Fs { return panicking{f} }
	if res := b.run(); res.Status != StatusFailed {
		t.Fatalf("%+v", res)
	}
}

func TestAddresses(t *testing.T) {
	own := []netip.Prefix{netip.MustParsePrefix("2a02:a44e:1234:1::/64"), netip.MustParsePrefix("93.184.216.10/32")}
	for a, want := range map[string]bool{
		"93.184.216.34": true, "2606:2800:220:1::1": true,
		"2a02:a44e:1234:1::10": false, "93.184.216.10": false, "::ffff:93.184.216.10": false, "10.0.0.1": false, "fe80::1%eth0": false,
	} {
		if got := allowedAddr(netip.MustParseAddr(a), nil, own); got != want {
			t.Errorf("%s: %v", a, got)
		}
	}
	if !allowedAddr(netip.MustParseAddr("2a02:a44e:1234:1::10"), []string{"2a02:a44e:1234:1::10"}, own) {
		t.Error("an address the administrator allowed was refused")
	}
	if len(ownNets()) == 0 {
		t.Error("the networks of this machine are not known")
	}
}
