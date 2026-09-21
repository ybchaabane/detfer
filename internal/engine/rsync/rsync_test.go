package rsync

import "testing"

func TestCommandDoesNotUseShell(t *testing.T) {
	c := Command("source path/; touch compromised", "-destination/$HOME")
	if c.Program != "rsync" {
		t.Fatalf("program = %q", c.Program)
	}
	if len(c.Args) != 6 || c.Args[4] != "source path/; touch compromised" || c.Args[5] != "-destination/$HOME" {
		t.Fatalf("unexpected argv: %#v", c.Args)
	}
}
