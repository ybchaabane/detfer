package process

import (
	"fmt"
	"os"
	"strconv"
	"strings"
)

// Identity reads the Linux kernel start tick, which distinguishes a reused PID.
// A zombie is no longer a running worker even if its proc entry remains.
func Identity(pid int) (string, bool, error) {
	info, err := Inspect(pid)
	return info.Start, info.Alive, err
}

type Snapshot struct {
	Start   string
	Alive   bool
	Group   int
	Session int
}

func Inspect(pid int) (Snapshot, error) {
	if pid <= 0 {
		return Snapshot{}, nil
	}
	data, err := os.ReadFile(fmt.Sprintf("/proc/%d/stat", pid))
	if os.IsNotExist(err) {
		return Snapshot{}, nil
	}
	if err != nil {
		return Snapshot{}, err
	}
	end := strings.LastIndexByte(string(data), ')')
	if end < 0 {
		return Snapshot{}, fmt.Errorf("malformed stat for pid %d", pid)
	}
	fields := strings.Fields(string(data[end+1:]))
	if len(fields) < 20 {
		return Snapshot{}, fmt.Errorf("short stat for pid %d", pid)
	}
	if _, err := strconv.ParseUint(fields[19], 10, 64); err != nil {
		return Snapshot{}, err
	}
	group, err := strconv.Atoi(fields[2])
	if err != nil {
		return Snapshot{}, err
	}
	session, err := strconv.Atoi(fields[3])
	if err != nil {
		return Snapshot{}, err
	}
	return Snapshot{Start: fields[19], Alive: fields[0] != "Z" && fields[0] != "X", Group: group, Session: session}, nil
}
