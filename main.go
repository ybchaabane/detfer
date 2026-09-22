package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"strings"
	"time"

	"remote-xfer/internal/agent"
	"remote-xfer/internal/bootstrap"
	"remote-xfer/internal/bootstrap/sshconfig"
	"remote-xfer/internal/config"
	"remote-xfer/internal/endpoint"
	"remote-xfer/internal/model"
	"remote-xfer/internal/planner"
	"remote-xfer/internal/process"
	"remote-xfer/internal/protocol"
	"remote-xfer/internal/store"
	"remote-xfer/internal/worker"
)

const version = "0.1.0-dev"

func main() {
	if len(os.Args) < 2 {
		usage()
		return
	}
	if len(os.Args) >= 3 && os.Args[1] == "agent" && os.Args[2] == "rpc" {
		executor := "remote"
		if len(os.Args) == 5 && os.Args[3] == "--executor" {
			executor = os.Args[4]
		}
		home, err := os.UserHomeDir()
		if err != nil {
			fatal(err)
		}
		if err := (agent.Server{Version: version, Store: store.New(filepath.Join(home, ".local/state/ssh-xfer/jobs")), Executor: executor}).Serve(os.Stdin, os.Stdout); err != nil {
			fatal(err)
		}
		return
	}
	if len(os.Args) == 3 && os.Args[1] == "worker" {
		home, err := os.UserHomeDir()
		if err != nil {
			fatal(err)
		}
		if err := (worker.Service{Store: store.New(filepath.Join(home, ".local/state/ssh-xfer/jobs"))}).Run(context.Background(), os.Args[2]); err != nil {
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
	case "cp":
		runCopy(os.Args[2:])
	default:
		fmt.Fprintf(os.Stderr, "unknown command %q\n", os.Args[1])
		usage()
		os.Exit(2)
	}
}
func usage() {
	fmt.Println("usage: ssh-xfer {version|endpoints|plan SRC DST|setup NODE --targets A,B --binary PATH|doctor NODE --targets A,B|cp SRC DST}")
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
	_ = fs.Parse(flagsFirst(args))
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
	_ = fs.Parse(flagsFirst(args))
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
	_ = fs.Parse(flagsFirst(args, "--targets", "--binary"))
	if fs.NArg() != 1 {
		fatal(errors.New("setup requires an executor node"))
	}
	if *binary == "" {
		fatal(errors.New("setup requires --binary PATH"))
	}
	c := loadConfig()
	if err := localAgentCheck(); err != nil {
		fatal(err)
	}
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
	_ = fs.Parse(flagsFirst(args, "--targets"))
	if fs.NArg() != 1 {
		fatal(errors.New("doctor requires an executor node"))
	}
	c := loadConfig()
	if err := localAgentCheck(); err != nil {
		fmt.Fprintln(os.Stderr, "✗", err)
		os.Exit(1)
	}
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

func localAgentCheck() error {
	sock := os.Getenv("SSH_AUTH_SOCK")
	if sock == "" {
		return errors.New("SSH_AUTH_SOCK is not set; start or unlock the local SSH agent before setup")
	}
	info, err := os.Stat(sock)
	if err != nil {
		return fmt.Errorf("SSH agent socket %q is unavailable: %w", sock, err)
	}
	if info.Mode()&os.ModeSocket == 0 {
		return fmt.Errorf("SSH_AUTH_SOCK %q is not a Unix socket", sock)
	}
	return nil
}

func runCopy(args []string) {
	fs := flag.NewFlagSet("cp", flag.ExitOnError)
	jsonOut := fs.Bool("json", false, "emit JSON")
	_ = fs.Parse(flagsFirst(args))
	if fs.NArg() != 2 {
		fatal(errors.New("cp requires SRC and DST"))
	}
	c := loadConfig()
	route, err := planner.Plan(c, fs.Arg(0), fs.Arg(1))
	if err != nil {
		fatal(err)
	}
	if route.Direction != model.Pull {
		fatal(errors.New("initial foreground transfer supports remote source to executor destination only"))
	}
	sourceLoc := c.Locations[route.Source.Location]
	destLoc := c.Locations[route.Destination.Location]
	executor := c.Nodes[route.Executor]
	sourcePath, err := rootedPath(sourceLoc.Root, route.Source.Path)
	if err != nil {
		fatal(err)
	}
	destination, err := rootedPath(destLoc.Root, route.Destination.Path)
	if err != nil {
		fatal(err)
	}
	home, err := remoteHome(context.Background(), executor)
	if err != nil {
		fatal(err)
	}
	spec := protocol.TransferSpec{Engine: route.Engine, Source: sourceLoc.Node + ":" + sourcePath, Destination: destination, ManagedConfig: path.Join(home, ".config/ssh-xfer/ssh/config")}
	request := protocol.Request{RequestID: fmt.Sprintf("%d", time.Now().UnixNano()), Method: "job.submit", Params: spec}
	client := agent.Client{Runner: process.OSRunner{}, AgentPath: path.Join(home, ".local/bin/ssh-xfer")}
	response, err := client.Call(context.Background(), executor, request)
	if err != nil {
		fatal(err)
	}
	var transfer protocol.TransferResult
	if err := json.Unmarshal(response.Result, &transfer); err != nil {
		fatal(fmt.Errorf("decode transfer result: %w", err))
	}
	if *jsonOut {
		emit(map[string]any{"route": route, "result": transfer})
		if transfer.ExitCode != 0 {
			os.Exit(1)
		}
		return
	}
	fmt.Printf("Executor: %s\nEngine: %s\nSource: %s\nDestination: %s\nExit code: %d\n", route.Executor, route.Engine, spec.Source, spec.Destination, transfer.ExitCode)
	if transfer.Stdout != "" {
		fmt.Print(transfer.Stdout)
	}
	if transfer.Stderr != "" {
		fmt.Fprint(os.Stderr, transfer.Stderr)
	}
	if transfer.ExitCode != 0 {
		os.Exit(1)
	}
}

func remoteHome(ctx context.Context, node model.Node) (string, error) {
	result, err := (process.OSRunner{}).Run(ctx, endpoint.Command(node, "printf", "%s", "$HOME"))
	if err != nil {
		return "", err
	}
	home, err := endpoint.ParseProbeValue(result)
	if err != nil {
		return "", err
	}
	if !strings.HasPrefix(home, "/") || strings.ContainsAny(home, "\r\n;|&$`'\"") {
		return "", fmt.Errorf("remote home path is unsafe: %q", home)
	}
	return home, nil
}

func rootedPath(root, relative string) (string, error) {
	if !strings.HasPrefix(root, "/") {
		return "", fmt.Errorf("location root must be absolute: %q", root)
	}
	if relative == "" || strings.Contains(relative, "\x00") {
		return "", errors.New("transfer path is empty or contains NUL")
	}
	for _, part := range strings.Split(relative, "/") {
		if part == ".." {
			return "", fmt.Errorf("transfer path escapes location root: %q", relative)
		}
	}
	return path.Join(root, relative), nil
}

func flagsFirst(args []string, valueFlags ...string) []string {
	values := map[string]bool{}
	for _, flagName := range valueFlags {
		values[flagName] = true
	}
	var flags, positional []string
	for i := 0; i < len(args); i++ {
		arg := args[i]
		if !strings.HasPrefix(arg, "-") {
			positional = append(positional, arg)
			continue
		}
		flags = append(flags, arg)
		name := arg
		if p := strings.IndexByte(name, '='); p >= 0 {
			name = name[:p]
		}
		if values[name] && !strings.ContainsRune(arg, '=') && i+1 < len(args) {
			i++
			flags = append(flags, args[i])
		}
	}
	return append(flags, positional...)
}
