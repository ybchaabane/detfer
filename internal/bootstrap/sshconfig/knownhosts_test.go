package sshconfig

import "testing"

func TestExtractKnownHostsDropsComments(t *testing.T) {
	got, err := ExtractKnownHosts([]byte("# Host example found: line 1\nexample ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIA==\n"))
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != "example ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIA==\n" {
		t.Fatalf("records = %q", got)
	}
}

func TestExtractKnownHostsRejectsEmptyOutput(t *testing.T) {
	if _, err := ExtractKnownHosts([]byte("# no matches\n")); err == nil {
		t.Fatal("expected no-record error")
	}
}
