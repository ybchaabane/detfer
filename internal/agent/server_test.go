package agent

import (
	"bytes"
	"context"
	"encoding/json"
	"github.com/ybchaabane/detfer/internal/process"
	"github.com/ybchaabane/detfer/internal/protocol"
	"github.com/ybchaabane/detfer/internal/store"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"
)

func TestMain(m *testing.M) {
	if len(os.Args) == 3 && os.Args[1] == "worker" && os.Getenv("DETFER_TEST_STORE") != "" {
		var signal [1]byte
		if _, err := io.ReadFull(os.Stdin, signal[:]); err != nil || signal[0] != 1 {
			os.Exit(2)
		}
		jobs := store.New(os.Getenv("DETFER_TEST_STORE"))
		job, err := jobs.Get(os.Args[2])
		if err != nil || job.PID == 0 {
			os.Exit(2)
		}
		job.State = store.Completed
		if jobs.Save(job) != nil {
			os.Exit(2)
		}
		os.Exit(0)
	}
	os.Exit(m.Run())
}

type recordingRunner struct {
	command  process.Command
	commands []process.Command
	result   process.Result
}

func (r *recordingRunner) Run(_ context.Context, command process.Command) (process.Result, error) {
	r.command = command
	r.commands = append(r.commands, command)
	if command.Program == "ssh" {
		for _, arg := range command.Args {
			if arg == "sh" {
				return process.Result{Stdout: []byte("/data\n")}, nil
			}
		}
	}
	return r.result, nil
}

func testManagedConfig(t *testing.T) string {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HOME", home)
	path := filepath.Join(home, ".config/detfer/ssh/config")
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		t.Fatal(err)
	}
	return path
}

func pullSpec(managed, destination string) protocol.TransferSpec {
	return protocol.TransferSpec{
		Engine: "rsync", Source: "alpha:/data", Destination: destination, ManagedConfig: managed,
		SourceRoot: "/data", SourcePath: "file", DestinationRoot: filepath.Dir(destination), DestinationPath: filepath.Base(destination),
	}
}

func (r *recordingRunner) dryRunCommand() process.Command {
	for _, command := range r.commands {
		if strings.Contains(strings.Join(command.Args, " "), "--dry-run") {
			return command
		}
	}
	return r.command
}

func TestServeHandshake(t *testing.T) {
	request := `{"protocol_major":1,"protocol_minor":0,"request_id":"1","method":"protocol.handshake","params":{}}` + "\n"
	var out bytes.Buffer
	if err := (Server{Version: "0.1.0"}).Serve(strings.NewReader(request), &out); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), `"protocol_major":1`) || !strings.Contains(out.String(), `"version":"0.1.0"`) {
		t.Fatalf("unexpected response: %s", out.String())
	}
}

func TestLogReadTailReturnsTheEndAndTruncationFlag(t *testing.T) {
	root := t.TempDir()
	jobs := store.New(root)
	id, _ := store.NewID("gamma")
	now := time.Now()
	if err := jobs.Create(store.Job{ID: id, Executor: "gamma", State: store.Running, CreatedAt: now, UpdatedAt: now, LogTruncated: true}); err != nil {
		t.Fatal(err)
	}
	body := strings.Repeat("old-line\n", 20) + "keep-me\nend\n"
	if err := jobs.AppendLog(id, "stdout", []byte(body)); err != nil {
		t.Fatal(err)
	}
	response := (Server{Store: jobs}).handle(protocol.Request{ProtocolMajor: 1, Method: "log.read", Params: protocol.LogRead{JobID: id, Stream: "stdout", Limit: 16, Tail: true}})
	if response.Error != "" {
		t.Fatal(response.Error)
	}
	var chunk protocol.LogChunk
	if err := json.Unmarshal(response.Result, &chunk); err != nil {
		t.Fatal(err)
	}
	if chunk.Data != "keep-me\nend\n" || chunk.Offset == 0 || !chunk.Truncated {
		t.Fatalf("tail chunk = %+v", chunk)
	}
}

