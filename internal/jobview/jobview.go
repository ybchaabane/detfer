package jobview

import (
	"context"
	"sort"
	"sync"
	"time"

	"github.com/ybchaabane/detfer/internal/store"
)

type Failure struct {
	Executor string `json:"executor"`
	Error    string `json:"error"`
}
type Result struct {
	Jobs   []store.Job `json:"jobs"`
	Errors []Failure   `json:"errors"`
}

func Collect(ctx context.Context, names []string, fetch func(context.Context, string) ([]store.Job, error)) Result {
	result := Result{Jobs: []store.Job{}, Errors: []Failure{}}
	var mu sync.Mutex
	var wg sync.WaitGroup
	sem := make(chan struct{}, 4)
	for _, name := range names {
		name := name
		wg.Add(1)
		go func() {
			defer wg.Done()
			select {
			case sem <- struct{}{}:
				defer func() { <-sem }()
			case <-ctx.Done():
				mu.Lock()
				result.Errors = append(result.Errors, Failure{Executor: name, Error: ctx.Err().Error()})
				mu.Unlock()
				return
			}
			callCtx, cancel := context.WithTimeout(ctx, 15*time.Second)
			defer cancel()
			jobs, err := fetch(callCtx, name)
			mu.Lock()
			defer mu.Unlock()
			if err != nil {
				result.Errors = append(result.Errors, Failure{Executor: name, Error: err.Error()})
				return
			}
			result.Jobs = append(result.Jobs, jobs...)
		}()
	}
	wg.Wait()
	sort.Slice(result.Jobs, func(i, j int) bool {
		if result.Jobs[i].CreatedAt.Equal(result.Jobs[j].CreatedAt) {
			return result.Jobs[i].ID < result.Jobs[j].ID
		}
		return result.Jobs[i].CreatedAt.After(result.Jobs[j].CreatedAt)
	})
	sort.Slice(result.Errors, func(i, j int) bool { return result.Errors[i].Executor < result.Errors[j].Executor })
	return result
}
