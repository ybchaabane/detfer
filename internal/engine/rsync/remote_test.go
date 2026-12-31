package rsync

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/ybchaabane/detfer/internal/process"
)

func TestRemotePullKeepsPathsOutOfSSHOption(t *testing.T) {
	c := RemotePull("/home/u/.config/detfer/ssh/config", "alpha:/data/a b", "/project/a b")
	if c.Program != "rsync" || c.Args[4] != "ssh -F /home/u/.config/detfer/ssh/config -o BatchMode=yes" || c.Args[6] != "alpha:/data/a b" || c.Args[7] != "/project/a b" {
		t.Fatalf("unexpected command: %#v", c)
	}
}

func TestRemotePullOptions(t *testing.T) {
	c := RemotePullWithOptions("/home/u/config", "alpha:/data", "/project", Options{DryRun: true, Contents: true, Progress: true})
	want := []string{"--archive", "--partial", "--protect-args", "--dry-run", "--out-format=%i %n", "--info=progress2", "-e", "ssh -F /home/u/config -o BatchMode=yes", "--", "alpha:/data/", "/project"}
	if len(c.Args) != len(want) {
		t.Fatalf("args = %#v, want %#v", c.Args, want)
	}
	for i := range want {
		if c.Args[i] != want[i] {
			t.Fatalf("args[%d] = %q, want %q", i, c.Args[i], want[i])
		}
	}
	verbose := RemotePullWithOptions("/home/u/config", "alpha:/data", "/project", Options{VerboseSSH: true})
	if verbose.Args[4] != "ssh -F /home/u/config -o BatchMode=yes -v" {
		t.Fatalf("verbose ssh = %q", verbose.Args[4])
	}
}

func TestRemotePushKeepsPathsOutOfSSHOption(t *testing.T) {
	c := RemotePushWithOptions("/home/u/.config/detfer/ssh/config", "/work/a b", "gamma:/project/a b", Options{})
	if c.Program != "rsync" || c.Args[4] != "ssh -F /home/u/.config/detfer/ssh/config -o BatchMode=yes" || c.Args[6] != "/work/a b" || c.Args[7] != "gamma:/project/a b" {
		t.Fatalf("unexpected command: %#v", c)
	}
}

func TestAllowlistedFlagsArePassedAsArguments(t *testing.T) {
	c := LocalCopyWithOptions("/data/source", "/data/destination", Options{Exclude: []string{"*.tmp", "cache/"}, BWLimit: "10m", Compress: true, Checksum: true})
	joined := strings.Join(c.Args, " ")
	for _, want := range []string{"--exclude=*.tmp", "--exclude=cache/", "--bwlimit=10m", "--compress", "--checksum"} {
		if !strings.Contains(joined, want) {
			t.Fatalf("args = %#v missing %s", c.Args, want)
		}
	}
	if err := ValidateFlags([]string{""}, ""); err == nil {
		t.Fatal("expected empty exclude to fail")
	}
	if err := ValidateFlags(nil, "fast"); err == nil {
		t.Fatal("expected invalid bwlimit to fail")
	}
}

func TestLocalCopyDoesNotUseSSH(t *testing.T) {
	c := LocalCopyWithOptions("/data/source", "/data/destination", Options{DryRun: true, Contents: true})
	want := []string{"--archive", "--partial", "--protect-args", "--dry-run", "--out-format=%i %n", "--", "/data/source/", "/data/destination"}
	if len(c.Args) != len(want) {
		t.Fatalf("args = %#v, want %#v", c.Args, want)
	}
	for i := range want {
		if c.Args[i] != want[i] {
			t.Fatalf("args[%d] = %q, want %q", i, c.Args[i], want[i])
		}
	}
}

func TestLocalDryRunItemizesWithoutWriting(t *testing.T) {
	if _, err := exec.LookPath("rsync"); err != nil {
		t.Skip("rsync is unavailable")
	}
	root := t.TempDir()
	source := filepath.Join(root, "source")
	destination := filepath.Join(root, "destination")
	if err := os.WriteFile(source, []byte("data"), 0600); err != nil {
		t.Fatal(err)
	}
	result, err := (process.OSRunner{}).Run(context.Background(), LocalCopyWithOptions(source, destination, Options{DryRun: true}))
	if err != nil || !strings.Contains(string(result.Stdout), ">f+++++++++ "+filepath.Base(source)) {
		t.Fatalf("dry run = %q, err = %v", result.Stdout, err)
	}
	if _, err := os.Lstat(destination); !os.IsNotExist(err) {
		t.Fatalf("dry run created destination: %v", err)
	}
}
