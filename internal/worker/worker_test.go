package worker

import (
	"context"
	"os"
	"path/filepath"
	"route-xfer/internal/model"
	"route-xfer/internal/protocol"
	"route-xfer/internal/store"
	"testing"
	"time"
)

func TestWorkerMissingJob(t *testing.T) {
	if err := (Service{Store: store.New(t.TempDir())}).Run(context.Background(), "gamma:missing"); err == nil {
		t.Fatal("expected missing job")
	}
}
func TestTransitionPersistsState(t *testing.T) {
	s := store.New(t.TempDir())
	id, _ := store.NewID("gamma")
	j := store.Job{ID: id, State: store.Submitted, Route: model.Route{}, Spec: protocol.TransferSpec{}, CreatedAt: time.Now(), UpdatedAt: time.Now()}
	if err := s.Create(j); err != nil {
		t.Fatal(err)
	}
	svc := Service{Store: s}
	if err := svc.transition(j, store.Authenticating, "test"); err != nil {
		t.Fatal(err)
	}
	got, _ := s.Get(id)
	if got.State != store.Authenticating {
		t.Fatalf("state=%s", got.State)
	}
}

func TestRunPersistsCompletionAndLogs(t *testing.T) {
	bin := t.TempDir()
	script := filepath.Join(bin, "rsync")
	if err := os.WriteFile(script, []byte("#!/bin/sh\necho transfer-output\nexit 0\n"), 0700); err != nil {
		t.Fatal(err)
	}
	oldPath := os.Getenv("PATH")
	defer os.Setenv("PATH", oldPath)
	os.Setenv("PATH", bin+string(os.PathListSeparator)+oldPath)
	s := store.New(t.TempDir())
	id, _ := store.NewID("gamma")
	now := time.Now()
	job := store.Job{ID: id, State: store.Submitted, Spec: protocol.TransferSpec{Engine: "rsync", Source: "alpha:/source", Destination: "/destination", ManagedConfig: "/home/u/config"}, CreatedAt: now, UpdatedAt: now}
	if err := s.Create(job); err != nil {
		t.Fatal(err)
	}
	if err := (&Service{Store: s}).Run(context.Background(), id); err != nil {
		t.Fatal(err)
	}
	got, err := s.Get(id)
	if err != nil || got.State != store.Completed {
		t.Fatalf("job=%+v err=%v", got, err)
	}
	data, _, err := s.ReadLog(id, "stdout", 0, 1024)
	if err != nil || string(data) != "transfer-output\n" {
		t.Fatalf("log=%q err=%v", data, err)
	}
}

func TestRunDistinguishesAuthenticationFromTransportFailure(t *testing.T) {
	for _, tc := range []struct {
		name, stderr string
		want         store.State
	}{
		{"transport dropped", "rsync: connection unexpectedly closed\n", store.Failed},
		{"authentication denied", "Permission denied (publickey).\n", store.AuthRequired},
	} {
		t.Run(tc.name, func(t *testing.T) {
			bin := t.TempDir()
			script := filepath.Join(bin, "rsync")
			if err := os.WriteFile(script, []byte("#!/bin/sh\nprintf '%s\\n' '"+tc.stderr[:len(tc.stderr)-1]+"' >&2\nexit 255\n"), 0700); err != nil {
				t.Fatal(err)
			}
			t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
			jobs := store.New(t.TempDir())
			id, err := store.NewID("gamma")
			if err != nil {
				t.Fatal(err)
			}
			now := time.Now()
			job := store.Job{ID: id, State: store.Submitted, Spec: protocol.TransferSpec{Engine: "rsync", Source: "alpha:/source", Destination: "/destination", ManagedConfig: "/home/u/config"}, CreatedAt: now, UpdatedAt: now}
			if err := jobs.Create(job); err != nil {
				t.Fatal(err)
			}
			if err := (&Service{Store: jobs}).Run(context.Background(), id); err != nil {
				t.Fatal(err)
			}
			got, err := jobs.Get(id)
			if err != nil || got.State != tc.want {
				t.Fatalf("state = %s, want %s; err = %v", got.State, tc.want, err)
			}
		})
	}
}

func TestResolvePathsExpandsExecutorEnvironment(t *testing.T) {
	t.Setenv("PROJECT", "/project/example")
	source, destination, err := ResolvePaths(protocol.TransferSpec{
		Source:          "alpha:$PROJECT/source",
		Destination:     "$WORK/result",
		SourceRoot:      "$PROJECT",
		SourcePath:      "source",
		DestinationRoot: "${WORK}",
		DestinationPath: "result",
	})
	if err == nil {
		t.Fatal("expected missing WORK error")
	}
	if source != "" || destination != "" {
		t.Fatalf("failed resolution returned paths %q and %q", source, destination)
	}

	t.Setenv("WORK", "/work/example")
	source, destination, err = ResolvePaths(protocol.TransferSpec{
		Source:          "alpha:$PROJECT/source",
		Destination:     "$WORK/result",
		SourceRoot:      "$PROJECT",
		SourcePath:      "source",
		DestinationRoot: "${WORK}",
		DestinationPath: "result",
	})
	if err != nil {
		t.Fatal(err)
	}
	if source != "alpha:/project/example/source" || destination != "/work/example/result" {
		t.Fatalf("resolved paths = %q and %q", source, destination)
	}
}

func TestProgressWriterHandlesCarriageReturnChunks(t *testing.T) {
	s := store.New(t.TempDir())
	id, _ := store.NewID("gamma")
	now := time.Now()
	if err := s.Create(store.Job{ID: id, State: store.Running, CreatedAt: now, UpdatedAt: now}); err != nil {
		t.Fatal(err)
	}
	w := &progressWriter{store: s, id: id}
	if _, err := w.Write([]byte("\r 1,024 25%   1MB/s")); err != nil {
		t.Fatal(err)
	}
	if _, err := w.Write([]byte("\r 2,048 50%   1MB/s\n")); err != nil {
		t.Fatal(err)
	}
	if err := w.Flush(); err != nil {
		t.Fatal(err)
	}
	job, err := s.Get(id)
	if err != nil || job.Progress == nil {
		t.Fatalf("job=%+v err=%v", job, err)
	}
	if job.Progress.BytesTransferred != 2048 || job.Progress.Percent != 50 || job.Progress.TotalBytes != 4096 {
		t.Fatalf("progress=%+v", job.Progress)
	}
	data, _, err := s.ReadLog(id, "stdout", 0, 1024)
	if err != nil || string(data) != "\r 1,024 25%   1MB/s\r 2,048 50%   1MB/s\n" {
		t.Fatalf("log=%q err=%v", data, err)
	}
}
