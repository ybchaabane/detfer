package process

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"testing"
)

func TestOSRunnerCapturesStdout(t *testing.T) {
	result, err := OSRunner{}.Run(context.Background(), Command{Program: "printf", Args: []string{"hello"}})
	if err != nil {
		t.Fatal(err)
	}
	if string(result.Stdout) != "hello" || result.Code != 0 {
		t.Fatalf("result = %+v", result)
	}
}

func TestOSRunnerCapturesFailure(t *testing.T) {
	result, err := OSRunner{}.Run(context.Background(), Command{Program: "sh", Args: []string{"-c", "printf err >&2; exit 7"}})
	if err == nil {
		t.Fatal("expected command failure")
	}
	if result.Code != 7 || string(result.Stderr) != "err" {
		t.Fatalf("result = %+v", result)
	}
}

func TestOSRunnerWritesFilesAndStdin(t *testing.T) {
	dir := t.TempDir()
	stdoutPath := filepath.Join(dir, "stdout")
	stderrPath := filepath.Join(dir, "stderr")
	stdout, err := os.Create(stdoutPath)
	if err != nil {
		t.Fatal(err)
	}
	defer stdout.Close()
	stderr, err := os.Create(stderrPath)
	if err != nil {
		t.Fatal(err)
	}
	defer stderr.Close()
	_, err = OSRunner{}.Run(context.Background(), Command{
		Program:    "sh",
		Args:       []string{"-c", "cat; printf oops >&2"},
		Stdin:      []byte("in"),
		StdoutFile: stdout,
		StderrFile: stderr,
	})
	if err != nil {
		t.Fatal(err)
	}
	gotOut, err := os.ReadFile(stdoutPath)
	if err != nil {
		t.Fatal(err)
	}
	gotErr, err := os.ReadFile(stderrPath)
	if err != nil {
		t.Fatal(err)
	}
	if string(gotOut) != "in" || string(gotErr) != "oops" {
		t.Fatalf("stdout=%q stderr=%q", gotOut, gotErr)
	}
}

func TestOSRunnerWritesToWriters(t *testing.T) {
	var stdout, stderr bytes.Buffer
	_, err := OSRunner{}.Run(context.Background(), Command{
		Program:      "sh",
		Args:         []string{"-c", "printf out; printf err >&2"},
		StdoutWriter: &stdout,
		StderrWriter: &stderr,
	})
	if err != nil {
		t.Fatal(err)
	}
	if stdout.String() != "out" || stderr.String() != "err" {
		t.Fatalf("stdout=%q stderr=%q", stdout.String(), stderr.String())
	}
}

func TestCommandExecAppliesDirAndEnv(t *testing.T) {
	dir := t.TempDir()
	cmd := Command{Program: "pwd", Dir: dir, Env: []string{"DETFER_TEST=1"}}.Exec(context.Background())
	if cmd.Dir != dir {
		t.Fatalf("dir = %q", cmd.Dir)
	}
	found := false
	for _, item := range cmd.Env {
		if item == "DETFER_TEST=1" {
			found = true
			break
		}
	}
	if !found {
		t.Fatal("expected extra env to be appended")
	}
}
