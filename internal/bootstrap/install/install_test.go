package install

import "testing"

func TestPlatform(t *testing.T) {
	for _, tc := range []struct{ s, m, want string }{{"Linux", "x86_64", "linux-amd64"}, {"Linux", "aarch64", "linux-arm64"}} {
		got, err := Platform(tc.s, tc.m)
		if err != nil || got != tc.want {
			t.Fatalf("Platform(%q,%q) = %q, %v", tc.s, tc.m, got, err)
		}
	}
}
func TestPathsVersioned(t *testing.T) {
	got, current := Paths("/home/u", "0.1.0", "remote-xfer")
	if got != "/home/u/.local/libexec/remote-xfer/versions/0.1.0/remote-xfer" || current != "/home/u/.local/bin/remote-xfer" {
		t.Fatalf("unexpected paths: %q %q", got, current)
	}
}
