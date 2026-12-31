package rsync

import "testing"

func TestParseProgress(t *testing.T) {
	got, ok := ParseProgress("  1,024  25%   1.2MB/s    0:00:01")
	if !ok {
		t.Fatal("expected progress")
	}
	if got.BytesTransferred != 1024 || got.Percent != 25 || got.TotalBytes != 4096 {
		t.Fatalf("progress = %+v", got)
	}
	got, ok = ParseProgress("        426,044B   6%    391KB/s    0:00:15")
	if !ok {
		t.Fatal("expected progress with a byte suffix")
	}
	if got.BytesTransferred != 426044 || got.Percent != 6 {
		t.Fatalf("suffixed progress = %+v", got)
	}
}

func TestParseProgressRejectsMalformedOutput(t *testing.T) {
	for _, line := range []string{"", "filename 1.2MB/s", "1024 %"} {
		if _, ok := ParseProgress(line); ok {
			t.Fatalf("expected malformed progress to be rejected: %q", line)
		}
	}
}
