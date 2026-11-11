package sshconfig

import (
	"strings"
	"testing"
)

func TestRenderUsesPublicSelector(t *testing.T) {
	got, err := Render([]Host{{Alias: "alpha", HostName: "login.example", User: "u1", PublicKey: "alpha.pub"}}, "/home/u/.config/remote-xfer/ssh")
	if err != nil {
		t.Fatal(err)
	}
	want := "Host alpha\n    HostName login.example\n    User u1\n    IdentityFile /home/u/.config/remote-xfer/ssh/keys/alpha.pub\n    IdentitiesOnly yes\n\n"
	if got != want {
		t.Fatalf("config mismatch:\n%s", got)
	}
}

func TestRenderIncludesAllTargets(t *testing.T) {
	got, err := Render([]Host{{Alias: "alpha", HostName: "alpha-login.example", PublicKey: "alpha.pub"}, {Alias: "beta", HostName: "beta-login.example", PublicKey: "beta.pub"}}, "/home/u/.config/remote-xfer/ssh")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(got, "Host alpha") || !strings.Contains(got, "Host beta") {
		t.Fatalf("combined config omitted target: %s", got)
	}
}

func TestRenderUsesToolOwnedKnownHosts(t *testing.T) {
	got, err := Render([]Host{{Alias: "alpha", HostName: "alpha-login.example", PublicKey: "alpha.pub", KnownHosts: "/home/u/.config/remote-xfer/ssh/known_hosts"}}, "/home/u/.config/remote-xfer/ssh")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(got, "UserKnownHostsFile /home/u/.config/remote-xfer/ssh/known_hosts") {
		t.Fatalf("known_hosts directive missing: %s", got)
	}
}
