package rsync

import "remote-xfer/internal/process"

// Command builds argv only; paths never pass through a shell.
func Command(source, destination string) process.Command {
	return process.Command{Program: "rsync", Args: []string{"--archive", "--partial", "--protect-args", "--", source, destination}}
}
