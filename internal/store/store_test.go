package store

import (
	"os"
	"testing"
	"time"
)

func TestStoreRoundTripAndEvents(t *testing.T) {
	root := t.TempDir()
	s := New(root)
	id, _ := NewID("gamma")
	j := Job{ID: id, Executor: "gamma", State: Submitted, CreatedAt: time.Now(), UpdatedAt: time.Now()}
	if err := s.Create(j); err != nil {
		t.Fatal(err)
	}
	if err := s.AppendEvent(id, Event{Time: time.Now(), Type: "state_change", To: Submitted}); err != nil {
		t.Fatal(err)
	}
	got, err := s.Get(id)
	if err != nil || got.ID != id {
		t.Fatalf("%+v %v", got, err)
	}
	if _, err := os.Stat(root + "/" + id + "/job.json"); err != nil {
		t.Fatal(err)
	}
}
func TestStoreRejectsTraversal(t *testing.T) {
	if _, err := New(t.TempDir()).Get("../bad"); err == nil {
		t.Fatal("expected invalid id")
	}
}
