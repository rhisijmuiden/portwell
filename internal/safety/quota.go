package safety

import (
	"context"
	"sort"
	"strings"
	"sync"
	"time"

	pmail "github.com/rhisijmuiden/portwell/internal/mail"
	"github.com/rhisijmuiden/portwell/internal/store"
	"github.com/rhisijmuiden/portwell/internal/vfs"
)

// Quotas:
//
//   - A user quota limits the user's personal storage: home folders (share
//     paths with {username}) and personal folders together.
//   - A group quota is the default for the group's members. When a user is
//     in several groups with a quota, the largest one applies; a quota set
//     on the user overrides the groups (0 = unlimited).
//   - A share quota limits the total size of a shared folder.
//
// Usage is counted by walking the storage now and then, and kept up to
// date in between from uploads and deletes.

type usage struct {
	bytes   int64
	known   bool
	scanned *time.Time
	warned  *time.Time
	dirtyAt time.Time
	changed bool
}

type limitSet struct {
	user  map[string]int64
	group map[string]int64
	share map[string]int64
}

type userLimit struct {
	limit  int64
	source string // "user", "group:<name>" or ""
	at     time.Time
}

type quotas struct {
	s *Service

	mu     sync.Mutex
	use    map[string]*usage
	limits limitSet
	loaded time.Time
	users  map[string]userLimit
}

func newQuotas(s *Service) *quotas {
	return &quotas{s: s, use: map[string]*usage{}, users: map[string]userLimit{}}
}

func (q *quotas) load(ctx context.Context) error {
	list, err := q.s.o.Store.ListQuotaUsage(ctx)
	if err != nil {
		return err
	}
	q.mu.Lock()
	for _, u := range list {
		q.use[u.Key] = &usage{bytes: u.Bytes, known: u.ScannedAt != nil, scanned: u.ScannedAt, warned: u.WarnedAt}
	}
	q.mu.Unlock()
	return q.reloadLimits(ctx)
}

// reloadLimits reads the configured quotas.
func (q *quotas) reloadLimits(ctx context.Context) error {
	list, err := q.s.o.Store.ListQuotas(ctx)
	if err != nil {
		return err
	}
	ls := limitSet{user: map[string]int64{}, group: map[string]int64{}, share: map[string]int64{}}
	for _, l := range list {
		switch l.Scope {
		case store.QuotaUser:
			ls.user[l.SubjectID] = l.LimitBytes
		case store.QuotaGroup:
			ls.group[l.SubjectID] = l.LimitBytes
		case store.QuotaShare:
			ls.share[l.SubjectID] = l.LimitBytes
		}
	}
	q.mu.Lock()
	q.limits, q.loaded = ls, time.Now()
	q.users = map[string]userLimit{}
	q.mu.Unlock()
	return nil
}

// Invalidate makes changed quotas apply right away.
func (s *Service) InvalidateQuotas(ctx context.Context) error { return s.quota.reloadLimits(ctx) }

// key returns the quota scope of a target ("" when none can apply).
func (q *quotas) key(t vfs.Target) string {
	if t.Mount == nil {
		return ""
	}
	if t.Mount.Personal {
		if t.User == nil {
			return ""
		}
		return "user:" + t.User.ID
	}
	if strings.HasPrefix(t.Mount.ShareID, vfs.FolderSharePrefix) {
		return ""
	}
	return "share:" + t.Mount.ShareID
}

// userLimit resolves the quota of a user (cached for a minute).
func (q *quotas) userLimit(id string) userLimit {
	q.mu.Lock()
	if ul, ok := q.users[id]; ok && time.Since(ul.at) < time.Minute {
		q.mu.Unlock()
		return ul
	}
	ls := q.limits
	q.mu.Unlock()

	ul := userLimit{at: time.Now()}
	if v, ok := ls.user[id]; ok {
		ul.limit, ul.source = v, "user"
	} else if len(ls.group) > 0 {
		ctx, cancel := bg()
		groups, err := q.s.o.Store.UserGroups(ctx, id)
		cancel()
		if err == nil {
			for _, g := range groups {
				if v, ok := ls.group[g.ID]; ok && v > ul.limit {
					ul.limit, ul.source = v, "group:"+g.Name
				}
			}
		}
	}
	q.mu.Lock()
	q.users[id] = ul
	q.mu.Unlock()
	return ul
}

