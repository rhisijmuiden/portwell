package backup

import (
	"archive/tar"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/klauspost/compress/zstd"
	"github.com/spf13/afero"

	"github.com/rhisijmuiden/portwell/internal/mail"
	"github.com/rhisijmuiden/portwell/internal/secret"
	"github.com/rhisijmuiden/portwell/internal/store"
	"github.com/rhisijmuiden/portwell/internal/version"
	"github.com/rhisijmuiden/portwell/internal/vfs"
)

// ErrBusy is returned while another backup or restore runs.
var ErrBusy = errors.New("another backup or restore is running, try again when it has finished")

// Options configures the service.
type Options struct {
	Store      *store.Store
	Box        *secret.Box
	VFS        *vfs.Manager
	Mail       *mail.Service
	Log        *slog.Logger
	DataDir    string
	ConfigPath string
	DBDriver   string
	DSN        string
	BaseURL    func() string
	Restart    func()
}

// Service runs backup jobs and restores.
type Service struct {
	o       Options
	op      sync.Mutex // one backup or restore at a time
	pmu     sync.Mutex
	current *Progress
}

// Progress is the state of the running operation.
type Progress struct {
	RunID     string    `json:"runId"`
	JobID     string    `json:"jobId"`
	JobName   string    `json:"jobName"`
	Kind      string    `json:"kind"`
	Phase     string    `json:"phase"`
	Current   string    `json:"current"`
	Files     int64     `json:"files"`
	Bytes     int64     `json:"bytes"`
	StartedAt time.Time `json:"startedAt"`
}

// New creates the service.
func New(o Options) *Service {
	if o.BaseURL == nil {
		o.BaseURL = func() string { return "" }
	}
	return &Service{o: o}
}

// Progress returns the running operation, or nil.
func (s *Service) Progress() *Progress {
	s.pmu.Lock()
	defer s.pmu.Unlock()
	if s.current == nil {
		return nil
	}
	p := *s.current
	return &p
}

// finish ends the running operation.
func (s *Service) finish() {
	s.pmu.Lock()
	s.current = nil
	s.op.Unlock()
	s.pmu.Unlock()
}

func (s *Service) update(fn func(p *Progress)) {
	s.pmu.Lock()
	if s.current != nil {
		fn(s.current)
	}
	s.pmu.Unlock()
}

func (s *Service) tmpDir() (string, error) {
	d := filepath.Join(s.o.DataDir, "backup-tmp")
	return d, os.MkdirAll(d, 0o700)
}

// ---------------------------------------------------------------- jobs

var secretFields = func(c *JobConfig) []*string {
	return []*string{&c.Target.Password, &c.Target.PrivateKey, &c.Target.KeyPassphrase, &c.Passphrase}
}

// DecodeJob opens a stored job's configuration.
func (s *Service) DecodeJob(j *store.BackupJob) (JobConfig, error) {
	var c JobConfig
	if err := json.Unmarshal([]byte(j.Config), &c); err != nil {
		return c, fmt.Errorf("backup job %s: %w", j.Name, err)
	}
	for _, p := range secretFields(&c) {
		if *p != "" {
			v, err := s.o.Box.Open(*p)
			if err != nil {
				return c, err
			}
			*p = v
		}
	}
	c.Normalize()
	return c, nil
}

// EncodeJob validates and seals a configuration into j and plans its next run.
func (s *Service) EncodeJob(j *store.BackupJob, c JobConfig) error {
	if err := c.Validate(); err != nil {
		return err
	}
	for _, p := range secretFields(&c) {
		if *p != "" {
			*p = s.o.Box.Seal(*p)
		}
	}
	b, _ := json.Marshal(c)
	j.Config = string(b)
	j.NextRunAt = nil
	if j.Enabled {
		j.NextRunAt = c.Schedule.Next(time.Now())
	}
	return nil
}

