package verify

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/ybchaabane/detfer/internal/process"
)

type localSourceRunner struct{ source string }

func (r localSourceRunner) Run(ctx context.Context, command process.Command) (process.Result, error) {
	return (process.OSRunner{}).Run(ctx, process.Command{
		Program: "sh", Args: []string{"-s", "--", r.source}, Stdin: command.Stdin,
	})
}

type localPushRunner struct{}

func (localPushRunner) Run(ctx context.Context, command process.Command) (process.Result, error) {
	if n := len(command.Args); n >= 3 && command.Args[n-3] == "test" && command.Args[n-2] == "-d" {
		path := strings.TrimPrefix(command.Args[n-1], "'")
		path = strings.TrimSuffix(path, "'")
		return (process.OSRunner{}).Run(ctx, process.Command{Program: "test", Args: []string{"-d", path}})
	}
	path := command.Args[len(command.Args)-1]
	path = strings.TrimPrefix(path, "'")
	path = strings.TrimSuffix(path, "'")
	return (process.OSRunner{}).Run(ctx, process.Command{Program: "sh", Args: []string{"-s", "--", path}, Stdin: command.Stdin})
}

func TestComparePushMatchesLocalDestination(t *testing.T) {
	root := t.TempDir()
	source := filepath.Join(root, "payload")
	destination := filepath.Join(root, "copied")
	if err := os.WriteFile(source, []byte("payload"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(destination, []byte("payload"), 0600); err != nil {
		t.Fatal(err)
	}
	summary, err := ComparePush(context.Background(), localPushRunner{}, "/unused/config", source, "gamma:"+destination, false, "")
	if err != nil || summary.Files != 1 {
		t.Fatalf("summary = %+v, error = %v", summary, err)
	}
	if err := os.WriteFile(destination, []byte("changed"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := ComparePush(context.Background(), localPushRunner{}, "/unused/config", source, "gamma:"+destination, false, ""); err == nil || !strings.Contains(err.Error(), "mismatch") {
		t.Fatalf("expected hash mismatch, got %v", err)
	}
}

func TestDirectoryManifestMatchesContentAndSymlinks(t *testing.T) {
	root := t.TempDir()
	source := filepath.Join(root, "source")
	destination := filepath.Join(root, "destination")
	for _, path := range []string{source, filepath.Join(source, "empty"), destination, filepath.Join(destination, "source"), filepath.Join(destination, "source", "empty")} {
		if err := os.MkdirAll(path, 0700); err != nil {
			t.Fatal(err)
		}
	}
	name := "a 'quote' and newline\n.txt"
	for _, path := range []string{filepath.Join(source, name), filepath.Join(destination, "source", name)} {
		if err := os.WriteFile(path, []byte("same content"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	for _, path := range []string{filepath.Join(source, "link"), filepath.Join(destination, "source", "link")} {
		if err := os.Symlink(name, path); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(destination, "source", "unrelated"), []byte("extra"), 0600); err != nil {
		t.Fatal(err)
	}
	summary, err := Compare(context.Background(), localSourceRunner{source}, "/unused/config", "source:"+source, destination, false, "")
	if err != nil {
		t.Fatal(err)
	}
	if summary.Files != 1 || summary.Directories != 2 || summary.Symlinks != 1 {
		t.Fatalf("summary = %+v", summary)
	}
	localSummary, err := CompareLocal(source, destination, false)
	if err != nil || localSummary != summary {
		t.Fatalf("local summary = %+v, remote summary = %+v, error = %v", localSummary, summary, err)
	}
	if err := os.WriteFile(filepath.Join(destination, "source", name), []byte("changed"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := Compare(context.Background(), localSourceRunner{source}, "/unused/config", "source:"+source, destination, false, ""); err == nil || !strings.Contains(err.Error(), "mismatch") {
		t.Fatalf("expected hash mismatch, got %v", err)
	}
	if _, err := CompareLocal(source, destination, false); err == nil || !strings.Contains(err.Error(), "mismatch") {
		t.Fatalf("expected local hash mismatch, got %v", err)
	}
}

func TestFileManifestUsesExistingDestinationDirectory(t *testing.T) {
	root := t.TempDir()
	source := filepath.Join(root, "payload")
	destination := filepath.Join(root, "destination")
	if err := os.WriteFile(source, []byte("payload"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(destination, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(destination, "payload"), []byte("payload"), 0600); err != nil {
		t.Fatal(err)
	}
	summary, err := Compare(context.Background(), localSourceRunner{source}, "/unused/config", "source:"+source, destination, false, "")
	if err != nil || summary.Files != 1 {
		t.Fatalf("summary = %+v, error = %v", summary, err)
	}
	localSummary, err := CompareLocal(source, destination, false)
	if err != nil || localSummary != summary {
		t.Fatalf("local summary = %+v, remote summary = %+v, error = %v", localSummary, summary, err)
	}
}

func TestRemoteIsDirDistinguishesMissingPathFromTransportFailure(t *testing.T) {
	missing := remoteIsDirRunner{code: 1, err: fmt.Errorf("exit 1")}
	got, err := remoteIsDir(context.Background(), missing, "/unused/config", "gamma", "/project/file", "")
	if err != nil || got {
		t.Fatalf("missing path = %t, err = %v", got, err)
	}
	dropped := remoteIsDirRunner{code: 255, err: fmt.Errorf("connection closed")}
	if _, err := remoteIsDir(context.Background(), dropped, "/unused/config", "gamma", "/project/file", ""); err == nil {
		t.Fatal("expected a transport failure to be returned")
	}
}

type remoteIsDirRunner struct {
	code int
	err  error
}

func (r remoteIsDirRunner) Run(context.Context, process.Command) (process.Result, error) {
	return process.Result{Code: r.code}, r.err
}

func TestCompareLocalContents(t *testing.T) {
	root := t.TempDir()
	source := filepath.Join(root, "source")
	destination := filepath.Join(root, "destination")
	for _, path := range []string{source, destination, filepath.Join(source, "empty"), filepath.Join(destination, "empty")} {
		if err := os.MkdirAll(path, 0700); err != nil {
			t.Fatal(err)
		}
	}
	for _, path := range []string{filepath.Join(source, "file"), filepath.Join(destination, "file")} {
		if err := os.WriteFile(path, []byte("same"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	summary, err := CompareLocal(source, destination, true)
	if err != nil || summary.Files != 1 || summary.Directories != 2 {
		t.Fatalf("summary = %+v, error = %v", summary, err)
	}
}

func TestNewDestinationDirectoryContainsSourceDirectory(t *testing.T) {
	root := t.TempDir()
	source := filepath.Join(root, "source")
	destination := filepath.Join(root, "new-copy")
	for _, dir := range []string{source, filepath.Join(destination, "source")} {
		if err := os.MkdirAll(dir, 0700); err != nil {
			t.Fatal(err)
		}
	}
	for _, file := range []string{filepath.Join(source, "file"), filepath.Join(destination, "source", "file")} {
		if err := os.WriteFile(file, []byte("same"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	for _, compare := range []struct {
		name string
		call func() (Summary, error)
	}{
		{"local", func() (Summary, error) { return CompareLocal(source, destination, false) }},
		{"remote", func() (Summary, error) {
			return Compare(context.Background(), localSourceRunner{source}, "/unused/config", "source:"+source, destination, false, "")
		}},
	} {
		t.Run(compare.name, func(t *testing.T) {
			summary, err := compare.call()
			if err != nil || summary.Files != 1 || summary.Directories != 1 {
				t.Fatalf("summary = %+v, error = %v", summary, err)
			}
		})
	}
}
