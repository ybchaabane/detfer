package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"sync"
	"time"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/ybchaabane/detfer/internal/agent"
	"github.com/ybchaabane/detfer/internal/bootstrap"
	"github.com/ybchaabane/detfer/internal/bootstrap/sshconfig"
	"github.com/ybchaabane/detfer/internal/config"
	"github.com/ybchaabane/detfer/internal/endpoint"
	"github.com/ybchaabane/detfer/internal/engine/rsync"
	"github.com/ybchaabane/detfer/internal/jobview"
	"github.com/ybchaabane/detfer/internal/model"
	"github.com/ybchaabane/detfer/internal/pathenv"
	"github.com/ybchaabane/detfer/internal/planner"
	"github.com/ybchaabane/detfer/internal/process"
	"github.com/ybchaabane/detfer/internal/protocol"
	"github.com/ybchaabane/detfer/internal/store"
	"github.com/ybchaabane/detfer/internal/termtext"
	"github.com/ybchaabane/detfer/internal/tui"
	"github.com/ybchaabane/detfer/internal/worker"
)

var version = "0.4.0-dev"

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
		if err := (agent.Server{Version: version, Store: store.New(jobStoreRoot(home)), Executor: executor}).Serve(os.Stdin, os.Stdout); err != nil {
			fatal(err)
		}
		return
	}
	if len(os.Args) == 3 && os.Args[1] == "worker" {
		if os.Getenv("DETFER_WORKER_START_GATE") == "1" {
			var signal [1]byte
			if _, err := io.ReadFull(os.Stdin, signal[:]); err != nil || signal[0] != 1 {
				fatal(errors.New("worker startup signal was not received"))
			}
		}
		home, err := os.UserHomeDir()
		if err != nil {
			fatal(err)
		}
		if err := (worker.Service{Store: store.New(jobStoreRoot(home))}).Run(context.Background(), os.Args[2]); err != nil {
			fatal(err)
		}
		return
	}
	switch os.Args[1] {
	case "help", "-h", "--help":
		usage()
	case "version":
		if len(os.Args) > 2 && os.Args[2] == "--json" {
			emit(map[string]any{"version": version, "protocol_major": protocol.Major, "protocol_minor": protocol.Minor})
			return
		}
		fmt.Println(version)
	case "config":
		runConfig(os.Args[2:])
	case "completion", "completions":
		runCompletion(os.Args[2:])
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
	case "jobs":
		runJobs(os.Args[2:])
	case "gc":
		runGC(os.Args[2:])
	case "prune":
		runPrune(os.Args[2:])
	case "status":
		runStatus(os.Args[2:])
	case "logs":
		runLogs(os.Args[2:])
	case "follow":
		runFollow(os.Args[2:])
	case "wait":
		runWait(os.Args[2:])
	case "cancel":
		runJobAction(os.Args[2:], "job.cancel")
	case "retry":
		runJobAction(os.Args[2:], "job.retry")
	case "tui":
		runTUI(os.Args[2:])
	default:
		fmt.Fprintf(os.Stderr, "unknown command %q\n\n%s", os.Args[1], usageText)
		os.Exit(2)
	}
}

const usageText = `detfer runs detached rsync transfers between SSH machines.

Usage:
  detfer COMMAND [options] [arguments]

Setup:
  config init        write a starter config file
  config check       validate the config file
  setup EXECUTOR     install the runtime and SSH settings on an executor
  doctor EXECUTOR    check that an executor and its routes are ready
  endpoints          list configured nodes and locations

Transfers:
  plan SRC DST       show which node would run a transfer
  cp SRC DST         preview (--dry-run) or submit a transfer
  jobs               list jobs on executor nodes
  status JOB         show a job's state and progress
  logs JOB           print a job's log
  follow JOB         stream a job's log until it finishes or --timeout
  wait JOB           wait until a job finishes
  cancel JOB         stop a running job
  retry JOB          restart a failed, cancelled, or interrupted job
  tui                browse and submit jobs in a terminal UI

Maintenance:
  gc EXECUTOR        find stale jobs and sockets (--dry-run to preview)
  prune EXECUTOR     preview old records and runtimes (--apply to remove)
  completion SHELL   print Bash, Zsh, or Fish completions
  version            print the version

SRC and DST are LOCATION:PATH using locations from the config file.
Run "detfer config" to print the path, or set $DETFER_CONFIG.
Run "detfer COMMAND -h" for a command's options.
`

func usage() { fmt.Print(usageText) }
func configPath() string {
	if p := os.Getenv("DETFER_CONFIG"); p != "" {
		return p
	}
	path, err := defaultConfigPath()
	if err != nil {
		return "config.toml"
	}
	if _, err := os.Stat(path); err == nil {
		return path
	}
	if legacy, err := legacyDarwinConfigPath(); err == nil {
		if _, err := os.Stat(legacy); err == nil {
			return legacy
		}
	}
	return path
}

