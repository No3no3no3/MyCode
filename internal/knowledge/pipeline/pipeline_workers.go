package pipeline

import (
	"context"
	"sync"
)

const defaultModelConcurrency = 3

func runOrderedJobs[T, R any](ctx context.Context, concurrency int, jobs []T, run func(context.Context, int, T) (R, error)) ([]R, error) {
	if len(jobs) == 0 {
		return []R{}, nil
	}
	if concurrency <= 0 {
		concurrency = defaultModelConcurrency
	}
	if concurrency > len(jobs) {
		concurrency = len(jobs)
	}

	workCtx, cancel := context.WithCancelCause(ctx)
	defer cancel(nil)

	jobIndexes := make(chan int)
	results := make([]R, len(jobs))
	var workers sync.WaitGroup
	workers.Add(concurrency)
	for range concurrency {
		go func() {
			defer workers.Done()
			for {
				select {
				case <-workCtx.Done():
					return
				case jobIndex, ok := <-jobIndexes:
					if !ok || workCtx.Err() != nil {
						return
					}
					result, err := run(workCtx, jobIndex, jobs[jobIndex])
					if err != nil {
						cancel(err)
						return
					}
					results[jobIndex] = result
				}
			}
		}()
	}

sendJobs:
	for jobIndex := range jobs {
		select {
		case jobIndexes <- jobIndex:
		case <-workCtx.Done():
			break sendJobs
		}
	}
	close(jobIndexes)
	workers.Wait()
	if err := context.Cause(workCtx); err != nil {
		return nil, err
	}
	return results, nil
}