// Run checks the schedule every 30 seconds until ctx ends.
func (s *Service) Run(ctx context.Context) {
	_ = s.o.Store.FailRunningBackups(ctx)
	tick := time.NewTicker(30 * time.Second)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		}
		jobs, err := s.o.Store.ListBackupJobs(ctx)
		if err != nil {
			continue
		}
		now := time.Now()
		for _, j := range jobs {
			if !j.Enabled || j.NextRunAt == nil || j.NextRunAt.After(now) {
				continue
			}
			if _, err := s.Start(ctx, j.ID, "auto"); errors.Is(err, ErrBusy) {
				break // try again on the next tick
			} else if err != nil {
				s.o.Log.Error("scheduled backup could not start", "job", j.Name, "err", err)
			}
		}
	}
}

// Start begins a backup of a job in the background and returns the run id.
// kind is auto, full or incremental.
func (s *Service) Start(ctx context.Context, jobID, kind string) (string, error) {
	j, err := s.o.Store.GetBackupJob(ctx, jobID)
	if err != nil {
		return "", err
	}
	cfg, err := s.DecodeJob(j)
	if err != nil {
		return "", err
	}
	if !s.op.TryLock() {
		return "", ErrBusy
	}
	run := &store.BackupRun{JobID: j.ID, JobName: j.Name, Kind: "full", Status: "running"}
	if kind == "incremental" {
		run.Kind = "incremental"
	}
	if err := s.o.Store.CreateBackupRun(ctx, run); err != nil {
		s.op.Unlock()
		return "", err
	}
	now := time.Now()
	next := cfg.Schedule.Next(now)
	if !j.Enabled {
		next = nil
	}
	_ = s.o.Store.SetBackupJobRun(ctx, j.ID, &now, next)
	s.pmu.Lock()
	s.current = &Progress{RunID: run.ID, JobID: j.ID, JobName: j.Name, Kind: run.Kind, Phase: "connecting", StartedAt: run.StartedAt}
	s.pmu.Unlock()
	go func() {
		defer s.finish()
		bctx, cancel := context.WithTimeout(context.Background(), 48*time.Hour)
		defer cancel()
		lg := &runLog{}
		err := s.backup(bctx, j, cfg, kind, run, lg)
		run.Status = "ok"
		if err != nil {
			run.Status, run.Error = "failed", err.Error()
			lg.add("ERROR: %v", err)
			s.o.Log.Error("backup failed", "job", j.Name, "err", err)
		} else {
			s.o.Log.Info("backup completed", "job", j.Name, "set", run.SetID, "files", run.Files, "bytes", run.Bytes)
		}
		run.Log = lg.String()
		_ = s.o.Store.FinishBackupRun(context.Background(), run)
		s.notify(cfg, run)
	}()
	return run.ID, nil
}

type runLog struct {
	mu sync.Mutex
	b  strings.Builder
}

func (l *runLog) add(format string, args ...any) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.b.Len() > 256<<10 {
		return
	}
	fmt.Fprintf(&l.b, "%s  %s\n", time.Now().Format("15:04:05"), fmt.Sprintf(format, args...))
}

func (l *runLog) String() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.String()
}