func TestSubmitCreatesPersistedJob(t *testing.T) {
	root := t.TempDir()
	t.Setenv("DETFER_TEST_STORE", root)
	managed := testManagedConfig(t)
	server := Server{Store: store.New(root), Executor: "gamma", Runner: &recordingRunner{}}
	response := server.handle(protocol.Request{ProtocolMajor: 1, Method: "job.submit", Params: protocol.JobSubmit{Executor: "gamma", Spec: protocol.TransferSpec{Engine: "rsync", Source: "alpha:/data/a b", Destination: "/project/a b", ManagedConfig: managed, SourceRoot: "/data", SourcePath: "a b", DestinationRoot: "/project", DestinationPath: "a b"}}})
	if response.Error != "" {
		t.Fatal(response.Error)
	}
	var job store.Job
	if err := json.Unmarshal(response.Result, &job); err != nil {
		t.Fatal(err)
	}
	if job.ID == "" || job.PID == 0 {
		t.Fatalf("unexpected job: %+v", job)
	}
}

func TestSubmitRejectsUnsafeManagedConfig(t *testing.T) {
	response := (Server{}).handle(protocol.Request{ProtocolMajor: 1, Method: "job.submit", Params: protocol.JobSubmit{Spec: protocol.TransferSpec{Engine: "rsync", Source: "a", Destination: "b", ManagedConfig: "/tmp/x;touch /tmp/pwned", SourceRoot: "/data", SourcePath: "a", DestinationRoot: "/project", DestinationPath: "b"}}})
	if response.Error == "" {
		t.Fatal("expected unsafe config rejection")
	}
}

func TestSubmitRejectsExistingDestinationUnlessOverwritten(t *testing.T) {
	destination := t.TempDir()
	managed := testManagedConfig(t)
	server := Server{Store: store.New(t.TempDir()), Executor: "gamma", Runner: &recordingRunner{}}
	response := server.handle(protocol.Request{ProtocolMajor: 1, Method: "job.submit", Params: protocol.JobSubmit{
		Executor: "gamma",
		Spec:     pullSpec(managed, destination),
	}})
	if response.Error == "" || !strings.Contains(response.Error, "destination already exists") {
		t.Fatalf("unexpected response: %q", response.Error)
	}
}

func TestSubmitAllowsExistingDestinationWithOverwrite(t *testing.T) {
	destination := t.TempDir()
	managed := testManagedConfig(t)
	root := t.TempDir()
	t.Setenv("DETFER_TEST_STORE", root)
	server := Server{Store: store.New(root), Executor: "gamma", Runner: &recordingRunner{}}
	spec := pullSpec(managed, destination)
	spec.Overwrite = true
	response := server.handle(protocol.Request{ProtocolMajor: 1, Method: "job.submit", Params: protocol.JobSubmit{
		Executor: "gamma",
		Spec:     spec,
	}})
	if response.Error != "" {
		t.Fatal(response.Error)
	}
	var job store.Job
	if err := json.Unmarshal(response.Result, &job); err != nil {
		t.Fatal(err)
	}
	if job.ID == "" || job.PID == 0 {
		t.Fatalf("unexpected job: %+v", job)
	}
}

func TestRetryKeepsControlConnectionUntilWorkerReady(t *testing.T) {
	root := t.TempDir()
	t.Setenv("DETFER_TEST_STORE", root)
	jobs := store.New(root)
	id, err := store.NewID("executor")
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	if err := jobs.Create(store.Job{ID: id, State: store.AuthRequired, CreatedAt: now, UpdatedAt: now}); err != nil {
		t.Fatal(err)
	}
	response := (Server{Store: jobs}).handle(protocol.Request{
		ProtocolMajor: 1, Method: "job.retry", Params: map[string]string{"job_id": id},
	})
	if response.Error != "" {
		t.Fatal(response.Error)
	}
	var job store.Job
	if err := json.Unmarshal(response.Result, &job); err != nil {
		t.Fatal(err)
	}
	if job.State != store.Completed || job.PID == 0 {
		t.Fatalf("retry returned before worker was ready: %+v", job)
	}
}

