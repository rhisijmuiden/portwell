package backup

import (
	"archive/tar"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/klauspost/compress/zstd"
	"github.com/spf13/afero"

	"github.com/rhisijmuiden/portwell/internal/store"
)

// RestoreStorage maps a backed-up storage backend to where it is restored.
type RestoreStorage struct {
	Source string `json:"source"` // backend id in the backup
	Dest   string `json:"dest"`   // backend id to restore into (default: the same)
}

// RestoreRequest says what to restore and where.
type RestoreRequest struct {
	JobID      string           `json:"jobId,omitempty"`
	Target     *TargetConfig    `json:"target,omitempty"` // instead of a job: any target
	Passphrase string           `json:"passphrase,omitempty"`
	SetID      string           `json:"setId"`
	System     bool             `json:"system"`
	Storage    []RestoreStorage `json:"storage"`
	Prefix     string           `json:"prefix,omitempty"`    // only paths under this folder
	Subfolder  string           `json:"subfolder,omitempty"` // restore into this folder instead of the original place
	Overwrite  bool             `json:"overwrite"`
	Restart    bool             `json:"restart"` // restart Portwell after a system restore
}

// SetSummary describes the contents of a set.
type SetSummary struct {
	Info    *Info           `json:"info"`
	Sources []SourceSummary `json:"sources"`
	Chain   []string        `json:"chain"` // sets needed to restore it
}

// SourceSummary counts the files of one source.
type SourceSummary struct {
	SourceInfo
	Files int64 `json:"files"`
	Bytes int64 `json:"bytes"`
}

// ResolveTarget returns the target (and passphrase) of a job, or the ad-hoc target.
func (s *Service) ResolveTarget(ctx context.Context, jobID string, t *TargetConfig, passphrase string) (TargetConfig, string, string, error) {
	if jobID != "" {
		j, err := s.o.Store.GetBackupJob(ctx, jobID)
		if err != nil {
			return TargetConfig{}, "", "", err
		}
		c, err := s.DecodeJob(j)
		if err != nil {
			return TargetConfig{}, "", "", err
		}
		if passphrase == "" {
			passphrase = c.Passphrase
		}
		return c.Target, passphrase, j.Name, nil
	}
	if t == nil {
		return TargetConfig{}, "", "", errors.New("choose a backup job or enter a backup target")
	}
	if err := t.Validate(); err != nil {
		return TargetConfig{}, "", "", err
	}
	return *t, passphrase, "", nil
}

// List returns the sets on a target.
func (s *Service) List(ctx context.Context, c TargetConfig) ([]*Info, error) {
	t, err := Dial(ctx, c, false, nil)
	if err != nil {
		return nil, err
	}
	defer t.Close()
	sets, _, err := ListSets(ctx, t)
	if sets == nil {
		sets = []*Info{}
	}
	return sets, err
}

// Summary reads a set's manifest.
func (s *Service) Summary(ctx context.Context, c TargetConfig, passphrase, setID string) (*SetSummary, error) {
	t, err := Dial(ctx, c, false, nil)
	if err != nil {
		return nil, err
	}
	defer t.Close()
	info, err := readInfo(ctx, t, setID)
	if err != nil {
		return nil, fmt.Errorf("backup %s: %w", setID, err)
	}
	m, err := readManifest(ctx, t, info, passphrase)
	if err != nil {
		return nil, err
	}
	sum := &SetSummary{Info: info}
	chain := map[string]bool{}
	for _, src := range info.Sources {
		ss := SourceSummary{SourceInfo: src}
		key := src.ID
		if src.Type == "system" {
			key = "system"
		}
		for _, e := range m.Entries {
			if e.Source == key && !e.Dir {
				ss.Files++
				ss.Bytes += e.Size
				chain[e.In] = true
			}
		}
		sum.Sources = append(sum.Sources, ss)
	}
	for id := range chain {
		sum.Chain = append(sum.Chain, id)
	}
	sort.Strings(sum.Chain)
	return sum, nil
}

