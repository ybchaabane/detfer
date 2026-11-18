package config

import (
	"os"
	"path/filepath"
	"testing"
)

func TestLoadExecutorFlag(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.toml")
	if err := os.WriteFile(path, []byte("[nodes.source]\nssh = \"source\"\n\n[nodes.destination]\nssh = \"destination\"\nexecutor = true\n"), 0600); err != nil {
		t.Fatal(err)
	}
	c, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if c.Nodes["source"].Executor || !c.Nodes["destination"].Executor {
		t.Fatalf("nodes = %+v", c.Nodes)
	}
}
