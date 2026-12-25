package syncer

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/rhisijmuiden/portwell/internal/auth"
	"github.com/rhisijmuiden/portwell/internal/backup"
	pmail "github.com/rhisijmuiden/portwell/internal/mail"
	"github.com/rhisijmuiden/portwell/internal/store"
)

// Digest is a user's subscription to a status mail about sync jobs.
type Digest struct {
	Every   string `json:"every"` // off, daily, weekly
	Time    string `json:"time"`  // HH:MM
	Weekday int    `json:"weekday"`
	// All covers every job on the server instead of the user's own
	// (administrators).
	All bool `json:"all"`
}

// Validate checks a subscription and fills defaults.
func (d *Digest) Validate() error {
	if d.Every == "" {
		d.Every = "off"
	}
	if d.Time == "" {
		d.Time = "08:00"
	}
	if !contains([]string{"off", "daily", "weekly"}, d.Every) {
		return errors.New("choose daily, weekly or off")
	}
	if _, err := time.Parse("15:04", d.Time); err != nil {
		return errors.New("enter the time as HH:MM")
	}
	if d.Weekday < 0 || d.Weekday > 6 {
		return errors.New("weekdays are 0 (Sunday) to 6 (Saturday)")
	}
	return nil
}

func (d Digest) next(t time.Time) *time.Time {
	switch d.Every {
	case "daily":
		return backup.Schedule{Mode: backup.ScheduleDaily, Time: d.Time}.Next(t)
	case "weekly":
		return backup.Schedule{Mode: backup.ScheduleWeekly, Time: d.Time, Weekdays: []int{d.Weekday}}.Next(t)
	}
	return nil
}

// Digest returns a user's subscription.
func (s *Service) Digest(ctx context.Context, userID string) (Digest, error) {
	d := Digest{}
	r, err := s.o.Store.GetSyncReport(ctx, userID)
	if err != nil && !errors.Is(err, store.ErrNotFound) {
		return d, err
	}
	if err == nil {
		_ = json.Unmarshal([]byte(r.Config), &d)
	}
	return d, d.Validate()
}

// SaveDigest stores a user's subscription.
func (s *Service) SaveDigest(ctx context.Context, userID string, d *Digest) error {
	if err := d.Validate(); err != nil {
		return err
	}
	b, _ := json.Marshal(d)
	r := &store.SyncReport{UserID: userID, Config: string(b), NextAt: d.next(time.Now())}
	if old, err := s.o.Store.GetSyncReport(ctx, userID); err == nil {
		r.LastAt = old.LastAt
	}
	return s.o.Store.SaveSyncReport(ctx, r)
}

// sendDigests sends the status mails whose time has come.
func (s *Service) sendDigests(ctx context.Context) {
	now := time.Now()
	list, err := s.o.Store.DueSyncReports(ctx, now)
	if err != nil {
		return
	}
	for _, r := range list {
		var d Digest
		_ = json.Unmarshal([]byte(r.Config), &d)
		if d.Validate() != nil {
			d.Every = "off"
		}
		since := now.Add(-day)
		if d.Every == "weekly" {
			since = now.Add(-7 * day)
		}
		if r.LastAt != nil && r.LastAt.After(since) {
			since = *r.LastAt
		}
		r.LastAt, r.NextAt = &now, d.next(now)
		if err := s.o.Store.SaveSyncReport(ctx, r); err != nil {
			continue // without this the same mail would go out every tick
		}
		u, err := s.o.Store.GetUser(ctx, r.UserID)
		if err != nil || u.Disabled || !strings.Contains(u.Email, "@") || d.Every == "off" {
			continue
		}
		admin := auth.IsAdmin(ctx, s.o.Store, u)
		if !admin && !s.Allowed(ctx, u) {
			continue
		}
		data, err := s.digest(ctx, u, d.All && admin, since, now)
		if err != nil {
			s.o.Log.Warn("status mail could not be made", "user", u.Username, "err", err)
			continue
		}
		if len(data.Jobs) > 0 {
			s.send([]string{u.Email}, pmail.TplSyncDigest, data)
		}
	}
}

