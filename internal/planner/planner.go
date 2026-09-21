package planner

import (
	"fmt"
	"remote-xfer/internal/config"
	"remote-xfer/internal/model"
	"strings"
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
	executor, direction := dl.Node, model.Pull
	if executor == sl.Node {
		direction = model.Push
	}
	if _, ok := c.Nodes[executor]; !ok {
		return model.Route{}, fmt.Errorf("executor node %q is not configured", executor)
	}
	return model.Route{Source: s, Destination: d, Executor: executor, Engine: "rsync", Direction: direction, Relay: false}, nil
}
