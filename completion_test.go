package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestCompletionScriptsMentionConfiguredCandidates(t *testing.T) {
	for _, shell := range []string{"bash", "zsh", "fish"} {
		script := completionScript(shell)
		if !strings.Contains(script, "completion candidates") {
			t.Fatalf("%s completion does not load configured names", shell)
		}
	}
}

func TestCompletionCandidatesUseLocalConfig(t *testing.T) {
	root := t.TempDir()
	path := filepath.Join(root, "config.toml")
	body := "[nodes.gamma]\nssh = \"gamma\"\nexecutor = true\n\n[nodes.alpha]\nssh = \"alpha\"\n\n[locations.gamma-project]\ntype = \"filesystem\"\nnode = \"gamma\"\nroot = \"/project\"\n\n[locations.alpha-work]\ntype = \"filesystem\"\nnode = \"alpha\"\nroot = \"/work\"\n"
	if err := os.WriteFile(path, []byte(body), 0600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("DETFER_CONFIG", path)
	if got := captureCompletionCandidates(t, "nodes"); got != "alpha\ngamma\n" {
		t.Fatalf("nodes = %q", got)
	}
	if got := captureCompletionCandidates(t, "executors"); got != "gamma\n" {
		t.Fatalf("executors = %q", got)
	}
	if got := captureCompletionCandidates(t, "locations"); got != "alpha-work\ngamma-project\n" {
		t.Fatalf("locations = %q", got)
	}
}

func TestCompletionScriptsParse(t *testing.T) {
	dir := t.TempDir()
	for _, shell := range []string{"bash", "zsh", "fish"} {
		bin, err := exec.LookPath(shell)
		if err != nil {
			continue
		}
		path := filepath.Join(dir, "detfer."+shell)
		if err := os.WriteFile(path, []byte(completionScript(shell)), 0600); err != nil {
			t.Fatal(err)
		}
		cmd := exec.Command(bin, "-n", path)
		if output, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("%s completion syntax: %v: %s", shell, err, output)
		}
	}
}

func completionScript(shell string) string {
	switch shell {
	case "bash":
		return bashCompletion
	case "zsh":
		return zshCompletion
	default:
		return fishCompletion
	}
}

func captureCompletionCandidates(t *testing.T, kind string) string {
	t.Helper()
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	stdout := os.Stdout
	os.Stdout = w
	printCompletionCandidates([]string{kind})
	_ = w.Close()
	os.Stdout = stdout
	var buf strings.Builder
	tmp := make([]byte, 1024)
	for {
		n, err := r.Read(tmp)
		if n > 0 {
			buf.Write(tmp[:n])
		}
		if err != nil {
			break
		}
	}
	_ = r.Close()
	return buf.String()
}
