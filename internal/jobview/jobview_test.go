package jobview

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/ybchaabane/detfer/internal/store"
)

func TestCollectKeepsReachableJobsAndReportsFailures(t *testing.T) {
	now := time.Now()
	result := Collect(context.Background(), []string{"slow", "good", "bad"}, func(ctx context.Context, name string) ([]store.Job, error) {
		switch name {
		case "bad":
			return nil, errors.New("unreachable")
		case "slow":
			return []store.Job{{ID: "slow:old", CreatedAt: now.Add(-time.Hour)}}, nil
		default:
			return []store.Job{{ID: "good:new", CreatedAt: now}}, nil
		}
	})
	if len(result.Jobs) != 2 || result.Jobs[0].ID != "good:new" || result.Jobs[1].ID != "slow:old" {
		t.Fatalf("jobs = %+v", result.Jobs)
	}
	if len(result.Errors) != 1 || result.Errors[0].Executor != "bad" {
		t.Fatalf("errors = %+v", result.Errors)
	}
}
