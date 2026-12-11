package retention

import (
	"os"
	"path/filepath"
	"slices"
	"syscall"
	"testing"
	"time"

	"github.com/ybchaabane/detfer/internal/store"
)

func TestPlanAndApplyPreserveRecentCurrentAndActive(t *testing.T) {
	home := t.TempDir()
	now := time.Now()
	jobs := store.New(filepath.Join(home, "jobs"))
	versions := filepath.Join(home, "versions")
	current := filepath.Join(home, "bin", "route-xfer")
	for _, name := range []string{"old", "current"} {
		dir := filepath.Join(versions, name)
		if err := os.MkdirAll(dir, 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "route-xfer"), []byte("runtime"), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.Chtimes(dir, now.Add(-31*24*time.Hour), now.Add(-31*24*time.Hour)); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.MkdirAll(filepath.Dir(current), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(versions, "current", "route-xfer"), current); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		id    string
		state store.State
		age   time.Duration
	}{
		{"node:old", store.Completed, 31 * 24 * time.Hour},
		{"node:recent", store.Completed, 29 * 24 * time.Hour},
	} {
		stamp := now.Add(-tc.age)
		if err := jobs.Create(store.Job{ID: tc.id, State: tc.state, CreatedAt: stamp, UpdatedAt: stamp}); err != nil {
			t.Fatal(err)
		}
	}
	svc := Service{Jobs: jobs, Versions: versions, Current: current, Now: now}
	want := []Candidate{{Kind: "job", Name: "node:old"}, {Kind: "runtime", Name: "old"}}
	planned, err := svc.Plan()
	if err != nil || !slices.Equal(planned, want) {
		t.Fatalf("plan = %+v, want %+v; err = %v", planned, want, err)
	}
	if _, err := os.Stat(filepath.Join(jobs.Root, "node:old")); err != nil {
		t.Fatalf("preview changed job: %v", err)
	}
	removed, err := svc.Apply()
	if err != nil || !slices.Equal(removed, want) {
		t.Fatalf("removed = %+v, want %+v; err = %v", removed, want, err)
	}
	for _, path := range []string{filepath.Join(jobs.Root, "node:old"), filepath.Join(versions, "old")} {
		if _, err := os.Lstat(path); !os.IsNotExist(err) {
			t.Fatalf("expired path still exists: %s, err = %v", path, err)
		}
	}
	for _, path := range []string{filepath.Join(jobs.Root, "node:recent"), filepath.Join(versions, "current", "route-xfer"), current} {
		if _, err := os.Lstat(path); err != nil {
			t.Fatalf("protected path missing: %s, err = %v", path, err)
		}
	}
}

func TestPlanPreservesAllVersionsWhileJobNeedsCleanup(t *testing.T) {
	home := t.TempDir()
	now := time.Now()
	jobs := store.New(filepath.Join(home, "jobs"))
	stamp := now.Add(-31 * 24 * time.Hour)
	if err := jobs.Create(store.Job{ID: "node:active", State: store.Running, CreatedAt: stamp, UpdatedAt: stamp}); err != nil {
		t.Fatal(err)
	}
	if err := jobs.Create(store.Job{ID: "node:orphan", State: store.Failed, PID: syscall.Getpgrp(), CreatedAt: stamp, UpdatedAt: stamp}); err != nil {
		t.Fatal(err)
	}
	versions := filepath.Join(home, "versions")
	for _, name := range []string{"old", "current"} {
		dir := filepath.Join(versions, name)
		if err := os.MkdirAll(dir, 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "route-xfer"), nil, 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.Chtimes(dir, stamp, stamp); err != nil {
			t.Fatal(err)
		}
	}
	current := filepath.Join(home, "route-xfer")
	if err := os.Symlink(filepath.Join(versions, "current", "route-xfer"), current); err != nil {
		t.Fatal(err)
	}
	plan, err := (Service{Jobs: jobs, Versions: versions, Current: current, Now: now}).Plan()
	if err != nil || len(plan) != 0 {
		t.Fatalf("unclean jobs must block pruning: %+v, err = %v", plan, err)
	}
}

func TestPlanLeavesSymlinksAndUnreadableRecordsUntouched(t *testing.T) {
	home := t.TempDir()
	now := time.Now()
	stamp := now.Add(-31 * 24 * time.Hour)
	jobs := store.New(filepath.Join(home, "jobs"))
	if err := os.MkdirAll(jobs.Root, 0700); err != nil {
		t.Fatal(err)
	}
	outside := filepath.Join(home, "outside")
	if err := os.Mkdir(outside, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(jobs.Root, "node:link")); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(jobs.Root, "node:unknown"), 0700); err != nil {
		t.Fatal(err)
	}
	versions := filepath.Join(home, "versions")
	for _, name := range []string{"old", "current"} {
		dir := filepath.Join(versions, name)
		if err := os.MkdirAll(dir, 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "route-xfer"), nil, 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.Chtimes(dir, stamp, stamp); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Symlink(outside, filepath.Join(versions, "linked")); err != nil {
		t.Fatal(err)
	}
	current := filepath.Join(home, "route-xfer")
	if err := os.Symlink(filepath.Join(versions, "current", "route-xfer"), current); err != nil {
		t.Fatal(err)
	}
	svc := Service{Jobs: jobs, Versions: versions, Current: current, Now: now}
	plan, err := svc.Plan()
	if err != nil || len(plan) != 0 {
		t.Fatalf("unreadable record must block pruning: %+v, err = %v", plan, err)
	}
	if _, err := svc.Apply(); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{outside, filepath.Join(jobs.Root, "node:link"), filepath.Join(versions, "old"), filepath.Join(versions, "linked")} {
		if _, err := os.Lstat(path); err != nil {
			t.Fatalf("protected path missing: %s, err = %v", path, err)
		}
	}
}