// DeleteSet removes a set and every incremental that builds on it.
func (s *Service) DeleteSet(ctx context.Context, c TargetConfig, setID string) ([]string, error) {
	t, err := Dial(ctx, c, false, nil)
	if err != nil {
		return nil, err
	}
	defer t.Close()
	sets, _, err := ListSets(ctx, t)
	if err != nil {
		return nil, err
	}
	var target *Info
	for _, si := range sets {
		if si.ID == setID {
			target = si
		}
	}
	if target == nil {
		return nil, store.ErrNotFound
	}
	// Everything newer in the same chain depends on this set.
	removed := []string{}
	for _, si := range sets {
		if si.ID == setID || (si.Base == target.Base && si.ID > setID) || (target.Kind == "full" && si.Base == setID) {
			if err := t.RemoveAll(ctx, si.ID); err != nil {
				return removed, err
			}
			removed = append(removed, si.ID)
		}
	}
	return removed, nil
}

// StartRestore begins a restore in the background and returns the run id.
func (s *Service) StartRestore(ctx context.Context, req RestoreRequest) (string, error) {
	tc, pass, jobName, err := s.ResolveTarget(ctx, req.JobID, req.Target, req.Passphrase)
	if err != nil {
		return "", err
	}
	if !req.System && len(req.Storage) == 0 {
		return "", errors.New("choose what to restore")
	}
	if req.SetID == "" {
		return "", errors.New("choose a backup")
	}
	if !s.op.TryLock() {
		return "", ErrBusy
	}
	run := &store.BackupRun{JobID: req.JobID, JobName: jobName, Kind: "restore", Status: "running", SetID: req.SetID}
	if err := s.o.Store.CreateBackupRun(ctx, run); err != nil {
		s.op.Unlock()
		return "", err
	}
	s.pmu.Lock()
	s.current = &Progress{RunID: run.ID, JobID: req.JobID, JobName: jobName, Kind: "restore", Phase: "connecting", StartedAt: run.StartedAt}
	s.pmu.Unlock()
	go func() {
		defer s.finish()
		rctx, cancel := context.WithTimeout(context.Background(), 48*time.Hour)
		defer cancel()
		lg := &runLog{}
		restartAfter, err := s.restore(rctx, tc, pass, req, run, lg)
		run.Status = "ok"
		if err != nil {
			run.Status, run.Error = "failed", err.Error()
			lg.add("ERROR: %v", err)
			s.o.Log.Error("restore failed", "set", req.SetID, "err", err)
		}
		run.Log = lg.String()
		_ = s.o.Store.FinishBackupRun(context.Background(), run)
		if err == nil && restartAfter && s.o.Restart != nil {
			s.o.Log.Warn("system restored from backup: restarting to activate it", "set", req.SetID)
			time.Sleep(2 * time.Second)
			s.o.Restart()
		}
	}()
	return run.ID, nil
}

const pendingDir = "restore-pending"
const pendingMarker = ".portwell-restore.json"

type pendingInfo struct {
	Set       string    `json:"set"`
	Database  string    `json:"database"`
	CreatedAt time.Time `json:"createdAt"`
}

