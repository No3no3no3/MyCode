package pipeline

import (
	"context"
	"errors"
	"fmt"
)

type structureWindowJob struct {
	conversationIndex int
	windowIndex       int
	window            ConversationWindow
}

func (p *KnowledgePipeline) structureWindows(ctx context.Context, jobs []structureWindowJob) ([]UnitFragment, error) {
	results, err := runOrderedJobs(ctx, p.modelConcurrency, jobs, func(ctx context.Context, _ int, job structureWindowJob) ([]UnitFragment, error) {
		items, err := p.structurer.Structure(ctx, job.window)
		if errors.Is(err, ErrNoUnitFragments) {
			return []UnitFragment{}, nil
		}
		if err != nil {
			return nil, fmt.Errorf("conversations[%d].windows[%d]: %w", job.conversationIndex, job.windowIndex, err)
		}
		return items, nil
	})
	if err != nil {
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
