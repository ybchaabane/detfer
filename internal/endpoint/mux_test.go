package endpoint

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/ybchaabane/detfer/internal/model"
)

func TestStartMuxCreatesPrivateProcessDirectory(t *testing.T) {
	mux, err := StartMux()
	if err != nil {
		t.Fatal(err)
	}
	defer mux.Close()
	info, err := os.Stat(mux.Dir)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0700 {
		t.Fatalf("mux dir mode = %o", info.Mode().Perm())
	}
	if !strings.HasPrefix(filepath.Base(mux.Dir), "detfer-tui-") || !strings.HasSuffix(mux.Path, "%C") {
		t.Fatalf("mux path = %s", mux.Path)
	}
}

func TestMuxCommandDoesNotShareAgentForwarding(t *testing.T) {
	mux := &Mux{Path: "/tmp/detfer-tui-test/%C", hosts: map[string]string{}}
	got := MuxCommand(mux, model.Node{SSH: "gamma"}, "true")
	joined := strings.Join(got.Args, " ")
	if !strings.Contains(joined, "ControlMaster=auto") || !strings.Contains(joined, "ControlPath=/tmp/detfer-tui-test/%C") || !strings.Contains(joined, "ControlPersist=no") {
		t.Fatalf("mux args = %v", got.Args)
	}
	forwarded := MuxCommand(mux, model.Node{SSH: "gamma", ForwardAgent: true}, "true")
	joined = strings.Join(forwarded.Args, " ")
	if !strings.Contains(joined, "ControlPath=none") || strings.Contains(joined, "ControlMaster=auto") {
		t.Fatalf("forwarded args = %v", forwarded.Args)
	}
}

func TestMuxCloseRemovesControlDirectory(t *testing.T) {
	mux, err := StartMux()
	if err != nil {
		t.Fatal(err)
	}
	dir := mux.Dir
	if err := os.WriteFile(filepath.Join(dir, "leftover"), []byte("x"), 0600); err != nil {
		t.Fatal(err)
	}
	mux.Close()
	if _, err := os.Stat(dir); !os.IsNotExist(err) {
		t.Fatalf("mux directory remains: %v", err)
	}
}
