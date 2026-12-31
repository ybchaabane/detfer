package planner

import (
	"strings"
	"testing"

	"github.com/ybchaabane/detfer/internal/config"
	"github.com/ybchaabane/detfer/internal/model"
)

func TestPlanSelectsDestinationExecutor(t *testing.T) {
	c := config.Config{Nodes: map[string]model.Node{
		"alpha": {Name: "alpha", SSH: "alpha"},
		"gamma": {Name: "gamma", SSH: "gamma", ForwardAgent: true},
	}, Locations: map[string]model.Location{
		"alpha-work":    {Name: "alpha-work", Type: model.Filesystem, Node: "alpha", Root: "/work"},
		"gamma-project": {Name: "gamma-project", Type: model.Filesystem, Node: "gamma", Root: "/project"},
	}}
	r, err := Plan(c, "alpha-work:run 42", "gamma-project:run 42")
	if err != nil {
		t.Fatal(err)
	}
	if r.Executor != "gamma" || r.Engine != "rsync" || r.Direction != model.Pull || r.Relay {
		t.Fatalf("unexpected route: %+v", r)
	}
}
func TestParseLocationRejectsMissingPath(t *testing.T) {
	if _, err := ParseLocation("alpha-work"); err == nil {
		t.Fatal("expected error")
	}
}

func TestPlanSelectsLocalRouteOnSameNode(t *testing.T) {
	c := config.Config{
		Nodes: map[string]model.Node{"gamma": {Name: "gamma", SSH: "gamma"}},
		Locations: map[string]model.Location{
			"source":      {Name: "source", Type: model.Filesystem, Node: "gamma", Root: "/project"},
			"destination": {Name: "destination", Type: model.Filesystem, Node: "gamma", Root: "/project"},
		},
	}
	route, err := Plan(c, "source:file", "destination:copy")
	if err != nil || route.Executor != "gamma" || route.Direction != model.Local || route.Relay {
		t.Fatalf("route = %+v, err = %v", route, err)
	}
}

func TestPlanSelectsSourcePushWhenOnlySourceIsExecutor(t *testing.T) {
	c := config.Config{Nodes: map[string]model.Node{
		"alpha": {Name: "alpha", SSH: "alpha", Executor: true, ForwardAgent: true},
		"gamma": {Name: "gamma", SSH: "gamma"},
	}, Locations: map[string]model.Location{
		"alpha-work":    {Name: "alpha-work", Type: model.Filesystem, Node: "alpha", Root: "/work"},
		"gamma-project": {Name: "gamma-project", Type: model.Filesystem, Node: "gamma", Root: "/project"},
	}}
	route, err := Plan(c, "alpha-work:run42", "gamma-project:run42")
	if err != nil {
		t.Fatal(err)
	}
	if route.Executor != "alpha" || route.Direction != model.Push || route.Relay {
		t.Fatalf("unexpected route: %+v", route)
	}
}

func TestPlanKeepsDestinationPullWhenDestinationIsExecutor(t *testing.T) {
	c := config.Config{Nodes: map[string]model.Node{
		"alpha": {Name: "alpha", SSH: "alpha", Executor: true, ForwardAgent: true},
		"gamma": {Name: "gamma", SSH: "gamma", Executor: true, ForwardAgent: true},
	}, Locations: map[string]model.Location{
		"alpha-work":    {Name: "alpha-work", Type: model.Filesystem, Node: "alpha", Root: "/work"},
		"gamma-project": {Name: "gamma-project", Type: model.Filesystem, Node: "gamma", Root: "/project"},
	}}
	route, err := Plan(c, "alpha-work:run42", "gamma-project:run42")
	if err != nil {
		t.Fatal(err)
	}
	if route.Executor != "gamma" || route.Direction != model.Pull {
		t.Fatalf("unexpected route: %+v", route)
	}
}

func TestPlanRejectsMissingNodeAndForwarding(t *testing.T) {
	c := config.Config{
		Nodes: map[string]model.Node{"gamma": {Name: "gamma", SSH: "gamma"}},
		Locations: map[string]model.Location{
			"source":      {Type: model.Filesystem, Node: "alpha", Root: "/work"},
			"destination": {Type: model.Filesystem, Node: "gamma", Root: "/project"},
		},
	}
	if _, err := Plan(c, "source:file", "destination:copy"); err == nil || !strings.Contains(err.Error(), "source node") {
		t.Fatalf("missing source node accepted: %v", err)
	}
	c.Nodes["alpha"] = model.Node{Name: "alpha", SSH: "alpha"}
	if _, err := Plan(c, "source:file", "destination:copy"); err == nil || !strings.Contains(err.Error(), "forward_agent") {
		t.Fatalf("missing agent forwarding accepted: %v", err)
	}
	c.Nodes["gamma"] = model.Node{Name: "gamma", SSH: "gamma", ForwardAgent: true}
	if _, err := Plan(c, "source:../escape", "destination:copy"); err == nil || !strings.Contains(err.Error(), "escapes") {
		t.Fatalf("traversal accepted: %v", err)
	}
	c.Locations["source"] = model.Location{Type: model.Filesystem, Node: "alpha", Root: "relative"}
	if _, err := Plan(c, "source:file", "destination:copy"); err == nil || !strings.Contains(err.Error(), "root") {
		t.Fatalf("invalid root accepted: %v", err)
	}
}
