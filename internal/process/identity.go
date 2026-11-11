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
	if pid <= 0 {
		return "", false, nil
	}
	data, err := os.ReadFile(fmt.Sprintf("/proc/%d/stat", pid))
	if os.IsNotExist(err) {
		return "", false, nil
	}
	if err != nil {
		return "", false, err
	}
	end := strings.LastIndexByte(string(data), ')')
	if end < 0 {
		return "", false, fmt.Errorf("malformed stat for pid %d", pid)
	}
	fields := strings.Fields(string(data[end+1:]))
	if len(fields) < 20 {
		return "", false, fmt.Errorf("short stat for pid %d", pid)
	}
	if _, err := strconv.ParseUint(fields[19], 10, 64); err != nil {
		return "", false, err
	}
	return fields[19], fields[0] != "Z" && fields[0] != "X", nil
}