func TestCancelCannotChangeCompletedJob(t *testing.T) {
	jobs := store.New(t.TempDir())
	id, err := store.NewID("executor")
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	if err := jobs.Create(store.Job{ID: id, State: store.Completed, CreatedAt: now, UpdatedAt: now}); err != nil {
		t.Fatal(err)
	}
	response := (Server{Store: jobs}).handle(protocol.Request{
		ProtocolMajor: 1, Method: "job.cancel", Params: map[string]string{"job_id": id},
	})
	if response.Error == "" {
		t.Fatal("cancelled a completed job")
	}
	job, err := jobs.Get(id)
	if err != nil || job.State != store.Completed {
		t.Fatalf("completed job changed: %+v, %v", job, err)
	}
}

func TestGCDetectsVanishedWorkerWithoutSignallingReusedPID(t *testing.T) {
	jobs := store.New(t.TempDir())
	id, err := store.NewID("executor")
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now().Add(-time.Minute)
	// The current test process is alive, but its start tick cannot match this record.
	if err := jobs.Create(store.Job{ID: id, State: store.Running, PID: os.Getpid(), PIDStart: "1", CreatedAt: now, UpdatedAt: now}); err != nil {
		t.Fatal(err)
	}
	server := Server{Store: jobs}
	dry := server.handle(protocol.Request{ProtocolMajor: 1, Method: "job.gc", Params: map[string]bool{"dry_run": true}})
	if dry.Error != "" || !strings.Contains(string(dry.Result), id) {
		t.Fatalf("dry run = %+v", dry)
	}
	job, err := jobs.Get(id)
	if err != nil || job.State != store.Running {
		t.Fatalf("dry run changed job: %+v, %v", job, err)
	}
	apply := server.handle(protocol.Request{ProtocolMajor: 1, Method: "job.gc", Params: map[string]bool{"dry_run": false}})
	if apply.Error != "" {
		t.Fatal(apply.Error)
	}
	job, err = jobs.Get(id)
	if err != nil || job.State != store.Interrupted {
		t.Fatalf("gc did not reconcile job: %+v, %v", job, err)
	}
}

func TestRetryRefusesUnidentifiedLiveProcessGroup(t *testing.T) {
	cmd := exec.Command("sleep", "10")
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = cmd.Process.Kill(); _ = cmd.Wait() }()
	jobs := store.New(t.TempDir())
	id, err := store.NewID("executor")
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	if err := jobs.Create(store.Job{ID: id, State: store.Interrupted, PID: cmd.Process.Pid, PIDStart: "1", CreatedAt: now, UpdatedAt: now}); err != nil {
		t.Fatal(err)
	}
	response := (Server{Store: jobs}).handle(protocol.Request{ProtocolMajor: 1, Method: "job.retry", Params: map[string]string{"job_id": id}})
	if response.Error == "" || !strings.Contains(response.Error, "retry is blocked") {
		t.Fatalf("retry result = %+v", response)
	}
	if err := syscall.Kill(cmd.Process.Pid, 0); err != nil {
		t.Fatalf("unidentified process was signalled: %v", err)
	}
}

