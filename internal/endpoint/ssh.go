package endpoint

import (
	"context"
	"fmt"
	"strconv"
	"strings"

	"github.com/ybchaabane/detfer/internal/model"
	"github.com/ybchaabane/detfer/internal/process"
)

type SSHConfig struct {
	Alias    string
	HostName string
	User     string
	Port     string
	Identity string
}

func Resolve(ctx context.Context, runner process.Runner, alias string) (SSHConfig, error) {
	result, err := runner.Run(ctx, process.Command{Program: "ssh", Args: []string{"-G", alias}})
	if err != nil {
		return SSHConfig{}, fmt.Errorf("resolve SSH host %q: %w", alias, err)
	}
	resolved := SSHConfig{Alias: alias}
	for _, line := range strings.Split(string(result.Stdout), "\n") {
		fields := strings.Fields(line)
		if len(fields) < 2 {
			continue
		}
		switch fields[0] {
		case "hostname":
			resolved.HostName = fields[1]
		case "user":
			resolved.User = fields[1]
		case "port":
			resolved.Port = fields[1]
		case "identityfile":
			if resolved.Identity == "" {
				resolved.Identity = fields[1]
			}
		}
	}
	if resolved.HostName == "" {
		return SSHConfig{}, fmt.Errorf("SSH host %q resolved without hostname", alias)
	}
	return resolved, nil
}

func Command(node model.Node, remoteArgs ...string) process.Command {
	args := make([]string, 0, len(remoteArgs)+5)
	args = append(args, "-T", "-o", "BatchMode=yes")
	if node.ForwardAgent {
		// A pre-existing multiplexed master may have been created without
		// forwarding and cannot be upgraded for this session.
		args = append(args, "-o", "ForwardAgent=yes", "-o", "ControlPath=none")
	}
	args = append(args, node.SSH)
	args = append(args, remoteArgs...)
	return process.Command{Program: "ssh", Args: args}
}

func BatchCommand(node model.Node, managedConfig string, target string, remoteArgs ...string) process.Command {
	args := []string{"-T", "-F", managedConfig, "-o", "BatchMode=yes", target}
	args = append(args, remoteArgs...)
	return process.Command{Program: "ssh", Args: args}
}

func ParseProbeValue(result process.Result) (string, error) {
	value := strings.TrimSpace(string(result.Stdout))
	if value == "" {
		return "", fmt.Errorf("remote probe returned no value")
	}
	return value, nil
}

func ParsePort(value string) error {
	port, err := strconv.Atoi(value)
	if err != nil || port < 1 || port > 65535 {
		return fmt.Errorf("invalid SSH port %q", value)
	}
	return nil
}
