package sshconfig

import "testing"

func TestValidatePublicKeyPath(t *testing.T) {
	if err := ValidatePublicKeyPath("id_ed25519.pub"); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{"id_ed25519", "private-key", "identity.pem"} {
		if err := ValidatePublicKeyPath(path); err == nil {
			t.Fatalf("accepted private/non-public path %q", path)
		}
	}
}
