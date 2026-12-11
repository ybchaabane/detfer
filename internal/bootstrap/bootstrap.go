package bootstrap

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/ybchaabane/detfer/internal/bootstrap/install"
	"github.com/ybchaabane/detfer/internal/bootstrap/sshconfig"
	"github.com/ybchaabane/detfer/internal/endpoint"
	"github.com/ybchaabane/detfer/internal/model"
	"github.com/ybchaabane/detfer/internal/process"
)

const toolName = "route-xfer"

var safePath = regexp.MustCompile(`^/[A-Za-z0-9._/+:-]+$`)

type Service struct {
	Runner  process.Runner
	Version string
	Binary  string
}

type Target struct {
	Node       model.Node
	Config     endpoint.SSHConfig
	KnownHosts []byte
}

func (s Service) Setup(ctx context.Context, executor model.Node, targets []Target) error {
	if s.Runner == nil {
		return fmt.Errorf("bootstrap runner is required")
	}
	if s.Version == "" || s.Binary == "" {
		return fmt.Errorf("bootstrap version and binary are required")
	}
	if !safeAlias(executor.SSH) {
		return fmt.Errorf("unsafe executor SSH alias %q", executor.SSH)
	}
	platform, err := s.remotePlatform(ctx, executor)
	if err != nil {
		return err
	}
	if platform == "" {
		return fmt.Errorf("remote platform detection returned empty result")
	}
	home, err := s.remoteHome(ctx, executor)
	if err != nil {
		return err
	}
	binary, err := os.ReadFile(s.Binary)
	if err != nil {
		return fmt.Errorf("read runtime: %w", err)
	}
	digest := sha256.Sum256(binary)
	identity := s.Version + "-" + hex.EncodeToString(digest[:8])
	if !regexp.MustCompile(`^[A-Za-z0-9._-]+$`).MatchString(identity) {
		return fmt.Errorf("unsafe runtime version %q", s.Version)
	}
	versioned, current := install.Paths(home, identity, toolName)
	if err := s.installAt(ctx, executor, versioned, current, hex.EncodeToString(digest[:])); err != nil {
		return err
	}
	if len(targets) > 0 {
		if err := s.configureTargets(ctx, executor, home, targets); err != nil {
			return err
		}
	}
	if failures := s.Doctor(ctx, executor, targets); len(failures) > 0 {
		messages := make([]string, 0, len(failures))
		for _, failure := range failures {
			messages = append(messages, failure.Error())
		}
		return fmt.Errorf("bootstrap validation failed: %s", strings.Join(messages, "; "))
	}
	return nil
}

func (s Service) Doctor(ctx context.Context, executor model.Node, targets []Target) []error {
	var failures []error
	if s.Runner == nil {
		return []error{fmt.Errorf("bootstrap runner is required")}
	}
	if _, err := s.remotePlatform(ctx, executor); err != nil {
		failures = append(failures, err)
		return failures
	}
	home, err := s.remoteHome(ctx, executor)
	if err != nil {
		failures = append(failures, err)
		return failures
	}
	managed := filepath.Join(home, ".config/route-xfer/ssh/config")
	if len(targets) > 0 {
		if _, err := s.Runner.Run(ctx, endpoint.Command(executor, "test", "-S", "$SSH_AUTH_SOCK")); err != nil {
			failures = append(failures, fmt.Errorf("forwarded SSH agent unavailable: %w", err))
		}
		if _, err := s.Runner.Run(ctx, endpoint.Command(executor, "ssh-add", "-L")); err != nil {
			failures = append(failures, fmt.Errorf("forwarded SSH identities unavailable: %w", err))
		}
	}
	if _, err := s.Runner.Run(ctx, endpoint.Command(executor, filepath.Join(home, ".local/bin/route-xfer"), "version", "--json")); err != nil {
		failures = append(failures, fmt.Errorf("remote runtime unavailable: %w", err))
	}
	if _, err := s.Runner.Run(ctx, endpoint.Command(executor, "rsync", "--version")); err != nil {
		failures = append(failures, fmt.Errorf("remote rsync unavailable: %w", err))
	}
	if len(targets) > 0 {
		if _, err := s.Runner.Run(ctx, endpoint.Command(executor, "test", "-r", managed)); err != nil {
			failures = append(failures, fmt.Errorf("managed SSH config: %w", err))
		}
	}
	for _, target := range targets {
		if err := sshconfig.ValidatePublicKeyPath(target.Node.PublicKey); err != nil {
			failures = append(failures, err)
			continue
		}
		if _, err := s.Runner.Run(ctx, endpoint.Command(executor, "ssh", "-T", "-F", managed, "-o", "BatchMode=yes", target.Node.Name, "true")); err != nil {
			failures = append(failures, fmt.Errorf("%s second-hop authentication: %w", target.Node.Name, err))
		}
	}
	return failures
}

