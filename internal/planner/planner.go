package planner

import (
	"fmt"
	"strings"

	"github.com/ybchaabane/detfer/internal/config"
	"github.com/ybchaabane/detfer/internal/model"
	"github.com/ybchaabane/detfer/internal/pathenv"
)

func ParseLocation(s string) (model.LocationRef, error) {
	p := strings.IndexByte(s, ':')
	if p <= 0 || p == len(s)-1 {
		return model.LocationRef{}, fmt.Errorf("location %q must be NAME:PATH", s)
	}
	return model.LocationRef{Location: s[:p], Path: s[p+1:]}, nil
}
func Plan(c config.Config, src, dst string) (model.Route, error) {
	s, err := ParseLocation(src)
	if err != nil {
		return model.Route{}, err
	}
	d, err := ParseLocation(dst)
	if err != nil {
		return model.Route{}, err
	}
	sl, ok := c.Locations[s.Location]
	if !ok {
		return model.Route{}, fmt.Errorf("unknown source location %q", s.Location)
	}
	dl, ok := c.Locations[d.Location]
	if !ok {
		return model.Route{}, fmt.Errorf("unknown destination location %q", d.Location)
	}
	if sl.Type != model.Filesystem || dl.Type != model.Filesystem {
		return model.Route{}, fmt.Errorf("initial rsync planner supports filesystem locations only")
	}
	if sl.Node == "" || dl.Node == "" {
		return model.Route{}, fmt.Errorf("filesystem locations require nodes")
	}
	for _, location := range []struct {
		name string
		root string
		path string
	}{
		{s.Location, sl.Root, s.Path},
		{d.Location, dl.Root, d.Path},
	} {
		if _, err := pathenv.Join(location.root, location.path); err != nil {
			return model.Route{}, fmt.Errorf("location %q: %w", location.name, err)
		}
	}
	sourceNode, ok := c.Nodes[sl.Node]
	if !ok || sourceNode.SSH == "" {
		return model.Route{}, fmt.Errorf("source node %q has no SSH alias", sl.Node)
	}
	destNode, ok := c.Nodes[dl.Node]
	if !ok || destNode.SSH == "" {
		return model.Route{}, fmt.Errorf("destination node %q has no SSH alias", dl.Node)
	}
	executor, direction := dl.Node, model.Pull
	if sl.Node == dl.Node {
		direction = model.Local
	} else if !destNode.Executor && sourceNode.Executor {
		executor, direction = sl.Node, model.Push
	}
	executorNode, ok := c.Nodes[executor]
	if !ok || executorNode.SSH == "" {
		return model.Route{}, fmt.Errorf("executor node %q has no SSH alias", executor)
	}
	if direction != model.Local && !executorNode.ForwardAgent {
		return model.Route{}, fmt.Errorf("executor node %q requires forward_agent for a cross-node route", executor)
	}
	return model.Route{Source: s, Destination: d, Executor: executor, Engine: "rsync", Direction: direction, Relay: false}, nil
}
