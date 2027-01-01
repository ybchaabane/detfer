package worker

import (
	"context"
	"fmt"
	"strings"

	"github.com/ybchaabane/detfer/internal/process"
	"github.com/ybchaabane/detfer/internal/protocol"
)

// The source host expands its own location root and rejects a path that
// resolves outside that root through a symlink. The final component may
// itself be a symlink unless --contents asks rsync to follow it.
const remoteSourceScript = `set -eu
set -f
root_expr=$1
relative=$2
contents=$3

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
  printf '%s' "$output"
}

canon() {
  path=$1
  missing=
  while :; do
    if resolved=$(readlink -f -- "$path" 2>/dev/null) && [ -n "$resolved" ]; then
      if [ -n "$missing" ]; then
        printf '%s/%s\n' "$resolved" "$missing"
      else
        printf '%s\n' "$resolved"
      fi
      return 0
    fi
    if [ -e "$path" ] || [ -L "$path" ]; then
      echo "cannot resolve $path" >&2
      exit 1
    fi
    parent=${path%/*}
    base=${path##*/}
    if [ "$parent" = "$path" ]; then
      echo "cannot resolve $path" >&2
      exit 1
    fi
    if [ -z "$parent" ]; then
      parent=/
    fi
    if [ -n "$missing" ]; then
      missing=$base/$missing
    else
      missing=$base
    fi
    path=$parent
  done
}

if [ -z "$relative" ]; then
  echo "transfer path is empty" >&2
  exit 1
fi
oldifs=$IFS
IFS=/
for part in $relative; do
  if [ "$part" = ".." ]; then
    echo "transfer path escapes the location root" >&2
    exit 1
  fi
done
IFS=$oldifs

root=$(expand_root "$root_expr")
case $root in
  /*) ;;
  *) echo "expanded source root is not absolute: $root" >&2; exit 1 ;;
esac

relative=${relative#/}
joined=${root%/}/$relative
checked=$joined
if [ "$contents" != 1 ]; then
  checked=${joined%/*}
  if [ -z "$checked" ]; then
    checked=/
  fi
fi

root_canon=$(canon "$root")
checked_canon=$(canon "$checked")
if [ "$checked_canon" != "$root_canon" ]; then
  prefix=$root_canon/
  case $root_canon in
    /) prefix=/ ;;
  esac
  case $checked_canon in
    "$prefix"*) ;;
    *) echo "$checked resolves outside location root $root" >&2; exit 1 ;;
  esac
fi
printf '%s\n' "$joined"
`

func ResolveTransfer(ctx context.Context, runner process.Runner, spec protocol.TransferSpec) (string, string, error) {
	source, destination, err := ResolvePaths(spec)
	if err != nil {
		return "", "", err
	}
	if spec.Push && spec.DestinationRoot != "" {
		destination, err = ResolveRemoteDestination(ctx, runner, spec)
		if err != nil {
			return "", "", err
		}
	}
	if !spec.Local && !spec.Push && spec.SourceRoot != "" {
		source, err = ResolveRemoteSource(ctx, runner, spec)
		if err != nil {
			return "", "", err
		}
	}
	return source, destination, nil
}

func recheckSource(ctx context.Context, spec protocol.TransferSpec, source string) error {
	return recheckTransfer(ctx, spec, source, "")
}

func recheckTransfer(ctx context.Context, spec protocol.TransferSpec, source, destination string) error {
	if spec.Local || spec.Push {
		resolved, _, err := ResolvePaths(spec)
		if err != nil {
			return err
		}
		if resolved != source {
			return fmt.Errorf("source path changed from %s to %s", source, resolved)
		}
	} else {
		if spec.SourceRoot == "" {
			return fmt.Errorf("transfer path metadata is incomplete")
		}
		resolved, err := ResolveRemoteSource(ctx, nil, spec)
		if err != nil {
			return err
		}
		if resolved != source {
			return fmt.Errorf("source path changed from %s to %s", source, resolved)
		}
	}
	if spec.Push {
		if spec.DestinationRoot == "" {
			return fmt.Errorf("transfer path metadata is incomplete")
		}
		resolved, err := ResolveRemoteDestination(ctx, nil, spec)
		if err != nil {
			return err
		}
		if destination != "" && resolved != destination {
			return fmt.Errorf("destination path changed from %s to %s", destination, resolved)
		}
		return nil
	}
	if destination != "" {
		_, resolved, err := ResolvePaths(spec)
		if err != nil {
			return err
		}
		if resolved != destination {
			return fmt.Errorf("destination path changed from %s to %s", destination, resolved)
		}
	}
	return nil
}