func (s *Service) notify(cfg JobConfig, run *store.BackupRun) {
	if s.o.Mail == nil || len(cfg.Notify.Emails) == 0 || cfg.Notify.On == "never" || (cfg.Notify.On == "failure" && run.Status == "ok") {
		return
	}
	end := time.Now()
	if run.FinishedAt != nil {
		end = *run.FinishedAt
	}
	u := s.o.BaseURL()
	if u != "" {
		u = strings.TrimRight(u, "/") + "/backups"
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	err := s.o.Mail.Send(ctx, mail.Message{To: cfg.Notify.Emails, Template: mail.TplBackupReport, Data: mail.BackupData{
		JobName: run.JobName, OK: run.Status == "ok", Kind: run.Kind, Started: run.StartedAt, Duration: end.Sub(run.StartedAt),
		Files: run.Files, Bytes: run.Bytes, Error: run.Error, URL: u,
	}})
	if err != nil && !errors.Is(err, mail.ErrDisabled) {
		s.o.Log.Warn("backup report not sent", "err", err)
	}
}

// ---------------------------------------------------------------- backup

func sourcesOf(cfg JobConfig, backends []*store.Backend) []SourceInfo {
	var out []SourceInfo
	if cfg.System {
		out = append(out, SourceInfo{Type: "system", Name: "Portwell"})
	}
	all := len(cfg.Storage) == 1 && cfg.Storage[0] == "*"
	for _, b := range backends {
		if all || containsStr(cfg.Storage, b.ID) {
			out = append(out, SourceInfo{Type: "storage", ID: b.ID, Name: b.Name})
		}
	}
	return out
}

func containsStr(xs []string, v string) bool {
	for _, x := range xs {
		if x == v {
			return true
		}
	}
	return false
}

func sameSources(a, b []SourceInfo) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i].Type != b[i].Type || a[i].ID != b[i].ID {
			return false
		}
	}
	return true
}

