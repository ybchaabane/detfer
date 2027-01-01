package worker

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/ybchaabane/detfer/internal/protocol"
	"github.com/ybchaabane/detfer/internal/store"
)

func TestRealLocalPermissionFailureAndRecovery(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root bypasses directory permissions")
	}
	if _, err := exec.LookPath("rsync"); err != nil {
		t.Skip("rsync unavailable")
	}
	root := t.TempDir()
	source := filepath.Join(root, "source")
	blocked := filepath.Join(root, "blocked")
	destination := filepath.Join(blocked, "result")
	if err := os.WriteFile(source, []byte("payload"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(blocked, 0500); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(blocked, 0700) })
	jobs := store.New(t.TempDir())
	id, err := store.NewID("executor")
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	if err := jobs.Create(store.Job{ID: id, State: store.Submitted, Spec: protocol.TransferSpec{Engine: "rsync", Local: true, Source: source, Destination: destination, SourceRoot: root, SourcePath: "source", DestinationRoot: root, DestinationPath: "blocked/result"}, CreatedAt: now, UpdatedAt: now}); err != nil {
		t.Fatal(err)
	}
	service := Service{Store: jobs}
	if err := service.Run(context.Background(), id); err != nil {
		t.Fatal(err)
	}
	job, err := jobs.Get(id)
	if err != nil || job.State != store.Failed {
		t.Fatalf("failed job = %+v, err=%v", job, err)
	}
	if _, err := os.Lstat(destination); !os.IsNotExist(err) {
		t.Fatalf("destination created: %v", err)
	}
	if err := os.Chmod(blocked, 0700); err != nil {
		t.Fatal(err)
	}
	if _, err := jobs.Update(id, func(j *store.Job) error { j.State = store.Submitted; return nil }); err != nil {
		t.Fatal(err)
	}
	if err := service.Run(context.Background(), id); err != nil {
		t.Fatal(err)
	}
	job, err = jobs.Get(id)
	if err != nil || job.State != store.Completed {
		t.Fatalf("retried job = %+v, err=%v", job, err)
	}
	data, err := os.ReadFile(destination)
	if err != nil || string(data) != "payload" {
		t.Fatalf("copied data=%q, err=%v", data, err)
	}
}

func TestFilesystemFailuresPreservePartialAndCanRetry(t *testing.T) {
	for _, diagnostic := range []string{"Permission denied", "Disk quota exceeded", "No space left on device"} {
		t.Run(diagnostic, func(t *testing.T) {
			bin := t.TempDir()
			script := "#!/bin/sh\n" +
				"for destination; do :; done\n" +
				"if [ \"$DETFER_TEST_FAULT\" = fail ]; then\n" +
				"  printf partial > \"$destination\"\n" +
				"  printf '%s\\n' \"$DETFER_TEST_DIAGNOSTIC\" >&2\n" +
				"  exit 23\n" +
				"fi\n" +
				"printf complete > \"$destination\"\n"
			if err := os.WriteFile(filepath.Join(bin, "rsync"), []byte(script), 0700); err != nil {
				t.Fatal(err)
			}
			t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
			t.Setenv("DETFER_TEST_FAULT", "fail")
			t.Setenv("DETFER_TEST_DIAGNOSTIC", diagnostic)
			jobs := store.New(t.TempDir())
			id, err := store.NewID("executor")
			if err != nil {
				t.Fatal(err)
			}
			destRoot := t.TempDir()
			destination := filepath.Join(destRoot, "copy")
			now := time.Now()
			job := store.Job{ID: id, State: store.Submitted, Spec: protocol.TransferSpec{Engine: "rsync", Local: true, Source: "/source", Destination: destination, SourceRoot: "/", SourcePath: "source", DestinationRoot: destRoot, DestinationPath: "copy"}, CreatedAt: now, UpdatedAt: now}
			if err := jobs.Create(job); err != nil {
				t.Fatal(err)
			}
			service := Service{Store: jobs}
			if err := service.Run(context.Background(), id); err != nil {
				t.Fatal(err)
			}
			failed, err := jobs.Get(id)
			if err != nil || failed.State != store.Failed || failed.ExitCode == nil || *failed.ExitCode != 23 {
				t.Fatalf("failed job = %+v, err = %v", failed, err)
			}
			if data, err := os.ReadFile(destination); err != nil || string(data) != "partial" {
				t.Fatalf("partial destination = %q, err = %v", data, err)
			}
			stderr, _, err := jobs.ReadLog(id, "stderr", 0, 4096)
			if err != nil || !strings.Contains(string(stderr), diagnostic) {
				t.Fatalf("stderr = %q, err = %v", stderr, err)
			}
			t.Setenv("DETFER_TEST_FAULT", "")
			if _, err := jobs.Update(id, func(j *store.Job) error { j.State = store.Submitted; return nil }); err != nil {
				t.Fatal(err)
			}
			if err := service.Run(context.Background(), id); err != nil {
				t.Fatal(err)
			}
			completed, err := jobs.Get(id)
			if err != nil || completed.State != store.Completed {
				t.Fatalf("retried job = %+v, err = %v", completed, err)
			}
			if data, err := os.ReadFile(destination); err != nil || string(data) != "complete" {
				t.Fatalf("retried destination = %q, err = %v", data, err)
			}
		})
	}
}
