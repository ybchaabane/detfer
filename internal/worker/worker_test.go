package worker

import (
	"context"
	"github.com/ybchaabane/detfer/internal/model"
	"github.com/ybchaabane/detfer/internal/protocol"
	"github.com/ybchaabane/detfer/internal/store"
	"os"
	"os/exec"
	"path/filepath"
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
	installFakeSSH(t, bin, "/source")
	oldPath := os.Getenv("PATH")
	defer os.Setenv("PATH", oldPath)
	os.Setenv("PATH", bin+string(os.PathListSeparator)+oldPath)
	s := store.New(t.TempDir())
	id, _ := store.NewID("gamma")
	now := time.Now()
	job := store.Job{ID: id, State: store.Submitted, Spec: fakePullSpec(), CreatedAt: now, UpdatedAt: now}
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

func TestRunLocalCopyAndVerification(t *testing.T) {
	if _, err := exec.LookPath("rsync"); err != nil {
		t.Skip("rsync is unavailable")
	}
	root := t.TempDir()
	source := filepath.Join(root, "source")
	destination := filepath.Join(root, "copy")
	if err := os.MkdirAll(filepath.Join(source, "empty"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(source, "file"), []byte("payload"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("file", filepath.Join(source, "link")); err != nil {
		t.Fatal(err)
	}
	jobs := store.New(t.TempDir())
	id, err := store.NewID("gamma")
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	job := store.Job{ID: id, State: store.Submitted, Spec: protocol.TransferSpec{Engine: "rsync", Local: true, Verify: true, Source: source, Destination: destination, SourceRoot: root, SourcePath: "source", DestinationRoot: root, DestinationPath: "copy"}, CreatedAt: now, UpdatedAt: now}
	if err := jobs.Create(job); err != nil {
		t.Fatal(err)
	}
	if err := (&Service{Store: jobs}).Run(context.Background(), id); err != nil {
		t.Fatal(err)
	}
	got, err := jobs.Get(id)
	if err != nil || got.State != store.Completed || got.Verification == nil || got.Verification.Files != 1 || got.Verification.Directories != 2 || got.Verification.Symlinks != 1 {
		t.Fatalf("job = %+v, err = %v", got, err)
	}
	if got.SSHPID != 0 || got.VerifyDir != "" {
		t.Fatalf("local copy opened an SSH verification session: %+v", got)
	}
}

func TestRunWaitsForSecondHopAuthentication(t *testing.T) {
	bin := t.TempDir()
	script := filepath.Join(bin, "rsync")
	body := "#!/bin/sh\n" +
		"sleep 0.2\n" +
		"printf 'Authenticated to alpha ([127.0.0.1]:22).\\n' >&2\n" +
		"sleep 0.4\n" +
		"printf 'transfer-output\\n'\n"
	if err := os.WriteFile(script, []byte(body), 0700); err != nil {
		t.Fatal(err)
	}
	installFakeSSH(t, bin, "/source")
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	jobs := store.New(t.TempDir())
	id, err := store.NewID("gamma")
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	job := store.Job{ID: id, State: store.Submitted, Spec: fakePullSpec(), CreatedAt: now, UpdatedAt: now}
	if err := jobs.Create(job); err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() { done <- (&Service{Store: jobs}).Run(context.Background(), id) }()
	deadline := time.Now().Add(2 * time.Second)
	var sawAuth, sawRunning bool
	for time.Now().Before(deadline) {
		got, err := jobs.Get(id)
		if err != nil {
			t.Fatal(err)
		}
		if got.State == store.Authenticating {
			sawAuth = true
		}
		if got.State == store.Running {
			if !sawAuth {
				t.Fatal("job became RUNNING before AUTHENTICATING")
			}
			sawRunning = true
			break
		}
		if got.State == store.Completed || got.State == store.Failed {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	if !sawRunning {
		got, _ := jobs.Get(id)
		t.Fatalf("job never reached RUNNING: %+v", got)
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
			installFakeSSH(t, bin, "/source")
			t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
			jobs := store.New(t.TempDir())
			id, err := store.NewID("gamma")
			if err != nil {
				t.Fatal(err)
			}
			now := time.Now()
			job := store.Job{ID: id, State: store.Submitted, Spec: fakePullSpec(), CreatedAt: now, UpdatedAt: now}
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

func TestRecheckSourceRejectsAChangedRemotePath(t *testing.T) {
	bin := t.TempDir()
	script := filepath.Join(bin, "ssh")
	if err := os.WriteFile(script, []byte("#!/bin/sh\nprintf '/data/swapped\\n'\n"), 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	spec := protocol.TransferSpec{Source: "alpha:/data/original", Destination: "/project/copy", ManagedConfig: "/home/u/config", SourceRoot: "/data", SourcePath: "original", DestinationRoot: "/project", DestinationPath: "copy"}
	if err := recheckSource(context.Background(), spec, "alpha:/data/original"); err == nil {
		t.Fatal("expected a changed source path to fail the recheck")
	}
}

func TestRecheckPushRejectsAChangedDestination(t *testing.T) {
	root := t.TempDir()
	source := filepath.Join(root, "payload")
	if err := os.WriteFile(source, []byte("payload"), 0600); err != nil {
		t.Fatal(err)
	}
	bin := t.TempDir()
	script := filepath.Join(bin, "ssh")
	if err := os.WriteFile(script, []byte("#!/bin/sh\nprintf '/project/swapped\\n'\n"), 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	spec := protocol.TransferSpec{Push: true, Source: source, Destination: "gamma:/project/copied", ManagedConfig: "/home/u/config", SourceRoot: root, SourcePath: "payload", DestinationRoot: "/project", DestinationPath: "copied"}
	if err := recheckTransfer(context.Background(), spec, source, "gamma:/project/copied"); err == nil {
		t.Fatal("expected a changed push destination to fail the recheck")
	}
}

func TestRunStopsWhenTheJobIsAlreadyCancelled(t *testing.T) {
	jobs := store.New(t.TempDir())
	id, err := store.NewID("gamma")
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	job := store.Job{ID: id, State: store.Cancelled, Spec: fakePullSpec(), CreatedAt: now, UpdatedAt: now}
	if err := jobs.Create(job); err != nil {
		t.Fatal(err)
	}
	if err := (&Service{Store: jobs}).Run(context.Background(), id); err != nil {
		t.Fatal(err)
	}
	got, err := jobs.Get(id)
	if err != nil || got.State != store.Cancelled {
		t.Fatalf("job=%+v err=%v", got, err)
	}
}

func fakePullSpec() protocol.TransferSpec {
	return protocol.TransferSpec{
		Engine: "rsync", Source: "alpha:/source", Destination: "/destination", ManagedConfig: "/home/u/config",
		SourceRoot: "/source", SourcePath: "file", DestinationRoot: "/", DestinationPath: "destination",
	}
}

func installFakeSSH(t *testing.T, bin, stdout string) {
	t.Helper()
	script := filepath.Join(bin, "ssh")
	if err := os.WriteFile(script, []byte("#!/bin/sh\nprintf '%s\\n' '"+stdout+"'\n"), 0700); err != nil {
		t.Fatal(err)
	}
}

func TestResolvePathsPushKeepsRemoteDestination(t *testing.T) {
	root := t.TempDir()
	source := filepath.Join(root, "payload")
	if err := os.WriteFile(source, []byte("payload"), 0600); err != nil {
		t.Fatal(err)
	}
	gotSource, destination, err := ResolvePaths(protocol.TransferSpec{
		Push:            true,
		Source:          source,
		Destination:     "gamma:/project/copied",
		SourceRoot:      root,
		SourcePath:      "payload",
		DestinationRoot: "/project",
		DestinationPath: "copied",
	})
	if err != nil {
		t.Fatal(err)
	}
	if gotSource != source || destination != "gamma:/project/copied" {
		t.Fatalf("resolved paths = %q and %q", gotSource, destination)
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
	if source != "alpha:$PROJECT/source" || destination != "/work/example/result" {
		t.Fatalf("resolved paths = %q and %q", source, destination)
	}
}

func TestLocalPathsRejectOverlapThroughSymlink(t *testing.T) {
	root := t.TempDir()
	source := filepath.Join(root, "source")
	if err := os.Mkdir(source, 0700); err != nil {
		t.Fatal(err)
	}
	alias := filepath.Join(root, "alias")
	if err := os.Symlink(source, alias); err != nil {
		t.Fatal(err)
	}
	for _, destination := range []string{root, source, filepath.Join(source, "inside"), filepath.Join(alias, "inside")} {
		if err := ValidateLocalPaths(source, destination); err == nil {
			t.Fatalf("overlapping destination accepted: %s", destination)
		}
	}
	if err := ValidateLocalPaths(source, filepath.Join(root, "sibling")); err != nil {
		t.Fatalf("sibling copy rejected: %v", err)
	}
}

func TestResolveLocalSourceWithColon(t *testing.T) {
	source, destination, err := ResolvePaths(protocol.TransferSpec{
		Local: true, Source: "/data/with:colon", Destination: "/data/target",
		SourceRoot: "/data", SourcePath: "with:colon", DestinationRoot: "/data", DestinationPath: "target",
	})
	if err != nil || source != "/data/with:colon" || destination != "/data/target" {
		t.Fatalf("paths = %q, %q; err = %v", source, destination, err)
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

func TestResolvePathsRejectsSymlinkEscape(t *testing.T) {
	base := t.TempDir()
	root := filepath.Join(base, "root")
	outside := filepath.Join(base, "outside")
	for _, dir := range []string{root, outside} {
		if err := os.Mkdir(dir, 0700); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Symlink(outside, filepath.Join(root, "link")); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "file"), []byte("x"), 0600); err != nil {
		t.Fatal(err)
	}
	spec := func(sourcePath, destinationPath string) protocol.TransferSpec {
		return protocol.TransferSpec{
			Local: true, Source: filepath.Join(root, sourcePath), Destination: filepath.Join(root, destinationPath),
			SourceRoot: root, SourcePath: sourcePath, DestinationRoot: root, DestinationPath: destinationPath,
		}
	}
	if _, _, err := ResolvePaths(spec("file", "link/new")); err == nil {
		t.Fatal("expected destination symlink escape to be rejected")
	}
	if _, _, err := ResolvePaths(spec("link/secret", "copy")); err == nil {
		t.Fatal("expected source symlink escape to be rejected")
	}
	if _, _, err := ResolvePaths(spec("link", "copy")); err != nil {
		t.Fatalf("a symlink source is copied as a link: %v", err)
	}
	if _, _, err := ResolvePaths(spec("file", "copy")); err != nil {
		t.Fatal(err)
	}
}
