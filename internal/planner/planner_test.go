package planner

import (
	"route-xfer/internal/config"
	"route-xfer/internal/model"
	"testing"
)

func TestPlanSelectsDestinationExecutor(t *testing.T) {
	c := config.Config{Nodes: map[string]model.Node{"gamma": {Name: "gamma"}}, Locations: map[string]model.Location{"alpha-work": {Name: "alpha-work", Type: model.Filesystem, Node: "alpha"}, "gamma-project": {Name: "gamma-project", Type: model.Filesystem, Node: "gamma"}}}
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
		Nodes: map[string]model.Node{"gamma": {Name: "gamma"}},
		Locations: map[string]model.Location{
			"source":      {Name: "source", Type: model.Filesystem, Node: "gamma"},
			"destination": {Name: "destination", Type: model.Filesystem, Node: "gamma"},
		},
	}
	route, err := Plan(c, "source:file", "destination:copy")
	if err != nil || route.Executor != "gamma" || route.Direction != model.Local || route.Relay {
		t.Fatalf("route = %+v, err = %v", route, err)
	}
}