func (s *Service) backup(ctx context.Context, j *store.BackupJob, cfg JobConfig, kind string, run *store.BackupRun, lg *runLog) error {
	backends, err := s.o.Store.ListBackends(ctx)
	if err != nil {
		return err
	}
	sources := sourcesOf(cfg, backends)
	if len(sources) == 0 {
		return errors.New("nothing to back up: the selected storage no longer exists")
	}
	lg.add("connecting to %s target %s", cfg.Target.Type, targetLabel(cfg.Target))
	t, err := Dial(ctx, cfg.Target, false, nil)
	if err != nil {
		return err
	}
	defer t.Close()
	sets, partial, err := ListSets(ctx, t)
	if err != nil {
		return err
	}
	for _, p := range partial {
		if ts, err := time.Parse("20060102T150405Z", p[:16]); err == nil && time.Since(ts) > time.Hour {
			lg.add("removing incomplete backup %s from an interrupted run", p)
			_ = t.RemoveAll(ctx, p)
		}
	}

	// Choose full or incremental.
	var mine []*Info
	for _, si := range sets {
		if si.JobID == j.ID {
			mine = append(mine, si)
		}
	}
	var base, parent *Info
	chainLen := 0
	for _, si := range mine { // newest first
		if parent == nil {
			parent = si
		}
		if si.Kind == "full" {
			base = si
			break
		}
	}
	if base != nil {
		for _, si := range mine {
			if si.Base == base.ID {
				chainLen++
			}
		}
	}
	encrypted := cfg.Passphrase != ""
	incremental := kind != "full" && base != nil && parent != nil && parent.Base == base.ID &&
		sameSources(base.Sources, sources) && base.Encrypted == encrypted
	if kind == "auto" && (cfg.FullEvery == 0 || chainLen > cfg.FullEvery) {
		incremental = false
	}
	if kind == "incremental" && !incremental {
		lg.add("no usable full backup to build on: making a full backup instead")
	}
	var prev map[string]ManifestEntry
	if incremental {
		m, err := readManifest(ctx, t, parent, cfg.Passphrase)
		if err != nil {
			lg.add("previous manifest unreadable (%v): making a full backup instead", err)
			incremental = false
		} else {
			prev = make(map[string]ManifestEntry, len(m.Entries))
			for _, e := range m.Entries {
				prev[e.key()] = e
			}
		}
	}
	run.Kind = "full"
	if incremental {
		run.Kind = "incremental"
	}
	s.update(func(p *Progress) { p.Kind = run.Kind; p.Phase = "backing-up" })
	now := time.Now()
	setID := newSetID(run.Kind, now)
	run.SetID = setID
	info := &Info{
		Format: FormatVersion, ID: setID, Kind: run.Kind, JobID: j.ID, JobName: j.Name, CreatedAt: now.UTC(),
		Version: version.Version, Database: s.o.DBDriver, Encrypted: encrypted, Sources: sources,
	}
	if incremental {
		info.Base, info.Parent = base.ID, parent.ID
	} else {
		info.Base = setID
	}
	lg.add("starting %s backup %s", run.Kind, setID)
	if err := t.MkdirAll(ctx, setID); err != nil {
		return fmt.Errorf("create backup folder: %w", err)
	}
	ok := false
	defer func() {
		if !ok {
			_ = t.RemoveAll(context.Background(), setID)
		}
	}()

	tmp, err := s.tmpDir()
	if err != nil {
		return err
	}
	suffix := ""
	if encrypted {
		suffix = ageSuffix
	}
	pw := &partWriter{ctx: ctx, t: t, dir: setID, tmpDir: tmp, suffix: suffix}
	enc, err := encrypter(pw, cfg.Passphrase)
	if err != nil {
		return err
	}
	zw, err := zstd.NewWriter(enc, zstd.WithEncoderLevel(zstd.SpeedDefault))
	if err != nil {
		return err
	}
	tw := tar.NewWriter(zw)
	m := &Manifest{Set: setID}

	add := func(source, p string, size int64, mtime time.Time, open func() (io.ReadCloser, error)) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		e := ManifestEntry{Source: source, Path: p, Size: size, MTime: mtime.Unix()}
		if old, ok := prev[e.key()]; ok && old.In != "" && !old.Dir && old.Size == e.Size && old.MTime == e.MTime && source != "system" {
			e.In = old.In
			m.Entries = append(m.Entries, e)
			return nil
		}
		rc, err := open()
		if err != nil {
			lg.add("skipped %s/%s: %v", source, p, err)
			return nil
		}
		defer rc.Close()
		hdr := &tar.Header{Name: tarName(source, p), Mode: 0o640, Size: size, ModTime: mtime, Typeflag: tar.TypeReg, Format: tar.FormatPAX}
		if err := tw.WriteHeader(hdr); err != nil {
			return err
		}
		n, err := io.CopyN(tw, rc, size)
		if n < size {
			// The file shrank while it was read: pad so the archive stays valid.
			lg.add("warning: %s/%s changed during the backup (%v)", source, p, err)
			if _, err := io.CopyN(tw, zeroReader{}, size-n); err != nil {
				return err
			}
		} else if err != nil && !errors.Is(err, io.EOF) {
			return err
		}
		e.In = setID
		m.Entries = append(m.Entries, e)
		info.Files++
		info.Bytes += size
		s.update(func(pr *Progress) { pr.Files++; pr.Bytes += size; pr.Current = source + "/" + p })
		return nil
	}

	for _, src := range sources {
		switch src.Type {
		case "system":
			lg.add("backing up the system (database, keys, certificates, settings)")
			if err := s.backupSystem(ctx, tmp, add); err != nil {
				return fmt.Errorf("system: %w", err)
			}
		case "storage":
			lg.add("backing up storage %q", src.Name)
			b, err := s.o.VFS.Backend(ctx, src.ID)
			if err != nil {
				return fmt.Errorf("storage %q: %w", src.Name, err)
			}
			if err := s.walkStorage(ctx, src.ID, b, cfg.Exclude, m, add, lg); err != nil {
				return fmt.Errorf("storage %q: %w", src.Name, err)
			}
		}
	}
	if err := tw.Close(); err != nil {
		return err
	}
	if err := zw.Close(); err != nil {
		return err
	}
	if err := enc.Close(); err != nil {
		return err
	}
	if err := pw.Close(); err != nil {
		return fmt.Errorf("upload: %w", err)
	}
	s.update(func(p *Progress) { p.Phase = "finishing" })
	ms, err := writeManifest(ctx, t, setID, cfg.Passphrase, m)
	if err != nil {
		return fmt.Errorf("upload manifest: %w", err)
	}
	info.Parts = pw.n
	info.Stored = pw.stored + ms
	for _, e := range m.Entries {
		if !e.Dir {
			info.Total++
		}
	}
	if err := writeInfo(ctx, t, info); err != nil {
		return fmt.Errorf("upload info: %w", err)
	}
	ok = true
	run.Files, run.Bytes = info.Files, info.Bytes
	lg.add("stored %d files (%s, %s on the target)", info.Files, human(info.Bytes), human(info.Stored))

	// Retention: keep the newest KeepFull chains of this job.
	mine = append([]*Info{info}, mine...)
	s.retention(ctx, t, mine, cfg.KeepFull, lg)
	return nil
}

