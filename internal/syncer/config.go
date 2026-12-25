// Package syncer keeps two folders on different systems the same: a NAS and
// a file server, or a remote server a user entered and a folder they may
// use in Portwell. It remembers what both sides looked like after the last
// run, so it can tell a deleted file from a new one, and it refuses to go on
// when a run would remove or replace suspiciously much.
package syncer

import (
	"errors"
	"fmt"
	"net/mail"
	"path"
	"strings"
	"time"

	"github.com/rhisijmuiden/portwell/internal/backup"
	"github.com/rhisijmuiden/portwell/internal/vfs"
)

// Side is one of the two folders of a job.
type Side int

// The two sides.
const (
	A Side = 0
	B Side = 1
)

func (s Side) other() Side { return 1 - s }

func (s Side) String() string {
	if s == A {
		return "a"
	}
	return "b"
}

// Endpoint kinds.
const (
	KindStorage = "storage" // a folder on connected storage (administrators)
	KindShare   = "share"   // a folder in the owner's view
	KindRemote  = "remote"  // a server that exists only in this job
)

// Endpoint is one side of a job.
type Endpoint struct {
	Kind      string `json:"kind"`
	BackendID string `json:"backendId,omitempty"`
	// Path is a folder on the storage or remote server, or a path in the
	// owner's view ("/Music/New").
	Path   string  `json:"path"`
	Remote *Remote `json:"remote,omitempty"`
	// Resolved is where a share path was on the storage the last time it
	// was used, so an administrator can take the job over.
	Resolved *Location `json:"resolved,omitempty"`
}

// Location is a folder on connected storage.
type Location struct {
	BackendID string `json:"backendId"`
	Path      string `json:"path"`
}

// Remote is a server whose details were entered in the job.
type Remote struct {
	Type   string            `json:"type"`
	Config vfs.BackendConfig `json:"config"` // password sealed at rest
	// Guarded refuses internal addresses. It is set for every server a user
	// entered, and stays when an administrator takes the job over.
	Guarded bool `json:"guarded,omitempty"`
}

// remoteTypes are the storage types that may be used as a remote.
var remoteTypes = []string{vfs.TypeFTP, vfs.TypeSFTP}

// RemoteTypes lists the types a remote can have in this build.
func RemoteTypes() []string {
	var out []string
	for _, t := range remoteTypes {
		if contains(vfs.Types, t) {
			out = append(out, t)
		}
	}
	return out
}

// Job modes. One-way jobs always go from A to B.
const (
	ModeTwoWay = "two_way" // changes go both ways
	ModeBackup = "backup"  // add and update on B, never delete there
	ModeMirror = "mirror"  // B becomes an exact copy of A
)

// Conflict rules, for files that changed on both sides.
const (
	ConflictKeepBoth = "keep_both"
	ConflictNewest   = "newest"
	ConflictA        = "a"
	ConflictB        = "b"
	ConflictAsk      = "ask"
)

// ScheduleMinutes runs a job every few minutes; the other modes are those of
// backup jobs.
const ScheduleMinutes = "minutes"

// Schedule says when a job runs by itself.
type Schedule struct {
	backup.Schedule
}

// Next returns the next run after t, or nil for manual jobs.
func (s Schedule) Next(t time.Time) *time.Time {
	if s.Mode == ScheduleMinutes {
		n := t.Add(time.Duration(max(s.Every, 1)) * time.Minute)
		return &n
	}
	return s.Schedule.Next(t)
}

