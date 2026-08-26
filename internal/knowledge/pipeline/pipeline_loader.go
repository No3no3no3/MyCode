package pipeline

import (
	"context"
	"fmt"

	knowledgeStore "mycode/internal/knowledge/store"
)

const maxResolverRefreshAttempts = 1

func (p *KnowledgePipeline) loadResolvedUnits(ctx context.Context, fragments []UnitFragment, groups []UnitGroup, index *KnowledgeIndex) ([]UnitGroup, map[string]string, error) {
	for attempt := 0; ; attempt++ {
		loader, err := knowledgeStore.NewKnowledgeLoader(index)
		if err != nil {
			return nil, nil, err
		}
		bodies := make(map[string]string)
		resolverChanged := false
		for groupIndex := range groups {
			if groups[groupIndex].ExistingUnit == nil {
				continue
			}
			loaded, changed, err := loader.LoadUnit(*groups[groupIndex].ExistingUnit)
			if err != nil {
				return nil, nil, fmt.Errorf("load existing topic unit %q: %w", groups[groupIndex].UnitTitle, err)
			}
			if changed {
				resolverChanged = true
				break
			}
			groups[groupIndex].ExistingUnit = &loaded.Ref
			bodies[loaded.Ref.ID] = loaded.BodyMarkdown
		}
		if !resolverChanged {
			return groups, bodies, nil
		}
		if attempt >= maxResolverRefreshAttempts {
			return nil, nil, fmt.Errorf("topic catalog identity kept changing while loading selected units")
		}
		groups, err = p.resolver.Resolve(ctx, fragments, index.Catalog())
		if err != nil {
			return nil, nil, fmt.Errorf("re-resolve unit fragments after catalog identity change: %w", err)
		}
	}
}

func (p *KnowledgePipeline) loadResolvedProjects(ctx context.Context, fragments []UnitFragment, groups []ProjectGroup, index *KnowledgeIndex) ([]ProjectGroup, map[string]ProjectState, error) {
	for attempt := 0; ; attempt++ {
		loader, err := knowledgeStore.NewKnowledgeLoader(index)
		if err != nil {
			return nil, nil, err
		}
		states := make(map[string]ProjectState)
		resolverChanged := false
		for groupIndex := range groups {
			if groups[groupIndex].ExistingProject == nil {
				continue
			}
			loaded, changed, err := loader.LoadProject(*groups[groupIndex].ExistingProject)
			if err != nil {
				return nil, nil, fmt.Errorf("load existing project %q: %w", groups[groupIndex].Destination.Name, err)
			}
			if changed {
				resolverChanged = true
				break
			}
			groups[groupIndex].ExistingProject = &loaded.Ref
			states[loaded.Ref.ID] = loaded.State
		}
		if !resolverChanged {
			return groups, states, nil
		}
		if attempt >= maxResolverRefreshAttempts {
			return nil, nil, fmt.Errorf("project catalog identity kept changing while loading selected projects")
		}
		groups, err = p.projectResolver.Resolve(ctx, fragments, index.Catalog())
		if err != nil {
			return nil, nil, fmt.Errorf("re-resolve project fragments after catalog identity change: %w", err)
		}
	}
}
