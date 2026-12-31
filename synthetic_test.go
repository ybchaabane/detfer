package main

import (
	"bytes"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/ybchaabane/detfer/internal/store"
)

// Exercises a detached job through separate CLI processes without live SSH hosts.
func TestSyntheticDetachedTransfer(t *testing.T) {
	root := t.TempDir()
	binDir := filepath.Join(root, "bin")
	executorHome := filepath.Join(root, "executor-home")
	sourceRoot := filepath.Join(root, "source")
	destinationRoot := filepath.Join(root, "destination")
	for _, dir := range []string{binDir, filepath.Join(executorHome, ".local/bin"), sourceRoot, destinationRoot} {
		if err := os.MkdirAll(dir, 0700); err != nil {
			t.Fatal(err)
		}
	}
	payload := []byte("synthetic transfer payload\n")
	if err := os.WriteFile(filepath.Join(sourceRoot, "payload"), payload, 0600); err != nil {
		t.Fatal(err)
	}
	binary := filepath.Join(executorHome, ".local/bin/detfer")
	build := exec.Command("go", "build", "-o", binary, ".")
	if output, err := build.CombinedOutput(); err != nil {
		t.Fatalf("build synthetic runtime: %v: %s", err, output)
	}
	sshScript := `#!/bin/sh
master=0
socket=
while [ "$#" -gt 0 ]; do
  case "$1" in
    -T) shift ;;
    -S) socket=$2; shift 2 ;;
    -v) shift ;;
    -o|-F|-p|-O) shift 2 ;;
    -M) master=1; shift ;;
    -f|-N) shift ;;
    *) break ;;
  esac
done
case "$1" in executor|source) ;; *) exit 2 ;; esac
if [ "$1" = executor ] && [ -e "$DETFER_SYNTH_HOME/executor-offline" ]; then
  printf 'ssh: executor is unreachable\n' >&2
  exit 255
fi
shift
export HOME="$DETFER_SYNTH_HOME"
if [ "$master" -eq 1 ]; then
  : > "$socket"
  trap 'rm -f -- "$socket"; exit 0' INT TERM
  while :; do sleep 1; done
fi
[ "$#" -eq 0 ] && exit 0
exec sh -c "$*"
`
	rsyncScript := `#!/bin/sh
dry_run=0
while [ "$#" -gt 0 ]; do
  case "$1" in
    --dry-run) dry_run=1; shift ;;
    -e) shift 2 ;;
    --) shift; break ;;
    *) shift ;;
  esac
done
source_path=${1#*:}
if [ "$dry_run" -eq 1 ]; then
  printf '>f+++++++++ payload\n'
else
  printf 'Authenticated to source ([127.0.0.1]:22).\n' >&2
  case "$source_path" in
    */retry-payload)
      if [ ! -e "$DETFER_SYNTH_HOME/retry-mark" ]; then
        : > "$DETFER_SYNTH_HOME/retry-mark"
        exit 12
      fi ;;
    */crash-payload)
      if [ ! -e "$DETFER_SYNTH_HOME/crash-mark" ]; then
        : > "$DETFER_SYNTH_HOME/crash-mark"
        exec sleep 8
      fi ;;
    */slow-payload) sleep 3 ;;
  esac
  case "$source_path" in
    */)
      mkdir -p -- "$2"
      cp -a -- "${source_path}." "$2/" ;;
    *)
      if [ -d "$source_path" ]; then
        mkdir -p -- "$2"
        cp -a -- "$source_path" "$2/"
      else
        cp -a -- "$source_path" "$2"
      fi ;;
  esac
  printf 'synthetic copy complete\n'
fi
`
	for name, body := range map[string]string{"ssh": sshScript, "rsync": rsyncScript} {
		if err := os.WriteFile(filepath.Join(binDir, name), []byte(body), 0700); err != nil {
			t.Fatal(err)
		}
	}
	configPath := filepath.Join(root, "config.toml")
	config := "[nodes.source]\nssh = \"source\"\n\n[nodes.executor]\nssh = \"executor\"\nforward_agent = true\n\n" +
		"[locations.src]\ntype = \"filesystem\"\nnode = \"source\"\nroot = \"" + sourceRoot + "\"\n\n" +
		"[locations.dst]\ntype = \"filesystem\"\nnode = \"executor\"\nroot = \"" + destinationRoot + "\"\n"
	if err := os.WriteFile(configPath, []byte(config), 0600); err != nil {
		t.Fatal(err)
	}
	env := append(os.Environ(), "PATH="+binDir+":"+os.Getenv("PATH"), "DETFER_CONFIG="+configPath, "DETFER_SYNTH_HOME="+executorHome)
	run := func(args ...string) []byte {
		t.Helper()
		cmd := exec.Command(binary, args...)
		cmd.Env = env
		output, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("detfer %v: %v: %s", args, err, output)
		}
		return output
	}
	runFailure := func(args ...string) []byte {
		t.Helper()
		cmd := exec.Command(binary, args...)
		cmd.Env = env
		output, err := cmd.CombinedOutput()
		if err == nil {
			t.Fatalf("detfer %v unexpectedly succeeded: %s", args, output)
		}
		return output
	}
	waitJob := func(id string) store.Job {
		t.Helper()
		var job store.Job
		deadline := time.Now().Add(8 * time.Second)
		for time.Now().Before(deadline) {
			if err := json.Unmarshal(run("status", id, "--json"), &job); err != nil {
				t.Fatal(err)
			}
			if job.State == store.Completed || job.State == store.Failed || job.State == store.AuthRequired {
				return job
			}
			time.Sleep(50 * time.Millisecond)
		}
		t.Fatalf("job %s did not finish: %+v", id, job)
		return job
	}
	preview := run("cp", "--dry-run", "src:payload", "dst:copied")
	if !bytes.Contains(preview, []byte("added")) {
		t.Fatalf("unexpected preview: %s", preview)
	}
	if _, err := os.Stat(filepath.Join(destinationRoot, "copied")); !os.IsNotExist(err) {
		t.Fatalf("dry run created destination: %v", err)
	}
	var submitted store.Job
	if err := json.Unmarshal(run("cp", "--verify", "--json", "src:payload", "dst:copied"), &submitted); err != nil {
		t.Fatal(err)
	}
	if submitted.ID == "" || submitted.PID == 0 {
		t.Fatalf("detached submission lost job identity or PID: %+v", submitted)
	}
	var reconnected store.Job
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if err := json.Unmarshal(run("status", submitted.ID, "--json"), &reconnected); err != nil {
			t.Fatal(err)
		}
		if reconnected.State == store.Completed {
			break
		}
		if reconnected.State == store.Failed || reconnected.State == store.AuthRequired {
			t.Fatalf("detached job failed: %+v", reconnected)
		}
		time.Sleep(50 * time.Millisecond)
	}
	if reconnected.State != store.Completed || reconnected.PID != submitted.PID {
		t.Fatalf("reconnected job = %+v, submitted = %+v", reconnected, submitted)
	}
	if reconnected.Verification == nil || reconnected.Verification.Files != 1 {
		t.Fatalf("file verification missing: %+v", reconnected.Verification)
	}
	copied, err := os.ReadFile(filepath.Join(destinationRoot, "copied"))
	if err != nil || !bytes.Equal(copied, payload) {
		t.Fatalf("copied bytes = %q, err = %v", copied, err)
	}
	if output := run("logs", submitted.ID); !strings.Contains(string(output), "synthetic copy complete") {
		t.Fatalf("missing worker output: %s", output)
	}

	tree := filepath.Join(sourceRoot, "tree")
	if err := os.MkdirAll(filepath.Join(tree, "empty"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(tree, "file"), payload, 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("file", filepath.Join(tree, "link")); err != nil {
		t.Fatal(err)
	}
	var directoryJob store.Job
	if err := json.Unmarshal(run("cp", "--verify", "--json", "src:tree", "dst:tree-result"), &directoryJob); err != nil {
		t.Fatal(err)
	}
	directoryJob = waitJob(directoryJob.ID)
	if directoryJob.State != store.Completed || directoryJob.Verification == nil || directoryJob.Verification.Files != 1 || directoryJob.Verification.Directories != 2 || directoryJob.Verification.Symlinks != 1 {
		t.Fatalf("directory verification failed: %+v", directoryJob)
	}
	var contentsJob store.Job
	if err := json.Unmarshal(run("cp", "--verify", "--contents", "--json", "src:tree", "dst:contents-result"), &contentsJob); err != nil {
		t.Fatal(err)
	}
	contentsJob = waitJob(contentsJob.ID)
	if contentsJob.State != store.Completed || contentsJob.Verification == nil || contentsJob.Verification.Files != 1 || contentsJob.Verification.Directories != 2 || contentsJob.Verification.Symlinks != 1 {
		t.Fatalf("contents verification failed: %+v", contentsJob)
	}

	for _, name := range []string{"retry-payload", "slow-payload", "crash-payload"} {
		if err := os.WriteFile(filepath.Join(sourceRoot, name), payload, 0600); err != nil {
			t.Fatal(err)
		}
	}
	var retryJob store.Job
	if err := json.Unmarshal(run("cp", "--json", "src:retry-payload", "dst:retried"), &retryJob); err != nil {
		t.Fatal(err)
	}
	if retryJob.State != store.Failed {
		t.Fatalf("expected synthetic first-attempt failure: %+v", retryJob)
	}
	if err := json.Unmarshal(run("retry", retryJob.ID, "--json"), &retryJob); err != nil {
		t.Fatal(err)
	}
	if retryJob.State != store.Completed {
		t.Fatalf("retry did not complete: %+v", retryJob)
	}
	var slowJob store.Job
	if err := json.Unmarshal(run("cp", "--json", "src:slow-payload", "dst:cancelled"), &slowJob); err != nil {
		t.Fatal(err)
	}
	if slowJob.State != store.Running {
		t.Fatalf("slow job did not remain active: %+v", slowJob)
	}
	if err := json.Unmarshal(run("cancel", slowJob.ID, "--json"), &slowJob); err != nil {
		t.Fatal(err)
	}
	if slowJob.State != store.Cancelled {
		t.Fatalf("cancel did not persist: %+v", slowJob)
	}
	if err := syscall.Kill(-slowJob.PID, 0); err != syscall.ESRCH {
		t.Fatalf("cancel left process group %d alive: %v", slowJob.PID, err)
	}
	if err := json.Unmarshal(run("retry", slowJob.ID, "--json"), &slowJob); err != nil {
		t.Fatal(err)
	}
	slowJob = waitJob(slowJob.ID)
	if slowJob.State != store.Completed {
		t.Fatalf("cancelled job did not complete on retry: %+v", slowJob)
	}
	offlineMarker := filepath.Join(executorHome, "executor-offline")
	var offlineJob store.Job
	if err := json.Unmarshal(run("cp", "--verify", "--json", "src:slow-payload", "dst:offline-completed"), &offlineJob); err != nil {
		t.Fatal(err)
	}
	if offlineJob.State != store.Running {
		t.Fatalf("offline test job did not remain active: %+v", offlineJob)
	}
	if err := os.WriteFile(offlineMarker, nil, 0600); err != nil {
		t.Fatal(err)
	}
	if output := runFailure("status", offlineJob.ID, "--json"); !bytes.Contains(output, []byte("connect to executor \"executor\"")) {
		t.Fatalf("status did not report executor outage: %s", output)
	}
	var unavailable struct {
		Jobs   []store.Job `json:"jobs"`
		Errors []struct {
			Executor string `json:"executor"`
			Error    string `json:"error"`
		} `json:"errors"`
	}
	if err := json.Unmarshal(runFailure("jobs", "--executor", "executor", "--json"), &unavailable); err != nil {
		t.Fatal(err)
	}
	if len(unavailable.Jobs) != 0 || len(unavailable.Errors) != 1 || unavailable.Errors[0].Executor != "executor" || !strings.Contains(unavailable.Errors[0].Error, "connect to executor") {
		t.Fatalf("jobs did not identify unavailable executor: %+v", unavailable)
	}
	localStore := store.New(jobStoreRoot(executorHome))
	deadline = time.Now().Add(8 * time.Second)
	for time.Now().Before(deadline) {
		persisted, err := localStore.Get(offlineJob.ID)
		if err != nil {
			t.Fatal(err)
		}
		if persisted.State == store.Completed {
			break
		}
		if persisted.State == store.Failed || persisted.State == store.AuthRequired {
			t.Fatalf("offline job failed while controller was unreachable: %+v", persisted)
		}
		time.Sleep(50 * time.Millisecond)
	}
	persisted, err := localStore.Get(offlineJob.ID)
	if err != nil || persisted.State != store.Completed {
		t.Fatalf("job did not complete while controller was offline: %+v, err = %v", persisted, err)
	}
	if err := os.Remove(offlineMarker); err != nil {
		t.Fatal(err)
	}
	offlineJob = waitJob(offlineJob.ID)
	if offlineJob.State != store.Completed || offlineJob.Verification == nil {
		t.Fatalf("offline job was not verified after reconnect: %+v", offlineJob)
	}
	if copied, err := os.ReadFile(filepath.Join(destinationRoot, "offline-completed")); err != nil || !bytes.Equal(copied, payload) {
		t.Fatalf("offline job destination = %q, err = %v", copied, err)
	}
	var crashed store.Job
	if err := json.Unmarshal(run("cp", "--json", "src:crash-payload", "dst:crash-retried"), &crashed); err != nil {
		t.Fatal(err)
	}
	if crashed.State != store.Running || crashed.RsyncPID <= 0 || crashed.RsyncStart == "" {
		t.Fatalf("crash test job did not record its child: %+v", crashed)
	}
	if err := syscall.Kill(crashed.PID, syscall.SIGKILL); err != nil {
		t.Fatal(err)
	}
	time.Sleep(2200 * time.Millisecond)
	if err := json.Unmarshal(run("status", crashed.ID, "--json"), &crashed); err != nil {
		t.Fatal(err)
	}
	if crashed.State != store.Interrupted {
		t.Fatalf("vanished worker not reconciled: %+v", crashed)
	}
	if err := syscall.Kill(-crashed.PID, 0); err != syscall.ESRCH {
		t.Fatalf("crashed job left process group %d alive: %v", crashed.PID, err)
	}
	if err := json.Unmarshal(run("retry", crashed.ID, "--json"), &crashed); err != nil {
		t.Fatal(err)
	}
	crashed = waitJob(crashed.ID)
	if crashed.State != store.Completed {
		t.Fatalf("crashed job did not complete on retry: %+v", crashed)
	}
	if err := os.Remove(filepath.Join(executorHome, "crash-mark")); err != nil {
		t.Fatal(err)
	}
	var verifiedCrash store.Job
	if err := json.Unmarshal(run("cp", "--verify", "--json", "src:crash-payload", "dst:verified-crash-retried"), &verifiedCrash); err != nil {
		t.Fatal(err)
	}
	if verifiedCrash.State != store.Running || verifiedCrash.VerifyDir == "" || verifiedCrash.SSHPID <= 0 {
		t.Fatalf("verified crash test did not record its SSH child: %+v", verifiedCrash)
	}
	socketDir := verifiedCrash.VerifyDir
	if err := syscall.Kill(verifiedCrash.PID, syscall.SIGKILL); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(offlineMarker, nil, 0600); err != nil {
		t.Fatal(err)
	}
	time.Sleep(2200 * time.Millisecond)
	if output := runFailure("status", verifiedCrash.ID, "--json"); !bytes.Contains(output, []byte("connect to executor \"executor\"")) {
		t.Fatalf("status did not report executor outage after worker loss: %s", output)
	}
	if err := os.Remove(offlineMarker); err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(run("status", verifiedCrash.ID, "--json"), &verifiedCrash); err != nil {
		t.Fatal(err)
	}
	if verifiedCrash.State != store.Interrupted {
		t.Fatalf("verified crash not reconciled: %+v", verifiedCrash)
	}
	if _, err := os.Stat(socketDir); !os.IsNotExist(err) {
		t.Fatalf("orphaned verification socket directory remains: %v", err)
	}
	if err := json.Unmarshal(run("retry", verifiedCrash.ID, "--json"), &verifiedCrash); err != nil {
		t.Fatal(err)
	}
	verifiedCrash = waitJob(verifiedCrash.ID)
	if verifiedCrash.State != store.Completed || verifiedCrash.Verification == nil {
		t.Fatalf("verified crash retry did not verify: %+v", verifiedCrash)
	}
}
