package process

import (
	"context"
	"os"
	"os/exec"
)

type Command struct {
	Program string
	Args    []string
	Env     []string
	Dir     string
}

func (c Command) Exec(ctx context.Context) *exec.Cmd {
	cmd := exec.CommandContext(ctx, c.Program, c.Args...)
	cmd.Env = append(os.Environ(), c.Env...)
	cmd.Dir = c.Dir
	return cmd
}
