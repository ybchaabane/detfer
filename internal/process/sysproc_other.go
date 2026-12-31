//go:build !linux

package process

import "os/exec"

func DetachOnParentDeath(cmd *exec.Cmd) {}
