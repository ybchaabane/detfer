package preview

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/ybchaabane/detfer/internal/process"
	"github.com/ybchaabane/detfer/internal/protocol"
)

type Space struct {
	SourceBytes   int64
	DestFreeBytes int64
	Known         bool
}

// Measure reports the source size and destination free space. Failures leave
// the result unknown so a dry-run can still show the rsync preview.
func Measure(ctx context.Context, runner process.Runner, spec protocol.TransferSpec, source, destination string) Space {
	if runner == nil {
		runner = process.OSRunner{}
	}
	sourceBytes, err := sourceSize(ctx, runner, spec, source)
	if err != nil {
		return Space{}
	}
	free, err := destFree(ctx, runner, destination)
	if err != nil {
		return Space{}
	}
	return Space{SourceBytes: sourceBytes, DestFreeBytes: free, Known: true}
}

func sourceSize(ctx context.Context, runner process.Runner, spec protocol.TransferSpec, source string) (int64, error) {
	if spec.Local {
		return parseDu(runner, ctx, process.Command{Program: "du", Args: []string{"-sb", "--", source}})
	}
	alias, path, ok := strings.Cut(source, ":")
	if !ok || alias == "" || !strings.HasPrefix(path, "/") || spec.ManagedConfig == "" {
		return 0, fmt.Errorf("remote source is required")
	}
	return parseDu(runner, ctx, process.Command{
		Program: "ssh",
		Args:    []string{"-T", "-F", spec.ManagedConfig, "-o", "BatchMode=yes", alias, "du", "-sb", "--", path},
	})
}

func destFree(ctx context.Context, runner process.Runner, destination string) (int64, error) {
	path := destination
	for {
		if _, err := os.Stat(path); err == nil {
			break
		} else if !os.IsNotExist(err) {
			return 0, err
		}
		parent := filepath.Dir(path)
		if parent == path {
			return 0, fmt.Errorf("no existing destination parent")
		}
		path = parent
	}
	result, err := runner.Run(ctx, process.Command{Program: "df", Args: []string{"-PB1", "--", path}})
	if err != nil {
		return 0, err
	}
	return parseDf(string(result.Stdout))
}

func parseDu(runner process.Runner, ctx context.Context, command process.Command) (int64, error) {
	result, err := runner.Run(ctx, command)
	if err != nil {
		return 0, err
	}
	fields := strings.Fields(string(result.Stdout))
	if len(fields) == 0 {
		return 0, fmt.Errorf("du returned no size")
	}
	return strconv.ParseInt(fields[0], 10, 64)
}

func parseDf(output string) (int64, error) {
	lines := strings.Split(strings.TrimSpace(output), "\n")
	if len(lines) < 2 {
		return 0, fmt.Errorf("df returned no filesystem line")
	}
	fields := strings.Fields(lines[len(lines)-1])
	if len(fields) < 4 {
		return 0, fmt.Errorf("df output is incomplete")
	}
	return strconv.ParseInt(fields[3], 10, 64)
}