// Config is everything a job needs.
type Config struct {
	A    Endpoint `json:"a"`
	B    Endpoint `json:"b"`
	Mode string   `json:"mode"`
	// DeleteOnA and DeleteOnB carry deletions over in a two-way job: a file
	// deleted on B is also deleted on A, and the other way round.
	DeleteOnA bool   `json:"deleteOnA"`
	DeleteOnB bool   `json:"deleteOnB"`
	Conflict  string `json:"conflict"`
	// Recoverable keeps deleted files in the recycle bin and replaced files
	// as earlier versions.
	Recoverable bool `json:"recoverable"`
	// GuardPercent stops a run that would delete or replace more than this
	// share of the files on one side.
	GuardPercent int      `json:"guardPercent"`
	Exclude      []string `json:"exclude"`
	// Verify reads every copied file back and compares it.
	Verify    bool `json:"verify"`
	LimitKBps int  `json:"limitKBps"`
	// Retries is how often a failed run is tried again, RetryMinutes apart,
	// before anybody gets a mail.
	Retries      int           `json:"retries"`
	RetryMinutes int           `json:"retryMinutes"`
	Schedule     Schedule      `json:"schedule"`
	Notify       backup.Notify `json:"notify"`
	LogDays      int           `json:"logDays"`
}

func (c *Config) end(s Side) *Endpoint {
	if s == A {
		return &c.A
	}
	return &c.B
}

// carries reports whether a deletion on the other side is repeated on s.
func (c *Config) carries(s Side) bool {
	if s == A {
		return c.DeleteOnA
	}
	return c.DeleteOnB
}

// DefaultExclude are system files of Windows, macOS and NAS devices.
var DefaultExclude = []string{
	"Thumbs.db", "desktop.ini", ".DS_Store", "~$*", "*.tmp", "*.part", "*.filepart", "*.crdownload",
	"$RECYCLE.BIN", "System Volume Information", "@eaDir", "@Recycle", "#recycle", "#snapshot", ".Trash-*", ".Trashes", ".recycle", "lost+found",
}

func contains(xs []string, v string) bool {
	for _, x := range xs {
		if x == v {
			return true
		}
	}
	return false
}

// Normalize fills defaults.
func (c *Config) Normalize() {
	if c.Mode == "" {
		c.Mode = ModeTwoWay
	}
	if c.Conflict == "" {
		c.Conflict = ConflictKeepBoth
	}
	if c.GuardPercent <= 0 {
		c.GuardPercent = 25
	}
	if c.Exclude == nil {
		c.Exclude = []string{}
	}
	if c.RetryMinutes <= 0 {
		c.RetryMinutes = 5
	}
	if c.Schedule.Mode == "" {
		c.Schedule.Mode = backup.ScheduleManual
	}
	if c.Schedule.Every <= 0 {
		c.Schedule.Every = 1
	}
	if c.Schedule.Time == "" {
		c.Schedule.Time = "02:00"
	}
	if c.Notify.On == "" {
		c.Notify.On = "failure"
	}
	if c.Notify.Emails == nil {
		c.Notify.Emails = []string{}
	}
	if c.LogDays <= 0 {
		c.LogDays = 90
	}
	for _, e := range []*Endpoint{&c.A, &c.B} {
		if e.Kind == "" {
			e.Kind = KindStorage
		}
		e.Path = vfs.Clean(e.Path)
		if e.Kind != KindRemote {
			e.Remote = nil
		}
		if e.Kind != KindStorage {
			e.BackendID = ""
		}
	}
}

