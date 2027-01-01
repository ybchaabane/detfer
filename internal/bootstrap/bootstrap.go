package bootstrap

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/ybchaabane/detfer/internal/bootstrap/install"
	"github.com/ybchaabane/detfer/internal/bootstrap/sshconfig"
	"github.com/ybchaabane/detfer/internal/endpoint"
	"github.com/ybchaabane/detfer/internal/model"
	"github.com/ybchaabane/detfer/internal/process"
)

const toolName = "detfer"

var safePath = regexp.MustCompile(`^/[A-Za-z0-9._/+:-]+$`)

// SafeRemotePath reports whether a remote path can be passed through a remote
// shell without quoting.
func SafeRemotePath(p string) bool { return safePath.MatchString(p) }

type Service struct {
	Runner  process.Runner
	Version string
	Binary  string
}

type Target struct {
	Node       model.Node
	Config     endpoint.SSHConfig
	KnownHosts []byte
	HopOnly    bool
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
	if len(binary) < 4 || string(binary[:4]) != "\x7fELF" {
		return fmt.Errorf("runtime binary must be a Linux executable")
	}
	digest := sha256.Sum256(binary)
	identity := s.Version + "-" + hex.EncodeToString(digest[:8])
	if !regexp.MustCompile(`^[A-Za-z0-9._-]+$`).MatchString(identity) {
		return fmt.Errorf("unsafe runtime version %q", s.Version)
	}
	versioned, current := install.Paths(home, identity, toolName)
	if err := s.installAt(ctx, executor, home, versioned, current, hex.EncodeToString(digest[:])); err != nil {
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
	if !safeAlias(executor.SSH) || (executor.Name != "" && !safeAlias(executor.Name)) {
		return []error{fmt.Errorf("unsafe executor alias %q", executor.SSH)}
	}
	for _, target := range targets {
		if !safeAlias(target.Node.Name) {
			return []error{fmt.Errorf("unsafe target alias %q", target.Node.Name)}
		}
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
	managed := filepath.Join(home, ".config/detfer/ssh/config")
	if len(targets) > 0 {
		if _, err := s.Runner.Run(ctx, endpoint.Command(executor, "test", "-S", "$SSH_AUTH_SOCK")); err != nil {
			failures = append(failures, fmt.Errorf("forwarded SSH agent unavailable: %w", err))
		}
		if _, err := s.Runner.Run(ctx, endpoint.Command(executor, "ssh-add", "-L")); err != nil {
			failures = append(failures, fmt.Errorf("forwarded SSH identities unavailable: %w", err))
		}
	}
	if _, err := s.Runner.Run(ctx, endpoint.Command(executor, filepath.Join(home, ".local/bin/detfer"), "version", "--json")); err != nil {
		failures = append(failures, fmt.Errorf("remote runtime unavailable: %w", err))
	}
	if _, err := s.Runner.Run(ctx, endpoint.Command(executor, "rsync", "--version")); err != nil {
		failures = append(failures, fmt.Errorf("remote rsync unavailable: %w", err))
	}
	if _, err := s.Runner.Run(ctx, endpoint.Command(executor, "flock", "--version")); err != nil {
		failures = append(failures, fmt.Errorf("remote flock unavailable: %w", err))
	}
	if _, err := s.Runner.Run(ctx, endpoint.Command(executor, "sha256sum", "--version")); err != nil {
		failures = append(failures, fmt.Errorf("remote sha256sum unavailable: %w", err))
	}
	if _, err := s.Runner.Run(ctx, endpoint.Command(executor, "find", "--version")); err != nil {
		failures = append(failures, fmt.Errorf("remote GNU find unavailable: %w", err))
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
			continue
		}
		if target.HopOnly {
			continue
		}
		for _, tool := range [][]string{{"rsync", "--version"}, {"sha256sum", "--version"}, {"find", "--version"}, {"readlink", "--version"}, {"printenv", "PATH"}} {
			args := append([]string{"ssh", "-T", "-F", managed, "-o", "BatchMode=yes", target.Node.Name}, tool...)
			if _, err := s.Runner.Run(ctx, endpoint.Command(executor, args...)); err != nil {
				failures = append(failures, fmt.Errorf("%s %s unavailable: %w", target.Node.Name, tool[0], err))
			}
		}
	}
	return failures
}

const locationRootScript = `set -eu
root_expr=$1
mode=$2
expand_root() {
  input=$1
  output=
  while [ -n "$input" ]; do
    case $input in
      \$\{*)
        rest=${input#\$\{}
        name=${rest%%\}*}
        after=${rest#*\}}
        if [ "$name" = "$rest" ]; then
          echo "invalid environment variable expression near $input" >&2
          exit 1
        fi
        case $name in
          ""|[0-9]*|*[!A-Za-z0-9_]*) echo "invalid environment variable expression near $input" >&2; exit 1 ;;
        esac
        value=$(printenv "$name" || true)
        if [ -z "$value" ]; then
          echo "environment variable $name is unset or empty" >&2
          exit 1
        fi
        output=$output$value
        input=$after
        ;;
      \$[A-Za-z_]*)
        rest=${input#\$}
        name=
        while [ -n "$rest" ]; do
          ch=${rest%"${rest#?}"}
          case $ch in
            [A-Za-z0-9_]) name=$name$ch; rest=${rest#?} ;;
            *) break ;;
          esac
        done
        value=$(printenv "$name" || true)
        if [ -z "$value" ]; then
          echo "environment variable $name is unset or empty" >&2
          exit 1
        fi
        output=$output$value
        input=$rest
        ;;
      \$*)
        echo "invalid environment variable expression near $input" >&2
        exit 1
        ;;
      *)
        output=$output${input%"${input#?}"}
        input=${input#?}
        ;;
    esac
  done
  printf '%s\n' "$output"
}
root=$(expand_root "$root_expr")
case $root in
  /*) ;;
  *) echo "expanded location root is not absolute: $root" >&2; exit 1 ;;
esac
if [ ! -d "$root" ]; then
  echo "location root $root is missing" >&2
  exit 1
fi
if [ ! -r "$root" ] || [ ! -x "$root" ]; then
  echo "location root $root is not readable" >&2
  exit 1
fi
if [ "$mode" = write ] && [ ! -w "$root" ]; then
  echo "location root $root is not writable" >&2
  exit 1
fi`

// CheckLocations expands each relevant location root on its owning host.
// Executor roots must be writable; second-hop roots must be readable.
// Push destinations are checked separately as writable second-hop roots.
func (s Service) CheckLocations(ctx context.Context, executor model.Node, targets []Target, locations []model.Location) []error {
	if s.Runner == nil {
		return []error{fmt.Errorf("bootstrap runner is required")}
	}
	home, err := s.remoteHome(ctx, executor)
	if err != nil {
		return []error{err}
	}
	managed := filepath.Join(home, ".config/detfer/ssh/config")
	targetByName := map[string]Target{}
	for _, target := range targets {
		targetByName[target.Node.Name] = target
	}
	names := make([]string, 0, len(locations))
	byName := map[string]model.Location{}
	for _, location := range locations {
		if location.Node != executor.Name {
			if _, ok := targetByName[location.Node]; !ok {
				continue
			}
		}
		names = append(names, location.Name)
		byName[location.Name] = location
	}
	sort.Strings(names)
	var failures []error
	for _, name := range names {
		location := byName[name]
		mode := "read"
		if location.Node == executor.Name {
			mode = "write"
		}
		if err := s.checkLocationRoot(ctx, executor, managed, targetByName[location.Node], location, mode); err != nil {
			failures = append(failures, fmt.Errorf("location %s: %w", name, err))
		}
	}
	return failures
}

// CheckWritableTargets requires the listed second-hop roots to be writable.
// Source-side push uses this for destination roots that a pull would only read.
func (s Service) CheckWritableTargets(ctx context.Context, executor model.Node, targets []Target, locations []model.Location) []error {
	if s.Runner == nil {
		return []error{fmt.Errorf("bootstrap runner is required")}
	}
	if len(locations) == 0 {
		return nil
	}
	home, err := s.remoteHome(ctx, executor)
	if err != nil {
		return []error{err}
	}
	managed := filepath.Join(home, ".config/detfer/ssh/config")
	targetByName := map[string]Target{}
	for _, target := range targets {
		targetByName[target.Node.Name] = target
	}
	var failures []error
	seen := map[string]bool{}
	for _, location := range locations {
		if location.Node == executor.Name || seen[location.Name] {
			continue
		}
		seen[location.Name] = true
		target, ok := targetByName[location.Node]
		if !ok {
			failures = append(failures, fmt.Errorf("location %s: destination node %s is not a setup target", location.Name, location.Node))
			continue
		}
		if err := s.checkLocationRoot(ctx, executor, managed, target, location, "write"); err != nil {
			failures = append(failures, fmt.Errorf("location %s: %w", location.Name, err))
		}
	}
	return failures
}

func (s Service) checkLocationRoot(ctx context.Context, executor model.Node, managed string, target Target, location model.Location, mode string) error {
	inner := "sh -c " + shellQuote(locationRootScript) + " sh " + shellQuote(location.Root) + " " + shellQuote(mode)
	var command process.Command
	if location.Node != executor.Name {
		if !safeAlias(target.Node.Name) {
			return fmt.Errorf("unsafe target alias %q", target.Node.Name)
		}
		// Controller SSH concatenates remote arguments, and the hop SSH does
		// the same. Quote the hop command for the executor shell so the
		// script and root stay single arguments on the source host.
		hop := "ssh -T -F " + shellQuote(managed) + " -o BatchMode=yes " + shellQuote(target.Node.Name) + " " + shellQuote(inner)
		command = endpoint.Command(executor, "sh", "-c", shellQuote(hop))
	} else {
		command = endpoint.Command(executor, "sh", "-c", shellQuote(inner))
	}
	result, err := s.Runner.Run(ctx, command)
	if err != nil {
		if detail := strings.TrimSpace(string(result.Stderr)); detail != "" {
			return fmt.Errorf("%s", detail)
		}
		return err
	}
	return nil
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

func (s Service) installAt(ctx context.Context, node model.Node, home, versioned, current, digest string) error {
	if !safePath.MatchString(versioned) || !safePath.MatchString(current) {
		return fmt.Errorf("unsafe generated installation path")
	}
	tmp := fmt.Sprintf("%s.tmp.%d", versioned, time.Now().UnixNano())
	link := fmt.Sprintf("%s.tmp.%d", current, time.Now().UnixNano())
	versions := filepath.Dir(filepath.Dir(versioned))
	if err := s.prepareDirs(ctx, node, home, []string{filepath.Dir(versions), versions, filepath.Dir(versioned)}, []string{filepath.Dir(current)}); err != nil {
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
	managedDir := filepath.Join(home, ".config/detfer/ssh")
	if err := s.prepareDirs(ctx, executor, home, []string{filepath.Dir(managedDir), managedDir, filepath.Join(managedDir, "keys")}, nil); err != nil {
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
		if target.Config.Port != "" {
			if err := endpoint.ParsePort(target.Config.Port); err != nil {
				return fmt.Errorf("%s: %w", target.Node.Name, err)
			}
		}
		host := sshconfig.FromNode(target.Node, target.Config.HostName, target.Config.User, target.Config.Port)
		host.KnownHosts = filepath.Join(managedDir, "known_hosts")
		hosts = append(hosts, host)
	}
	knownHostsPath := filepath.Join(managedDir, "known_hosts")
	if len(knownHosts) > 0 {
		tmpKnownHosts, err := os.CreateTemp("", "detfer-known-hosts-")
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
	tmp, err := os.CreateTemp("", "detfer-ssh-config-")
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

// prepareDirsScript creates tool-owned directories as 0700 and refuses to use
// any directory between them and $HOME that another user could rename entries
// in. Otherwise a group member could swap the SSH config or runtime binary.
const prepareDirsScript = `set -e
umask 077
uid=$(id -u)
check() {
  set -- "$1" $(ls -ldnL -- "$1")
  if [ "$4" != "$uid" ]; then echo "$1 is not owned by uid $uid" >&2; exit 1; fi
  case $2 in ?????w*|????????w*) echo "$1 is group- or world-writable" >&2; exit 1;; esac
}
mode=
for arg do
  case $arg in
    --private|--shared|--check) mode=$arg ;;
    *)
      case $mode in
        --private) mkdir -p -- "$arg"; chmod 700 -- "$arg" ;;
        --shared) mkdir -p -- "$arg" ;;
      esac
      check "$arg" ;;
  esac
done`

func (s Service) prepareDirs(ctx context.Context, node model.Node, home string, private, shared []string) error {
	seen := map[string]bool{}
	var ancestors []string
	for _, dir := range append(append([]string{}, private...), shared...) {
		if !safePath.MatchString(dir) || !strings.HasPrefix(dir, home+"/") {
			return fmt.Errorf("unsafe tool directory %q", dir)
		}
		for parent := filepath.Dir(dir); ; parent = filepath.Dir(parent) {
			if !seen[parent] {
				seen[parent] = true
				ancestors = append(ancestors, parent)
			}
			if parent == home || parent == "/" {
				break
			}
		}
	}
	args := []string{"--shared"}
	args = append(args, shared...)
	args = append(args, "--private")
	args = append(args, private...)
	args = append(args, "--check")
	args = append(args, ancestors...)
	remote := []string{"sh", "-c", shellQuote(prepareDirsScript), "sh"}
	for _, arg := range args {
		remote = append(remote, shellQuote(arg))
	}
	_, err := s.Runner.Run(ctx, endpoint.Command(node, remote...))
	return err
}

func (s Service) copy(ctx context.Context, local, remote string) error {
	if local == "" || strings.HasPrefix(local, "-") {
		return fmt.Errorf("unsafe local upload path %q", local)
	}
	_, err := s.Runner.Run(ctx, process.Command{Program: "scp", Args: []string{"-o", "BatchMode=yes", local, remote}})
	return err
}
func safeAlias(s string) bool {
	return s != "" && !strings.HasPrefix(s, "-") && !strings.ContainsAny(s, " \t\r\n;|&$`'\"")
}
func shellQuote(s string) string { return "'" + strings.ReplaceAll(s, "'", "'\\''") + "'" }
