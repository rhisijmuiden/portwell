package syncer

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"path"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"unicode/utf8"

	"github.com/spf13/afero"
	"golang.org/x/text/unicode/norm"

	"github.com/rhisijmuiden/portwell/internal/vfs"
)

// Entry is a file or folder on one side.
type Entry struct {
	Path  string `json:"p"`           // relative to the job's folder, "/a/b.txt"
	Dir   bool   `json:"d,omitempty"` //
	Size  int64  `json:"s,omitempty"`
	MTime int64  `json:"m,omitempty"` // Unix milliseconds
}

// Issue is something a run leaves alone, and why.
type Issue struct {
	Side   Side
	Path   string
	Reason string
	Detail string
	Error  bool // needs attention, as opposed to a file type that is never synced
}

// Reasons for leaving an item alone.
const (
	SkipLink       = "link"       // symbolic link, junction or device
	SkipName       = "name"       // name with characters no system handles safely
	SkipOtherName  = "other_name" // name the other side does not allow
	SkipCase       = "case"       // two names that differ only in case
	SkipType       = "type"       // a file on one side, a folder on the other
	SkipUnreadable = "unreadable" // folder could not be listed
	SkipDeep       = "deep"       // too many nested folders
	SkipChanging   = "changing"   // being written right now
	SkipMoved      = "moved_on"   // changed since this run looked at it
	SkipInfected   = "infected"   // refused by the virus scanner earlier
	SkipNotEmpty   = "not_empty"  // folder still holds something
	SkipConflict   = "conflict"   // waits for a choice
	SkipMore       = "more"       // stands for lines that were left out, Detail is how many
	tempPrefix     = ".pwsync-"   // temporary files of running jobs
	maxDepth       = 100          //
	scanWorkers    = 6            // folders listed at the same time per side
	probeSuffix    = ".probe"     //
	maxEntries     = 5_000_000    // stop before memory runs out
	maxUserEntries = 500_000      // the same for the jobs of users
	reservedName   = ".portwell"  // recycle bin and versions
)

// Scan is what one side looks like.
type Scan struct {
	Entries map[string]*Entry
	// Blocked holds items (and everything below them) that are unknown or
	// unsupported; a run never touches them on either side.
	Blocked map[string]string
	// Kept are folders that hold excluded items, so they cannot go away.
	Kept   map[string]bool
	Issues []Issue
	Files  int64
	Bytes  int64
	// Stale are temporary files an interrupted run of this job left behind.
	Stale []string
	// Probe is set when the probe file of this run was seen.
	Probe bool
}

func newScan() *Scan {
	return &Scan{Entries: map[string]*Entry{}, Blocked: map[string]string{}, Kept: map[string]bool{}}
}

// keyOf folds case and Unicode form, so both sides use the same key for a
// file whose name differs only in that (Windows, macOS, NAS).
func keyOf(p string) string { return strings.ToLower(norm.NFC.String(p)) }

// matcher decides which items are excluded.
type matcher struct{ base, full []string }

