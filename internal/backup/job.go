package backup

import (
	"errors"
	"fmt"
	"net/mail"
	"sort"
	"strings"
	"time"
)

// Schedule modes.
const (
	ScheduleManual = "manual"
	ScheduleHourly = "hourly"
	ScheduleDaily  = "daily"
	ScheduleWeekly = "weekly"
)

// Schedule says when a job runs by itself.
type Schedule struct {
	Mode     string `json:"mode"`
	Every    int    `json:"every,omitempty"` // hourly: every N hours
	Time     string `json:"time,omitempty"`  // daily/weekly: "HH:MM" local time
	Weekdays []int  `json:"weekdays,omitempty"`
}

// Notify says who gets a mail after a run.
type Notify struct {
	On     string   `json:"on"` // never | failure | always
	Emails []string `json:"emails"`
}

// JobConfig is everything a backup job needs.
type JobConfig struct {
	Target TargetConfig `json:"target"`
	// System backs up the database, keys, certificates and settings.
	System bool `json:"system"`
	// Storage lists storage backend IDs whose files are backed up
	// ("*" = every backend).
	Storage  []string `json:"storage"`
	Exclude  []string `json:"exclude,omitempty"` // glob patterns on file names, e.g. *.tmp
	Schedule Schedule `json:"schedule"`
	// FullEvery makes a full backup after this many incrementals
	// (0 = every run is full).
	FullEvery int `json:"fullEvery"`
	// KeepFull is how many full backups (each with its incrementals) are
	// kept on the target.
	KeepFull   int    `json:"keepFull"`
	Passphrase string `json:"passphrase,omitempty"` // encrypts the backup (age, scrypt); sealed at rest
	Notify     Notify `json:"notify"`
}

// Normalize fills defaults.
func (j *JobConfig) Normalize() {
	if j.Schedule.Mode == "" {
		j.Schedule.Mode = ScheduleManual
	}
	if j.Schedule.Every <= 0 {
		j.Schedule.Every = 6
	}
	if j.Schedule.Time == "" {
		j.Schedule.Time = "02:00"
	}
	if j.FullEvery < 0 {
		j.FullEvery = 0
	}
	if j.KeepFull <= 0 {
		j.KeepFull = 4
	}
	if j.Notify.On == "" {
		j.Notify.On = "failure"
	}
	if j.Storage == nil {
		j.Storage = []string{}
	}
	if j.Notify.Emails == nil {
		j.Notify.Emails = []string{}
	}
	sort.Ints(j.Schedule.Weekdays)
}

// Validate checks a job before it is saved.
func (j *JobConfig) Validate() error {
	j.Normalize()
	if err := j.Target.Validate(); err != nil {
		return err
	}
	if !j.System && len(j.Storage) == 0 {
		return errors.New("choose what to back up: the system, storage, or both")
	}
	switch j.Schedule.Mode {
	case ScheduleManual:
	case ScheduleHourly:
		if j.Schedule.Every > 24 {
			return errors.New("hourly backups run every 1 to 24 hours")
		}
	case ScheduleDaily, ScheduleWeekly:
		if _, err := time.Parse("15:04", j.Schedule.Time); err != nil {
			return errors.New("enter the time as HH:MM")
		}
		if j.Schedule.Mode == ScheduleWeekly && len(j.Schedule.Weekdays) == 0 {
			return errors.New("choose at least one weekday")
		}
		for _, d := range j.Schedule.Weekdays {
			if d < 0 || d > 6 {
				return errors.New("weekdays are 0 (Sunday) to 6 (Saturday)")
			}
		}
	default:
		return fmt.Errorf("unknown schedule %q", j.Schedule.Mode)
	}
	if j.KeepFull > 365 {
		return errors.New("keep at most 365 full backups")
	}
	switch j.Notify.On {
	case "never", "failure", "always":
	default:
		return fmt.Errorf("unknown notification setting %q", j.Notify.On)
	}
	clean := j.Notify.Emails[:0]
	for _, e := range j.Notify.Emails {
		e = strings.TrimSpace(e)
		if e == "" {
			continue
		}
		if _, err := mail.ParseAddress(e); err != nil {
			return fmt.Errorf("%q is not a valid e-mail address", e)
		}
		clean = append(clean, e)
	}
	j.Notify.Emails = clean
	if j.Passphrase != "" && len(j.Passphrase) < 12 {
		return errors.New("use an encryption passphrase of at least 12 characters")
	}
	return nil
}

// Next returns the next run after t, or nil for manual jobs.
func (s Schedule) Next(t time.Time) *time.Time {
	t = t.Local()
	var n time.Time
	switch s.Mode {
	case ScheduleHourly:
		every := s.Every
		if every <= 0 {
			every = 1
		}
		n = t.Truncate(time.Hour).Add(time.Duration(every) * time.Hour)
	case ScheduleDaily, ScheduleWeekly:
		hm, err := time.Parse("15:04", s.Time)
		if err != nil {
			return nil
		}
		for i := 0; i <= 7; i++ {
			d := t.AddDate(0, 0, i)
			c := time.Date(d.Year(), d.Month(), d.Day(), hm.Hour(), hm.Minute(), 0, 0, time.Local)
			if !c.After(t) {
				continue
			}
			if s.Mode == ScheduleWeekly && !containsInt(s.Weekdays, int(c.Weekday())) {
				continue
			}
			n = c
			break
		}
		if n.IsZero() {
			return nil
		}
	default:
		return nil
	}
	return &n
}

func containsInt(xs []int, v int) bool {
	for _, x := range xs {
		if x == v {
			return true
		}
	}
	return false
}