func (s *Service) digest(ctx context.Context, u *store.User, all bool, since, until time.Time) (pmail.SyncDigestData, error) {
	owner := u.ID
	if all {
		owner = store.SyncAll
	}
	out := pmail.SyncDigestData{Name: u.DisplayName, All: all, From: since, Until: until, URL: s.link("")}
	if out.Name == "" {
		out.Name = u.Username
	}
	jobs, err := s.o.Store.ListSyncJobs(ctx, owner)
	if err != nil {
		return out, err
	}
	for _, j := range jobs {
		if !j.Enabled && !j.Held {
			continue
		}
		runs, err := s.o.Store.ListSyncRuns(ctx, store.SyncRunFilter{Owner: store.SyncAll, JobID: j.ID, Since: since})
		if err != nil {
			return out, err
		}
		d := pmail.SyncDigestJob{Name: j.Name, Held: j.Held, Runs: len(runs)}
		if all {
			d.Owner = j.OwnerName
		}
		for i, r := range runs {
			var res Result
			_ = json.Unmarshal(r.Summary, &res)
			if i == 0 {
				d.Status, d.Error, d.LastAt = r.Status, r.Error, r.StartedAt
			}
			if r.Status == StatusFailed || r.Status == StatusPartial {
				d.Failed++
			}
			for _, side := range []Side{A, B} {
				d.Copied += res.Done.Copies[side]
				d.Updated += res.Done.Updates[side]
				d.Deleted += res.Done.Deletes[side]
			}
			d.Bytes += r.Bytes
			if r.Changes > 0 && len(d.Files) < 6 {
				for _, action := range []string{string(OpCopy), string(OpUpdate)} {
					items, _ := s.o.Store.ListSyncItems(ctx, r.ID, store.SyncItemFilter{Action: action, Limit: 6})
					for _, it := range items {
						if it.OK && len(d.Files) < 6 {
							d.Files = append(d.Files, strings.TrimPrefix(it.Path, "/"))
						}
					}
				}
			}
		}
		out.Jobs = append(out.Jobs, d)
	}
	// What needs attention comes first.
	sort.SliceStable(out.Jobs, func(i, k int) bool { return !out.Jobs[i].Good() && out.Jobs[k].Good() })
	return out, nil
}

func (s *Service) link(jobID string) string {
	u := strings.TrimRight(s.o.BaseURL(), "/")
	if u == "" {
		return ""
	}
	u += "/sync"
	if jobID != "" {
		u += "/" + jobID
	}
	return u
}

// report mails about one run.
func (s *Service) report(a *activeRun, c *Config, owner *store.User, res Result, event string) {
	to := c.Notify.Emails
	switch {
	case a.job.OwnerID != "":
		to = nil
		if owner != nil && strings.Contains(owner.Email, "@") {
			to = []string{owner.Email}
		}
	case len(to) == 0 && event != "done":
		to = s.adminEmails(context.Background())
	}
	d := pmail.SyncData{
		Event: event, JobName: a.job.Name, Started: a.started, Tries: c.Retries + 1, Error: res.Error, Failed: res.Failed,
		Reason: res.Reason, Conflicts: len(res.Open), Bytes: a.run.Bytes, URL: s.link(a.job.ID),
	}
	n := res.Done
	if event == "blocked" {
		n = res.Planned
	}
	for _, side := range []Side{A, B} {
		d.Copied += n.Copies[side]
		d.Updated += n.Updates[side]
		d.Deleted += n.Deletes[side]
	}
	if d.Error == "" && res.Failed > 0 {
		if items, err := s.o.Store.ListSyncItems(context.Background(), a.run.ID, store.SyncItemFilter{Action: "failed", Limit: 1}); err == nil && len(items) > 0 {
			why := items[0].Detail
			if why == "" {
				why = items[0].Reason
			}
			d.Error = fmt.Sprintf("%s: %s", items[0].Path, why)
		}
	}
	s.send(to, pmail.TplSyncReport, d)
}

// reportHeld tells the administrators about jobs that were put on hold.
func (s *Service) reportHeld(ctx context.Context, jobs []*store.SyncJob) {
	d := pmail.SyncHeldData{Owner: jobs[0].OwnerName, State: s.OwnerState(ctx, jobs[0].OwnerID), URL: s.link("")}
	for _, j := range jobs {
		d.Jobs = append(d.Jobs, j.Name)
	}
	s.o.Log.Warn("sync jobs put on hold", "owner", d.Owner, "reason", d.State, "jobs", len(d.Jobs))
	s.send(s.adminEmails(ctx), pmail.TplSyncHeld, d)
}

func (s *Service) adminEmails(ctx context.Context) []string {
	users, err := s.o.Store.ListUsers(ctx)
	if err != nil {
		return nil
	}
	var out []string
	for _, u := range users {
		if !u.Disabled && strings.Contains(u.Email, "@") && auth.IsAdmin(ctx, s.o.Store, u) {
			out = append(out, u.Email)
		}
	}
	return out
}

func (s *Service) send(to []string, tpl string, data any) {
	if s.o.Mail == nil || len(to) == 0 {
		return
	}
	s.mu.Lock()
	if s.closing {
		s.mu.Unlock()
		return
	}
	s.wg.Add(1)
	s.mu.Unlock()
	go func() {
		defer s.wg.Done()
		ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
		defer cancel()
		if !s.o.Mail.Enabled(ctx) {
			return
		}
		if err := s.o.Mail.Send(ctx, pmail.Message{To: to, Template: tpl, Data: data}); err != nil {
			s.o.Log.Warn("mail about a sync job not sent", "template", tpl, "err", err)
		}
	}()
}
