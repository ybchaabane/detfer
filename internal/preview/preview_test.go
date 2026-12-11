package preview

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/ybchaabane/detfer/internal/engine/rsync"
	"github.com/ybchaabane/detfer/internal/process"
	"github.com/ybchaabane/detfer/internal/protocol"
)

func TestBoundedWriterDrainsWithoutExceedingBudget(t *testing.T) {
	var out bytes.Buffer
	b := &budget{remaining: 4}
	w := boundedWriter{target: &out, budget: b}
	n, err := w.Write([]byte("123456"))
	if err != nil || n != 6 || out.String() != "1234" || !b.overflow {
		t.Fatalf("n=%d, err=%v, out=%q, overflow=%t", n, err, out.String(), b.overflow)
	}
}

func TestUnrecognizedOutputIsIncomplete(t *testing.T) {
	service := Service{Root: t.TempDir(), Runner: fakeRunner{result: process.Result{Stdout: []byte("unexpected line\n")}}}
	result, err := service.Create(context.Background(), process.Command{}, "/source", "/dest", false, false, false, false)
	if err != nil {
		t.Fatal(err)
	}
	if result.Complete || result.ExitCode == 0 || !strings.Contains(result.Stderr, "unrecognized") {
		t.Fatalf("preview = %+v", result)
	}
}

func TestLocalPreviewPagesAndDoesNotWriteDestination(t *testing.T) {
	if _, err := exec.LookPath("rsync"); err != nil {
		t.Skip("rsync unavailable")
	}
	root := t.TempDir()
	source := filepath.Join(root, "source")
	destination := filepath.Join(root, "destination")
	if err := os.Mkdir(source, 0700); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 205; i++ {
		if err := os.WriteFile(filepath.Join(source, fmt.Sprintf("file-%03d", i)), []byte("data"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	service := Service{Root: filepath.Join(root, "previews")}
	result, err := service.Create(context.Background(), rsync.LocalCopyWithOptions(source, destination, rsync.Options{DryRun: true}), source, destination, false, false, false, false)
	if err != nil {
		t.Fatal(err)
	}
	if !result.Complete || result.ExitCode != 0 || result.Counts.Added != 206 || len(result.Changes) != PageSize || result.NextOffset != PageSize {
		t.Fatalf("preview = %+v", result)
	}
	page, err := service.Page(protocol.PreviewPageRequest{PreviewID: result.PreviewID, Offset: PageSize, Limit: PageSize})
	if err != nil {
		t.Fatal(err)
	}
	if len(page.Changes) != 6 || page.NextOffset != 0 {
		t.Fatalf("second page = %+v", page)
	}
	if page.Changes[5].DestinationPath != filepath.Join(destination, "source", "file-204") {
		t.Fatalf("last change = %+v", page.Changes[5])
	}
	if _, err := os.Lstat(destination); !os.IsNotExist(err) {
		t.Fatalf("dry run wrote destination: %v", err)
	}
}

func TestLocalPreviewPreservesUnusualNamesAndSymlinks(t *testing.T) {
	if _, err := exec.LookPath("rsync"); err != nil {
		t.Skip("rsync unavailable")
	}
	root := t.TempDir()
	source := filepath.Join(root, "source")
	destination := filepath.Join(root, "destination")
	if err := os.Mkdir(source, 0700); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"line\nbreak", "slash\\#012digits", "café"} {
		if err := os.WriteFile(filepath.Join(source, name), []byte("data"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Mkdir(filepath.Join(source, "empty"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("café", filepath.Join(source, "link")); err != nil {
		t.Fatal(err)
	}
	service := Service{Root: filepath.Join(root, "previews")}
	result, err := service.Create(context.Background(), rsync.LocalCopyWithOptions(source, destination, rsync.Options{DryRun: true, Contents: true}), source, destination, false, false, true, false)
	if err != nil {
		t.Fatal(err)
	}
	if !result.Complete || result.ExitCode != 0 {
		t.Fatalf("preview = %+v", result)
	}
	paths := map[string]bool{}
	for _, change := range result.Changes {
		paths[change.DestinationPath] = true
	}
	for _, name := range []string{"line\nbreak", "slash\\#012digits", "café", "empty", "link"} {
		if !paths[filepath.Join(destination, name)] {
			t.Fatalf("missing %q in %+v", name, result.Changes)
		}
	}
	if _, err := os.Lstat(destination); !os.IsNotExist(err) {
		t.Fatalf("dry run wrote destination: %v", err)
	}
}

func TestParseEscapedNamesAndRejectTraversal(t *testing.T) {
	change, ok := parse(">f+++++++++ file\\#012name", "/destination", true, true)
	if !ok || change.Action != "add" || change.DestinationPath != "/destination/file\nname" {
		t.Fatalf("change = %+v, ok = %t", change, ok)
	}
	change, ok = parse(".f...p..... existing", "/destination", false, false)
	if !ok || change.Action != "metadata" || change.DestinationPath != "/destination" {
		t.Fatalf("metadata = %+v, ok = %t", change, ok)
	}
	if _, ok = parse(">f+++++++++ ../escape", "/destination", true, true); ok {
		t.Fatal("traversal accepted")
	}
	change, ok = parse(">f+++++++++ source.txt", "/destination", false, false)
	if !ok || change.DestinationPath != "/destination" {
		t.Fatalf("direct file destination = %+v", change)
	}
	change, ok = parse(">f+++++++++ source.txt", "/destination", false, true)
	if !ok || change.DestinationPath != "/destination/source.txt" {
		t.Fatalf("directory destination = %+v", change)
	}
}

type fakeRunner struct{ result process.Result }

func (f fakeRunner) Run(context.Context, process.Command) (process.Result, error) {
	return f.result, nil
}

func TestPreviewExpiresAndRemovesRecord(t *testing.T) {
	root := t.TempDir()
	now := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	service := Service{Root: root, Runner: fakeRunner{result: process.Result{Stdout: []byte(">f+++++++++ file\n")}}, Now: func() time.Time { return now }}
	result, err := service.Create(context.Background(), process.Command{}, "/source", "/dest", false, false, false, false)
	if err != nil {
		t.Fatal(err)
	}
	now = now.Add(Age + time.Second)
	if _, err := service.Page(protocol.PreviewPageRequest{PreviewID: result.PreviewID, Offset: 0, Limit: 1}); err == nil || !strings.Contains(err.Error(), "expired") {
		t.Fatalf("expiry error = %v", err)
	}
	if _, err := os.Lstat(filepath.Join(root, result.PreviewID)); !os.IsNotExist(err) {
		t.Fatalf("expired preview remains: %v", err)
	}
}
