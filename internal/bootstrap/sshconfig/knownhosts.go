package sshconfig

import (
	"bufio"
	"bytes"
	"encoding/base64"
	"fmt"
	"strings"
)

// ExtractKnownHosts keeps only actual known_hosts records from ssh-keygen -F
// output, dropping its human-readable comments.
func ExtractKnownHosts(output []byte) ([]byte, error) {
	var records [][]byte
	scanner := bufio.NewScanner(bytes.NewReader(output))
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		fields := strings.Fields(line)
		keyTypeIndex, keyDataIndex := 1, 2
		if len(fields) > 0 && strings.HasPrefix(fields[0], "@") {
			keyTypeIndex, keyDataIndex = 2, 3
		}
		if len(fields) <= keyDataIndex || fields[keyTypeIndex] == "" {
			return nil, fmt.Errorf("invalid known_hosts record returned by ssh-keygen")
		}
		if _, err := base64.StdEncoding.DecodeString(fields[keyDataIndex]); err != nil {
			return nil, fmt.Errorf("invalid known_hosts record returned by ssh-keygen")
		}
		records = append(records, []byte(line))
	}
	if err := scanner.Err(); err != nil {
		return nil, err
	}
	if len(records) == 0 {
		return nil, fmt.Errorf("no verified host-key record found")
	}
	return append(bytes.Join(records, []byte{'\n'}), '\n'), nil
}
