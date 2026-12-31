package rsync

import "github.com/ybchaabane/detfer/internal/process"

type Options struct {
	DryRun      bool
	Contents    bool
	Progress    bool
	ControlPath string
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
	remoteShell := "ssh -F " + managedConfig + " -o BatchMode=yes"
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
	args = append(args, "--", source, destination)
	return process.Command{Program: "rsync", Args: args}
}
