package verify

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/ybchaabane/detfer/internal/process"
)

type Entry struct {
	Kind  byte
	Value string
}

type Summary struct {
	Files       int
	Directories int
	Symlinks    int
}

// Source paths are resolved on the executor before this command is built. The
// source hashes its own files and returns only a NUL-delimited manifest.
const remoteManifestScript = `set -eu
root=$1
if [ -d "$root" ] && [ ! -L "$root" ]; then
  printf 'D\0'
  cd -- "$root"
  find . -printf '%y\0%p\0%l\0'
  printf '\0'
  find . -type f -exec sha256sum -z -- {} +
else
  printf 'E\0'
  parent=${root%/*}
  [ -n "$parent" ] || parent=/
  name=${root##*/}
  cd -- "$parent"
  entry="./$name"
  find "$entry" -maxdepth 0 -printf '%y\0%p\0%l\0'
  printf '\0'
  if [ -f "$entry" ] && [ ! -L "$entry" ]; then
    sha256sum -z -- "$entry"
  fi
fi
`

func Compare(ctx context.Context, runner process.Runner, managedConfig, source, destination string, contents bool, socket string) (Summary, error) {
	remote, err := remoteManifest(ctx, runner, managedConfig, source, socket)
	if err != nil {
		return Summary{}, err
	}
	colon := strings.IndexByte(source, ':')
	return compareEntries(remote, source[colon+1:], destination, contents)
}

func ComparePush(ctx context.Context, runner process.Runner, managedConfig, source, destination string, contents bool, socket string) (Summary, error) {
	local, err := localManifest(source)
	if err != nil {
		return Summary{}, err
	}
	colon := strings.IndexByte(destination, ':')
	if colon <= 0 || colon == len(destination)-1 || !strings.HasPrefix(destination[colon+1:], "/") {
		return Summary{}, fmt.Errorf("push verification destination must be ALIAS:/absolute/path")
	}
	root, ok := local["."]
	if !ok {
		return Summary{}, fmt.Errorf("source manifest has no root entry")
	}
	target := destination[colon+1:]
	if root.Kind == 'd' && !contents {
		target = filepath.Join(target, filepath.Base(source))
	} else if root.Kind != 'd' {
		isDir, err := remoteIsDir(ctx, runner, managedConfig, destination[:colon], target, socket)
		if err != nil {
			return Summary{}, err
		}
		if isDir {
			target = filepath.Join(target, filepath.Base(source))
		}
	}
	remote, err := remoteManifest(ctx, runner, managedConfig, destination[:colon]+":"+target, socket)
	if err != nil {
		return Summary{}, err
	}
	return compareManifests(local, remote)
}

func localManifest(source string) (map[string]Entry, error) {
	entries := map[string]Entry{}
	err := filepath.WalkDir(source, func(path string, _ os.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		relative, err := filepath.Rel(source, path)
		if err != nil {
			return err
		}
		entry, err := localEntry(source, relative)
		if err != nil {
			return err
		}
		entries[relative] = entry
		return nil
	})
	return entries, err
}

func compareManifests(expected, actual map[string]Entry) (Summary, error) {
	var summary Summary
	paths := make([]string, 0, len(expected))
	for path := range expected {
		paths = append(paths, path)
	}
	sort.Slice(paths, func(i, j int) bool {
		depthI, depthJ := strings.Count(paths[i], "/"), strings.Count(paths[j], "/")
		if depthI != depthJ {
			return depthI < depthJ
		}
		return paths[i] < paths[j]
	})
	for _, path := range paths {
		want := expected[path]
		got, exists := actual[path]
		if !exists || got != want {
			return Summary{}, fmt.Errorf("verification mismatch at %q", path)
		}
		switch want.Kind {
		case 'f':
			summary.Files++
		case 'd':
			summary.Directories++
		case 'l':
			summary.Symlinks++
		}
	}
	return summary, nil
}

func remoteIsDir(ctx context.Context, runner process.Runner, managedConfig, alias, path, socket string) (bool, error) {
	if runner == nil {
		return false, fmt.Errorf("verification runner is required")
	}
	args := []string{"-T", "-F", managedConfig, "-o", "BatchMode=yes"}
	if socket != "" {
		args = append(args, "-S", socket, "-o", "ControlMaster=auto")
	}
	args = append(args, alias, "test", "-d", shellQuote(path))
	result, err := runner.Run(ctx, process.Command{Program: "ssh", Args: args})
	if err != nil {
		if result.Code == 1 {
			return false, nil
		}
		return false, err
	}
	return true, nil
}

func CompareLocal(source, destination string, contents bool) (Summary, error) {
	entries := map[string]Entry{}
	err := filepath.WalkDir(source, func(path string, _ os.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		relative, err := filepath.Rel(source, path)
		if err != nil {
			return err
		}
		entry, err := localEntry(source, relative)
		if err != nil {
			return err
		}
		entries[relative] = entry
		return nil
	})
	if err != nil {
		return Summary{}, err
	}
	return compareEntries(entries, source, destination, contents)
}

func compareEntries(remote map[string]Entry, sourcePath, destination string, contents bool) (Summary, error) {
	root, ok := remote["."]
	if !ok {
		return Summary{}, fmt.Errorf("source manifest has no root entry")
	}
	target := destination
	if root.Kind == 'd' && !contents {
		target = filepath.Join(destination, filepath.Base(sourcePath))
	} else if root.Kind != 'd' {
		if info, err := os.Stat(destination); err == nil && info.IsDir() {
			target = filepath.Join(destination, filepath.Base(sourcePath))
		}
	}
	var summary Summary
	paths := make([]string, 0, len(remote))
	for path := range remote {
		paths = append(paths, path)
	}
	sort.Slice(paths, func(i, j int) bool {
		depthI, depthJ := strings.Count(paths[i], "/"), strings.Count(paths[j], "/")
		if depthI != depthJ {
			return depthI < depthJ
		}
		return paths[i] < paths[j]
	})
	for _, path := range paths {
		expected := remote[path]
		actual, err := localEntry(target, path)
		if err != nil || actual != expected {
			return Summary{}, fmt.Errorf("verification mismatch at %q", path)
		}
		switch expected.Kind {
		case 'f':
			summary.Files++
		case 'd':
			summary.Directories++
		case 'l':
			summary.Symlinks++
		}
	}
	return summary, nil
}

