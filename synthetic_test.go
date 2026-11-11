package main

import (
	"bytes"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"remote-xfer/internal/store"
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
	binary := filepath.Join(executorHome, ".local/bin/ssh-xfer")
	build := exec.Command("go", "build", "-o", binary, ".")
	if output, err := build.CombinedOutput(); err != nil {
		t.Fatalf("build synthetic runtime: %v: %s", err, output)
	}
	sshScript := `#!/bin/sh
while [ "$#" -gt 0 ]; do
  case "$1" in
    -T) shift ;;
    -o|-F|-p) shift 2 ;;
    *) break ;;
  esac
done
[ "$1" = executor ] || exit 2
shift
export HOME="$SSH_XFER_SYNTH_HOME"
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
  printf 'synthetic preview\n'
else
  cp -- "$source_path" "$2"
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
	env := append(os.Environ(), "PATH="+binDir+":"+os.Getenv("PATH"), "SSH_XFER_CONFIG="+configPath, "SSH_XFER_SYNTH_HOME="+executorHome)
	run := func(args ...string) []byte {
		t.Helper()
		cmd := exec.Command(binary, args...)
		cmd.Env = env
		output, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("ssh-xfer %v: %v: %s", args, err, output)
		}
		return output
	}
	preview := run("cp", "--dry-run", "src:payload", "dst:copied")
	if !bytes.Contains(preview, []byte("synthetic preview")) {
		t.Fatalf("unexpected preview: %s", preview)
	}
	if _, err := os.Stat(filepath.Join(destinationRoot, "copied")); !os.IsNotExist(err) {
		t.Fatalf("dry run created destination: %v", err)
	}
	var submitted store.Job
	if err := json.Unmarshal(run("cp", "--json", "src:payload", "dst:copied"), &submitted); err != nil {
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
	copied, err := os.ReadFile(filepath.Join(destinationRoot, "copied"))
	if err != nil || !bytes.Equal(copied, payload) {
		t.Fatalf("copied bytes = %q, err = %v", copied, err)
	}
	if output := run("logs", submitted.ID); !strings.Contains(string(output), "synthetic copy complete") {
		t.Fatalf("missing worker output: %s", output)
	}
}
