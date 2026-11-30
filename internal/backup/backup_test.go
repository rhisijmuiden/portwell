package backup

import (
	"context"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/rhisijmuiden/portwell/internal/secret"
	"github.com/rhisijmuiden/portwell/internal/store"
	"github.com/rhisijmuiden/portwell/internal/vfs"
)

type env struct {
	svc     *Service
	st      *store.Store
	files   string
	target  string
	backend string
	dataDir string
}

func setup(t *testing.T) *env {
	t.Helper()
	ctx := context.Background()
	dir := t.TempDir()
	dataDir := filepath.Join(dir, "data")
	st, err := store.Open(ctx, "sqlite", "", dataDir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	box, err := secret.Load(dataDir)
	if err != nil {
		t.Fatal(err)
	}
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	vm := vfs.NewManager(st, box, log)
	t.Cleanup(vm.Close)
	files := filepath.Join(dir, "files")
	os.MkdirAll(filepath.Join(files, "docs"), 0o755)
	write(t, filepath.Join(files, "docs", "a.txt"), "alpha")
	write(t, filepath.Join(files, "b.bin"), "bravo")
	write(t, filepath.Join(files, "skip.tmp"), "temp")
	b := &store.Backend{Name: "disk", Type: vfs.TypeLocal, Enabled: true, Config: vm.EncodeConfig(vfs.BackendConfig{Path: files})}
	if err := st.CreateBackend(ctx, b); err != nil {
		t.Fatal(err)
	}
	cfgPath := filepath.Join(dir, "portwell.yaml")
	write(t, cfgPath, "http:\n  listen: :8080\n")
	svc := New(Options{Store: st, Box: box, VFS: vm, Log: log, DataDir: dataDir, ConfigPath: cfgPath, DBDriver: "sqlite"})
	return &env{svc: svc, st: st, files: files, target: filepath.Join(dir, "remote"), backend: b.ID, dataDir: dataDir}
}

func write(t *testing.T, p, s string) {
	t.Helper()
	if err := os.WriteFile(p, []byte(s), 0o644); err != nil {
		t.Fatal(err)
	}
}

func (e *env) job(t *testing.T, pass string) string {
	t.Helper()
	j := &store.BackupJob{Name: "test", Enabled: true}
	cfg := JobConfig{Target: TargetConfig{Type: TypeLocal, Path: e.target}, System: true, Storage: []string{e.backend}, Exclude: []string{"*.tmp"}, FullEvery: 3, KeepFull: 1, Passphrase: pass}
	if err := e.svc.EncodeJob(j, cfg); err != nil {
		t.Fatal(err)
	}
	if err := e.st.CreateBackupJob(context.Background(), j); err != nil {
		t.Fatal(err)
	}
	return j.ID
}

func (e *env) wait(t *testing.T, runID string) *store.BackupRun {
	t.Helper()
	for i := 0; i < 200; i++ {
		r, err := e.st.GetBackupRun(context.Background(), runID)
		if err != nil {
			t.Fatal(err)
		}
		if r.Status != "running" {
			if r.Status != "ok" {
				t.Fatalf("run failed: %s\n%s", r.Error, r.Log)
			}
			// The service releases its lock right after the run is saved.
			for e.svc.Progress() != nil {
				time.Sleep(10 * time.Millisecond)
			}
			return r
		}
		time.Sleep(50 * time.Millisecond)
	}
	t.Fatal("run did not finish")
	return nil
}

func TestBackupIncrementalRestore(t *testing.T) {
	for _, pass := range []string{"", "correct horse battery"} {
		t.Run("encrypted="+map[bool]string{true: "yes", false: "no"}[pass != ""], func(t *testing.T) {
			ctx := context.Background()
			e := setup(t)
			id := e.job(t, pass)

			id1, err := e.svc.Start(ctx, id, "auto")
			if err != nil {
				t.Fatal(err)
			}
			r1 := e.wait(t, id1)
			if r1.Kind != "full" {
				t.Fatalf("first run is %s", r1.Kind)
			}
			time.Sleep(1100 * time.Millisecond) // new set id and mtime
			write(t, filepath.Join(e.files, "docs", "a.txt"), "alpha v2")
			write(t, filepath.Join(e.files, "c.txt"), "charlie")
			r2 := e.wait(t, must(e.svc.Start(ctx, id, "auto")))
			if r2.Kind != "incremental" {
				t.Fatalf("second run is %s\n%s", r2.Kind, r2.Log)
			}

			tc := TargetConfig{Type: TypeLocal, Path: e.target}
			sets, err := e.svc.List(ctx, tc)
			if err != nil || len(sets) != 2 {
				t.Fatalf("sets: %v %v", len(sets), err)
			}
			sum, err := e.svc.Summary(ctx, tc, pass, r2.SetID)
			if err != nil {
				t.Fatal(err)
			}
			if len(sum.Chain) != 2 {
				t.Fatalf("incremental should need both sets, got %v", sum.Chain)
			}
			if pass != "" {
				if _, err := e.svc.Summary(ctx, tc, "wrong passphrase!", r2.SetID); err == nil {
					t.Fatal("wrong passphrase accepted")
				}
			}

			// Restore storage into a subfolder.
			rr := e.wait(t, must(e.svc.StartRestore(ctx, RestoreRequest{JobID: id, SetID: r2.SetID, Storage: []RestoreStorage{{Source: e.backend}}, Subfolder: "/restored"})))
			if rr.Files != 3 {
				t.Fatalf("restored %d files\n%s", rr.Files, rr.Log)
			}
			for p, want := range map[string]string{"docs/a.txt": "alpha v2", "b.bin": "bravo", "c.txt": "charlie"} {
				got, err := os.ReadFile(filepath.Join(e.files, "restored", p))
				if err != nil || string(got) != want {
					t.Fatalf("%s = %q, %v", p, got, err)
				}
			}
			if _, err := os.Stat(filepath.Join(e.files, "restored", "skip.tmp")); err == nil {
				t.Fatal("excluded file was backed up")
			}
			// The full backup restores the old version.
			e.wait(t, must(e.svc.StartRestore(ctx, RestoreRequest{JobID: id, SetID: r1.SetID, Storage: []RestoreStorage{{Source: e.backend}}, Subfolder: "/old"})))
			if got, _ := os.ReadFile(filepath.Join(e.files, "old", "docs", "a.txt")); string(got) != "alpha" {
				t.Fatalf("old a.txt = %q", got)
			}

			// System restore is staged, then activated at start-up.
			e.wait(t, must(e.svc.StartRestore(ctx, RestoreRequest{JobID: id, SetID: r2.SetID, System: true})))
			if _, err := os.Stat(filepath.Join(e.dataDir, pendingDir, "portwell.db")); err != nil {
				t.Fatal("database not staged")
			}
			e.st.Close()
			cfgPath := e.svc.o.ConfigPath
			if err := ApplyPendingRestore(e.dataDir, cfgPath, filepath.Join(e.dataDir, "portwell.db"), "", e.svc.o.Log); err != nil {
				t.Fatal(err)
			}
			if _, err := os.Stat(cfgPath + ".restored"); err != nil {
				t.Fatal("config not restored next to the current one")
			}
			st2, err := store.Open(ctx, "sqlite", "", e.dataDir)
			if err != nil {
				t.Fatal(err)
			}
			defer st2.Close()
			if jobs, _ := st2.ListBackupJobs(ctx); len(jobs) != 1 {
				t.Fatal("restored database has no job")
			}
		})
	}
}

func TestRetentionAndFullEvery(t *testing.T) {
	ctx := context.Background()
	e := setup(t)
	id := e.job(t, "")
	kinds := ""
	for i := 0; i < 6; i++ {
		r := e.wait(t, must(e.svc.Start(ctx, id, "auto")))
		kinds += r.Kind[:1]
		time.Sleep(1100 * time.Millisecond)
	}
	// FullEvery 3: full + 3 incrementals, then a new full.
	if kinds != "fiiifi" {
		t.Fatalf("kinds %s", kinds)
	}
	sets, _ := e.svc.List(ctx, TargetConfig{Type: TypeLocal, Path: e.target})
	// KeepFull 1: only the newest chain (full + 1 incremental) remains.
	if len(sets) != 2 {
		t.Fatalf("%d sets after retention", len(sets))
	}
}

func TestSchedule(t *testing.T) {
	base := time.Date(2026, 11, 30, 10, 30, 0, 0, time.Local) // a Monday
	n := Schedule{Mode: ScheduleDaily, Time: "02:00"}.Next(base)
	if n == nil || n.Day() != 1 || n.Hour() != 2 {
		t.Fatalf("daily: %v", n)
	}
	n = Schedule{Mode: ScheduleWeekly, Time: "23:00", Weekdays: []int{0}}.Next(base)
	if n == nil || n.Weekday() != time.Sunday {
		t.Fatalf("weekly: %v", n)
	}
	n = Schedule{Mode: ScheduleHourly, Every: 4}.Next(base)
	if n == nil || n.Hour() != 14 || n.Minute() != 0 {
		t.Fatalf("hourly: %v", n)
	}
	if (Schedule{Mode: ScheduleManual}).Next(base) != nil {
		t.Fatal("manual has a next run")
	}
}

func must(id string, err error) string {
	if err != nil {
		panic(err)
	}
	return id
}

func init() { ScryptWorkFactor = 10 }
