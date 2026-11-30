// Package alerts mails administrators when activity matches a rule, for
// example when files in a folder change or sign-ins keep failing. Matching
// events are collected per rule for a short window and sent as one digest,
// so a bulk upload produces one mail and not hundreds.
package alerts

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	netmail "net/mail"
	"path"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/rhisijmuiden/portwell/internal/mail"
	"github.com/rhisijmuiden/portwell/internal/store"
)

// MaxListed is the number of events listed in one mail.
const MaxListed = 25

// maxBuffered bounds the events kept per rule while a window is open.
const maxBuffered = MaxListed

// Config is what a rule matches and who it notifies.
type Config struct {
	// Actions to match (upload, delete, login, ...); empty matches all.
	Actions []string `json:"actions"`
	// Paths are folders (prefix match) or glob patterns; empty matches
	// every path, including events without one (sign-ins, admin changes).
	Paths []string `json:"paths"`
	// Users are user names; empty matches everyone.
	Users []string `json:"users"`
	// Protocols (ftp, sftp, web, ...); empty matches all.
	Protocols []string `json:"protocols"`
	// OnlyFailures matches failed events only (e.g. failed sign-ins).
	OnlyFailures bool `json:"onlyFailures"`
	// Recipients get the mail.
	Recipients []string `json:"recipients"`
	// Lang is the mail language; empty uses the mail server default.
	Lang string `json:"lang"`
	// WindowMinutes collects events for this long before mailing
	// (0 = mail within a few seconds).
	WindowMinutes int `json:"windowMinutes"`
	// Threshold is the minimum number of events in the window before a
	// mail is sent (e.g. 5 failed sign-ins in 10 minutes).
	Threshold int `json:"threshold"`
}

// Rule is an alert rule as the API shows it.
type Rule struct {
	ID          string     `json:"id"`
	Name        string     `json:"name"`
	Enabled     bool       `json:"enabled"`
	Config      Config     `json:"config"`
	LastFiredAt *time.Time `json:"lastFiredAt"`
	FiredCount  int64      `json:"firedCount"`
	CreatedAt   time.Time  `json:"createdAt"`
	UpdatedAt   time.Time  `json:"updatedAt"`
}

// Normalize cleans the settings.
func (c *Config) Normalize() {
	clean := func(in []string, lower bool) []string {
		out := []string{}
		seen := map[string]bool{}
		for _, s := range in {
			for _, part := range strings.FieldsFunc(s, func(r rune) bool { return r == ',' || r == ';' || r == '\n' }) {
				part = strings.TrimSpace(part)
				if lower {
					part = strings.ToLower(part)
				}
				if part != "" && !seen[part] {
					seen[part] = true
					out = append(out, part)
				}
			}
		}
		return out
	}
	c.Actions = clean(c.Actions, true)
	c.Users = clean(c.Users, true)
	c.Protocols = clean(c.Protocols, true)
	c.Recipients = clean(c.Recipients, false)
	paths := []string{}
	for _, p := range clean(c.Paths, false) {
		paths = append(paths, cleanPattern(p))
	}
	c.Paths = paths
	if c.Lang != "en" && c.Lang != "nl" {
		c.Lang = ""
	}
	if c.Threshold < 1 {
		c.Threshold = 1
	}
}

// Validate checks the settings.
func (c *Config) Validate() error {
	if len(c.Recipients) == 0 {
		return errors.New("add at least one recipient")
	}
	for i, r := range c.Recipients {
		a, err := netmail.ParseAddress(r)
		if err != nil {
			return fmt.Errorf("%q is not a valid e-mail address", r)
		}
		c.Recipients[i] = a.Address
	}
	if c.WindowMinutes < 0 || c.WindowMinutes > 1440 {
		return errors.New("the window must be between 0 and 1440 minutes")
	}
	if c.Threshold > 10000 {
		return errors.New("the threshold must be 10000 or less")
	}
	if c.Threshold > 1 && c.WindowMinutes == 0 {
		return errors.New("a threshold needs a window of at least one minute")
	}
	for _, p := range c.Paths {
		if _, err := path.Match(p, "/"); err != nil {
			return fmt.Errorf("invalid pattern %q", p)
		}
	}
	return nil
}

