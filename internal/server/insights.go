package server

import (
	"context"
	"encoding/csv"
	"encoding/json"
	"errors"

	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/rhisijmuiden/portwell/internal/alerts"
	"github.com/rhisijmuiden/portwell/internal/store"
	"github.com/rhisijmuiden/portwell/internal/vfs"
)

// ---------------------------------------------------------------- activity filters and export

// parseTime accepts RFC 3339 or a date (YYYY-MM-DD, local time). For an
// end date the whole day is included.
func parseTime(v string, end bool) time.Time {
	v = strings.TrimSpace(v)
	if v == "" {
		return time.Time{}
	}
	if t, err := time.Parse(time.RFC3339Nano, v); err == nil {
		return t
	}
	if t, err := time.ParseInLocation("2006-01-02", v, time.Local); err == nil {
		if end {
			t = t.AddDate(0, 0, 1)
		}
		return t
	}
	return time.Time{}
}

func auditFilter(q url.Values) store.AuditFilter {
	f := store.AuditFilter{
		From: parseTime(q.Get("from"), false), To: parseTime(q.Get("to"), true),
		UserID: q.Get("user"), Username: strings.TrimSpace(q.Get("username")),
		Protocol: strings.ToLower(strings.TrimSpace(q.Get("protocol"))), Query: q.Get("q"),
		OnlyFailed: q.Get("failed") == "1" || q.Get("failed") == "true",
	}
	for _, a := range strings.Split(q.Get("action"), ",") {
		if a = strings.TrimSpace(a); a != "" {
			f.Actions = append(f.Actions, a)
		}
	}
	if b := parseTime(q.Get("before"), false); !b.IsZero() && (f.To.IsZero() || b.Before(f.To)) {
		f.To = b
	}
	return f
}

func (s *Server) handleActivity(w http.ResponseWriter, r *http.Request) {
	f := auditFilter(r.URL.Query())
	f.Limit, _ = strconv.Atoi(r.URL.Query().Get("limit"))
	list, err := s.store.SearchAudit(r.Context(), f)
	if err != nil {
		storeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, list)
}

// csvSafe stops spreadsheet apps from running a cell as a formula.
func csvSafe(v string) string {
	if v != "" && strings.ContainsRune("=+-@\t\r", rune(v[0])) {
		return "'" + v
	}
	return v
}

func (s *Server) handleActivityExport(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	f := auditFilter(q)
	format := strings.ToLower(q.Get("format"))
	if format != "json" {
		format = "csv"
	}
	name := "portwell-activity-" + time.Now().Format("20060102-150405") + "." + format
	s.auditWeb(r, nil, "activity_exported", true, strings.ToUpper(format))
	w.Header().Set("Content-Disposition", `attachment; filename="`+name+`"`)
	w.Header().Set("Cache-Control", "no-store")
	ctx := r.Context()
	if format == "json" {
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		w.Write([]byte("[\n"))
		first := true
		enc := json.NewEncoder(w)
		err := s.store.QueryAudit(ctx, f, func(e store.AuditEvent) error {
			if !first {
				if _, err := w.Write([]byte(",")); err != nil {
					return err
				}
			}
			first = false
			return enc.Encode(e)
		})
		if err != nil {
			s.log.Warn("activity export stopped", "err", err)
			return
		}
		w.Write([]byte("]\n"))
		return
	}
	w.Header().Set("Content-Type", "text/csv; charset=utf-8")
	w.Write([]byte("\xef\xbb\xbf")) // BOM so Excel reads UTF-8
	cw := csv.NewWriter(w)
	cw.Write([]string{"time", "user", "protocol", "action", "path", "target", "remote_address", "bytes", "ok", "detail"})
	err := s.store.QueryAudit(ctx, f, func(e store.AuditEvent) error {
		cw.Write([]string{
			e.At.UTC().Format(time.RFC3339), csvSafe(e.Username), e.Protocol, e.Action, csvSafe(e.Path), csvSafe(e.Target),
			e.RemoteAddr, strconv.FormatInt(e.Bytes, 10), strconv.FormatBool(e.OK), csvSafe(e.Detail),
		})
		return cw.Error()
	})
	cw.Flush()
	if err != nil {
		s.log.Warn("activity export stopped", "err", err)
	}
}

// ---------------------------------------------------------------- alert rules

type alertInput struct {
	Name    string        `json:"name"`
	Enabled bool          `json:"enabled"`
	Config  alerts.Config `json:"config"`
}

func (in *alertInput) validate() error {
	in.Name = strings.TrimSpace(in.Name)
	if in.Name == "" {
		return errors.New("give the rule a name")
	}
	if len(in.Name) > 120 {
		return errors.New("the name is too long")
	}
	in.Config.Normalize()
	return in.Config.Validate()
}