// limit returns the limit of a scope; 0 means none.
func (q *quotas) limit(key string) int64 {
	kind, id, _ := strings.Cut(key, ":")
	switch kind {
	case "user":
		return q.userLimit(id).limit
	case "share":
		q.mu.Lock()
		defer q.mu.Unlock()
		return q.limits.share[id]
	}
	return 0
}

func (q *quotas) entry(key string) *usage {
	u := q.use[key]
	if u == nil {
		u = &usage{}
		q.use[key] = u
	}
	return u
}

// used returns the current usage of a scope and whether it was counted.
func (q *quotas) used(key string) (int64, bool) {
	q.mu.Lock()
	defer q.mu.Unlock()
	u := q.use[key]
	if u == nil {
		return 0, false
	}
	return u.bytes, u.known
}

// Allowance implements vfs.Guard.
func (s *Service) Allowance(t vfs.Target) int64 {
	key := s.quota.key(t)
	if key == "" {
		return -1
	}
	limit := s.quota.limit(key)
	if limit <= 0 {
		return -1
	}
	used, known := s.quota.used(key)
	if !known {
		s.quota.dirty(key)
	}
	if left := limit - used; left > 0 {
		return left
	}
	return 0
}

// Quota implements vfs.Guard.
func (s *Service) Quota(u *store.User, m *vfs.Mount) (int64, int64, bool) {
	key := s.quota.key(vfs.Target{User: u, Mount: m})
	if key == "" {
		return 0, 0, false
	}
	limit := s.quota.limit(key)
	if limit <= 0 {
		return 0, 0, false
	}
	used, _ := s.quota.used(key)
	free := limit - used
	if free < 0 {
		free = 0
	}
	return free, limit, true
}

// changed adds delta bytes to the scope of t.
func (q *quotas) changed(t vfs.Target, delta int64, recount bool) {
	key := q.key(t)
	if key == "" {
		return
	}
	q.mu.Lock()
	u := q.entry(key)
	u.bytes += delta
	if u.bytes < 0 {
		u.bytes = 0
	}
	u.changed = true
	if recount && u.dirtyAt.IsZero() {
		u.dirtyAt = time.Now()
	}
	q.mu.Unlock()
	if delta > 0 {
		q.checkWarning(key)
	}
}

// dirty asks for a recount of a scope soon.
func (q *quotas) dirty(key string) {
	if key == "" {
		return
	}
	q.mu.Lock()
	if u := q.entry(key); u.dirtyAt.IsZero() {
		u.dirtyAt = time.Now()
	}
	q.mu.Unlock()
}

// dirtyBackend asks for a recount of every scope.
func (q *quotas) dirtyBackend(string) {
	q.mu.Lock()
	for _, u := range q.use {
		if u.dirtyAt.IsZero() {
			u.dirtyAt = time.Now()
		}
	}
	q.mu.Unlock()
}

