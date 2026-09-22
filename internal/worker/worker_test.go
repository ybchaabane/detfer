package worker

import (
	"context"
	"remote-xfer/internal/model"
	"remote-xfer/internal/protocol"
	"remote-xfer/internal/store"
	"testing"
	"time"
)

func TestWorkerMissingJob(t *testing.T) {
	if err := (Service{Store: store.New(t.TempDir())}).Run(context.Background(), "gamma:missing"); err == nil {
		t.Fatal("expected missing job")
	}
}
func TestTransitionPersistsState(t *testing.T) {
	s := store.New(t.TempDir())
	id, _ := store.NewID("gamma")
	j := store.Job{ID: id, State: store.Submitted, Route: model.Route{}, Spec: protocol.TransferSpec{}, CreatedAt: time.Now(), UpdatedAt: time.Now()}
	if err := s.Create(j); err != nil {
		t.Fatal(err)
	}
	svc := Service{Store: s}
	if err := svc.transition(j, store.Authenticating, "test"); err != nil {
		t.Fatal(err)
	}
	got, _ := s.Get(id)
	if got.State != store.Authenticating {
		t.Fatalf("state=%s", got.State)
	}
}
