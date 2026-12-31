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
		"[nodes.x]\nssh = \"x\"\n\n[locations.a$b]\ntype = \"filesystem\"\nnode = \"x\"\nroot = \"/data\"\n",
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

func TestLoadRejectsWrongTypesWithoutPanicking(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.toml")
	if err := os.WriteFile(path, []byte("[nodes.gamma]\nssh = true\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := Load(path); err == nil {
		t.Fatal("expected a type error")
	}
}

func TestLoadRequiresCompleteLocations(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.toml")
	body := "[nodes.gamma]\nssh = \"gamma\"\n\n[locations.work]\ntype = \"filesystem\"\nnode = \"gamma\"\n"
	if err := os.WriteFile(path, []byte(body), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := Load(path); err == nil {
		t.Fatal("expected missing root to be rejected")
	}
}

func TestLoadRejectsUnusedRemoteLocationKey(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.toml")
	body := "[nodes.gamma]\nssh = \"gamma\"\n\n[locations.work]\ntype = \"filesystem\"\nnode = \"gamma\"\nroot = \"/data\"\nremote = \"s3:bucket\"\n"
	if err := os.WriteFile(path, []byte(body), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := Load(path); err == nil {
		t.Fatal("expected unused remote key to be rejected")
	}
}

func TestLoadRejectsUnsupportedTOML(t *testing.T) {
	for _, body := range []string{
		"[nodes.gamma]\nssh = gamma\n",
		"[nodes.gamma]\nssh = \"gamma\"\nkeys = [\"a\"]\n",
		"[nodes.gamma.extra]\nssh = \"gamma\"\n",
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

func TestLoadProxyJump(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.toml")
	body := "[nodes.jump]\nssh = \"jump\"\n\n[nodes.source]\nssh = \"source\"\nproxy_jump = \"jump\"\n"
	if err := os.WriteFile(path, []byte(body), 0600); err != nil {
		t.Fatal(err)
	}
	c, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if c.Nodes["source"].ProxyJump != "jump" {
		t.Fatalf("proxy_jump = %q", c.Nodes["source"].ProxyJump)
	}
}

func TestLoadRejectsInvalidProxyJump(t *testing.T) {
	for _, body := range []string{
		"[nodes.source]\nssh = \"source\"\nproxy_jump = \"missing\"\n",
		"[nodes.source]\nssh = \"source\"\nproxy_jump = \"source\"\n",
		"[nodes.jump]\nssh = \"jump\"\nproxy_jump = \"source\"\n\n[nodes.source]\nssh = \"source\"\nproxy_jump = \"jump\"\n",
		"[nodes.source]\nssh = \"source\"\nproxy_jump = \"jump host\"\n",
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

func TestLoadKeepsHashInsideQuotedRoot(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.toml")
	body := "[nodes.gamma]\nssh = \"gamma\"\n\n[locations.work]\ntype = \"filesystem\"\nnode = \"gamma\"\nroot = \"/data/set#1\"\n"
	if err := os.WriteFile(path, []byte(body), 0600); err != nil {
		t.Fatal(err)
	}
	c, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if c.Locations["work"].Root != "/data/set#1" {
		t.Fatalf("root = %q", c.Locations["work"].Root)
	}
}