func ResolveRemoteSource(ctx context.Context, runner process.Runner, spec protocol.TransferSpec) (string, error) {
	if spec.Local || spec.SourceRoot == "" {
		return "", fmt.Errorf("remote source resolution requires a remote source root")
	}
	colon := strings.IndexByte(spec.Source, ':')
	if colon <= 0 {
		return "", fmt.Errorf("remote source must include a host alias")
	}
	if spec.ManagedConfig == "" {
		return "", fmt.Errorf("remote source resolution requires managed_config")
	}
	if runner == nil {
		runner = process.OSRunner{}
	}
	contents := "0"
	if spec.Contents {
		contents = "1"
	}
	alias := spec.Source[:colon]
	command := process.Command{
		Program: "ssh",
		Args: []string{
			"-T", "-F", spec.ManagedConfig, "-o", "BatchMode=yes",
			alias, "sh", "-s", "--",
			shellQuote(spec.SourceRoot), shellQuote(spec.SourcePath), shellQuote(contents),
		},
		Stdin: []byte(remoteSourceScript),
	}
	result, err := runner.Run(ctx, command)
	if err != nil {
		detail := strings.TrimSpace(string(result.Stderr))
		if detail == "" {
			return "", fmt.Errorf("resolve source path on %s: %w", alias, err)
		}
		return "", fmt.Errorf("resolve source path on %s: %s", alias, detail)
	}
	resolved := strings.TrimSpace(string(result.Stdout))
	if resolved == "" || !strings.HasPrefix(resolved, "/") || strings.ContainsAny(resolved, "\n\r") {
		return "", fmt.Errorf("source host %s returned an invalid path", alias)
	}
	return alias + ":" + resolved, nil
}

func ResolveRemoteDestination(ctx context.Context, runner process.Runner, spec protocol.TransferSpec) (string, error) {
	if !spec.Push || spec.DestinationRoot == "" {
		return "", fmt.Errorf("remote destination resolution requires a push destination root")
	}
	colon := strings.IndexByte(spec.Destination, ':')
	if colon <= 0 {
		return "", fmt.Errorf("remote destination must include a host alias")
	}
	if spec.ManagedConfig == "" {
		return "", fmt.Errorf("remote destination resolution requires managed_config")
	}
	if runner == nil {
		runner = process.OSRunner{}
	}
	alias := spec.Destination[:colon]
	command := process.Command{
		Program: "ssh",
		Args: []string{
			"-T", "-F", spec.ManagedConfig, "-o", "BatchMode=yes",
			alias, "sh", "-s", "--",
			shellQuote(spec.DestinationRoot), shellQuote(spec.DestinationPath), shellQuote("1"),
		},
		Stdin: []byte(remoteSourceScript),
	}
	result, err := runner.Run(ctx, command)
	if err != nil {
		detail := strings.TrimSpace(string(result.Stderr))
		if detail == "" {
			return "", fmt.Errorf("resolve destination path on %s: %w", alias, err)
		}
		return "", fmt.Errorf("resolve destination path on %s: %s", alias, detail)
	}
	resolved := strings.TrimSpace(string(result.Stdout))
	if resolved == "" || !strings.HasPrefix(resolved, "/") || strings.ContainsAny(resolved, "\n\r") {
		return "", fmt.Errorf("destination host %s returned an invalid path", alias)
	}
	return alias + ":" + resolved, nil
}

func RemotePathState(ctx context.Context, runner process.Runner, managedConfig, remote string) (exists, isDir bool, err error) {
	alias, path, ok := strings.Cut(remote, ":")
	if !ok || alias == "" || !strings.HasPrefix(path, "/") {
		return false, false, fmt.Errorf("remote path must be ALIAS:/absolute/path")
	}
	if managedConfig == "" {
		return false, false, fmt.Errorf("remote path check requires managed_config")
	}
	if runner == nil {
		runner = process.OSRunner{}
	}
	script := `set -eu
path=$1
if [ -e "$path" ] || [ -L "$path" ]; then
  if [ -d "$path" ]; then
    printf 'dir\n'
  else
    printf 'file\n'
  fi
else
  printf 'missing\n'
fi`
	result, runErr := runner.Run(ctx, process.Command{
		Program: "ssh",
		Args:    []string{"-T", "-F", managedConfig, "-o", "BatchMode=yes", alias, "sh", "-s", "--", shellQuote(path)},
		Stdin:   []byte(script),
	})
	if runErr != nil {
		detail := strings.TrimSpace(string(result.Stderr))
		if detail == "" {
			return false, false, fmt.Errorf("check destination on %s: %w", alias, runErr)
		}
		return false, false, fmt.Errorf("check destination on %s: %s", alias, detail)
	}
	switch strings.TrimSpace(string(result.Stdout)) {
	case "missing":
		return false, false, nil
	case "dir":
		return true, true, nil
	case "file":
		return true, false, nil
	default:
		return false, false, fmt.Errorf("destination host %s returned an invalid path state", alias)
	}
}

func shellQuote(s string) string { return "'" + strings.ReplaceAll(s, "'", "'\\''") + "'" }
