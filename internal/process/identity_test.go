package process

import (
	"os"
	"testing"
)

func TestIdentityReadsCurrentProcess(t *testing.T) {
	if _, err := os.Stat("/proc"); err != nil {
		t.Skip("/proc is required")
	}
	start, alive, err := Identity(os.Getpid())
	if err != nil {
		t.Fatal(err)
	}
	if start == "" || !alive {
		t.Fatalf("start=%q alive=%t", start, alive)
	}
	info, err := Inspect(os.Getpid())
	if err != nil {
		t.Fatal(err)
	}
	if info.Start != start || info.Group == 0 || info.Session == 0 {
		t.Fatalf("inspect = %+v", info)
	}
}

func TestIdentityIgnoresMissingAndInvalidPIDs(t *testing.T) {
	if _, err := os.Stat("/proc"); err != nil {
		t.Skip("/proc is required")
	}
	for _, pid := range []int{0, -1, 1 << 30} {
		start, alive, err := Identity(pid)
		if err != nil {
			t.Fatalf("pid %d: %v", pid, err)
		}
		if start != "" || alive {
			t.Fatalf("pid %d: start=%q alive=%t", pid, start, alive)
		}
	}
}