// Validate checks a job before it is saved.
func (c *Config) Validate() error {
	c.Normalize()
	for _, s := range []Side{A, B} {
		e := c.end(s)
		label := "the first folder"
		if s == B {
			label = "the second folder"
		}
		switch e.Kind {
		case KindStorage:
			if e.BackendID == "" {
				return errors.New("choose the storage of " + label)
			}
		case KindShare:
			if e.Path == "/" {
				return errors.New("choose " + label)
			}
		case KindRemote:
			if e.Remote == nil || !contains(RemoteTypes(), e.Remote.Type) {
				return errors.New("choose the type of server for " + label)
			}
			e.Remote.Config.Host = strings.TrimSpace(e.Remote.Config.Host)
			e.Remote.Config.Root = ""
			if err := e.Remote.Config.Validate(e.Remote.Type); err != nil {
				return err
			}
			if e.Remote.Type == vfs.TypeSFTP && !strings.HasPrefix(e.Remote.Config.HostKey, "SHA256:") {
				return errors.New("connect to the server and trust its host key first")
			}
			if strings.ContainsAny(e.Remote.Config.Username+e.Remote.Config.Password, "\r\n\x00") {
				return errors.New("the user name or password contains characters that are not allowed")
			}
		default:
			return fmt.Errorf("unknown kind of folder %q", e.Kind)
		}
		if vfs.IsReserved(e.Path) || strings.Contains(e.Path+"/", vfs.ReservedDir+"/") {
			return errors.New("this folder is used by Portwell itself")
		}
		if strings.ContainsFunc(e.Path, isControl) {
			return errors.New("the path contains characters that are not allowed")
		}
	}
	if !contains([]string{ModeTwoWay, ModeBackup, ModeMirror}, c.Mode) {
		return fmt.Errorf("unknown kind of job %q", c.Mode)
	}
	if !contains([]string{ConflictKeepBoth, ConflictNewest, ConflictA, ConflictB, ConflictAsk}, c.Conflict) {
		return fmt.Errorf("unknown conflict rule %q", c.Conflict)
	}
	if c.GuardPercent > 100 {
		return errors.New("the safety limit is a percentage from 1 to 100")
	}
	if len(c.Exclude) > 200 {
		return errors.New("use at most 200 patterns to skip files")
	}
	clean := []string{}
	for _, p := range c.Exclude {
		if p = strings.TrimSpace(p); p == "" {
			continue
		}
		if _, err := path.Match(p, "x"); err != nil {
			return fmt.Errorf("%q is not a valid pattern", p)
		}
		clean = append(clean, p)
	}
	c.Exclude = clean
	if c.LimitKBps < 0 {
		c.LimitKBps = 0
	}
	if c.Retries < 0 || c.Retries > 20 {
		return errors.New("retry between 0 and 20 times")
	}
	if c.RetryMinutes > 1440 {
		return errors.New("wait at most 1440 minutes between retries")
	}
	if c.LogDays > 3650 {
		return errors.New("keep the audit log at most 3650 days")
	}
	switch c.Schedule.Mode {
	case backup.ScheduleManual:
	case ScheduleMinutes:
		if c.Schedule.Every > 1440 {
			return errors.New("run at least once every 1440 minutes")
		}
	case backup.ScheduleHourly:
		if c.Schedule.Every > 24 {
			return errors.New("hourly jobs run every 1 to 24 hours")
		}
	case backup.ScheduleDaily, backup.ScheduleWeekly:
		if _, err := time.Parse("15:04", c.Schedule.Time); err != nil {
			return errors.New("enter the time as HH:MM")
		}
		if c.Schedule.Mode == backup.ScheduleWeekly && len(c.Schedule.Weekdays) == 0 {
			return errors.New("choose at least one weekday")
		}
		for _, d := range c.Schedule.Weekdays {
			if d < 0 || d > 6 {
				return errors.New("weekdays are 0 (Sunday) to 6 (Saturday)")
			}
		}
	default:
		return fmt.Errorf("unknown schedule %q", c.Schedule.Mode)
	}
	if !contains([]string{"never", "failure", "always"}, c.Notify.On) {
		return fmt.Errorf("unknown notification setting %q", c.Notify.On)
	}
	emails := []string{}
	for _, e := range c.Notify.Emails {
		if e = strings.TrimSpace(e); e == "" {
			continue
		}
		a, err := mail.ParseAddress(e)
		if err != nil {
			return fmt.Errorf("%q is not a valid e-mail address", e)
		}
		emails = append(emails, a.Address)
	}
	if len(emails) > 20 {
		return errors.New("send mail to at most 20 addresses")
	}
	c.Notify.Emails = emails
	return nil
}

func isControl(r rune) bool { return r < 0x20 || r == 0x7f }

// nested reports whether one folder is, or lies inside, the other.
func nested(a, b string) bool {
	a, b = strings.ToLower(vfs.Clean(a)), strings.ToLower(vfs.Clean(b))
	in := func(x, y string) bool { return y == "/" || x == y || strings.HasPrefix(x, y+"/") }
	return in(a, b) || in(b, a)
}