type zeroReader struct{}

func (zeroReader) Read(b []byte) (int, error) {
	for i := range b {
		b[i] = 0
	}
	return len(b), nil
}

func (s *Service) retention(ctx context.Context, t Target, mine []*Info, keep int, lg *runLog) {
	var fulls []string
	for _, si := range mine {
		if si.Kind == "full" {
			fulls = append(fulls, si.ID)
		}
	}
	sort.Sort(sort.Reverse(sort.StringSlice(fulls)))
	if len(fulls) <= keep {
		return
	}
	drop := map[string]bool{}
	for _, f := range fulls[keep:] {
		drop[f] = true
	}
	for _, si := range mine {
		if drop[si.Base] {
			lg.add("retention: removing %s", si.ID)
			if err := t.RemoveAll(ctx, si.ID); err != nil {
				lg.add("retention: could not remove %s: %v", si.ID, err)
			}
		}
	}
}

type addFunc func(source, p string, size int64, mtime time.Time, open func() (io.ReadCloser, error)) error

// System files: the database snapshot, the top-level files of the data
// folder (secret key, ...), the tls/ and ssh/ folders and the config file.
func (s *Service) backupSystem(ctx context.Context, tmp string, add addFunc) error {
	dbName := "portwell.db"
	if s.o.DBDriver == "postgres" {
		dbName = "portwell.pgdump.sql"
	}
	snap := filepath.Join(tmp, "snapshot-"+dbName)
	os.Remove(snap)
	defer os.Remove(snap)
	if err := s.o.Store.Snapshot(ctx, snap, s.o.DSN); err != nil {
		return fmt.Errorf("database snapshot: %w", err)
	}
	addFile := func(name, full string) error {
		fi, err := os.Stat(full)
		if err != nil {
			return nil
		}
		return add("system", name, fi.Size(), fi.ModTime(), func() (io.ReadCloser, error) { return os.Open(full) })
	}
	if err := addFile(dbName, snap); err != nil {
		return err
	}
	des, err := os.ReadDir(s.o.DataDir)
	if err != nil {
		return err
	}
	for _, d := range des {
		n := d.Name()
		switch {
		case d.Type().IsRegular() && !skipDataFile(n):
			if err := addFile(n, filepath.Join(s.o.DataDir, n)); err != nil {
				return err
			}
		case d.IsDir() && (n == "tls" || n == "ssh"):
			root := filepath.Join(s.o.DataDir, n)
			err := filepath.WalkDir(root, func(p string, de fs.DirEntry, err error) error {
				if err != nil || !de.Type().IsRegular() {
					return nil
				}
				rel, _ := filepath.Rel(s.o.DataDir, p)
				return addFile(filepath.ToSlash(rel), p)
			})
			if err != nil {
				return err
			}
		}
	}
	if s.o.ConfigPath != "" {
		if err := addFile("config/"+filepath.Base(s.o.ConfigPath), s.o.ConfigPath); err != nil {
			return err
		}
	}
	return nil
}

