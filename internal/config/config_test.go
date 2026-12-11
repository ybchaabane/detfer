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

func TestLoadRejectsUnsafeNamesAndAliases(t *testing.T) {
	for _, body := range []string{
		"[nodes.x;touch]\nssh = \"x\"\n",
		"[nodes.x]\nssh = \"-oProxyCommand=touch\"\n",
		"[nodes.x]\nssh = \"x y\"\n",
		"[locations.a$b]\nnode = \"x\"\n",
	} {
		path := filepath.Join(t.TempDir(), "config.toml")
		if err := os.WriteFile(path, []byte(body), 0600); err != nil {
			t.Fatal(err)
		}
		if _, err := Load(path); err == nil {
			t.Fatalf("expected %q to be rejected", body)
		}
	}
}
