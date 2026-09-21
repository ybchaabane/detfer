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

type Result struct {
	Stdout []byte
	Stderr []byte
	Code   int
}

type Runner interface {
	Run(context.Context, Command) (Result, error)
}

type OSRunner struct{}

func (OSRunner) Run(ctx context.Context, command Command) (Result, error) {
	cmd := command.Exec(ctx)
	stdout, err := cmd.Output()
	result := Result{Stdout: stdout}
	if err == nil {
		return result, nil
	}
	if exitErr, ok := err.(*exec.ExitError); ok {
		result.Stderr = exitErr.Stderr
		result.Code = exitErr.ExitCode()
	}
	return result, err
}
