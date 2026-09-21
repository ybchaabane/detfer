package main

import (
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"os"
	"path/filepath"

	"remote-xfer/internal/config"
	"remote-xfer/internal/planner"
)

const version = "0.1.0-dev"

func main() {
	if len(os.Args) < 2 {
		usage()
		return
	}
	switch os.Args[1] {
	case "version":
		fmt.Println(version)
	case "endpoints":
		runEndpoints(os.Args[2:])
	case "plan":
		runPlan(os.Args[2:])
	default:
		fmt.Fprintf(os.Stderr, "unknown command %q\n", os.Args[1])
		usage()
		os.Exit(2)
	}
}
func usage() { fmt.Println("usage: ssh-xfer {version|endpoints|plan SRC DST}") }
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
