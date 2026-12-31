package worker

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/ybchaabane/detfer/internal/process"
	"github.com/ybchaabane/detfer/internal/protocol"
)

func TestRemoteSourceScriptExpandsAndConfines(t *testing.T) {
	root := t.TempDir()
	outside := t.TempDir()
	if err := os.Mkdir(filepath.Join(root, "data"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "data", "file"), []byte("ok"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(root, "link")); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PROJECT", root)

	got := runRemoteSourceScript(t, "$PROJECT", "data/file", "0")
	if got != filepath.Join(root, "data/file") {
		t.Fatalf("resolved = %q", got)
	}
	if _, err := runRemoteSourceScriptErr("$PROJECT", "link/secret", "0"); err == nil {
		t.Fatal("expected symlink escape to be rejected")
	}
	if _, err := runRemoteSourceScriptErr("$PROJECT", "missing/../escape", "0"); err == nil {
		t.Fatal("expected parent escape to be rejected")
	}
	if got := runRemoteSourceScript(t, "$PROJECT", "link", "0"); got != filepath.Join(root, "link") {
		t.Fatalf("symlink source = %q", got)
	}
	if _, err := runRemoteSourceScriptErr("$PROJECT", "link", "1"); err == nil {
		t.Fatal("expected --contents to follow and reject the symlink")
	}
	if _, err := runRemoteSourceScriptErr("$MISSING", "data/file", "0"); err == nil {
		t.Fatal("expected unset source root to fail")
	}
}

func TestResolveRemoteSourceUsesSSH(t *testing.T) {
	runner := &recordingSSH{stdout: "/project/example/data\n"}
	got, err := ResolveRemoteSource(context.Background(), runner, protocol.TransferSpec{
		Source:        "alpha:$PROJECT/data",
		ManagedConfig: "/home/u/config",
		SourceRoot:    "$PROJECT",
		SourcePath:    "data",
	})
	if err != nil {
		t.Fatal(err)
	}
	if got != "alpha:/project/example/data" {
		t.Fatalf("source = %q", got)
	}
	if runner.command.Program != "ssh" || runner.command.Args[5] != "alpha" {
		t.Fatalf("command = %#v", runner.command)
	}
}

type recordingSSH struct {
	command process.Command
	stdout  string
}

func (r *recordingSSH) Run(_ context.Context, command process.Command) (process.Result, error) {
	r.command = command
	return process.Result{Stdout: []byte(r.stdout)}, nil
}

func runRemoteSourceScript(t *testing.T, root, relative, contents string) string {
	t.Helper()
	out, err := runRemoteSourceScriptErr(root, relative, contents)
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func runRemoteSourceScriptErr(root, relative, contents string) (string, error) {
	cmd := exec.Command("sh", "-s", "--", root, relative, contents)
	cmd.Stdin = strings.NewReader(remoteSourceScript)
	out, err := cmd.CombinedOutput()
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(string(out)), nil
}
