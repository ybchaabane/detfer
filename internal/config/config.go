package config

import (
	"bufio"
	"fmt"
	"github.com/ybchaabane/detfer/internal/model"
	"os"
	"strconv"
	"strings"
)

type Config struct {
	Nodes     map[string]model.Node     `json:"nodes"`
	Locations map[string]model.Location `json:"locations"`
}

// Load parses the small TOML subset needed by the initial configuration contract.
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
		line := strings.TrimSpace(strings.SplitN(s.Text(), "#", 2)[0])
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
				n.SSH = parsed.(string)
			case "public_key":
				n.PublicKey = parsed.(string)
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
			default:
				return c, fmt.Errorf("%s:%d: unknown node key %q", path, lineNo, key)
			}
			c.Nodes[name] = n
		case "locations":
			l := c.Locations[name]
			l.Name = name
			switch key {
			case "type":
				l.Type = model.LocationKind(parsed.(string))
			case "node":
				l.Node = parsed.(string)
			case "root":
				l.Root = parsed.(string)
			case "remote":
				l.Remote = parsed.(string)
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
	return c, nil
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
