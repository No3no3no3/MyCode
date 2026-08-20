package pipeline

import (
	"context"
	"errors"
	"fmt"
	"sync"
)

const defaultStructureConcurrency = 3

type structureWindowJob struct {
	conversationIndex int
	windowIndex       int
	window            ConversationWindow
}

func (p *KnowledgePipeline) structureWindows(ctx context.Context, jobs []structureWindowJob) ([]UnitFragment, error) {
	if len(jobs) == 0 {
		return []UnitFragment{}, nil
	}

	workerCount := p.structureConcurrency
	if workerCount <= 0 {
		workerCount = defaultStructureConcurrency
	}
	if workerCount > len(jobs) {
		workerCount = len(jobs)
	}

	workCtx, cancel := context.WithCancelCause(ctx)
	defer cancel(nil)

	jobIndexes := make(chan int)
	results := make([][]UnitFragment, len(jobs))

	var workers sync.WaitGroup
	workers.Add(workerCount)
	for workerIndex := 0; workerIndex < workerCount; workerIndex++ {
		go func() {
			defer workers.Done()
			for {
				select {
				case <-workCtx.Done():
					return
				case jobIndex, ok := <-jobIndexes:
					if !ok {
						return
					}
					if workCtx.Err() != nil {
						return
					}

					job := jobs[jobIndex]
					items, err := p.structurer.Structure(workCtx, job.window)
					if errors.Is(err, ErrNoUnitFragments) {
						continue
					}
					if err != nil {
						cancel(fmt.Errorf("conversations[%d].windows[%d]: %w", job.conversationIndex, job.windowIndex, err))
						return
					}
					results[jobIndex] = items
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

	fragmentCount := 0
	for _, items := range results {
		fragmentCount += len(items)
	}
	fragments := make([]UnitFragment, 0, fragmentCount)
	for _, items := range results {
		fragments = append(fragments, items...)
	}
	return fragments, nil
}
