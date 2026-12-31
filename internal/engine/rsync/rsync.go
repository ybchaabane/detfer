package rsync

import (
	"fmt"
	"regexp"
	"strings"

	"github.com/ybchaabane/detfer/internal/process"
)

type Options struct {
	DryRun      bool
	Contents    bool
	Progress    bool
	ControlPath string
	VerboseSSH  bool
	Exclude     []string
	BWLimit     string
	Compress    bool
	Checksum    bool
}

var bwlimitPattern = regexp.MustCompile(`^[0-9]+(\.[0-9]+)?[KkMmGgTt]?$`)

func ValidateFlags(exclude []string, bwlimit string) error {
	for _, pattern := range exclude {
		if pattern == "" || strings.ContainsAny(pattern, "\x00\n\r") {
			return fmt.Errorf("exclude pattern is empty or contains a control character")
		}
	}
	if bwlimit != "" && !bwlimitPattern.MatchString(bwlimit) {
		return fmt.Errorf("bwlimit must be a number with an optional K, M, G, or T suffix")
	}
	return nil
}

func appendFlags(args []string, options Options) []string {
	for _, pattern := range options.Exclude {
		args = append(args, "--exclude="+pattern)
	}
	if options.BWLimit != "" {
		args = append(args, "--bwlimit="+options.BWLimit)
	}
	if options.Compress {
		args = append(args, "--compress")
	}
	if options.Checksum {
		args = append(args, "--checksum")
	}
	return args
}

// Command builds argv only; paths never pass through a shell.
func Command(source, destination string) process.Command {
	return process.Command{Program: "rsync", Args: []string{"--archive", "--partial", "--protect-args", "--", source, destination}}
}

func RemotePull(managedConfig, source, destination string) process.Command {
	return RemotePullWithOptions(managedConfig, source, destination, Options{})
}

func RemotePullWithOptions(managedConfig, source, destination string, options Options) process.Command {
	if options.Contents && source != "" && source[len(source)-1] != '/' {
		source += "/"
	}
	args := []string{"--archive", "--partial", "--protect-args"}
	if options.DryRun {
		args = append(args, "--dry-run", "--out-format=%i %n")
	}
	if options.Progress {
		args = append(args, "--info=progress2")
	}
	args = appendFlags(args, options)
	remoteShell := "ssh -F " + managedConfig + " -o BatchMode=yes"
	if options.VerboseSSH {
		remoteShell += " -v"
	}
	if options.ControlPath != "" {
		remoteShell += " -S " + options.ControlPath + " -o ControlMaster=auto"
	}
	args = append(args, "-e", remoteShell, "--", source, destination)
	return process.Command{Program: "rsync", Args: args}
}

func RemotePushWithOptions(managedConfig, source, destination string, options Options) process.Command {
	if options.Contents && source != "" && source[len(source)-1] != '/' {
		source += "/"
	}
	args := []string{"--archive", "--partial", "--protect-args"}
	if options.DryRun {
		args = append(args, "--dry-run", "--out-format=%i %n")
	}
	if options.Progress {
		args = append(args, "--info=progress2")
	}
	args = appendFlags(args, options)
	remoteShell := "ssh -F " + managedConfig + " -o BatchMode=yes"
	if options.VerboseSSH {
		remoteShell += " -v"
	}
	if options.ControlPath != "" {
		remoteShell += " -S " + options.ControlPath + " -o ControlMaster=auto"
	}
	args = append(args, "-e", remoteShell, "--", source, destination)
	return process.Command{Program: "rsync", Args: args}
}

func LocalCopyWithOptions(source, destination string, options Options) process.Command {
	if options.Contents && source != "" && source[len(source)-1] != '/' {
		source += "/"
	}
	args := []string{"--archive", "--partial", "--protect-args"}
	if options.DryRun {
		args = append(args, "--dry-run", "--out-format=%i %n")
	}
	if options.Progress {
		args = append(args, "--info=progress2")
	}
	args = appendFlags(args, options)
	args = append(args, "--", source, destination)
	return process.Command{Program: "rsync", Args: args}
}
