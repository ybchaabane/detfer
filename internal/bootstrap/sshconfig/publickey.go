package sshconfig

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// ValidatePublicKeyPath rejects private-key paths before any provisioning
// operation can read or upload them.
func ValidatePublicKeyPath(path string) error {
	if strings.HasSuffix(path, ".pub") {
		return nil
	}
	if strings.Contains(strings.ToLower(path), "private") || strings.HasSuffix(path, "_rsa") || strings.HasSuffix(path, "_ed25519") || strings.HasSuffix(path, "_ecdsa") {
		return fmt.Errorf("refusing non-public SSH identity %q; provide the corresponding .pub file", path)
	}
	return fmt.Errorf("SSH identity must be an explicit public-key file ending in .pub: %q", path)
}

func ReadPublicKey(path string) ([]byte, error) {
	if err := ValidatePublicKeyPath(path); err != nil {
		return nil, err
	}
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	if len(strings.TrimSpace(string(b))) == 0 {
		return nil, fmt.Errorf("public-key file %q is empty", path)
	}
	return b, nil
}

func ExpandUserPath(path string) (string, error) {
	if path == "~" {
		return os.UserHomeDir()
	}
	if !strings.HasPrefix(path, "~/") {
		return filepath.Clean(path), nil
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(home, strings.TrimPrefix(path, "~/")), nil
}