func remoteManifest(ctx context.Context, runner process.Runner, managedConfig, source, socket string) (map[string]Entry, error) {
	colon := strings.IndexByte(source, ':')
	if colon <= 0 || colon == len(source)-1 || !strings.HasPrefix(source[colon+1:], "/") {
		return nil, fmt.Errorf("verification source must be ALIAS:/absolute/path")
	}
	if runner == nil {
		return nil, fmt.Errorf("verification runner is required")
	}
	args := []string{"-T", "-F", managedConfig, "-o", "BatchMode=yes"}
	if socket != "" {
		args = append(args, "-S", socket, "-o", "ControlMaster=auto")
	}
	args = append(args, source[:colon], "sh", "-s", "--", shellQuote(source[colon+1:]))
	command := process.Command{Program: "ssh", Args: args, Stdin: []byte(remoteManifestScript)}
	result, err := runner.Run(ctx, command)
	if err != nil {
		return nil, fmt.Errorf("read source manifest: %w: %s", err, strings.TrimSpace(string(result.Stderr)))
	}
	return parseManifest(result.Stdout, filepath.Base(source[colon+1:]))
}

func parseManifest(data []byte, base string) (map[string]Entry, error) {
	if len(data) == 0 || data[len(data)-1] != 0 {
		return nil, fmt.Errorf("incomplete source manifest")
	}
	parts := bytes.Split(data[:len(data)-1], []byte{0})
	if len(parts) < 5 || (string(parts[0]) != "D" && string(parts[0]) != "E") {
		return nil, fmt.Errorf("invalid source manifest header")
	}
	directoryRoot := string(parts[0]) == "D"
	entries := map[string]Entry{}
	i := 1
	for i < len(parts) && len(parts[i]) > 0 {
		if i+2 >= len(parts) {
			return nil, fmt.Errorf("truncated source manifest entry")
		}
		kind := parts[i]
		if len(kind) != 1 || (kind[0] != 'f' && kind[0] != 'd' && kind[0] != 'l') {
			return nil, fmt.Errorf("unsupported source file type %q", kind)
		}
		path, err := relativePath(string(parts[i+1]), directoryRoot, base)
		if err != nil {
			return nil, err
		}
		if _, exists := entries[path]; exists {
			return nil, fmt.Errorf("duplicate source manifest path %q", path)
		}
		entries[path] = Entry{Kind: kind[0], Value: string(parts[i+2])}
		i += 3
	}
	if i >= len(parts) {
		return nil, fmt.Errorf("source manifest has no hash separator")
	}
	i++
	for ; i < len(parts); i++ {
		record := parts[i]
		if len(record) < 67 || record[64] != ' ' || record[65] != ' ' {
			return nil, fmt.Errorf("invalid SHA-256 manifest record")
		}
		if _, err := hex.DecodeString(string(record[:64])); err != nil {
			return nil, fmt.Errorf("invalid SHA-256 digest: %w", err)
		}
		path, err := relativePath(string(record[66:]), directoryRoot, base)
		if err != nil {
			return nil, err
		}
		entry, exists := entries[path]
		if !exists || entry.Kind != 'f' || entry.Value != "" {
			return nil, fmt.Errorf("unexpected SHA-256 record for %q", path)
		}
		entry.Value = string(record[:64])
		entries[path] = entry
	}
	for path, entry := range entries {
		if entry.Kind == 'f' && entry.Value == "" {
			return nil, fmt.Errorf("missing SHA-256 record for %q", path)
		}
	}
	return entries, nil
}

func relativePath(path string, directoryRoot bool, base string) (string, error) {
	if directoryRoot {
		if path == "." {
			return ".", nil
		}
		if strings.HasPrefix(path, "./") {
			relative := strings.TrimPrefix(path, "./")
			if filepath.IsLocal(relative) {
				return relative, nil
			}
		}
	} else if path == "./"+base {
		return ".", nil
	}
	return "", fmt.Errorf("invalid source manifest path %q", path)
}

func localEntry(root, relative string) (Entry, error) {
	path := root
	if relative != "." {
		path = filepath.Join(root, relative)
	}
	info, err := os.Lstat(path)
	if err != nil {
		return Entry{}, err
	}
	entry := Entry{}
	switch {
	case info.Mode().IsRegular():
		entry.Kind = 'f'
		file, err := os.Open(path)
		if err != nil {
			return Entry{}, err
		}
		hash := sha256.New()
		_, copyErr := io.Copy(hash, file)
		closeErr := file.Close()
		if copyErr != nil {
			return Entry{}, copyErr
		}
		if closeErr != nil {
			return Entry{}, closeErr
		}
		entry.Value = hex.EncodeToString(hash.Sum(nil))
	case info.IsDir():
		entry.Kind = 'd'
	case info.Mode()&os.ModeSymlink != 0:
		entry.Kind = 'l'
		entry.Value, err = os.Readlink(path)
		if err != nil {
			return Entry{}, err
		}
	default:
		return Entry{}, fmt.Errorf("unsupported destination file type at %q", relative)
	}
	return entry, nil
}

func shellQuote(value string) string {
	return "'" + strings.ReplaceAll(value, "'", "'\\''") + "'"
}
