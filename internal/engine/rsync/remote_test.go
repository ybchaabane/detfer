package rsync

import "testing"

func TestRemotePullKeepsPathsOutOfSSHOption(t *testing.T) {
	c := RemotePull("/home/u/.config/ssh-xfer/ssh/config", "alpha:/data/a b", "/project/a b")
	if c.Program != "rsync" || c.Args[4] != "ssh -F /home/u/.config/ssh-xfer/ssh/config" || c.Args[6] != "alpha:/data/a b" || c.Args[7] != "/project/a b" {
		t.Fatalf("unexpected command: %#v", c)
	}
}
