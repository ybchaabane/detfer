package sshconfig

import (
	"fmt"
	"github.com/ybchaabane/detfer/internal/model"
	"path/filepath"
	"strings"
)

type Host struct {
	Alias, HostName, User, Port, PublicKey, KnownHosts, ProxyJump string
}

// Render creates only tool-owned host entries, never the full controller config.
func Render(hosts []Host, remoteConfigDir string) (string, error) {
	var b strings.Builder
	for _, h := range hosts {
		if h.Alias == "" || h.HostName == "" || h.PublicKey == "" {
			return "", fmt.Errorf("host alias, hostname, and public key are required")
		}
		if !safeHostValue(h.HostName) {
			return "", fmt.Errorf("unsafe HostName %q for host %s", h.HostName, h.Alias)
		}
		if h.User != "" && !safeHostValue(h.User) {
			return "", fmt.Errorf("unsafe User %q for host %s", h.User, h.Alias)
		}
		if h.Port != "" && !safePort(h.Port) {
			return "", fmt.Errorf("unsafe Port %q for host %s", h.Port, h.Alias)
		}
		if h.ProxyJump != "" && (h.ProxyJump == h.Alias || strings.ContainsAny(h.ProxyJump, " \t\n")) {
			return "", fmt.Errorf("invalid ProxyJump %q for host %s", h.ProxyJump, h.Alias)
		}
		b.WriteString("Host ")
		b.WriteString(h.Alias)
		b.WriteByte('\n')
		b.WriteString("    HostName ")
		b.WriteString(h.HostName)
		b.WriteByte('\n')
		if h.User != "" {
			b.WriteString("    User ")
			b.WriteString(h.User)
			b.WriteByte('\n')
		}
		if h.Port != "" {
			b.WriteString("    Port ")
			b.WriteString(h.Port)
			b.WriteByte('\n')
		}
		b.WriteString("    IdentityFile ")
		b.WriteString(filepath.Join(remoteConfigDir, "keys", filepath.Base(h.PublicKey)))
		b.WriteByte('\n')
		b.WriteString("    IdentitiesOnly yes\n")
		b.WriteString("    StrictHostKeyChecking yes\n")
		if h.KnownHosts != "" {
			// Keep host verification isolated to the tool-owned file.
			b.WriteString("    UserKnownHostsFile ")
			b.WriteString(h.KnownHosts)
			b.WriteByte('\n')
		}
		if h.ProxyJump != "" {
			b.WriteString("    ProxyJump ")
			b.WriteString(h.ProxyJump)
			b.WriteByte('\n')
		}
		b.WriteByte('\n')
	}
	return b.String(), nil
}
func FromNode(n model.Node, hostName, user, port string) Host {
	return Host{Alias: n.Name, HostName: hostName, User: user, Port: port, PublicKey: n.PublicKey, ProxyJump: n.ProxyJump}
}

func safeHostValue(value string) bool {
	if value == "" || strings.HasPrefix(value, "-") {
		return false
	}
	for _, r := range value {
		if r >= 'A' && r <= 'Z' || r >= 'a' && r <= 'z' || r >= '0' && r <= '9' || r == '.' || r == '_' || r == '-' || r == ':' {
			continue
		}
		return false
	}
	return true
}

func safePort(value string) bool {
	if value == "" {
		return false
	}
	n := 0
	for _, r := range value {
		if r < '0' || r > '9' {
			return false
		}
		n = n*10 + int(r-'0')
		if n > 65535 {
			return false
		}
	}
	return n >= 1
}