func cleanPattern(p string) string {
	p = strings.ReplaceAll(strings.TrimSpace(p), "\\", "/")
	if !strings.HasPrefix(p, "/") {
		p = "/" + p
	}
	for strings.Contains(p, "//") {
		p = strings.ReplaceAll(p, "//", "/")
	}
	if len(p) > 1 {
		p = strings.TrimSuffix(p, "/")
	}
	return p
}

func matchPath(pattern, p string) bool {
	if p == "" {
		return false
	}
	pattern, p = strings.ToLower(pattern), strings.ToLower(cleanPattern(p))
	if pattern == "/" {
		return true
	}
	if !strings.ContainsAny(pattern, "*?[") {
		return p == pattern || strings.HasPrefix(p, pattern+"/")
	}
	// A glob matches the path itself or any folder above it, so
	// "/Projects/*/Contracts" also matches files inside those folders.
	for q := p; ; q = path.Dir(q) {
		if ok, _ := path.Match(pattern, q); ok {
			return true
		}
		if q == "/" || q == "." {
			return false
		}
	}
}

func contains(list []string, v string) bool {
	v = strings.ToLower(v)
	for _, s := range list {
		if s == v {
			return true
		}
	}
	return false
}

// Match reports whether an event matches the rule settings.
func (c *Config) Match(e store.AuditEvent) bool {
	if c.OnlyFailures && e.OK {
		return false
	}
	if len(c.Actions) > 0 && !contains(c.Actions, e.Action) {
		return false
	}
	if len(c.Protocols) > 0 && !contains(c.Protocols, e.Protocol) {
		return false
	}
	if len(c.Users) > 0 && !contains(c.Users, e.Username) {
		return false
	}
	if len(c.Paths) > 0 {
		ok := false
		for _, p := range c.Paths {
			if matchPath(p, e.Path) || matchPath(p, e.Target) {
				ok = true
				break
			}
		}
		if !ok {
			return false
		}
	}
	return true
}

// FromStore decodes a stored rule.
func FromStore(a store.AlertRule) Rule {
	r := Rule{ID: a.ID, Name: a.Name, Enabled: a.Enabled, LastFiredAt: a.LastFiredAt, FiredCount: a.FiredCount, CreatedAt: a.CreatedAt, UpdatedAt: a.UpdatedAt}
	_ = json.Unmarshal([]byte(a.Config), &r.Config)
	r.Config.Normalize()
	return r
}

// ToStore encodes a rule for the database.
func ToStore(r Rule) store.AlertRule {
	b, _ := json.Marshal(r.Config)
	return store.AlertRule{ID: r.ID, Name: r.Name, Enabled: r.Enabled, Config: string(b)}
}

// ---------------------------------------------------------------- engine

type batch struct {
	first  time.Time
	last   time.Time
	count  int
	events []store.AuditEvent
}

// Mailer sends alert mails (implemented by *mail.Service).
type Mailer interface {
	Send(ctx context.Context, m mail.Message) error
}

// Engine matches events against the enabled rules and sends digests.
type Engine struct {
	st      *store.Store
	mail    Mailer
	log     *slog.Logger
	baseURL func() string

	ch     chan store.AuditEvent
	reload chan struct{}
	now    func() time.Time

	mu      sync.Mutex
	rules   []Rule
	pending map[string]*batch
	dropped atomic.Int64
}

// New creates an engine; call Run to start it.
func New(st *store.Store, m Mailer, log *slog.Logger, baseURL func() string) *Engine {
	if baseURL == nil {
		baseURL = func() string { return "" }
	}
	return &Engine{
		st: st, mail: m, log: log, baseURL: baseURL,
		ch: make(chan store.AuditEvent, 4096), reload: make(chan struct{}, 1),
		now: func() time.Time { return time.Now().UTC() }, pending: map[string]*batch{},
	}
}

// Observe offers an event to the engine without blocking.
func (en *Engine) Observe(e store.AuditEvent) {
	if en == nil {
		return
	}
	select {
	case en.ch <- e:
	default:
		en.dropped.Add(1)
	}
}

// Reload makes the engine read the rules again (after a change).
func (en *Engine) Reload() {
	if en == nil {
		return
	}
	select {
	case en.reload <- struct{}{}:
	default:
	}
}