func defaultConfigPath() (string, error) {
	if d := os.Getenv("XDG_CONFIG_HOME"); d != "" {
		if !filepath.IsAbs(d) {
			return "", fmt.Errorf("XDG_CONFIG_HOME is not an absolute path")
		}
		return filepath.Join(d, "detfer", "config.toml"), nil
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(home, ".config", "detfer", "config.toml"), nil
}

func legacyDarwinConfigPath() (string, error) {
	if runtime.GOOS != "darwin" {
		return "", os.ErrNotExist
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(home, "Library", "Application Support", "detfer", "config.toml"), nil
}

func jobStoreRoot(home string) string {
	return filepath.Join(home, ".local/state/detfer/jobs")
}
func loadConfig() config.Config {
	path := configPath()
	c, err := config.Load(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			fatal(fmt.Errorf("config file %s not found; run detfer config init or set DETFER_CONFIG", path))
		}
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
		fmt.Printf("node %-16s ssh=%s forward-agent=%t", name, n.SSH, n.ForwardAgent)
		if n.ProxyJump != "" {
			fmt.Printf(" proxy-jump=%s", n.ProxyJump)
		}
		fmt.Println()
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
func fatal(err error) {
	fmt.Fprintln(os.Stderr, "error:", termtext.ForFile(os.Stderr, err.Error()))
	os.Exit(1)
}

func targetNodes(c config.Config, names string) ([]bootstrap.Target, error) {
	if names == "" {
		return nil, errors.New("--targets is required")
	}
	runner := process.OSRunner{}
	order, requested, err := targetOrder(c, names)
	if err != nil {
		return nil, err
	}
	var targets []bootstrap.Target
	for _, name := range order {
		target, err := resolveTarget(c, runner, name)
		if err != nil {
			return nil, err
		}
		target.HopOnly = !requested[name]
		targets = append(targets, target)
	}
	return targets, nil
}

func targetOrder(c config.Config, names string) ([]string, map[string]bool, error) {
	requested := map[string]bool{}
	var order []string
	for _, name := range strings.Split(names, ",") {
		name = strings.TrimSpace(name)
		if name == "" {
			return nil, nil, errors.New("empty target node")
		}
		if _, ok := c.Nodes[name]; !ok {
			return nil, nil, fmt.Errorf("unknown target node %q", name)
		}
		if !requested[name] {
			requested[name] = true
			order = append(order, name)
		}
	}
	listed := map[string]bool{}
	for name := range requested {
		listed[name] = true
	}
	for _, name := range append([]string{}, order...) {
		for hop := c.Nodes[name].ProxyJump; hop != ""; hop = c.Nodes[hop].ProxyJump {
			if !requested[hop] {
				requested[hop] = true
				order = append(order, hop)
			}
		}
	}
	return order, listed, nil
}

func resolveTarget(c config.Config, runner process.Runner, name string) (bootstrap.Target, error) {
	node, ok := c.Nodes[name]
	if !ok {
		return bootstrap.Target{}, fmt.Errorf("unknown target node %q", name)
	}
	resolved, err := endpoint.Resolve(context.Background(), runner, node.SSH)
	if err != nil {
		return bootstrap.Target{}, err
	}
	key := node.PublicKey
	if key == "" {
		key = resolved.Identity + ".pub"
	}
	key, err = sshconfig.ExpandUserPath(key)
	if err != nil {
		return bootstrap.Target{}, fmt.Errorf("expand %s public key: %w", name, err)
	}
	if _, err := os.Stat(key); err != nil {
		return bootstrap.Target{}, fmt.Errorf("public key for %s not found at %q: %w", name, key, err)
	}
	knownHosts, err := controllerKnownHosts(runner, resolved)
	if err != nil {
		return bootstrap.Target{}, fmt.Errorf("known host keys for %s: %w", name, err)
	}
	node.PublicKey = key
	return bootstrap.Target{Node: node, Config: resolved, KnownHosts: knownHosts}, nil
}

func controllerKnownHosts(runner process.Runner, resolved endpoint.SSHConfig) ([]byte, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return nil, err
	}
	knownHostsPath := filepath.Join(home, ".ssh", "known_hosts")
	if _, err := os.Stat(knownHostsPath); err != nil {
		return nil, fmt.Errorf("read %s: %w", knownHostsPath, err)
	}
	candidates := []string{resolved.HostName}
	if resolved.Port != "" && resolved.Port != "22" {
		candidates = append(candidates, "["+resolved.HostName+"]:"+resolved.Port)
	}
	var records []byte
	seen := map[string]bool{}
	for _, candidate := range candidates {
		result, _ := runner.Run(context.Background(), process.Command{Program: "ssh-keygen", Args: []string{"-F", candidate, "-f", knownHostsPath}})
		if len(result.Stdout) == 0 {
			continue
		}
		selected, err := sshconfig.ExtractKnownHosts(result.Stdout)
		if err != nil {
			return nil, err
		}
		for _, line := range strings.Split(string(selected), "\n") {
			if line != "" && !seen[line] {
				seen[line] = true
				records = append(records, []byte(line+"\n")...)
			}
		}
	}
	if len(records) == 0 {
		return nil, fmt.Errorf("no entry for %s in %s", resolved.HostName, knownHostsPath)
	}
	return records, nil
}

func runSetup(args []string) {
	fs := flag.NewFlagSet("setup", flag.ExitOnError)
	targetsArg := fs.String("targets", "", "comma-separated second-hop target nodes")
	localOnly := fs.Bool("local-only", false, "install without a second-hop SSH target")
	binary := fs.String("binary", "", "Linux runtime binary to upload")
	_ = fs.Parse(flagsFirst(args, "--targets", "--binary"))
	if fs.NArg() != 1 {
		fatal(errors.New("setup requires an executor node"))
	}
	if *binary == "" {
		fatal(errors.New("setup requires --binary PATH"))
	}
	c := loadConfig()
	if err := requireLocalAgent(*localOnly); err != nil {
		fatal(err)
	}
	executor, ok := c.Nodes[fs.Arg(0)]
	if !ok {
		fatal(fmt.Errorf("unknown executor node %q", fs.Arg(0)))
	}
	var targets []bootstrap.Target
	if *localOnly {
		if *targetsArg != "" {
			fatal(errors.New("--local-only cannot be combined with --targets"))
		}
	} else {
		var err error
		targets, err = targetNodes(c, *targetsArg)
		if err != nil {
			fatal(err)
		}
	}
	if err := (bootstrap.Service{Runner: process.OSRunner{}, Version: version, Binary: *binary}).Setup(context.Background(), executor, targets); err != nil {
		fatal(err)
	}
	fmt.Println("setup complete")
}

func runDoctor(args []string) {
	fs := flag.NewFlagSet("doctor", flag.ExitOnError)
	targetsArg := fs.String("targets", "", "comma-separated second-hop target nodes")
	localOnly := fs.Bool("local-only", false, "check an executor without a second-hop SSH target")
	_ = fs.Parse(flagsFirst(args, "--targets"))
	if fs.NArg() != 1 {
		fatal(errors.New("doctor requires an executor node"))
	}
	c := loadConfig()
	if err := requireLocalAgent(*localOnly); err != nil {
		fmt.Fprintln(os.Stderr, "✗", termtext.ForFile(os.Stderr, err.Error()))
		os.Exit(1)
	}
	executor, ok := c.Nodes[fs.Arg(0)]
	if !ok {
		fatal(fmt.Errorf("unknown executor node %q", fs.Arg(0)))
	}
	var targets []bootstrap.Target
	if *localOnly {
		if *targetsArg != "" {
			fatal(errors.New("--local-only cannot be combined with --targets"))
		}
	} else {
		var err error
		targets, err = targetNodes(c, *targetsArg)
		if err != nil {
			fatal(err)
		}
	}
	service := bootstrap.Service{Runner: process.OSRunner{}}
	failures := service.Doctor(context.Background(), executor, targets)
	locations := make([]model.Location, 0, len(c.Locations))
	for name, location := range c.Locations {
		location.Name = name
		locations = append(locations, location)
	}
	failures = append(failures, service.CheckLocations(context.Background(), executor, targets, locations)...)
	failures = append(failures, service.CheckWritableTargets(context.Background(), executor, targets, pushDestinations(c, executor.Name, locations))...)
	if len(failures) > 0 {
		for _, failure := range failures {
			fmt.Fprintln(os.Stderr, "✗", termtext.ForFile(os.Stderr, failure.Error()))
		}
		os.Exit(1)
	}
	fmt.Println("doctor: ready")
}

func pushDestinations(c config.Config, executor string, locations []model.Location) []model.Location {
	var dests []model.Location
	seen := map[string]bool{}
	for _, source := range locations {
		if source.Node != executor || source.Name == "" {
			continue
		}
		for _, dest := range locations {
			if dest.Node == executor || dest.Name == "" || seen[dest.Name] {
				continue
			}
			route, err := planner.Plan(c, source.Name+":push-check", dest.Name+":push-check")
			if err != nil || route.Executor != executor || route.Direction != model.Push {
				continue
			}
			seen[dest.Name] = true
			dests = append(dests, dest)
		}
	}
	return dests
}

func requireLocalAgent(localOnly bool) error {
	if localOnly {
		return nil
	}
	return localAgentCheck()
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
	foreground := fs.Bool("foreground", false, "wait for completion")
	dryRun := fs.Bool("dry-run", false, "preview the transfer without creating a job")
	allChanges := fs.Bool("all", false, "show every preview change")
	overwrite := fs.Bool("overwrite", false, "allow an existing destination")
	contents := fs.Bool("contents", false, "copy directory contents instead of the directory itself")
	verifyCopy := fs.Bool("verify", false, "compare SHA-256 manifests after copying")
	var exclude stringList
	fs.Var(&exclude, "exclude", "exclude paths matching this rsync pattern; repeatable")
	bwlimit := fs.String("bwlimit", "", "limit transfer bandwidth, for example 10m")
	compress := fs.Bool("compress", false, "compress file data during the transfer")
	checksum := fs.Bool("checksum", false, "skip files that already match by checksum")
	_ = fs.Parse(flagsFirst(args, "--exclude", "--bwlimit"))
	if fs.NArg() != 2 {
		fatal(errors.New("cp requires SRC and DST"))
	}
	if err := rsync.ValidateFlags(exclude, *bwlimit); err != nil {
		fatal(err)
	}
	c := loadConfig()
	options := protocol.TransferSpec{DryRun: *dryRun, Overwrite: *overwrite, Contents: *contents, Verify: *verifyCopy, Exclude: exclude, BWLimit: *bwlimit, Compress: *compress, Checksum: *checksum}
	if *allChanges && !*dryRun {
		fatal(errors.New("--all requires --dry-run"))
	}
	if *dryRun {
		preview, err := previewTransfer(context.Background(), c, fs.Arg(0), fs.Arg(1), options)
		if err != nil {
			fatal(err)
		}
		if *allChanges {
			client, node, err := newJobClient(c, preview.Executor)
			if err != nil {
				fatal(err)
			}
			for offset := preview.NextOffset; offset > 0; {
				page, err := previewPageClient(context.Background(), client, node, preview.PreviewID, offset, protocol.PreviewPageSize)
				if err != nil {
					fatal(err)
				}
				preview.Changes = append(preview.Changes, page.Changes...)
				offset = page.NextOffset
			}
			preview.NextOffset = 0
		}
		if *jsonOut {
			emit(preview)
		} else {
			printPreview(preview)
		}
		if preview.ExitCode != 0 {
			os.Exit(1)
		}
		return
	}
	client, executor, job, err := submitJob(context.Background(), c, fs.Arg(0), fs.Arg(1), options)
	if err != nil {
		fatal(err)
	}
	if *jsonOut {
		if *foreground {
			job, _ = waitJob(client, executor, job, true, 0)
		}
		emit(job)
		return
	}
	if !*foreground {
		fmt.Printf("%s\n", job.ID)
		return
	}
	job, _ = waitJob(client, executor, job, true, 0)
	if job.State != store.Completed {
		os.Exit(1)
	}
}

func submitJob(ctx context.Context, c config.Config, source, destination string, options protocol.TransferSpec) (agent.Client, model.Node, store.Job, error) {
	client, executor, route, spec, err := buildTransfer(ctx, c, source, destination, options)
	if err != nil {
		return agent.Client{}, model.Node{}, store.Job{}, err
	}
	request := protocol.Request{
		RequestID: fmt.Sprintf("%d", time.Now().UnixNano()),
		Method:    "job.submit",
		Params: protocol.JobSubmit{
			Executor:      route.Executor,
			Route:         route,
			Spec:          spec,
			WorkerVersion: version,
		},
	}
	response, err := client.Call(ctx, executor, request)
	if err != nil {
		return agent.Client{}, model.Node{}, store.Job{}, err
	}
	var job store.Job
	if err := json.Unmarshal(response.Result, &job); err != nil {
		return agent.Client{}, model.Node{}, store.Job{}, fmt.Errorf("decode job: %w", err)
	}
	return client, executor, job, nil
}

func previewTransfer(ctx context.Context, c config.Config, source, destination string, options protocol.TransferSpec) (protocol.TransferPreview, error) {
	client, executor, route, spec, err := buildTransfer(ctx, c, source, destination, options)
	if err != nil {
		return protocol.TransferPreview{}, err
	}
	response, err := client.Call(ctx, executor, protocol.Request{
		RequestID: fmt.Sprintf("%d", time.Now().UnixNano()),
		Method:    "transfer.preview",
		Params:    protocol.TransferPreviewRequest{Executor: route.Executor, Route: route, Spec: spec},
	})
	if err != nil {
		return protocol.TransferPreview{}, err
	}
	var preview protocol.TransferPreview
	if err := json.Unmarshal(response.Result, &preview); err != nil {
		return protocol.TransferPreview{}, fmt.Errorf("decode transfer preview: %w", err)
	}
	preview.Executor = route.Executor
	return preview, nil
}

func previewPage(ctx context.Context, c config.Config, executor, id string, offset, limit int) (protocol.PreviewPage, error) {
	client, node, err := newJobClient(c, executor)
	if err != nil {
		return protocol.PreviewPage{}, err
	}
	return previewPageClient(ctx, client, node, id, offset, limit)
}
func previewPageClient(ctx context.Context, client agent.Client, node model.Node, id string, offset, limit int) (protocol.PreviewPage, error) {
	response, err := client.Call(ctx, node, protocol.Request{RequestID: fmt.Sprintf("%d", time.Now().UnixNano()), Method: "transfer.preview.page", Params: protocol.PreviewPageRequest{PreviewID: id, Offset: offset, Limit: limit}})
	if err != nil {
		return protocol.PreviewPage{}, err
	}
	var page protocol.PreviewPage
	if err := json.Unmarshal(response.Result, &page); err != nil {
		return protocol.PreviewPage{}, err
	}
	return page, nil
}

func buildTransfer(ctx context.Context, c config.Config, source, destination string, options protocol.TransferSpec) (agent.Client, model.Node, model.Route, protocol.TransferSpec, error) {
	route, err := planner.Plan(c, source, destination)
	if err != nil {
		return agent.Client{}, model.Node{}, model.Route{}, protocol.TransferSpec{}, err
	}
	if route.Direction != model.Pull && route.Direction != model.Local && route.Direction != model.Push {
		return agent.Client{}, model.Node{}, model.Route{}, protocol.TransferSpec{}, errors.New("unsupported transfer direction")
	}
	sourceLoc := c.Locations[route.Source.Location]
	destLoc := c.Locations[route.Destination.Location]
	executor := c.Nodes[route.Executor]
	sourcePath, err := rootedPath(sourceLoc.Root, route.Source.Path)
	if err != nil {
		return agent.Client{}, model.Node{}, model.Route{}, protocol.TransferSpec{}, err
	}
	destinationPath, err := rootedPath(destLoc.Root, route.Destination.Path)
	if err != nil {
		return agent.Client{}, model.Node{}, model.Route{}, protocol.TransferSpec{}, err
	}
	home, err := remoteHome(ctx, executor)
	if err != nil {
		return agent.Client{}, model.Node{}, model.Route{}, protocol.TransferSpec{}, err
	}
	options.Engine = route.Engine
	options.Source = sourceLoc.Node + ":" + sourcePath
	options.Destination = destinationPath
	if route.Direction == model.Local {
		options.Source = sourcePath
		options.Local = true
	}
	if route.Direction == model.Push {
		options.Source = sourcePath
		options.Destination = destLoc.Node + ":" + destinationPath
		options.Push = true
	}
	options.ManagedConfig = path.Join(home, ".config/detfer/ssh/config")
	options.SourceRoot = sourceLoc.Root
	options.SourcePath = route.Source.Path
	options.DestinationRoot = destLoc.Root
	options.DestinationPath = route.Destination.Path
	client := agent.Client{Runner: process.OSRunner{}, AgentPath: path.Join(home, ".local/bin/detfer")}
	required := transferCapabilities(options)
	if err := requireCapabilities(ctx, client, executor, required); err != nil {
		return agent.Client{}, model.Node{}, model.Route{}, protocol.TransferSpec{}, err
	}
	return client, executor, route, options, nil
}

func transferCapabilities(options protocol.TransferSpec) []string {
	required := []string{"job.submit"}
	if options.Local {
		required = append(required, "transfer.local")
	}
	if options.Push {
		required = append(required, "transfer.push")
	}
	if options.DryRun {
		required = append(required, "transfer.preview.page")
	}
	if options.Verify && !options.DryRun {
		required = append(required, "transfer.verify.sha256")
	}
	if len(options.Exclude) > 0 || options.BWLimit != "" || options.Compress || options.Checksum {
		required = append(required, "transfer.rsync.flags")
	}
	return required
}

func requireVerificationCapability(ctx context.Context, client agent.Client, executor model.Node) error {
	return requireCapabilities(ctx, client, executor, []string{"transfer.verify.sha256"})
}

func requireCapabilities(ctx context.Context, client agent.Client, executor model.Node, required []string) error {
	response, err := client.Call(ctx, executor, protocol.Request{RequestID: fmt.Sprintf("%d", time.Now().UnixNano()), Method: "protocol.handshake", Params: map[string]any{}})
	if err != nil {
		return fmt.Errorf("check remote capabilities: %w", err)
	}
	var handshake protocol.Handshake
	if err := json.Unmarshal(response.Result, &handshake); err != nil {
		return fmt.Errorf("decode remote capabilities: %w", err)
	}
	for _, requiredCapability := range required {
		found := false
		for _, capability := range handshake.Capabilities {
			if capability == requiredCapability {
				found = true
				break
			}
		}
		if !found {
			return fmt.Errorf("remote runtime lacks %s; rerun setup with the current binary", requiredCapability)
		}
	}
	return nil
}

func printPreview(preview protocol.TransferPreview) {
	fmt.Printf("Source:      %s\nDestination: %s\nExists:      %t\nExit code:   %d\nChanges:     %d added, %d updated, %d metadata\n", preview.Source, preview.Destination, preview.DestinationExists, preview.ExitCode, preview.Counts.Added, preview.Counts.Updated, preview.Counts.Metadata)
	if preview.SpaceKnown {
		fmt.Printf("Source size: %d bytes\nFree space:  %d bytes\n", preview.SourceBytes, preview.DestFreeBytes)
		if preview.SourceBytes > preview.DestFreeBytes {
			fmt.Println("Warning:     destination free space is smaller than the source size")
		}
	}
	if preview.DestinationConflict {
		fmt.Println("Conflict:    destination exists; use --overwrite to allow submission")
	}
	printPreviewPage(protocol.PreviewPage{Changes: preview.Changes, NextOffset: preview.NextOffset})
	if preview.Stderr != "" {
		fmt.Fprintf(os.Stderr, "\n%s", termtext.ForFile(os.Stderr, preview.Stderr))
	}
}

func printPreviewPage(page protocol.PreviewPage) {
	for _, change := range page.Changes {
		fmt.Printf("%-9s %q (%s)\n", change.Action, change.DestinationPath, change.Itemize)
	}
	if page.NextOffset > 0 {
		fmt.Printf("More changes available at offset %d; use --all to show them.\n", page.NextOffset)
	}
}

func runJobs(args []string) {
	fs := flag.NewFlagSet("jobs", flag.ExitOnError)
	jsonOut := fs.Bool("json", false, "emit JSON")
	executorArg := fs.String("executor", "", "executor node")
	_ = fs.Parse(flagsFirst(args, "--executor"))
	c := loadConfig()
	names := []string{}
	if *executorArg != "" {
		if _, ok := c.Nodes[*executorArg]; !ok {
			fatal(fmt.Errorf("unknown executor node %q", *executorArg))
		}
		names = []string{*executorArg}
	} else {
		names = configuredExecutors(c)
	}
	if len(names) == 0 {
		fatal(errors.New("no executor nodes configured"))
	}
	result := jobview.Collect(context.Background(), names, func(ctx context.Context, name string) ([]store.Job, error) { return remoteJobs(ctx, c, name) })
	if *jsonOut {
		emit(result)
	} else {
		for _, job := range result.Jobs {
			fmt.Println(termtext.ForFile(os.Stdout, formatJobLine(job)))
		}
		for _, failure := range result.Errors {
			fmt.Fprintf(os.Stderr, "%s: %s\n", failure.Executor, termtext.ForFile(os.Stderr, failure.Error))
		}
	}
	if len(result.Errors) > 0 {
		os.Exit(1)
	}
}

func formatJobLine(job store.Job) string {
	source := job.Route.Source.Location + ":" + job.Route.Source.Path
	destination := job.Route.Destination.Location + ":" + job.Route.Destination.Path
	line := fmt.Sprintf("%-28s %-14s %-12s %s → %s", job.ID, job.State, job.Executor, source, destination)
	if job.Progress != nil && (job.Progress.Percent > 0 || job.Progress.BytesTransferred > 0) {
		if job.Progress.Percent > 0 {
			line += fmt.Sprintf("  %.0f%%", job.Progress.Percent)
		} else {
			line += fmt.Sprintf("  %d B", job.Progress.BytesTransferred)
		}
	}
	if !job.UpdatedAt.IsZero() {
		line += "  " + job.UpdatedAt.Local().Format("2006-01-02 15:04")
	}
	if job.Error != "" {
		line += "  " + job.Error
	}
	return line
}

func configuredExecutors(c config.Config) []string {
	names := []string{}
	for name, node := range c.Nodes {
		if node.Executor {
			names = append(names, name)
		}
	}
	sort.Strings(names)
	return names
}

func runGC(args []string) {
	fs := flag.NewFlagSet("gc", flag.ExitOnError)
	dryRun := fs.Bool("dry-run", false, "inspect without changing job state")
	jsonOut := fs.Bool("json", false, "emit JSON")
	_ = fs.Parse(flagsFirst(args))
	if fs.NArg() != 1 {
		fatal(errors.New("gc requires an executor node"))
	}
	c := loadConfig()
	client, node, err := newJobClient(c, fs.Arg(0))
	if err != nil {
		fatal(err)
	}
	response, err := client.Call(context.Background(), node, protocol.Request{
		RequestID: fmt.Sprintf("%d", time.Now().UnixNano()),
		Method:    "job.gc",
		Params:    map[string]bool{"dry_run": *dryRun},
	})
	if err != nil {
		fatal(err)
	}
	if *jsonOut {
		fmt.Println(string(response.Result))
		return
	}
	var candidates []struct {
		JobID  string `json:"job_id"`
		Action string `json:"action"`
	}
	if err := json.Unmarshal(response.Result, &candidates); err != nil {
		fatal(err)
	}
	for _, candidate := range candidates {
		fmt.Printf("%s: %s\n", candidate.JobID, candidate.Action)
	}
	if len(candidates) == 0 {
		fmt.Println("gc: no stale active jobs")
	}
}

func runPrune(args []string) {
	fs := flag.NewFlagSet("prune", flag.ExitOnError)
	apply := fs.Bool("apply", false, "remove eligible records and unused runtime versions")
	jsonOut := fs.Bool("json", false, "emit JSON")
	_ = fs.Parse(flagsFirst(args))
	if fs.NArg() != 1 {
		fatal(errors.New("prune requires an executor node"))
	}
	c := loadConfig()
	client, node, err := newJobClient(c, fs.Arg(0))
	if err != nil {
		fatal(err)
	}
	response, err := client.Call(context.Background(), node, protocol.Request{
		RequestID: fmt.Sprintf("%d", time.Now().UnixNano()),
		Method:    "job.prune",
		Params:    map[string]bool{"apply": *apply},
	})
	if err != nil {
		fatal(err)
	}
	if *jsonOut {
		fmt.Println(string(response.Result))
		return
	}
	var candidates []struct {
		Kind string `json:"kind"`
		Name string `json:"name"`
	}
	if err := json.Unmarshal(response.Result, &candidates); err != nil {
		fatal(err)
	}
	verb := "eligible"
	if *apply {
		verb = "removed"
	}
	for _, candidate := range candidates {
		fmt.Printf("%s %s: %s\n", verb, candidate.Kind, candidate.Name)
	}
	if len(candidates) == 0 {
		fmt.Println("prune: no eligible records or runtime versions")
	}
}

func runTUI(args []string) {
	fs := flag.NewFlagSet("tui", flag.ExitOnError)
	executorArg := fs.String("executor", "", "executor node")
	_ = fs.Parse(flagsFirst(args, "--executor"))
	c := loadConfig()
	names := configuredExecutors(c)
	if *executorArg != "" {
		if _, ok := c.Nodes[*executorArg]; !ok {
			fatal(fmt.Errorf("unknown executor node %q", *executorArg))
		}
		names = []string{*executorArg}
	}
	if len(names) == 0 {
		fatal(errors.New("no executor nodes configured"))
	}
	mux, err := endpoint.StartMux()
	if err != nil {
		fatal(err)
	}
	defer mux.Close()
	var cacheMu sync.Mutex
	clientCache := map[string]tui.Backend{}
	backend := tui.MultiBackend{Names: names, Open: func(ctx context.Context, name string) (tui.Backend, error) {
		cacheMu.Lock()
		if cached, ok := clientCache[name]; ok {
			cacheMu.Unlock()
			return cached, nil
		}
		cacheMu.Unlock()
		client, node, err := newJobClientMux(ctx, c, name, mux)
		if err != nil {
			return nil, err
		}
		opened := tui.RemoteBackend{Client: client, Node: node}
		cacheMu.Lock()
		clientCache[name] = opened
		cacheMu.Unlock()
		return opened, nil
	}}
	locations := make([]string, 0, len(c.Locations))
	for location := range c.Locations {
		locations = append(locations, location)
	}
	transferer := tui.TransfererFuncs{
		SubmitFunc: func(ctx context.Context, source, destination string, options protocol.TransferSpec) (store.Job, error) {
			_, _, job, err := submitJob(ctx, c, source, destination, options)
			return job, err
		},
		PreviewFunc: func(ctx context.Context, source, destination string, options protocol.TransferSpec) (protocol.TransferPreview, error) {
			return previewTransfer(ctx, c, source, destination, options)
		},
		PageFunc: func(ctx context.Context, executor, id string, offset, limit int) (protocol.PreviewPage, error) {
			return previewPage(ctx, c, executor, id, offset, limit)
		},
	}
	if _, err := tea.NewProgram(tui.NewWithTransferer(backend, transferer, locations)).Run(); err != nil {
		mux.Close()
		fatal(err)
	}
}

func runStatus(args []string) {
	fs := flag.NewFlagSet("status", flag.ExitOnError)
	jsonOut := fs.Bool("json", false, "emit JSON")
	_ = fs.Parse(flagsFirst(args))
	if fs.NArg() != 1 {
		fatal(errors.New("status requires JOB"))
	}
	c := loadConfig()
	client, node := clientForJob(c, fs.Arg(0))
	response, err := client.Call(context.Background(), node, protocol.Request{RequestID: fmt.Sprintf("%d", time.Now().UnixNano()), Method: "job.get", Params: map[string]string{"job_id": fs.Arg(0)}})
	if err != nil {
		fatal(err)
	}
	var job store.Job
	if err := json.Unmarshal(response.Result, &job); err != nil {
		fatal(err)
	}
	if *jsonOut {
		emit(job)
		return
	}
	printJob(job)
}

func runLogs(args []string) {
	fs := flag.NewFlagSet("logs", flag.ExitOnError)
	jsonOut := fs.Bool("json", false, "emit JSON")
	stream := fs.String("stream", "stdout", "stdout or stderr")
	offset := fs.Int64("offset", 0, "byte offset")
	limit := fs.Int("limit", 64*1024, "maximum bytes")
	_ = fs.Parse(flagsFirst(args, "--stream", "--offset", "--limit"))
	if fs.NArg() != 1 {
		fatal(errors.New("logs requires JOB"))
	}
	c := loadConfig()
	client, node := clientForJob(c, fs.Arg(0))
	chunk := readLog(client, node, fs.Arg(0), *stream, *offset, *limit)
	if *jsonOut {
		emit(chunk)
		return
	}
	fmt.Print(termtext.ForFile(os.Stdout, chunk.Data))
}

func runFollow(args []string) {
	fs := flag.NewFlagSet("follow", flag.ExitOnError)
	stream := fs.String("stream", "both", "stdout, stderr, or both")
	timeout := fs.Duration("timeout", 0, "stop following after this duration and leave the job running")
	_ = fs.Parse(flagsFirst(args, "--stream", "--timeout"))
	if fs.NArg() != 1 {
		fatal(errors.New("follow requires JOB"))
	}
	if *timeout < 0 {
		fatal(errors.New("--timeout must be positive"))
	}
	streams, err := followStreams(*stream)
	if err != nil {
		fatal(err)
	}
	c := loadConfig()
	client, node := clientForJob(c, fs.Arg(0))
	job := store.Job{ID: fs.Arg(0)}
	offsets := map[string]int64{}
	var deadline time.Time
	if *timeout > 0 {
		deadline = time.Now().Add(*timeout)
	}
	for {
		response, err := client.Call(context.Background(), node, protocol.Request{RequestID: fmt.Sprintf("%d", time.Now().UnixNano()), Method: "job.get", Params: map[string]string{"job_id": job.ID}})
		if err != nil {
			fatal(err)
		}
		if err := json.Unmarshal(response.Result, &job); err != nil {
			fatal(err)
		}
		for _, name := range streams {
			chunk := readLog(client, node, job.ID, name, offsets[name], 64*1024)
			if chunk.Data == "" {
				continue
			}
			text := termtext.ForFile(os.Stdout, chunk.Data)
			if len(streams) > 1 {
				fmt.Printf("[%s]\n%s", name, text)
			} else {
				fmt.Print(text)
			}
			offsets[name] = chunk.NextOffset
		}
		if terminal(job.State) {
			break
		}
		if !deadline.IsZero() && !time.Now().Before(deadline) {
			fmt.Fprintln(os.Stderr, "follow timed out; job is still running")
			os.Exit(1)
		}
		time.Sleep(500 * time.Millisecond)
	}
}

func followStreams(stream string) ([]string, error) {
	switch stream {
	case "both", "":
		return []string{"stdout", "stderr"}, nil
	case "stdout", "stderr":
		return []string{stream}, nil
	default:
		return nil, fmt.Errorf("follow --stream must be stdout, stderr, or both")
	}
}

func runWait(args []string) {
	fs := flag.NewFlagSet("wait", flag.ExitOnError)
	jsonOut := fs.Bool("json", false, "emit JSON")
	notify := fs.Bool("notify", false, "send a desktop notification when the job finishes")
	timeout := fs.Duration("timeout", 0, "stop waiting after this duration and leave the job running")
	_ = fs.Parse(flagsFirst(args, "--timeout"))
	if fs.NArg() != 1 {
		fatal(errors.New("wait requires JOB"))
	}
	if *timeout < 0 {
		fatal(errors.New("--timeout must be positive"))
	}
	c := loadConfig()
	client, node := clientForJob(c, fs.Arg(0))
	job, timedOut := waitJob(client, node, store.Job{ID: fs.Arg(0)}, false, *timeout)
	if timedOut {
		if *jsonOut {
			emit(job)
		} else {
			printJob(job)
		}
		fmt.Fprintln(os.Stderr, "wait timed out; job is still running")
		os.Exit(1)
	}
	if *notify {
		notifyJob(job)
	}
	if *jsonOut {
		emit(job)
	} else {
		printJob(job)
	}
	if job.State != store.Completed {
		os.Exit(1)
	}
}

func notifyJob(job store.Job) {
	title := "detfer " + string(job.State)
	body := job.ID
	if job.Error != "" {
		body += ": " + job.Error
	}
	switch runtime.GOOS {
	case "darwin":
		_ = exec.Command("osascript", "-e", fmt.Sprintf("display notification %q with title %q", body, title)).Run()
	default:
		if path, err := exec.LookPath("notify-send"); err == nil {
			_ = exec.Command(path, title, body).Run()
		}
	}
}

func runJobAction(args []string, method string) {
	fs := flag.NewFlagSet(method, flag.ExitOnError)
	jsonOut := fs.Bool("json", false, "emit JSON")
	_ = fs.Parse(flagsFirst(args))
	if fs.NArg() != 1 {
		fatal(fmt.Errorf("%s requires JOB", method))
	}
	c := loadConfig()
	client, node := clientForJob(c, fs.Arg(0))
	response, err := client.Call(context.Background(), node, protocol.Request{RequestID: fmt.Sprintf("%d", time.Now().UnixNano()), Method: method, Params: map[string]string{"job_id": fs.Arg(0)}})
	if err != nil {
		fatal(err)
	}
	var job store.Job
	if err := json.Unmarshal(response.Result, &job); err != nil {
		fatal(err)
	}
	if *jsonOut {
		emit(job)
		return
	}
	printJob(job)
}

func remoteJobs(ctx context.Context, c config.Config, name string) ([]store.Job, error) {
	client, node, err := newJobClientContext(ctx, c, name)
	if err != nil {
		return nil, err
	}
	response, err := client.Call(ctx, node, protocol.Request{RequestID: fmt.Sprintf("%d", time.Now().UnixNano()), Method: "job.list", Params: map[string]any{}})
	if err != nil {
		return nil, err
	}
	var jobs []store.Job
	err = json.Unmarshal(response.Result, &jobs)
	return jobs, err
}
func newJobClient(c config.Config, name string) (agent.Client, model.Node, error) {
	return newJobClientContext(context.Background(), c, name)
}
func newJobClientContext(ctx context.Context, c config.Config, name string) (agent.Client, model.Node, error) {
	return newJobClientMux(ctx, c, name, nil)
}
func newJobClientMux(ctx context.Context, c config.Config, name string, mux *endpoint.Mux) (agent.Client, model.Node, error) {
	node, ok := c.Nodes[name]
	if !ok {
		return agent.Client{}, model.Node{}, fmt.Errorf("unknown executor node %q", name)
	}
	home, err := remoteHomeMux(ctx, node, mux)
	if err != nil {
		return agent.Client{}, node, err
	}
	return agent.Client{Runner: process.OSRunner{}, AgentPath: path.Join(home, ".local/bin/detfer"), Mux: mux}, node, nil
}
func clientForJob(c config.Config, id string) (agent.Client, model.Node) {
	p := strings.IndexByte(id, ':')
	if p <= 0 {
		fatal(fmt.Errorf("job ID %q does not include an executor", id))
	}
	client, node, err := newJobClient(c, id[:p])
	if err != nil {
		fatal(err)
	}
	return client, node
}
func readLog(client agent.Client, node model.Node, id, stream string, offset int64, limit int) protocol.LogChunk {
	response, err := client.Call(context.Background(), node, protocol.Request{RequestID: fmt.Sprintf("%d", time.Now().UnixNano()), Method: "log.read", Params: protocol.LogRead{JobID: id, Stream: stream, Offset: offset, Limit: limit}})
	if err != nil {
		fatal(err)
	}
	var chunk protocol.LogChunk
	if err := json.Unmarshal(response.Result, &chunk); err != nil {
		fatal(err)
	}
	return chunk
}
func waitJob(client agent.Client, node model.Node, job store.Job, show bool, timeout time.Duration) (store.Job, bool) {
	var deadline time.Time
	if timeout > 0 {
		deadline = time.Now().Add(timeout)
	}
	for {
		response, err := client.Call(context.Background(), node, protocol.Request{RequestID: fmt.Sprintf("%d", time.Now().UnixNano()), Method: "job.get", Params: map[string]string{"job_id": job.ID}})
		if err != nil {
			fatal(err)
		}
		if err := json.Unmarshal(response.Result, &job); err != nil {
			fatal(err)
		}
		if show {
			fmt.Fprintf(os.Stderr, "%s %s\n", job.ID, job.State)
		}
		if terminal(job.State) {
			return job, false
		}
		if !deadline.IsZero() && !time.Now().Before(deadline) {
			return job, true
		}
		time.Sleep(500 * time.Millisecond)
	}
}
func terminal(state store.State) bool {
	return state == store.Completed || state == store.AuthRequired || state == store.Failed || state == store.Cancelled || state == store.Interrupted
}
func printJob(job store.Job) {
	fmt.Printf("%s\nstate: %s\nexecutor: %s\nsource: %s\ndestination: %s\n",
		termtext.ForFile(os.Stdout, job.ID),
		job.State,
		termtext.ForFile(os.Stdout, job.Executor),
		termtext.ForFile(os.Stdout, job.Spec.Source),
		termtext.ForFile(os.Stdout, job.Spec.Destination),
	)
	if job.Progress != nil {
		fmt.Printf("progress: %.1f%% (%d/%d bytes)\n", job.Progress.Percent, job.Progress.BytesTransferred, job.Progress.TotalBytes)
	}
	if job.Verification != nil {
		fmt.Printf("verified: %d files, %d directories, %d symlinks (%s)\n", job.Verification.Files, job.Verification.Directories, job.Verification.Symlinks, job.Verification.Algorithm)
	}
	if job.Error != "" {
		fmt.Printf("error: %s\n", termtext.ForFile(os.Stdout, job.Error))
	}
}

func remoteHome(ctx context.Context, node model.Node) (string, error) {
	return remoteHomeMux(ctx, node, nil)
}
func remoteHomeMux(ctx context.Context, node model.Node, mux *endpoint.Mux) (string, error) {
	node.ForwardAgent = false
	command := endpoint.Command(node, "printf", "%s", "$HOME")
	if mux != nil {
		command = endpoint.MuxCommand(mux, node, "printf", "%s", "$HOME")
	}
	result, err := (process.OSRunner{}).Run(ctx, command)
	if err != nil && mux != nil {
		mux.Reset()
		result, err = (process.OSRunner{}).Run(ctx, endpoint.MuxCommand(mux, node, "printf", "%s", "$HOME"))
	}
	if err != nil {
		return "", fmt.Errorf("connect to executor %q: %w", node.Name, err)
	}
	home, err := endpoint.ParseProbeValue(result)
	if err != nil {
		return "", err
	}
	if !bootstrap.SafeRemotePath(home) {
		return "", fmt.Errorf("remote home path is unsafe: %q", home)
	}
	return home, nil
}

func rootedPath(root, relative string) (string, error) {
	return pathenv.Join(root, relative)
}

type stringList []string

func (s *stringList) String() string { return strings.Join(*s, ",") }
func (s *stringList) Set(value string) error {
	*s = append(*s, value)
	return nil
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
