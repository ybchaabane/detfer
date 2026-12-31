//go:build linux

package process

import (
	"os/exec"
	"syscall"
)

func DetachOnParentDeath(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{Pdeathsig: syscall.SIGTERM}
}