func (s *Service) restore(ctx context.Context, tc TargetConfig, pass string, req RestoreRequest, run *store.BackupRun, lg *runLog) (bool, error) {
	lg.add("connecting to %s target %s", tc.Type, targetLabel(tc))
	t, err := Dial(ctx, tc, false, nil)
	if err != nil {
		return false, err
	}
	defer t.Close()
	info, err := readInfo(ctx, t, req.SetID)
	if err != nil {
		return false, fmt.Errorf("backup %s: %w", req.SetID, err)
	}
	m, err := readManifest(ctx, t, info, pass)
	if err != nil {
		return false, err
	}
	dest := map[string]string{}
	for _, rs := range req.Storage {
		d := rs.Dest
		if d == "" {
			d = rs.Source
		}
		dest[rs.Source] = d
	}
	prefix := strings.TrimRight(path.Clean("/"+strings.TrimSpace(req.Prefix)), "/")
	sub := strings.TrimRight(path.Clean("/"+strings.TrimSpace(req.Subfolder)), "/")
	wanted := map[string]ManifestEntry{}
	bySet := map[string]int{}
	var dirs []ManifestEntry
	for _, e := range m.Entries {
		if e.Source == "system" {
			if !req.System {
				continue
			}
		} else {
			if _, ok := dest[e.Source]; !ok {
				continue
			}
			if prefix != "" && e.Path != prefix && !strings.HasPrefix(e.Path, prefix+"/") {
				continue
			}
		}
		if e.Dir {
			dirs = append(dirs, e)
			continue
		}
		wanted[tarName(e.Source, e.Path)] = e
		bySet[e.In]++
	}
	if len(wanted) == 0 && len(dirs) == 0 {
		return false, errors.New("the backup holds nothing that matches the selection")
	}
	lg.add("restoring %d files from %s", len(wanted), req.SetID)

	// Destination file systems.
	fss := map[string]afero.Fs{}
	for src, d := range dest {
		b, err := s.o.VFS.Backend(ctx, d)
		if err != nil {
			return false, fmt.Errorf("restore destination: %w", err)
		}
		fss[src] = b
	}
	pending := filepath.Join(s.o.DataDir, pendingDir)
	if req.System {
		os.RemoveAll(pending)
		if err := os.MkdirAll(pending, 0o700); err != nil {
			return false, err
		}
	}
	destPath := func(p string) string {
		if sub == "" {
			return p
		}
		return sub + p
	}
	for _, d := range dirs {
		_ = fss[d.Source].MkdirAll(destPath(d.Path), 0o755)
	}

	s.update(func(p *Progress) { p.Phase = "restoring" })
	ids := make([]string, 0, len(bySet))
	for id := range bySet {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	var skipped int64
	for _, id := range ids {
		si := info
		if id != info.ID {
			if si, err = readInfo(ctx, t, id); err != nil {
				return false, fmt.Errorf("backup %s needs %s, which is missing on the target: %w", req.SetID, id, err)
			}
		}
		lg.add("reading %s", id)
		suffix := ""
		if si.Encrypted {
			suffix = ageSuffix
		}
		pr := &partReader{ctx: ctx, t: t, dir: id, suffix: suffix, parts: si.Parts}
		r, err := decrypter(pr, pass, si.Encrypted)
		if err != nil {
			pr.Close()
			return false, err
		}
		zr, err := zstd.NewReader(r)
		if err != nil {
			pr.Close()
			return false, err
		}
		tr := tar.NewReader(zr)
		for {
			hdr, err := tr.Next()
			if errors.Is(err, io.EOF) {
				break
			}
			if err != nil {
				zr.Close()
				pr.Close()
				return false, fmt.Errorf("read %s: %w", id, err)
			}
			e, ok := wanted[hdr.Name]
			if !ok || e.In != id {
				continue
			}
			if e.Source == "system" {
				if err := writePending(pending, e.Path, tr); err != nil {
					zr.Close()
					pr.Close()
					return false, err
				}
			} else {
				fsys := fss[e.Source]
				dp := destPath(e.Path)
				if !req.Overwrite {
					if _, err := fsys.Stat(dp); err == nil {
						skipped++
						continue
					}
				}
				if err := writeFs(fsys, dp, tr, time.Unix(e.MTime, 0)); err != nil {
					lg.add("could not restore %s: %v", dp, err)
					continue
				}
			}
			run.Files++
			run.Bytes += e.Size
			s.update(func(p *Progress) { p.Files++; p.Bytes += e.Size; p.Current = e.Path })
		}
		zr.Close()
		pr.Close()
	}
	if skipped > 0 {
		lg.add("skipped %d files that already exist (overwrite is off)", skipped)
	}
	lg.add("restored %d files (%s)", run.Files, human(run.Bytes))
	if req.System {
		b, _ := json.Marshal(pendingInfo{Set: req.SetID, Database: info.Database, CreatedAt: time.Now().UTC()})
		if err := os.WriteFile(filepath.Join(pending, pendingMarker), b, 0o600); err != nil {
			return false, err
		}
		lg.add("the system part is staged and is activated when Portwell restarts")
		return req.Restart, nil
	}
	return false, nil
}

func writePending(root, rel string, r io.Reader) error {
	rel = path.Clean("/" + rel)[1:]
	if rel == "" || strings.HasPrefix(rel, "..") {
		return fmt.Errorf("bad path %q in backup", rel)
	}
	full := filepath.Join(root, filepath.FromSlash(rel))
	if err := os.MkdirAll(filepath.Dir(full), 0o700); err != nil {
		return err
	}
	f, err := os.OpenFile(full, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
	if err != nil {
		return err
	}
	if _, err := io.Copy(f, r); err != nil {
		f.Close()
		return err
	}
	return f.Close()
}

func writeFs(fsys afero.Fs, p string, r io.Reader, mtime time.Time) error {
	if err := fsys.MkdirAll(path.Dir(p), 0o755); err != nil {
		return err
	}
	f, err := fsys.OpenFile(p, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o644)
	if err != nil {
		return err
	}
	if _, err := io.Copy(f, r); err != nil {
		f.Close()
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	_ = fsys.Chtimes(p, mtime, mtime)
	return nil
}

// ApplyPendingRestore activates a staged system restore. It runs at start-up
// before the database is opened. The files it replaces are moved to
// <dataDir>/pre-restore-<time> so the previous state can be recovered.
func ApplyPendingRestore(dataDir, configPath, dbPath, dsn string, log *slog.Logger) error {
	pending := filepath.Join(dataDir, pendingDir)
	raw, err := os.ReadFile(filepath.Join(pending, pendingMarker))
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	var pi pendingInfo
	_ = json.Unmarshal(raw, &pi)
	keep := filepath.Join(dataDir, "pre-restore-"+time.Now().UTC().Format("20060102T150405Z"))
	log.Warn("activating a restore from backup", "set", pi.Set, "previousFilesMovedTo", keep)
	if err := os.MkdirAll(keep, 0o700); err != nil {
		return err
	}
	moveAside := func(p string) {
		if _, err := os.Stat(p); err != nil {
			return
		}
		rel, err := filepath.Rel(dataDir, p)
		if err != nil || strings.HasPrefix(rel, "..") {
			rel = filepath.Base(p)
		}
		dst := filepath.Join(keep, rel)
		os.MkdirAll(filepath.Dir(dst), 0o700)
		if err := os.Rename(p, dst); err != nil {
			log.Warn("could not move aside", "file", p, "err", err)
		}
	}
	var pgDump string
	err = filepath.WalkDir(pending, func(p string, d os.DirEntry, err error) error {
		if err != nil || d.IsDir() || d.Name() == pendingMarker {
			return err
		}
		rel, _ := filepath.Rel(pending, p)
		rel = filepath.ToSlash(rel)
		var dst string
		switch {
		case rel == "portwell.db":
			dst = dbPath
			moveAside(dbPath + "-wal")
			moveAside(dbPath + "-shm")
		case rel == "portwell.pgdump.sql":
			dst = filepath.Join(dataDir, "portwell-restore.pgdump.sql")
			pgDump = dst
		case strings.HasPrefix(rel, "config/"):
			if configPath == "" {
				return nil
			}
			// The restored config is placed next to the current one, not over
			// it: paths and ports may differ on this machine.
			dst = configPath + ".restored"
		default:
			dst = filepath.Join(dataDir, filepath.FromSlash(rel))
		}
		moveAside(dst)
		if err := os.MkdirAll(filepath.Dir(dst), 0o700); err == nil {
			if err = os.Rename(p, dst); err == nil {
				return nil
			}
		}
		if strings.HasPrefix(rel, "config/") {
			// The config folder can be read-only (systemd ProtectSystem).
			alt := filepath.Join(dataDir, filepath.Base(configPath)+".restored")
			log.Warn("restored config placed in the data folder", "file", alt)
			return os.Rename(p, alt)
		}
		return os.Rename(p, dst)
	})
	if err != nil {
		return fmt.Errorf("activate restore: %w", err)
	}
	os.RemoveAll(pending)
	if pgDump != "" {
		bin, err := exec.LookPath("psql")
		if err != nil {
			log.Error("PostgreSQL restore needs psql: load the dump manually", "file", pgDump)
			return nil
		}
		out, err := exec.Command(bin, "--single-transaction", "-v", "ON_ERROR_STOP=1", "--quiet", "-f", pgDump, dsn).CombinedOutput()
		if err != nil {
			return fmt.Errorf("restore PostgreSQL dump %s: %v: %s", pgDump, err, strings.TrimSpace(string(out)))
		}
		os.Rename(pgDump, filepath.Join(keep, filepath.Base(pgDump)))
	}
	log.Info("restore activated", "set", pi.Set)
	return nil
}