func (s Service) remoteHome(ctx context.Context, node model.Node) (string, error) {
	result, err := s.Runner.Run(ctx, endpoint.Command(node, "printf", "%s", "$HOME"))
	if err != nil {
		return "", fmt.Errorf("detect remote home: %w", err)
	}
	home, err := endpoint.ParseProbeValue(result)
	if err != nil {
		return "", err
	}
	if !safePath.MatchString(home) {
		return "", fmt.Errorf("remote home path is unsafe: %q", home)
	}
	return home, nil
}

func (s Service) remotePlatform(ctx context.Context, node model.Node) (string, error) {
	osResult, err := s.Runner.Run(ctx, endpoint.Command(node, "uname", "-s"))
	if err != nil {
		return "", fmt.Errorf("detect remote OS: %w", err)
	}
	archResult, err := s.Runner.Run(ctx, endpoint.Command(node, "uname", "-m"))
	if err != nil {
		return "", fmt.Errorf("detect remote architecture: %w", err)
	}
	osName, err := endpoint.ParseProbeValue(osResult)
	if err != nil {
		return "", err
	}
	arch, err := endpoint.ParseProbeValue(archResult)
	if err != nil {
		return "", err
	}
	return install.Platform(osName, arch)
}

func (s Service) installAt(ctx context.Context, node model.Node, versioned, current, digest string) error {
	if !safePath.MatchString(versioned) || !safePath.MatchString(current) {
		return fmt.Errorf("unsafe generated installation path")
	}
	tmp := fmt.Sprintf("%s.tmp.%d", versioned, time.Now().UnixNano())
	link := fmt.Sprintf("%s.tmp.%d", current, time.Now().UnixNano())
	if _, err := s.Runner.Run(ctx, endpoint.Command(node, "mkdir", "-p", filepath.Dir(versioned))); err != nil {
		return fmt.Errorf("create runtime directory: %w", err)
	}
	if err := s.copy(ctx, s.Binary, node.SSH+":"+tmp); err != nil {
		return fmt.Errorf("upload runtime: %w", err)
	}
	installScript := "set -e; chmod 700 -- " + shellQuote(tmp) +
		"; printf '%s  %s\\n' " + shellQuote(digest) + " " + shellQuote(tmp) + " | sha256sum -c - >/dev/null" +
		"; " + shellQuote(tmp) + " version --json >/dev/null" +
		"; if test -e " + shellQuote(versioned) + "; then printf '%s  %s\\n' " + shellQuote(digest) + " " + shellQuote(versioned) + " | sha256sum -c - >/dev/null; rm -- " + shellQuote(tmp) + "; else mv -- " + shellQuote(tmp) + " " + shellQuote(versioned) + "; fi" +
		"; mkdir -p -- " + shellQuote(filepath.Dir(current)) +
		"; ln -s -- " + shellQuote(versioned) + " " + shellQuote(link) +
		"; mv -Tf -- " + shellQuote(link) + " " + shellQuote(current)
	lock := filepath.Join(filepath.Dir(filepath.Dir(versioned)), ".install.lock")
	command := "flock -x " + shellQuote(lock) + " sh -c " + shellQuote(installScript)
	if _, err := s.Runner.Run(ctx, endpoint.Command(node, "sh", "-c", shellQuote(command))); err != nil {
		return fmt.Errorf("validate and activate runtime: %w", err)
	}
	return nil
}

