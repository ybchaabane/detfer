package verify

import (
	"context"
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