func (en *Engine) load(ctx context.Context) {
	list, err := en.st.ListAlertRules(ctx)
	if err != nil {
		en.log.Error("load alert rules", "err", err)
		return
	}
	rules := []Rule{}
	ids := map[string]bool{}
	for _, a := range list {
		r := FromStore(a)
		if r.Enabled {
			rules = append(rules, r)
			ids[r.ID] = true
		}
	}
	en.mu.Lock()
	en.rules = rules
	for id := range en.pending {
		if !ids[id] {
			delete(en.pending, id) // rule deleted or disabled
		}
	}
	en.mu.Unlock()
}

// Run processes events until ctx ends, then sends what is due.
func (en *Engine) Run(ctx context.Context) {
	en.load(ctx)
	tick := time.NewTicker(10 * time.Second)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			sctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			en.flush(sctx, true)
			cancel()
			return
		case <-en.reload:
			en.load(ctx)
		case e := <-en.ch:
			en.handle(e)
		case <-tick.C:
			en.flush(ctx, false)
		}
	}
}

func (en *Engine) handle(e store.AuditEvent) {
	en.mu.Lock()
	defer en.mu.Unlock()
	for _, r := range en.rules {
		if !r.Config.Match(e) {
			continue
		}
		b := en.pending[r.ID]
		if b == nil {
			b = &batch{first: e.At}
			en.pending[r.ID] = b
		}
		b.count++
		b.last = e.At
		if len(b.events) < maxBuffered {
			b.events = append(b.events, e)
		}
	}
}

type due struct {
	rule  Rule
	batch *batch
}

// flush sends every batch whose window has passed (all when final).
func (en *Engine) flush(ctx context.Context, final bool) {
	now := en.now()
	var send []due
	en.mu.Lock()
	for _, r := range en.rules {
		b := en.pending[r.ID]
		if b == nil {
			continue
		}
		window := time.Duration(r.Config.WindowMinutes) * time.Minute
		if !final && now.Sub(b.first) < window {
			continue
		}
		delete(en.pending, r.ID)
		if b.count >= r.Config.Threshold {
			send = append(send, due{r, b})
		}
	}
	en.mu.Unlock()
	for _, d := range send {
		if err := en.send(ctx, d.rule, d.batch); err != nil {
			en.log.Warn("alert mail not sent", "rule", d.rule.Name, "err", err)
			continue
		}
		if err := en.st.MarkAlertFired(ctx, d.rule.ID, now); err != nil {
			en.log.Warn("record alert", "rule", d.rule.Name, "err", err)
		}
	}
}

func (en *Engine) send(ctx context.Context, r Rule, b *batch) error {
	data := mail.AlertData{
		Rule: r.Name, Count: b.count, From: b.first, Until: b.last,
		WindowMinutes: r.Config.WindowMinutes, Truncated: b.count > len(b.events),
	}
	if base := strings.TrimRight(en.baseURL(), "/"); base != "" {
		data.URL = base + "/activity"
	}
	for _, e := range b.events {
		data.Events = append(data.Events, mail.AlertEvent{At: e.At, User: e.Username, Action: e.Action, Path: e.Path, Target: e.Target, Protocol: e.Protocol, Address: e.RemoteAddr, OK: e.OK, Detail: e.Detail})
	}
	return en.mail.Send(ctx, mail.Message{To: r.Config.Recipients, Template: mail.TplAlert, Lang: r.Config.Lang, Data: data})
}

// SendTest mails an example alert for a rule to its recipients.
func (en *Engine) SendTest(ctx context.Context, r Rule) error {
	at := en.now()
	b := &batch{first: at.Add(-2 * time.Minute), last: at, count: 2, events: []store.AuditEvent{
		{At: at.Add(-2 * time.Minute), Username: "alex", Action: "upload", Path: "/Projects/Offer 2027.pdf", Protocol: "sftp", RemoteAddr: "203.0.113.24", OK: true},
		{At: at, Username: "alex", Action: "delete", Path: "/Projects/Old offer.pdf", Protocol: "web", RemoteAddr: "203.0.113.24", OK: true},
	}}
	if len(r.Config.Paths) > 0 && r.Config.Paths[0] != "/" && !strings.ContainsAny(r.Config.Paths[0], "*?[") {
		for i := range b.events {
			b.events[i].Path = r.Config.Paths[0] + "/" + path.Base(b.events[i].Path)
		}
	}
	r.Name = r.Name + " (test)"
	return en.send(ctx, r, b)
}