func TestPruneRequiresExplicitApply(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	jobs := store.New(filepath.Join(home, ".local/state/detfer/jobs"))
	stamp := time.Now().Add(-31 * 24 * time.Hour)
	if err := jobs.Create(store.Job{ID: "executor:old", State: store.Completed, CreatedAt: stamp, UpdatedAt: stamp}); err != nil {
		t.Fatal(err)
	}
	server := Server{Store: jobs}
	request := protocol.Request{ProtocolMajor: 1, Method: "job.prune", Params: map[string]bool{"apply": false}}
	preview := server.handle(request)
	if preview.Error != "" || !strings.Contains(string(preview.Result), `"executor:old"`) {
		t.Fatalf("prune preview = %+v", preview)
	}
	if _, err := jobs.Get("executor:old"); err != nil {
		t.Fatalf("preview removed job: %v", err)
	}
	request.Params = map[string]bool{"apply": true}
	applied := server.handle(request)
	if applied.Error != "" || !strings.Contains(string(applied.Result), `"executor:old"`) {
		t.Fatalf("prune apply = %+v", applied)
	}
	if _, err := jobs.Get("executor:old"); !os.IsNotExist(err) {
		t.Fatalf("expired job remains: %v", err)
	}
}

func TestPreviewRunsDryRunOnExecutor(t *testing.T) {
	destination := t.TempDir() + "/new"
	managed := testManagedConfig(t)
	runner := &recordingRunner{result: process.Result{Stdout: []byte(">f+++++++++ data\n")}}
	server := Server{Runner: runner, PreviewRoot: t.TempDir()}
	spec := pullSpec(managed, destination)
	spec.Contents = true
	spec.Source = "alpha:/data"
	response := server.handle(protocol.Request{ProtocolMajor: 1, Method: "transfer.preview", Params: protocol.TransferPreviewRequest{Spec: spec}})
	if response.Error != "" {
		t.Fatal(response.Error)
	}
	var preview protocol.TransferPreview
	if err := json.Unmarshal(response.Result, &preview); err != nil {
		t.Fatal(err)
	}
	if preview.ExitCode != 0 || !preview.Complete || preview.Counts.Added != 1 || len(preview.Changes) != 1 || preview.DestinationExists || preview.DestinationConflict {
		t.Fatalf("unexpected preview: %+v", preview)
	}
	pageResponse := server.handle(protocol.Request{ProtocolMajor: 1, Method: "transfer.preview.page", Params: protocol.PreviewPageRequest{PreviewID: preview.PreviewID, Offset: 0, Limit: 1}})
	if pageResponse.Error != "" {
		t.Fatal(pageResponse.Error)
	}
	var page protocol.PreviewPage
	if err := json.Unmarshal(pageResponse.Result, &page); err != nil || len(page.Changes) != 1 {
		t.Fatalf("page=%+v, err=%v", page, err)
	}
	command := runner.dryRunCommand()
	joined := strings.Join(command.Args, " ")
	if !strings.Contains(joined, "--dry-run") || !strings.Contains(joined, "alpha:/data") {
		t.Fatalf("preview command = %#v", command)
	}
}

func TestPreviewReportsExistingDestinationConflict(t *testing.T) {
	destination := t.TempDir()
	for _, overwrite := range []bool{false, true} {
		managed := testManagedConfig(t)
		spec := pullSpec(managed, destination)
		spec.Overwrite = overwrite
		response := (Server{Runner: &recordingRunner{}, PreviewRoot: t.TempDir()}).handle(protocol.Request{ProtocolMajor: 1, Method: "transfer.preview", Params: protocol.TransferPreviewRequest{Spec: spec}})
		if response.Error != "" {
			t.Fatal(response.Error)
		}
		var preview protocol.TransferPreview
		if err := json.Unmarshal(response.Result, &preview); err != nil {
			t.Fatal(err)
		}
		if !preview.DestinationExists || preview.DestinationConflict == overwrite {
			t.Fatalf("overwrite=%t, preview=%+v", overwrite, preview)
		}
	}
}

