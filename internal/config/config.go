package config

import (
	"bufio"
	"fmt"
	"os"
	"regexp"
	"strconv"
	"strings"

	"github.com/ybchaabane/detfer/internal/model"
	"github.com/ybchaabane/detfer/internal/pathenv"
)

type Config struct {
	Nodes     map[string]model.Node     `json:"nodes"`
	Locations map[string]model.Location `json:"locations"`
}

// Load parses the small TOML subset needed by the configuration contract.
func Load(path string) (Config, error) {
	c := Config{Nodes: map[string]model.Node{}, Locations: map[string]model.Location{}}
	f, err := os.Open(path)
	if err != nil {
		return c, err
	}
	defer f.Close()
	section, name := "", ""
	s := bufio.NewScanner(f)
	for lineNo := 1; s.Scan(); lineNo++ {
		line := strings.TrimSpace(stripComment(s.Text()))
		if line == "" {
			continue
		}
		if strings.HasPrefix(line, "[") && strings.HasSuffix(line, "]") {
			parts := strings.Split(strings.Trim(line, "[]"), ".")
			if len(parts) != 2 {
				return c, fmt.Errorf("%s:%d: expected [nodes.name] or [locations.name]", path, lineNo)
			}
			section, name = parts[0], parts[1]
			continue
		}
		kv := strings.SplitN(line, "=", 2)
		if len(kv) != 2 || name == "" {
			return c, fmt.Errorf("%s:%d: expected key = value", path, lineNo)
		}
		key, raw := strings.TrimSpace(kv[0]), strings.TrimSpace(kv[1])
		parsed, err := value(raw)
		if err != nil {
			return c, fmt.Errorf("%s:%d: %w", path, lineNo, err)
		}
		switch section {
		case "nodes":
			n := c.Nodes[name]
			n.Name = name
			switch key {
			case "ssh":
				text, err := asString(path, lineNo, key, parsed)
				if err != nil {
					return c, err
				}
				n.SSH = text
			case "public_key":
				text, err := asString(path, lineNo, key, parsed)
				if err != nil {
					return c, err
				}
				n.PublicKey = text
			case "forward_agent":
				flag, ok := parsed.(bool)
				if !ok {
					return c, fmt.Errorf("%s:%d: forward_agent must be boolean", path, lineNo)
				}
				n.ForwardAgent = flag
			case "executor":
				flag, ok := parsed.(bool)
				if !ok {
					return c, fmt.Errorf("%s:%d: executor must be boolean", path, lineNo)
				}
				n.Executor = flag
			case "proxy_jump":
				text, err := asString(path, lineNo, key, parsed)
				if err != nil {
					return c, err
				}
				n.ProxyJump = text
			default:
				return c, fmt.Errorf("%s:%d: unknown node key %q", path, lineNo, key)
			}
			c.Nodes[name] = n
		case "locations":
			l := c.Locations[name]
			l.Name = name
			switch key {
			case "type":
				text, err := asString(path, lineNo, key, parsed)
				if err != nil {
					return c, err
				}
				l.Type = model.LocationKind(text)
			case "node":
				text, err := asString(path, lineNo, key, parsed)
				if err != nil {
					return c, err
				}
				l.Node = text
			case "root":
				text, err := asString(path, lineNo, key, parsed)
				if err != nil {
					return c, err
				}
				l.Root = text
			case "remote":
				return c, fmt.Errorf("%s:%d: location key %q is unused; filesystem locations use root", path, lineNo, key)
			default:
				return c, fmt.Errorf("%s:%d: unknown location key %q", path, lineNo, key)
			}
			c.Locations[name] = l
		default:
			return c, fmt.Errorf("%s:%d: unknown section", path, lineNo)
		}
	}
	if err := s.Err(); err != nil {
		return c, err
	}
	if err := c.validate(); err != nil {
		return c, fmt.Errorf("%s: %w", path, err)
	}
	return c, nil
}

// Names and SSH aliases reach remote shell commands and ssh argv, so they are
// limited to characters that cannot be read as options or shell syntax.
var (
	safeName  = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_-]*$`)
	safeAlias = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._@-]*$`)
)

func (c Config) validate() error {
	for name, n := range c.Nodes {
		if !safeName.MatchString(name) {
			return fmt.Errorf("node name %q may contain only letters, digits, '_' and '-'", name)
		}
		if n.SSH == "" {
			return fmt.Errorf("node %s: ssh is required", name)
		}
		if !safeAlias.MatchString(n.SSH) {
			return fmt.Errorf("node %s: ssh alias %q may contain only letters, digits, '.', '_', '@' and '-', and must not start with '-'", name, n.SSH)
		}
		if n.ProxyJump != "" {
			if !safeName.MatchString(n.ProxyJump) {
				return fmt.Errorf("node %s: proxy_jump %q may contain only letters, digits, '_' and '-'", name, n.ProxyJump)
			}
			if n.ProxyJump == name {
				return fmt.Errorf("node %s: proxy_jump cannot name the same node", name)
			}
			if _, ok := c.Nodes[n.ProxyJump]; !ok {
				return fmt.Errorf("node %s: unknown proxy_jump node %q", name, n.ProxyJump)
			}
		}
	}
	for name := range c.Nodes {
		seen := map[string]bool{}
		for hop := c.Nodes[name].ProxyJump; hop != ""; hop = c.Nodes[hop].ProxyJump {
			if seen[hop] || hop == name {
				return fmt.Errorf("node %s: proxy_jump cycle", name)
			}
			seen[hop] = true
		}
	}
	for name, location := range c.Locations {
		if !safeName.MatchString(name) {
			return fmt.Errorf("location name %q may contain only letters, digits, '_' and '-'", name)
		}
		if location.Type != model.Filesystem {
			return fmt.Errorf("location %s: type must be %q", name, model.Filesystem)
		}
		if location.Node == "" {
			return fmt.Errorf("location %s: node is required", name)
		}
		if _, ok := c.Nodes[location.Node]; !ok {
			return fmt.Errorf("location %s: unknown node %q", name, location.Node)
		}
		if location.Root == "" || !pathenv.ValidRoot(location.Root) {
			return fmt.Errorf("location %s: root must be an absolute or environment-based path", name)
		}
	}
	return nil
}

func asString(path string, lineNo int, key string, parsed any) (string, error) {
	text, ok := parsed.(string)
	if !ok {
		return "", fmt.Errorf("%s:%d: %s must be a quoted string", path, lineNo, key)
	}
	return text, nil
}

func stripComment(line string) string {
	inQuote := false
	escaped := false
	for i := 0; i < len(line); i++ {
		switch line[i] {
		case '\\':
			if inQuote {
				escaped = !escaped
				continue
			}
		case '"':
			if !escaped {
				inQuote = !inQuote
			}
		case '#':
			if !inQuote {
				return line[:i]
			}
		}
		escaped = false
	}
	return line
}

func value(s string) (any, error) {
	if s == "true" || s == "false" {
		return strconv.ParseBool(s)
	}
	if len(s) >= 2 && s[0] == '"' && s[len(s)-1] == '"' {
		return strconv.Unquote(s)
	}
	return nil, fmt.Errorf("unsupported value %q", s)
}