func (s *Server) handleListAlerts(w http.ResponseWriter, r *http.Request) {
	list, err := s.store.ListAlertRules(r.Context())
	if err != nil {
		storeError(w, err)
		return
	}
	out := make([]alerts.Rule, 0, len(list))
	for _, a := range list {
		out = append(out, alerts.FromStore(a))
	}
	writeJSON(w, http.StatusOK, map[string]any{"rules": out, "mailEnabled": s.mail != nil && s.mail.Enabled(r.Context())})
}

func (s *Server) handleCreateAlert(w http.ResponseWriter, r *http.Request) {
	var in alertInput
	if !decodeJSON(w, r, &in) {
		return
	}
	if err := in.validate(); err != nil {
		writeError(w, http.StatusBadRequest, "invalid", err.Error())
		return
	}
	rec := alerts.ToStore(alerts.Rule{Name: in.Name, Enabled: in.Enabled, Config: in.Config})
	if err := s.store.CreateAlertRule(r.Context(), &rec); err != nil {
		storeError(w, err)
		return
	}
	s.alerts.Reload()
	s.auditWeb(r, nil, "alert_created", true, in.Name)
	writeJSON(w, http.StatusCreated, alerts.FromStore(rec))
}

func (s *Server) handleUpdateAlert(w http.ResponseWriter, r *http.Request) {
	var in alertInput
	if !decodeJSON(w, r, &in) {
		return
	}
	if err := in.validate(); err != nil {
		writeError(w, http.StatusBadRequest, "invalid", err.Error())
		return
	}
	rec := alerts.ToStore(alerts.Rule{ID: r.PathValue("id"), Name: in.Name, Enabled: in.Enabled, Config: in.Config})
	if err := s.store.UpdateAlertRule(r.Context(), &rec); err != nil {
		storeError(w, err)
		return
	}
	s.alerts.Reload()
	s.auditWeb(r, nil, "alert_updated", true, in.Name)
	got, err := s.store.GetAlertRule(r.Context(), rec.ID)
	if err != nil {
		storeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, alerts.FromStore(got))
}

