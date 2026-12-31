package store

import (
	"os"
	"strings"
	"sync"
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

func TestReadLogTailReturnsTheEndAndDropsAPartialFirstLine(t *testing.T) {
	s := New(t.TempDir())
	id, _ := NewID("executor")
	now := time.Now()
	if err := s.Create(Job{ID: id, State: Running, CreatedAt: now, UpdatedAt: now}); err != nil {
		t.Fatal(err)
	}
	body := strings.Repeat("old-line\n", 20) + "keep-me\nend\n"
	if err := s.AppendLog(id, "stdout", []byte(body)); err != nil {
		t.Fatal(err)
	}
	data, start, next, err := s.ReadLogTail(id, "stdout", 16)
	if err != nil {
		t.Fatal(err)
	}
	if start == 0 || next != int64(len(body)) || string(data) != "keep-me\nend\n" {
		t.Fatalf("tail = %q start=%d next=%d", data, start, next)
	}
}

func TestConcurrentUpdatesPreserveIndependentFields(t *testing.T) {
	s := New(t.TempDir())
	id, _ := NewID("executor")
	now := time.Now()
	if err := s.Create(Job{ID: id, State: Running, CreatedAt: now, UpdatedAt: now}); err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	for i := 0; i < 20; i++ {
		wg.Add(2)
		go func() {
			defer wg.Done()
			if _, err := s.Update(id, func(j *Job) error { j.LogTruncated = true; return nil }); err != nil {
				t.Error(err)
			}
		}()
		go func() {
			defer wg.Done()
			if _, err := s.Update(id, func(j *Job) error { j.Progress = &Progress{BytesTransferred: 42}; return nil }); err != nil {
				t.Error(err)
			}
		}()
	}
	wg.Wait()
	job, err := s.Get(id)
	if err != nil {
		t.Fatal(err)
	}
	if !job.LogTruncated || job.Progress == nil || job.Progress.BytesTransferred != 42 {
		t.Fatalf("lost update: %+v", job)
	}
}
