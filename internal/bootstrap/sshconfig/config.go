package sshconfig

import (
	"fmt"
	"github.com/ybchaabane/detfer/internal/model"
	"path/filepath"
	"strings"
)

type Host struct{ Alias, HostName, User, Port, PublicKey, KnownHosts string }

// Render creates only tool-owned host entries, never the full controller config.
func Render(hosts []Host, remoteConfigDir string) (string, error) {
	var b strings.Builder
	for _, h := range hosts {
		if h.Alias == "" || h.HostName == "" || h.PublicKey == "" {
			return "", fmt.Errorf("host alias, hostname, and public key are required")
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
		if h.KnownHosts != "" {
			// Keep host verification isolated to the tool-owned file.
			b.WriteString("    UserKnownHostsFile ")
			b.WriteString(h.KnownHosts)
			b.WriteByte('\n')
		}
		b.WriteByte('\n')
	}
	return b.String(), nil
}
func FromNode(n model.Node, hostName, user, port string) Host {
	return Host{Alias: n.Name, HostName: hostName, User: user, Port: port, PublicKey: n.PublicKey}
}
