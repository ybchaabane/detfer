package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"remote-xfer/internal/agent"
	"remote-xfer/internal/bootstrap"
	"remote-xfer/internal/bootstrap/sshconfig"
	"remote-xfer/internal/config"
	"remote-xfer/internal/endpoint"
	"remote-xfer/internal/planner"
	"remote-xfer/internal/process"
	"remote-xfer/internal/protocol"
)

const version = "0.1.0-dev"

func main() {
	if len(os.Args) < 2 {
		usage()
		return
	}
	if len(os.Args) == 3 && os.Args[1] == "agent" && os.Args[2] == "rpc" {
		if err := (agent.Server{Version: version}).Serve(os.Stdin, os.Stdout); err != nil {
			fatal(err)
		}
		return
	}
	switch os.Args[1] {
	case "version":
		if len(os.Args) > 2 && os.Args[2] == "--json" {
			emit(map[string]any{"version": version, "protocol_major": protocol.Major, "protocol_minor": 0})
			return
		}
		fmt.Println(version)
	case "endpoints":
		runEndpoints(os.Args[2:])
	case "plan":
		runPlan(os.Args[2:])
	case "setup":
		runSetup(os.Args[2:])
	case "doctor":
		runDoctor(os.Args[2:])
	default:
		fmt.Fprintf(os.Stderr, "unknown command %q\n", os.Args[1])
		usage()
		os.Exit(2)
	}
}
func usage() {
	fmt.Println("usage: ssh-xfer {version|endpoints|plan SRC DST|setup NODE --targets A,B --binary PATH|doctor NODE --targets A,B}")
}
func configPath() string {
	if p := os.Getenv("SSH_XFER_CONFIG"); p != "" {
		return p
	}
	if d, err := os.UserConfigDir(); err == nil {
		return filepath.Join(d, "ssh-xfer", "config.toml")
	}
	return "config.toml"
}
func loadConfig() config.Config {
	c, err := config.Load(configPath())
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		fatal(err)
	}
	return c
}
func runEndpoints(args []string) {
	fs := flag.NewFlagSet("endpoints", flag.ExitOnError)
	jsonOut := fs.Bool("json", false, "emit JSON")
	_ = fs.Parse(args)
	c := loadConfig()
	if *jsonOut {
		emit(c)
		return
	}
	for name, n := range c.Nodes {
		fmt.Printf("node %-16s ssh=%s forward-agent=%t\n", name, n.SSH, n.ForwardAgent)
	}
	for name, l := range c.Locations {
		fmt.Printf("location %-12s type=%s", name, l.Type)
		if l.Node != "" {
			fmt.Printf(" node=%s", l.Node)
		}
		fmt.Printf(" root=%s\n", l.Root)
	}
}
func runPlan(args []string) {
	fs := flag.NewFlagSet("plan", flag.ExitOnError)
	jsonOut := fs.Bool("json", false, "emit JSON")
	_ = fs.Parse(args)
	if fs.NArg() != 2 {
		fatal(errors.New("plan requires SRC and DST"))
	}
	route, err := planner.Plan(loadConfig(), fs.Arg(0), fs.Arg(1))
	if err != nil {
		fatal(err)
	}
	if *jsonOut {
		emit(route)
		return
	}
	fmt.Printf("Executor: %s\nEngine:   %s\nDirection: %s\nRelay:     %t\nData path: %s → %s\n", route.Executor, route.Engine, route.Direction, route.Relay, route.Source.Location, route.Destination.Location)
}
func emit(v any) {
	b, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		fatal(err)
	}
	fmt.Println(string(b))
}
func fatal(err error) { fmt.Fprintln(os.Stderr, "error:", err); os.Exit(1) }

func targetNodes(c config.Config, names string) ([]bootstrap.Target, error) {
	if names == "" {
		return nil, errors.New("--targets is required")
	}
	runner := process.OSRunner{}
	var targets []bootstrap.Target
	for _, name := range strings.Split(names, ",") {
		name = strings.TrimSpace(name)
		node, ok := c.Nodes[name]
		if !ok {
			return nil, fmt.Errorf("unknown target node %q", name)
		}
		resolved, err := endpoint.Resolve(context.Background(), runner, node.SSH)
		if err != nil {
			return nil, err
		}
		key := node.PublicKey
		if key == "" {
			key = resolved.Identity + ".pub"
		}
		key, err = sshconfig.ExpandUserPath(key)
		if err != nil {
			return nil, fmt.Errorf("expand %s public key: %w", name, err)
		}
		if _, err := os.Stat(key); err != nil {
			return nil, fmt.Errorf("public key for %s not found at %q: %w", name, key, err)
		}
		node.PublicKey = key
		targets = append(targets, bootstrap.Target{Node: node, Config: resolved})
	}
	return targets, nil
}

func runSetup(args []string) {
	fs := flag.NewFlagSet("setup", flag.ExitOnError)
	targetsArg := fs.String("targets", "", "comma-separated second-hop target nodes")
	binary := fs.String("binary", "", "controller binary to upload")
	_ = fs.Parse(args)
	if fs.NArg() != 1 {
		fatal(errors.New("setup requires an executor node"))
	}
	if *binary == "" {
		fatal(errors.New("setup requires --binary PATH"))
	}
	c := loadConfig()
	executor, ok := c.Nodes[fs.Arg(0)]
	if !ok {
		fatal(fmt.Errorf("unknown executor node %q", fs.Arg(0)))
	}
	targets, err := targetNodes(c, *targetsArg)
	if err != nil {
		fatal(err)
	}
	if err := (bootstrap.Service{Runner: process.OSRunner{}, Version: version, Binary: *binary}).Setup(context.Background(), executor, targets); err != nil {
		fatal(err)
	}
	fmt.Println("setup complete")
}

func runDoctor(args []string) {
	fs := flag.NewFlagSet("doctor", flag.ExitOnError)
	targetsArg := fs.String("targets", "", "comma-separated second-hop target nodes")
	_ = fs.Parse(args)
	if fs.NArg() != 1 {
		fatal(errors.New("doctor requires an executor node"))
	}
	c := loadConfig()
	executor, ok := c.Nodes[fs.Arg(0)]
	if !ok {
		fatal(fmt.Errorf("unknown executor node %q", fs.Arg(0)))
	}
	targets, err := targetNodes(c, *targetsArg)
	if err != nil {
		fatal(err)
	}
	failures := (bootstrap.Service{Runner: process.OSRunner{}}).Doctor(context.Background(), executor, targets)
	if len(failures) > 0 {
		for _, failure := range failures {
			fmt.Fprintln(os.Stderr, "✗", failure)
		}
		os.Exit(1)
	}
	fmt.Println("doctor: ready")
}