func (s Service) configureTargets(ctx context.Context, executor model.Node, home string, targets []Target) error {
	managedDir := filepath.Join(home, ".config/route-xfer/ssh")
	if _, err := s.Runner.Run(ctx, endpoint.Command(executor, "mkdir", "-p", filepath.Join(managedDir, "keys"))); err != nil {
		return fmt.Errorf("create managed SSH directory: %w", err)
	}
	hosts := make([]sshconfig.Host, 0, len(targets))
	var knownHosts []byte
	for _, target := range targets {
		if err := sshconfig.ValidatePublicKeyPath(target.Node.PublicKey); err != nil {
			return err
		}
		if !safeAlias(target.Node.Name) {
			return fmt.Errorf("unsafe target alias %q", target.Node.Name)
		}
		if err := s.copy(ctx, target.Node.PublicKey, executor.SSH+":"+managedDir+"/keys/"+filepath.Base(target.Node.PublicKey)); err != nil {
			return fmt.Errorf("upload %s public key: %w", target.Node.Name, err)
		}
		if len(target.KnownHosts) == 0 {
			return fmt.Errorf("no verified host keys available for %s; connect to it from the controller first", target.Node.Name)
		}
		knownHosts = append(knownHosts, target.KnownHosts...)
		host := sshconfig.FromNode(target.Node, target.Config.HostName, target.Config.User, target.Config.Port)
		host.KnownHosts = filepath.Join(managedDir, "known_hosts")
		hosts = append(hosts, host)
	}
	knownHostsPath := filepath.Join(managedDir, "known_hosts")
	if len(knownHosts) > 0 {
		tmpKnownHosts, err := os.CreateTemp("", "route-xfer-known-hosts-")
		if err != nil {
			return fmt.Errorf("create known_hosts staging file: %w", err)
		}
		tmpKnownHostsName := tmpKnownHosts.Name()
		defer os.Remove(tmpKnownHostsName)
		if _, err := tmpKnownHosts.Write(knownHosts); err != nil {
			tmpKnownHosts.Close()
			return fmt.Errorf("stage known_hosts: %w", err)
		}
		if err := tmpKnownHosts.Close(); err != nil {
			return fmt.Errorf("close known_hosts staging file: %w", err)
		}
		if err := s.copy(ctx, tmpKnownHostsName, executor.SSH+":"+knownHostsPath+".tmp"); err != nil {
			return fmt.Errorf("upload known_hosts: %w", err)
		}
		if _, err := s.Runner.Run(ctx, endpoint.Command(executor, "chmod", "600", knownHostsPath+".tmp")); err != nil {
			return fmt.Errorf("protect known_hosts: %w", err)
		}
		if _, err := s.Runner.Run(ctx, endpoint.Command(executor, "mv", "-f", knownHostsPath+".tmp", knownHostsPath)); err != nil {
			return fmt.Errorf("activate known_hosts: %w", err)
		}
	}
	config, err := sshconfig.Render(hosts, managedDir)
	if err != nil {
		return err
	}
	tmp, err := os.CreateTemp("", "route-xfer-ssh-config-")
	if err != nil {
		return fmt.Errorf("create managed SSH config staging file: %w", err)
	}
	tmpName := tmp.Name()
	defer os.Remove(tmpName)
	if _, err := tmp.WriteString(config); err != nil {
		tmp.Close()
		return fmt.Errorf("stage managed SSH config: %w", err)
	}
	if err := tmp.Close(); err != nil {
		return fmt.Errorf("close managed SSH config staging file: %w", err)
	}
	configPath := filepath.Join(managedDir, "config")
	if err := s.copy(ctx, tmpName, executor.SSH+":"+configPath+".tmp"); err != nil {
		return fmt.Errorf("upload managed SSH config: %w", err)
	}
	if _, err := s.Runner.Run(ctx, endpoint.Command(executor, "chmod", "600", configPath+".tmp")); err != nil {
		return fmt.Errorf("protect managed SSH config: %w", err)
	}
	if _, err := s.Runner.Run(ctx, endpoint.Command(executor, "mv", "-f", configPath+".tmp", configPath)); err != nil {
		return fmt.Errorf("activate managed SSH config: %w", err)
	}
	return nil
}

func (s Service) copy(ctx context.Context, local, remote string) error {
	if local == "" || strings.HasPrefix(local, "-") {
		return fmt.Errorf("unsafe local upload path %q", local)
	}
	_, err := s.Runner.Run(ctx, process.Command{Program: "scp", Args: []string{local, remote}})
	return err
}
func safeAlias(s string) bool    { return s != "" && !strings.ContainsAny(s, " \t\r\n;|&$`'\"") }
func shellQuote(s string) string { return "'" + strings.ReplaceAll(s, "'", "'\\''") + "'" }