func skipDataFile(n string) bool {
	return strings.HasPrefix(n, "portwell.db") || strings.HasSuffix(n, ".part") || strings.HasSuffix(n, ".tmp") ||
		strings.HasSuffix(n, ".old") || strings.HasSuffix(n, ".log")
}

func excluded(patterns []string, name string) bool {
	for _, p := range patterns {
		if ok, _ := path.Match(p, name); ok {
			return true
		}
	}
	return false
}

// quarantinePath holds infected uploads (see internal/safety).
var quarantinePath = path.Join(vfs.ReservedDir, "quarantine")

func (s *Service) walkStorage(ctx context.Context, id string, b afero.Fs, exclude []string, m *Manifest, add addFunc, lg *runLog) error {
	var walk func(dir string) error
	walk = func(dir string) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		fis, err := afero.ReadDir(b, dir)
		if err != nil {
			if dir == "/" {
				return err
			}
			lg.add("skipped folder %s: %v", dir, err)
			return nil
		}
		for _, fi := range fis {
			p := path.Join(dir, fi.Name())
			if excluded(exclude, fi.Name()) || p == quarantinePath {
				continue // infected uploads never go into a backup
			}
			if fi.IsDir() {
				m.Entries = append(m.Entries, ManifestEntry{Source: id, Path: p, Dir: true, MTime: fi.ModTime().Unix()})
				if err := walk(p); err != nil {
					return err
				}
				continue
			}
			if !fi.Mode().IsRegular() {
				continue
			}
			full := p
			if err := add(id, p, fi.Size(), fi.ModTime(), func() (io.ReadCloser, error) { return b.Open(full) }); err != nil {
				return err
			}
		}
		return nil
	}
	return walk("/")
}

func targetLabel(c TargetConfig) string {
	if c.Type == TypeLocal {
		return c.Path
	}
	return c.Username + "@" + c.Host + ":" + rootPath(c.Path)
}

func human(n int64) string {
	const unit = 1024
	if n < unit {
		return fmt.Sprintf("%d B", n)
	}
	div, exp := int64(unit), 0
	for x := n / unit; x >= unit; x /= unit {
		div *= unit
		exp++
	}
	return fmt.Sprintf("%.1f %cB", float64(n)/float64(div), "KMGTPE"[exp])
}

// TestResult is the outcome of a target connection test.
type TestResult struct {
	OK          bool   `json:"ok"`
	Error       string `json:"error,omitempty"`
	HostKey     string `json:"hostKey,omitempty"`     // fingerprint the server presented (sftp/scp)
	HostKeyNew  bool   `json:"hostKeyNew,omitempty"`  // not yet pinned
	HostKeyDiff bool   `json:"hostKeyDiff,omitempty"` // differs from the pinned key
	Sets        int    `json:"sets"`
}

// TestTarget connects, writes, lists and removes a small file.
func TestTarget(ctx context.Context, c TargetConfig) TestResult {
	if err := c.Validate(); err != nil {
		return TestResult{Error: err.Error()}
	}
	var seen string
	t, err := Dial(ctx, c, true, &seen)
	res := TestResult{HostKey: seen}
	if seen != "" {
		res.HostKeyNew = c.HostKey == ""
		res.HostKeyDiff = c.HostKey != "" && c.HostKey != seen
	}
	if err != nil {
		res.Error = err.Error()
		return res
	}
	defer t.Close()
	if err := t.MkdirAll(ctx, ""); err != nil {
		res.Error = "create folder: " + err.Error()
		return res
	}
	probe := ".portwell-write-test"
	body := strings.NewReader("portwell")
	if err := t.Put(ctx, probe, body, int64(body.Len())); err != nil {
		res.Error = "write test file: " + err.Error()
		return res
	}
	sets, _, err := ListSets(ctx, t)
	if err != nil {
		res.Error = err.Error()
		return res
	}
	_ = t.RemoveAll(ctx, probe)
	res.Sets = len(sets)
	res.OK = true
	return res
}
