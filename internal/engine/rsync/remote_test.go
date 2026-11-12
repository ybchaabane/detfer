package rsync

import "testing"

func TestRemotePullKeepsPathsOutOfSSHOption(t *testing.T) {
	c := RemotePull("/home/u/.config/route-xfer/ssh/config", "alpha:/data/a b", "/project/a b")
	if c.Program != "rsync" || c.Args[4] != "ssh -F /home/u/.config/route-xfer/ssh/config" || c.Args[6] != "alpha:/data/a b" || c.Args[7] != "/project/a b" {
		t.Fatalf("unexpected command: %#v", c)
	}
}

func TestRemotePullOptions(t *testing.T) {
	c := RemotePullWithOptions("/home/u/config", "alpha:/data", "/project", Options{DryRun: true, Contents: true, Progress: true})
	want := []string{"--archive", "--partial", "--protect-args", "--dry-run", "--info=progress2", "-e", "ssh -F /home/u/config", "--", "alpha:/data/", "/project"}
	if len(c.Args) != len(want) {
		t.Fatalf("args = %#v, want %#v", c.Args, want)
	}
	for i := range want {
		if c.Args[i] != want[i] {
			t.Fatalf("args[%d] = %q, want %q", i, c.Args[i], want[i])
		}
	}
}

func TestLocalCopyDoesNotUseSSH(t *testing.T) {
	c := LocalCopyWithOptions("/data/source", "/data/destination", Options{DryRun: true, Contents: true})
	want := []string{"--archive", "--partial", "--protect-args", "--dry-run", "--", "/data/source/", "/data/destination"}
	if len(c.Args) != len(want) {
		t.Fatalf("args = %#v, want %#v", c.Args, want)
	}
	for i := range want {
		if c.Args[i] != want[i] {
			t.Fatalf("args[%d] = %q, want %q", i, c.Args[i], want[i])
		}
	}
}
