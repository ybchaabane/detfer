package process

import (
	"bytes"
	"context"
	"io"
	"os"
	"os/exec"
)

type Command struct {
	Program      string
	Args         []string
	Env          []string
	Dir          string
	Stdin        []byte
	StdoutFile   *os.File
	StderrFile   *os.File
	StdoutWriter io.Writer
	StderrWriter io.Writer
}

func (c Command) Exec(ctx context.Context) *exec.Cmd {
	cmd := exec.CommandContext(ctx, c.Program, c.Args...)
	cmd.Env = append(os.Environ(), c.Env...)
	cmd.Dir = c.Dir
	if c.Stdin != nil {
		cmd.Stdin = bytes.NewReader(c.Stdin)
	}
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
	if command.StdoutWriter != nil || command.StderrWriter != nil {
		cmd.Stdout = command.StdoutWriter
		cmd.Stderr = command.StderrWriter
		err := cmd.Run()
		result := Result{}
		if exitErr, ok := err.(*exec.ExitError); ok {
			result.Code = exitErr.ExitCode()
		}
		return result, err
	}
	if command.StdoutFile != nil || command.StderrFile != nil {
		cmd.Stdout = command.StdoutFile
		cmd.Stderr = command.StderrFile
		err := cmd.Run()
		result := Result{}
		if exitErr, ok := err.(*exec.ExitError); ok {
			result.Code = exitErr.ExitCode()
		}
		return result, err
	}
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
