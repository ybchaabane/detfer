//go:build linux

package process

import (
	"os/exec"
	"syscall"
	"testing"
)

func TestDetachOnParentDeathSetsPdeathsig(t *testing.T) {
	cmd := exec.Command("true")
	DetachOnParentDeath(cmd)
	if cmd.SysProcAttr == nil || cmd.SysProcAttr.Pdeathsig != syscall.SIGTERM {
		t.Fatalf("sysproc = %+v", cmd.SysProcAttr)
	}
}