func newMatcher(patterns []string) *matcher {
	m := &matcher{}
	for _, p := range patterns {
		p = strings.TrimSuffix(keyOf(strings.ReplaceAll(strings.TrimSpace(p), `\`, "/")), "/")
		if p == "" {
			continue
		}
		if strings.Contains(p, "/") {
			m.full = append(m.full, "/"+strings.TrimPrefix(p, "/"))
		} else {
			m.base = append(m.base, p)
		}
	}
	return m
}

func (m *matcher) match(key string) bool {
	base := path.Base(key)
	for _, p := range m.base {
		if ok, _ := path.Match(p, base); ok {
			return true
		}
	}
	for _, p := range m.full {
		if ok, _ := path.Match(p, key); ok {
			return true
		}
	}
	return false
}

// badName reports names that cannot be used safely: Portwell and some
// protocols treat a backslash as a separator, and control characters could
// inject commands into an FTP session.
func badName(n string) bool {
	return n == "" || n == "." || n == ".." || !utf8.ValidString(n) || strings.ContainsAny(n, `/\`) || strings.ContainsFunc(n, isControl)
}

// windowsRefuses reports names that Windows does not allow. "a:b" would
// even silently write into a hidden stream of the file "a".
func windowsRefuses(n string) bool {
	if strings.ContainsAny(n, `<>:"|?*`) || strings.HasSuffix(n, ".") || strings.HasSuffix(n, " ") {
		return true
	}
	stem, _, _ := strings.Cut(strings.ToUpper(n), ".")
	switch stem = strings.TrimSpace(stem); stem {
	case "CON", "PRN", "AUX", "NUL":
		return true
	}
	return len(stem) == 4 && (strings.HasPrefix(stem, "COM") || strings.HasPrefix(stem, "LPT")) && stem[3] >= '1' && stem[3] <= '9'
}

type scanOptions struct {
	side      Side
	exclude   *matcher
	temp      string // prefix of this job's temporary files
	probe     string
	traits    vfs.Traits
	windows   bool // the other side refuses names Windows refuses
	max       int  // most items, 0 = maxEntries
	onEntries func(n int)
}

// scan lists everything below the root of fsys. An error means the side as
// a whole cannot be trusted; problems with a part of it end up in Blocked.
func scan(ctx context.Context, fsys afero.Fs, o scanOptions) (*Scan, error) {
	s := newScan()
	if o.max <= 0 {
		o.max = maxEntries
	}
	var mu sync.Mutex
	var count atomic.Int64
	level := []string{"/"}
	for depth := 0; len(level) > 0; depth++ {
		var next []string
		var wg sync.WaitGroup
		var rootErr error
		work := make(chan string)
		for range min(scanWorkers, len(level)) {
			wg.Add(1)
			go func() {
				defer wg.Done()
				for dir := range work {
					// Counted are all items, also those left alone.
					if ctx.Err() != nil || count.Load() > int64(o.max) {
						continue
					}
					var fis []fs.FileInfo
					err := safely(func() (err error) { fis, err = vfs.ReadDirLinks(fsys, dir); return err })
					if n := count.Add(int64(len(fis))); o.onEntries != nil {
						o.onEntries(int(n))
					}
					if count.Load() > int64(o.max) {
						continue
					}
					mu.Lock()
					if err != nil {
						if dir == "/" {
							rootErr = err
						} else {
							s.block(o.side, dir, SkipUnreadable, err.Error(), true)
						}
					} else {
						next = append(next, s.add(dir, fis, o, depth)...)
					}
					mu.Unlock()
				}
			}()
		}
		for _, d := range level {
			work <- d
		}
		close(work)
		wg.Wait()
		if rootErr != nil {
			return nil, rootErr
		}
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if count.Load() > int64(o.max) {
			return nil, fmt.Errorf("too many files for one job (more than %d), split it into several jobs", o.max)
		}
		sort.Strings(next)
		level = next
	}
	return s, nil
}

func (s *Scan) block(side Side, p, reason, detail string, isErr bool) {
	k := keyOf(p)
	if e := s.Entries[k]; e != nil && !e.Dir {
		s.Files--
		s.Bytes -= e.Size
		delete(s.Entries, k)
	}
	s.Blocked[k] = reason
	s.Issues = append(s.Issues, Issue{Side: side, Path: p, Reason: reason, Detail: detail, Error: isErr})
}

// add records the contents of dir and returns the folders to visit.
func (s *Scan) add(dir string, fis []fs.FileInfo, o scanOptions, depth int) []string {
	var dirs []string
	names := map[string]int{}
	for _, fi := range fis {
		names[keyOf(fi.Name())]++
	}
	seen := map[string]bool{}
	dirKey := keyOf(dir)
	for _, fi := range fis {
		n := fi.Name()
		if n == "." || n == ".." {
			continue
		}
		if badName(n) {
			s.Kept[dirKey] = true
			s.block(o.side, path.Join(dir, strings.Map(func(r rune) rune {
				if r == '/' || r == '\\' || isControl(r) {
					return '\uFFFD'
				}
				return r
			}, strings.ToValidUTF8(n, "\uFFFD"))), SkipName, "", false)
			continue
		}
		p := path.Join(dir, n)
		key := keyOf(p)
		if strings.HasPrefix(n, tempPrefix) {
			switch {
			case o.probe != "" && n == o.probe:
				s.Probe = true
			case o.temp != "" && strings.HasPrefix(n, o.temp) && !fi.IsDir():
				s.Stale = append(s.Stale, p)
			default:
				s.Kept[dirKey] = true
			}
			continue
		}
		if strings.EqualFold(n, reservedName) || o.exclude.match(key) {
			s.Kept[dirKey] = true
			continue
		}
		mode := fi.Mode()
		link := mode&(fs.ModeSymlink|fs.ModeIrregular|fs.ModeDevice|fs.ModeNamedPipe|fs.ModeSocket|fs.ModeCharDevice) != 0
		if link && o.traits.ReparseFiles && !fi.IsDir() && mode&fs.ModeSymlink != 0 {
			link = false
		}
		switch {
		case link:
			s.block(o.side, p, SkipLink, "", false)
		case names[keyOf(n)] > 1:
			if !seen[key] {
				seen[key] = true
				s.block(o.side, p, SkipCase, "", false)
			}
		case o.windows && windowsRefuses(n):
			s.block(o.side, p, SkipOtherName, "", false)
		case fi.IsDir():
			s.Entries[key] = &Entry{Path: p, Dir: true}
			if depth >= maxDepth {
				s.block(o.side, p, SkipDeep, "", true)
			} else {
				dirs = append(dirs, p)
			}
		default:
			s.Entries[key] = &Entry{Path: p, Size: fi.Size(), MTime: fi.ModTime().UnixMilli()}
			s.Files++
			s.Bytes += fi.Size()
		}
	}
	return dirs
}

// safely turns a panic into an error: these goroutines work with what
// other systems send, and one bad answer must not end Portwell.
func safely(fn func() error) (err error) {
	defer func() {
		if v := recover(); v != nil {
			err = fmt.Errorf("internal error: %v", v)
		}
	}()
	return fn()
}

// rootState tells whether the job's folder exists.
func rootState(fsys afero.Fs) (exists bool, err error) {
	fi, err := fsys.Stat("/")
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return false, nil
		}
		return false, err
	}
	if !fi.IsDir() {
		return false, fmt.Errorf("this is a file, not a folder")
	}
	return true, nil
}