// scopes lists every scope that has a limit.
func (q *quotas) scopes(ctx context.Context) []string {
	q.mu.Lock()
	ls := q.limits
	q.mu.Unlock()
	set := map[string]bool{}
	for id, v := range ls.user {
		if v > 0 {
			set["user:"+id] = true
		}
	}
	for gid, v := range ls.group {
		if v <= 0 {
			continue
		}
		ids, err := q.s.o.Store.GroupMemberIDs(ctx, gid)
		if err != nil {
			continue
		}
		for _, id := range ids {
			if _, own := ls.user[id]; !own {
				set["user:"+id] = true
			}
		}
	}
	for id, v := range ls.share {
		if v > 0 {
			set["share:"+id] = true
		}
	}
	out := make([]string, 0, len(set))
	for k := range set {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

// tick recounts scopes that are due and stores the figures.
func (q *quotas) tick(ctx context.Context) {
	if err := q.reloadLimits(ctx); err != nil {
		q.s.o.Log.Warn("reading quotas failed", "err", err)
		return
	}
	every := time.Duration(q.s.Settings().Quota.ScanMinutes) * time.Minute
	for _, key := range q.scopes(ctx) {
		if ctx.Err() != nil {
			return
		}
		q.mu.Lock()
		u := q.entry(key)
		due := u.scanned == nil || time.Since(*u.scanned) > every || (!u.dirtyAt.IsZero() && time.Since(u.dirtyAt) > 15*time.Second)
		q.mu.Unlock()
		if due {
			q.recount(ctx, key)
		}
	}
	q.flush(ctx)
}

// RecountSoon asks for a recount of every quota, after files changed
// outside of the views of users.
func (s *Service) RecountSoon() { s.quota.dirtyBackend("") }

// Recount counts the usage of every scope with a quota now.
func (s *Service) Recount(ctx context.Context) {
	_ = s.quota.reloadLimits(ctx)
	for _, key := range s.quota.scopes(ctx) {
		s.quota.recount(ctx, key)
	}
	s.quota.flush(ctx)
}

func (q *quotas) recount(ctx context.Context, key string) {
	started := time.Now()
	n, err := q.measure(ctx, key)
	if err != nil {
		q.s.o.Log.Warn("counting storage use failed", "scope", key, "err", err)
		return
	}
	q.mu.Lock()
	u := q.entry(key)
	u.bytes, u.known, u.changed = n, true, true
	now := time.Now().UTC()
	u.scanned = &now
	if !u.dirtyAt.IsZero() && !u.dirtyAt.After(started) {
		u.dirtyAt = time.Time{}
	}
	q.mu.Unlock()
	q.checkWarning(key)
}

// measure walks the storage of a scope.
func (q *quotas) measure(ctx context.Context, key string) (int64, error) {
	kind, id, _ := strings.Cut(key, ":")
	st := q.s.o.Store
	type loc struct{ backend, root string }
	var locs []loc
	switch kind {
	case "user":
		u, err := st.GetUser(ctx, id)
		if err != nil {
			return 0, err
		}
		access, err := q.s.o.VFS.UserAccess(ctx, u)
		if err != nil {
			return 0, err
		}
		for _, a := range access {
			if a.Personal {
				p, _ := vfs.ExpandSharePath(a.Share.Path, u)
				locs = append(locs, loc{a.Share.BackendID, p})
			}
		}
	case "share":
		sh, err := st.GetShare(ctx, id)
		if err != nil {
			return 0, err
		}
		if !strings.Contains(sh.Path, "{user") {
			locs = append(locs, loc{sh.BackendID, vfs.Clean(sh.Path)})
		}
	}
	var total int64
	for _, l := range locs {
		b, err := q.s.backend(ctx, l.backend)
		if err != nil {
			return 0, err
		}
		var walk func(string) error
		walk = func(dir string) error {
			if err := ctx.Err(); err != nil {
				return err
			}
			fis, err := vfs.ReadDir(b, dir)
			if err != nil {
				return nil // missing or unreadable folders count as empty
			}
			for _, fi := range fis {
				p := dir + "/" + fi.Name()
				if dir == "/" {
					p = "/" + fi.Name()
				}
				if vfs.IsReserved(p) {
					continue
				}
				if fi.IsDir() {
					if err := walk(p); err != nil {
						return err
					}
				} else {
					total += fi.Size()
				}
			}
			return nil
		}
		if err := walk(l.root); err != nil {
			return 0, err
		}
	}
	return total, nil
}

// flush stores changed figures.
func (q *quotas) flush(ctx context.Context) {
	q.mu.Lock()
	var out []store.QuotaUsage
	for k, u := range q.use {
		if u.changed && u.known {
			out = append(out, store.QuotaUsage{Key: k, Bytes: u.bytes, ScannedAt: u.scanned, WarnedAt: u.warned})
			u.changed = false
		}
	}
	q.mu.Unlock()
	for _, u := range out {
		if err := q.s.o.Store.SaveQuotaUsage(ctx, u); err != nil {
			q.s.o.Log.Warn("saving storage use failed", "scope", u.Key, "err", err)
		}
	}
}

// checkWarning mails once when a scope passes the warning level, and
// re-arms when usage drops well below it.
func (q *quotas) checkWarning(key string) {
	limit := q.limit(key)
	if limit <= 0 {
		return
	}
	warnAt := q.s.Settings().Quota.WarnPercent
	q.mu.Lock()
	u := q.entry(key)
	if !u.known {
		q.mu.Unlock()
		return
	}
	pct := int(u.bytes * 100 / limit)
	send := false
	switch {
	case pct >= warnAt && u.warned == nil:
		now := time.Now().UTC()
		u.warned, u.changed, send = &now, true, true
	case pct < warnAt-5 && u.warned != nil:
		u.warned, u.changed = nil, true
	}
	used := u.bytes
	q.mu.Unlock()
	if send {
		q.notify(key, used, limit, pct)
	}
}

func (q *quotas) notify(key string, used, limit int64, pct int) {
	ctx, cancel := bg()
	defer cancel()
	kind, id, _ := strings.Cut(key, ":")
	data := pmail.QuotaData{Used: used, Limit: limit, Percent: pct, URL: q.s.o.BaseURL() + "/files"}
	var to []string
	switch kind {
	case "user":
		if !q.s.Settings().Quota.NotifyUser {
			return
		}
		u, err := q.s.o.Store.GetUser(ctx, id)
		if err != nil || !strings.Contains(u.Email, "@") {
			return
		}
		data.Name = u.DisplayName
		if data.Name == "" {
			data.Name = u.Username
		}
		to = []string{u.Email}
	case "share":
		sh, err := q.s.o.Store.GetShare(ctx, id)
		if err != nil {
			return
		}
		data.Share = sh.Name
		data.URL = q.s.o.BaseURL() + "/quotas"
		to = q.s.adminEmails(ctx)
	}
	q.s.o.Log.Info("storage quota almost full", "scope", key, "percent", pct)
	q.s.sendMail(to, pmail.TplQuotaWarning, data)
}

// ---------------------------------------------------------------- overview

// UsageView is the usage of one scope for the administrator.
type UsageView struct {
	ID        string     `json:"id"`
	Name      string     `json:"name"`
	Detail    string     `json:"detail,omitempty"`
	Limit     int64      `json:"limitBytes"`         // effective limit, 0 = none
	Own       *int64     `json:"ownLimit,omitempty"` // set on this user or share
	Source    string     `json:"source,omitempty"`   // user | group:<name>
	Used      int64      `json:"usedBytes"`
	Counted   bool       `json:"counted"`
	ScannedAt *time.Time `json:"scannedAt,omitempty"`
}

// Overview lists the quotas and usage of users, groups and shares.
type Overview struct {
	Users  []UsageView `json:"users"`
	Groups []UsageView `json:"groups"`
	Shares []UsageView `json:"shares"`
}

// QuotaOverview builds the administrator's quota page.
func (s *Service) QuotaOverview(ctx context.Context) (Overview, error) {
	if err := s.quota.reloadLimits(ctx); err != nil {
		return Overview{}, err
	}
	st := s.o.Store
	s.quota.mu.Lock()
	ls := s.quota.limits
	s.quota.mu.Unlock()
	view := func(key string, v *UsageView) {
		s.quota.mu.Lock()
		if u := s.quota.use[key]; u != nil {
			v.Used, v.Counted, v.ScannedAt = u.bytes, u.known, u.scanned
		}
		s.quota.mu.Unlock()
	}
	out := Overview{Users: []UsageView{}, Groups: []UsageView{}, Shares: []UsageView{}}
	users, err := st.ListUsers(ctx)
	if err != nil {
		return out, err
	}
	for _, u := range users {
		ul := s.quota.userLimit(u.ID)
		v := UsageView{ID: u.ID, Name: u.Username, Detail: u.DisplayName, Limit: ul.limit, Source: ul.source}
		if own, ok := ls.user[u.ID]; ok {
			v.Own = &own
		}
		view("user:"+u.ID, &v)
		out.Users = append(out.Users, v)
	}
	groups, err := st.ListGroups(ctx)
	if err != nil {
		return out, err
	}
	for _, g := range groups {
		v := UsageView{ID: g.ID, Name: g.Name, Detail: g.Description}
		if l, ok := ls.group[g.ID]; ok {
			v.Limit, v.Own = l, &l
		}
		out.Groups = append(out.Groups, v)
	}
	shares, err := st.ListShares(ctx)
	if err != nil {
		return out, err
	}
	for _, sh := range shares {
		v := UsageView{ID: sh.ID, Name: sh.Name, Detail: sh.Path}
		if l, ok := ls.share[sh.ID]; ok {
			v.Limit, v.Own = l, &l
		}
		view("share:"+sh.ID, &v)
		out.Shares = append(out.Shares, v)
	}
	return out, nil
}

// MyQuota is the quota of a user's personal storage.
type MyQuota struct {
	Limit   int64 `json:"limitBytes"` // 0 = no limit
	Used    int64 `json:"usedBytes"`
	Counted bool  `json:"counted"`
	Warn    int   `json:"warnPercent"`
}

// UserQuota returns the personal quota of a user.
func (s *Service) UserQuota(u *store.User) MyQuota {
	key := "user:" + u.ID
	q := MyQuota{Limit: s.quota.limit(key), Warn: s.Settings().Quota.WarnPercent}
	q.Used, q.Counted = s.quota.used(key)
	if q.Limit > 0 && !q.Counted {
		s.quota.dirty(key)
	}
	return q
}