func TestLocalPreviewUsesExecutorFilesystem(t *testing.T) {
	root := t.TempDir()
	source := filepath.Join(root, "source")
	destination := filepath.Join(root, "destination")
	if err := os.WriteFile(source, []byte("data"), 0600); err != nil {
		t.Fatal(err)
	}
	runner := &recordingRunner{}
	response := (Server{Runner: runner, PreviewRoot: t.TempDir()}).handle(protocol.Request{ProtocolMajor: 1, Method: "transfer.preview", Params: protocol.TransferPreviewRequest{Spec: protocol.TransferSpec{
		Engine: "rsync", Local: true, Source: source, Destination: destination,
		SourceRoot: root, SourcePath: "source", DestinationRoot: root, DestinationPath: "destination",
	}}})
	if response.Error != "" {
		t.Fatal(response.Error)
	}
	command := runner.dryRunCommand()
	joined := strings.Join(command.Args, " ")
	if !strings.Contains(joined, "--dry-run") || strings.Contains(joined, " -e ") || !strings.Contains(joined, source) {
		t.Fatalf("local preview command = %#v", command)
	}
}

func TestLocalSubmitRejectsOverlappingPaths(t *testing.T) {
	root := t.TempDir()
	source := filepath.Join(root, "source")
	if err := os.Mkdir(source, 0700); err != nil {
		t.Fatal(err)
	}
	response := (Server{}).handle(protocol.Request{ProtocolMajor: 1, Method: "job.submit", Params: protocol.JobSubmit{Spec: protocol.TransferSpec{
		Engine: "rsync", Local: true, Source: source, Destination: filepath.Join(source, "inside"),
		SourceRoot: root, SourcePath: "source", DestinationRoot: source, DestinationPath: "inside",
	}}})
	if !strings.Contains(response.Error, "overlap") {
		t.Fatalf("overlap accepted: %+v", response)
	}
}
func TestSubmitRejectsMissingPathMetadata(t *testing.T) {
	response := (Server{}).handle(protocol.Request{ProtocolMajor: 1, Method: "job.submit", Params: protocol.JobSubmit{Spec: protocol.TransferSpec{
		Engine: "rsync", Source: "alpha:/data", Destination: "/project/copy", ManagedConfig: testManagedConfig(t),
	}}})
	if response.Error == "" || !strings.Contains(response.Error, "path metadata") {
		t.Fatalf("missing roots accepted: %+v", response)
	}
}

func TestSubmitRejectsUnmanagedConfigPath(t *testing.T) {
	response := (Server{}).handle(protocol.Request{ProtocolMajor: 1, Method: "job.submit", Params: protocol.JobSubmit{Spec: protocol.TransferSpec{
		Engine: "rsync", Source: "alpha:/data", Destination: "/project/copy", ManagedConfig: "/tmp/other-config",
		SourceRoot: "/data", SourcePath: "file", DestinationRoot: "/project", DestinationPath: "copy",
	}}})
	if response.Error == "" || !strings.Contains(response.Error, "tool-owned") {
		t.Fatalf("unmanaged config accepted: %+v", response)
	}
}

func TestHandleRejectsNewerProtocolMinor(t *testing.T) {
	response := (Server{}).handle(protocol.Request{ProtocolMajor: 1, ProtocolMinor: protocol.Minor + 1, Method: "protocol.handshake"})
	if response.Error == "" || !strings.Contains(response.Error, "protocol minor mismatch") {
		t.Fatalf("newer minor accepted: %+v", response)
	}
}

func TestServeRejectsUnsupportedMethod(t *testing.T) {
	request := protocol.Request{ProtocolMajor: 1, Method: "exec"}
	var out bytes.Buffer
	b, _ := json.Marshal(request)
	if err := (Server{}).Serve(bytes.NewReader(append(b, '\n')), &out); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), "unsupported RPC method") {
		t.Fatalf("unexpected response: %s", out.String())
	}
}

func TestOnlySecondHopMethodsForwardAgent(t *testing.T) {
	for _, method := range []string{"transfer.preview", "job.submit", "job.retry"} {
		if !NeedsAgent(method) {
			t.Fatalf("%s should forward the agent", method)
		}
	}
	for _, method := range []string{"job.get", "job.list", "log.read", "job.cancel", "job.gc", "job.prune", "transfer.preview.page", "protocol.handshake"} {
		if NeedsAgent(method) {
			t.Fatalf("%s should not forward the agent", method)
		}
	}
}
