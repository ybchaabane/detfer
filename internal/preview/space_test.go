package preview

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/ybchaabane/detfer/internal/process"
	"github.com/ybchaabane/detfer/internal/protocol"
)

func TestParseDfReadsAvailableBytes(t *testing.T) {
	got, err := parseDf("Filesystem 1B-blocks Used Available Use% Mounted on\n/dev/sda1 1000 400 600 40% /\n")
	if err != nil || got != 600 {
		t.Fatalf("available = %d, err = %v", got, err)
	}
}

func TestMeasureLocalSourceAndDestination(t *testing.T) {
	root := t.TempDir()
	source := filepath.Join(root, "source")
	if err := os.WriteFile(source, []byte("payload"), 0600); err != nil {
		t.Fatal(err)
	}
	space := Measure(context.Background(), process.OSRunner{}, protocol.TransferSpec{Local: true}, source, filepath.Join(root, "missing", "dest"))
	if !space.Known || space.SourceBytes < 7 || space.DestFreeBytes <= 0 {
		t.Fatalf("space = %+v", space)
	}
}
