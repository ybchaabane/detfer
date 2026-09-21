package sshconfig

import "testing"

func TestRenderUsesPublicSelector(t *testing.T) {
	got, err := Render([]Host{{Alias: "alpha", HostName: "login.example", User: "u1", PublicKey: "alpha.pub"}}, "/home/u/.config/ssh-xfer/ssh")
	if err != nil {
		t.Fatal(err)
	}
	want := "Host alpha\n    HostName login.example\n    User u1\n    IdentityFile /home/u/.config/ssh-xfer/ssh/keys/alpha.pub\n    IdentitiesOnly yes\n\n"
	if got != want {
		t.Fatalf("config mismatch:\n%s", got)
	}
}
