package main

import (
	_ "embed"
	"errors"
	"flag"
	"fmt"
	"os"
	"path/filepath"

	"github.com/ybchaabane/detfer/internal/config"
)

//go:embed examples/config.toml
var exampleConfig string

func runConfig(args []string) {
	if len(args) == 0 {
		fmt.Println(configPath())
		return
	}
	switch args[0] {
	case "init":
		runConfigInit(args[1:])
	case "check":
		runConfigCheck(args[1:])
	default:
		fatal(fmt.Errorf("unknown config command %q", args[0]))
	}
}

func runConfigInit(args []string) {
	fs := flag.NewFlagSet("config init", flag.ExitOnError)
	force := fs.Bool("force", false, "overwrite an existing config file")
	_ = fs.Parse(args)
	path := configPath()
	if err := writeExampleConfig(path, *force); err != nil {
		fatal(err)
	}
	fmt.Println(path)
}

func runConfigCheck(args []string) {
	fs := flag.NewFlagSet("config check", flag.ExitOnError)
	jsonOut := fs.Bool("json", false, "emit JSON")
	_ = fs.Parse(args)
	path := configPath()
	c, err := config.Load(path)
	if err != nil {
		fatal(err)
	}
	if *jsonOut {
		emit(map[string]any{"path": path, "nodes": len(c.Nodes), "locations": len(c.Locations), "executors": configuredExecutors(c)})
		return
	}
	fmt.Printf("%s: %d nodes, %d locations, %d executors\n", path, len(c.Nodes), len(c.Locations), len(configuredExecutors(c)))
}

func writeExampleConfig(path string, force bool) error {
	if _, err := os.Stat(path); err == nil && !force {
		return fmt.Errorf("config file %s already exists; use --force to overwrite", path)
	} else if err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		return err
	}
	return os.WriteFile(path, []byte(exampleConfig), 0600)
}