func (s *Server) handleDeleteAlert(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	rec, err := s.store.GetAlertRule(r.Context(), id)
	if err != nil {
		storeError(w, err)
		return
	}
	if err := s.store.DeleteAlertRule(r.Context(), id); err != nil {
		storeError(w, err)
		return
	}
	s.alerts.Reload()
	s.auditWeb(r, nil, "alert_deleted", true, rec.Name)
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (s *Server) handleTestAlert(w http.ResponseWriter, r *http.Request) {
	var in alertInput
	if !decodeJSON(w, r, &in) {
		return
	}
	if in.Name == "" {
		in.Name = "Portwell"
	}
	if err := in.validate(); err != nil {
		writeError(w, http.StatusBadRequest, "invalid", err.Error())
		return
	}
	if s.alerts == nil {
		writeError(w, http.StatusServiceUnavailable, "unavailable", "Alerts are not running.")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 30*time.Second)
	defer cancel()
	if err := s.alerts.SendTest(ctx, alerts.Rule{Name: in.Name, Config: in.Config}); err != nil {
		writeJSON(w, http.StatusOK, map[string]any{"ok": false, "error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

// ---------------------------------------------------------------- statistics

type storageStat struct {
	ID        string `json:"id"`
	Name      string `json:"name"`
	Type      string `json:"type"`
	Enabled   bool   `json:"enabled"`
	Free      int64  `json:"free"`
	Total     int64  `json:"total"`
	Supported bool   `json:"supported"`
	Error     string `json:"error,omitempty"`
}

type storageCache struct {
	mu   sync.Mutex
	at   time.Time
	list []storageStat
}

const storageCacheTTL = time.Minute

// storageStats asks every backend for its free space, in parallel, and
// caches the answer briefly because remote shares can be slow.
func (s *Server) storageStats(ctx context.Context, refresh bool) []storageStat {
	c := &s.storageCache
	c.mu.Lock()
	defer c.mu.Unlock()
	if !refresh && c.list != nil && time.Since(c.at) < storageCacheTTL {
		return c.list
	}
	backends, err := s.store.ListBackends(ctx)
	if err != nil {
		return []storageStat{}
	}
	out := make([]storageStat, len(backends))
	var wg sync.WaitGroup
	for i, b := range backends {
		out[i] = storageStat{ID: b.ID, Name: b.Name, Type: b.Type, Enabled: b.Enabled}
		if !b.Enabled || s.vfs == nil {
			continue
		}
		wg.Add(1)
		go func(st *storageStat, id string) {
			defer wg.Done()
			done := make(chan struct{})
			go func() {
				defer close(done)
				be, err := s.vfs.Backend(context.Background(), id)
				if err != nil {
					st.Error = err.Error()
					return
				}
				f, ok := be.(vfs.Freer)
				if !ok {
					return
				}
				free, total, err := f.Free()
				if errors.Is(err, errors.ErrUnsupported) {
					return
				}
				st.Supported = true
				if err != nil {
					st.Error = err.Error()
					return
				}
				st.Free, st.Total = free, total
			}()
			select {
			case <-done:
			case <-time.After(5 * time.Second):
				st.Error = "timed out"
			}
		}(&out[i], b.ID)
	}
	wg.Wait()
	// Copy so a late goroutine (after a timeout) cannot change the cache.
	res := make([]storageStat, len(out))
	copy(res, out)
	c.list, c.at = res, time.Now()
	return res
}

type trafficPoint struct {
	T    time.Time `json:"t"`
	In   int64     `json:"in"`
	Out  int64     `json:"out"`
	Peak int       `json:"peak"`
}

type protoTraffic struct {
	Protocol string `json:"protocol"`
	In       int64  `json:"in"`
	Out      int64  `json:"out"`
}

func (s *Server) handleStats(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	ranges := map[string]time.Duration{"24h": 24 * time.Hour, "7d": 7 * 24 * time.Hour, "30d": 30 * 24 * time.Hour}
	rng := r.URL.Query().Get("range")
	span, ok := ranges[rng]
	if !ok {
		rng, span = "24h", 24*time.Hour
	}
	now := time.Now().UTC()
	start := now.Truncate(time.Hour).Add(-span + time.Hour)

	// Live state.
	conns := s.presence.List()
	byProto := map[string]int{}
	users := map[string]bool{}
	for _, c := range conns {
		byProto[c.Protocol]++
		if c.Username != "" {
			users[strings.ToLower(c.Username)] = true
		}
	}
	live := map[string]any{"connections": len(conns), "byProtocol": byProto, "users": len(users)}
	if s.stats != nil {
		live["rate"] = s.stats.Rate()
	}

	// Traffic: hourly buckets, including what has not been written yet.
	samples, err := s.store.ListTraffic(ctx, start)
	if err != nil {
		storeError(w, err)
		return
	}
	if s.stats != nil {
		for _, p := range s.stats.Pending() {
			if !p.Bucket.Before(start) {
				samples = append(samples, p)
			}
		}
	}
	idx := map[int64]*trafficPoint{}
	series := []*trafficPoint{}
	for t := start; !t.After(now); t = t.Add(time.Hour) {
		p := &trafficPoint{T: t}
		idx[t.Unix()] = p
		series = append(series, p)
	}
	protoTotals := map[string]*protoTraffic{}
	var totalIn, totalOut int64
	for _, sm := range samples {
		p := idx[sm.Bucket.UTC().Truncate(time.Hour).Unix()]
		if p == nil {
			continue
		}
		p.In += sm.BytesIn
		p.Out += sm.BytesOut
		p.Peak += sm.PeakConns // sum of per-protocol peaks: an upper bound
		totalIn += sm.BytesIn
		totalOut += sm.BytesOut
		pt := protoTotals[sm.Protocol]
		if pt == nil {
			pt = &protoTraffic{Protocol: sm.Protocol}
			protoTotals[sm.Protocol] = pt
		}
		pt.In += sm.BytesIn
		pt.Out += sm.BytesOut
	}
	protoList := []protoTraffic{}
	for _, p := range protoTotals {
		protoList = append(protoList, *p)
	}
	sort.Slice(protoList, func(i, j int) bool { return protoList[i].In+protoList[i].Out > protoList[j].In+protoList[j].Out })

	top, err := s.store.TopUsers(ctx, start, 8)
	if err != nil {
		storeError(w, err)
		return
	}
	actions, err := s.store.CountActions(ctx, start)
	if err != nil {
		storeError(w, err)
		return
	}
	var failedLogins, uploads, downloads, changes int64
	for _, a := range actions {
		switch a.Action {
		case "login":
			failedLogins += a.Failed
		case "upload":
			uploads += a.Count
		case "download":
			downloads += a.Count
		}
		switch a.Action {
		case "upload", "delete", "rename", "mkdir", "copy":
			changes += a.Count
		}
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"range": rng, "from": start, "generatedAt": now,
		"live": live,
		"traffic": map[string]any{
			"series": series, "totalIn": totalIn, "totalOut": totalOut, "byProtocol": protoList,
		},
		"storage": map[string]any{
			"backends": s.storageStats(ctx, r.URL.Query().Get("refresh") == "1"),
			"database": map[string]any{"driver": s.store.Driver(), "size": s.store.DatabaseSize(ctx)},
		},
		"topUsers": top,
		"actions":  actions,
		"summary":  map[string]int64{"uploads": uploads, "downloads": downloads, "changes": changes, "failedLogins": failedLogins},
	})
}
