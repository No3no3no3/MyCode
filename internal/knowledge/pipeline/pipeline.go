package pipeline

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"mycode/internal/core/message"
)

type KnowledgePipeline struct {
	root            string
	structurer      *Structurer
	resolver        *UnitResolver
	projectResolver *ProjectResolver
	stateResolver   *ProjectStateResolver
	topic           *TopicUnitComposer
	project         *ProjectStateSynthesizer
	writer          *MarkdownWriter
}

type KnowledgePipelineResult struct {
	Fragments           []UnitFragment      `json:"fragments"`
	Groups              []UnitGroup         `json:"groups"`
	ProjectGroups       []ProjectGroup      `json:"project_groups"`
	ChangeSets          []MarkdownChangeSet `json:"change_sets"`
	Catalog             KnowledgeCatalog    `json:"catalog"`
	MarkdownCommitted   bool                `json:"markdown_committed"`
	CatalogIndexUpdated bool                `json:"catalog_index_updated"`
	CatalogRepairNeeded bool                `json:"catalog_repair_needed"`
}

func NewKnowledgePipeline(root string, generator message.StructuredGenerator) (*KnowledgePipeline, error) {
	structurer, err := NewConversationStructurer(generator)
	if err != nil {
		return nil, err
	}
	resolver, err := NewUnitResolver(generator)
	if err != nil {
		return nil, err
	}
	projectResolver, err := NewProjectResolver(generator)
	if err != nil {
		return nil, err
	}
	stateResolver, err := NewProjectStateResolver(generator)
	if err != nil {
		return nil, err
	}
	topic, err := NewTopicUnitComposer(generator)
	if err != nil {
		return nil, err
	}
	project, err := NewProjectStateSynthesizer(generator)
	if err != nil {
		return nil, err
	}
	writer, err := NewMarkdownWriter(root)
	if err != nil {
		return nil, err
	}
	return &KnowledgePipeline{
		root: filepath.Clean(root), structurer: structurer, resolver: resolver, projectResolver: projectResolver,
		stateResolver: stateResolver, topic: topic, project: project, writer: writer,
	}, nil
}

// Run executes one self-contained batch. All semantic drafts are completed
// before the writer is called; no Ledger, snapshot, or cross-batch TurnRef is
// created.
func (p *KnowledgePipeline) Run(ctx context.Context, conversations []UnifiedConversation) (KnowledgePipelineResult, error) {
	if p == nil {
		return KnowledgePipelineResult{}, fmt.Errorf("knowledge pipeline is required")
	}
	if len(conversations) == 0 {
		return KnowledgePipelineResult{}, fmt.Errorf("conversations are required")
	}
	knowledgeIndex, err := OpenKnowledgeIndex(p.root)
	if err != nil {
		return KnowledgePipelineResult{}, fmt.Errorf("open knowledge catalog index: %w", err)
	}
	catalog := knowledgeIndex.Catalog()
	corpus := NewBatchCorpus()
	fragments := make([]UnitFragment, 0)
	for conversationIndex, conversation := range conversations {
		if _, err := corpus.AddConversation(conversation); err != nil {
			return KnowledgePipelineResult{}, fmt.Errorf("conversations[%d]: %w", conversationIndex, err)
		}
		windows, err := BuildDefaultConversationWindows(conversation)
		if err != nil {
			return KnowledgePipelineResult{}, fmt.Errorf("conversations[%d] windows: %w", conversationIndex, err)
		}
		for windowIndex, window := range windows {
			items, err := p.structurer.Structure(ctx, window)
			if errors.Is(err, ErrNoUnitFragments) {
				continue
			}
			if err != nil {
				return KnowledgePipelineResult{}, fmt.Errorf("conversations[%d].windows[%d]: %w", conversationIndex, windowIndex, err)
			}
			fragments = append(fragments, items...)
		}
	}
	if len(fragments) == 0 {
		return KnowledgePipelineResult{Fragments: []UnitFragment{}, Groups: []UnitGroup{}, ProjectGroups: []ProjectGroup{}, ChangeSets: []MarkdownChangeSet{}, Catalog: catalog}, nil
	}
	fragments, err = DeduplicateUnitFragments(fragments)
	if err != nil {
		return KnowledgePipelineResult{}, fmt.Errorf("deduplicate unit fragments: %w", err)
	}
	projectFragments := make([]UnitFragment, 0)
	unitFragments := make([]UnitFragment, 0, len(fragments))
	for _, fragment := range fragments {
		if fragment.Destination.Type == DestinationProject {
			projectFragments = append(projectFragments, fragment)
		} else {
			unitFragments = append(unitFragments, fragment)
		}
	}
	// Topic ： 把属于同一个 H3 的 fragments 合并； Inbox：按 Inbox 名 + UnitTitle 直接分组。
	groups, err := p.resolver.Resolve(ctx, unitFragments, catalog)
	if err != nil {
		return KnowledgePipelineResult{}, fmt.Errorf("resolve unit fragments: %w", err)
	}
	// 把同一个真实项目的 fragments 合并
	projectGroups, err := p.projectResolver.Resolve(ctx, projectFragments, catalog)
	if err != nil {
		return KnowledgePipelineResult{}, fmt.Errorf("resolve project fragments: %w", err)
	}
	groups, existingBodies, err := p.loadResolvedUnits(ctx, unitFragments, groups, knowledgeIndex)
	if err != nil {
		return KnowledgePipelineResult{}, err
	}
	projectGroups, existingProjects, err := p.loadResolvedProjects(ctx, projectFragments, projectGroups, knowledgeIndex)
	if err != nil {
		return KnowledgePipelineResult{}, err
	}
	catalog = knowledgeIndex.Catalog()

	changeSets := make([]MarkdownChangeSet, 0, len(groups)+len(projectGroups))
	for index, group := range groups {
		switch group.Destination.Type {
		case DestinationTopic:
			existingBody := ""
			if group.ExistingUnit != nil {
				existingBody = existingBodies[group.ExistingUnit.ID]
			}
			draft, err := p.topic.Compose(ctx, group, existingBody, corpus)
			if err != nil {
				return KnowledgePipelineResult{}, fmt.Errorf("compose topic unit %d: %w", index, err)
			}
			set, err := BuildTopicChangeSet(group, draft)
			if err != nil {
				return KnowledgePipelineResult{}, fmt.Errorf("build topic change %d: %w", index, err)
			}
			set.BaseRevision, set.CheckBaseRevision = knowledgeIndex.ContentRevision(set.FilePath), true
			changeSets = append(changeSets, set)
		case DestinationInbox:
			set, err := BuildInboxChangeSet(group)
			if err != nil {
				return KnowledgePipelineResult{}, fmt.Errorf("build inbox change %d: %w", index, err)
			}
			set.BaseRevision, set.CheckBaseRevision = knowledgeIndex.ContentRevision(set.FilePath), true
			changeSets = append(changeSets, set)
		}
	}
	for _, group := range projectGroups {
		existingState := emptyProjectState()
		if group.ExistingProject != nil {
			existingState = cloneProjectState(existingProjects[group.ExistingProject.ID])
		}
		currentState, err := p.stateResolver.Resolve(ctx, group.Destination, existingState, group.Fragments, corpus)
		if err != nil {
			return KnowledgePipelineResult{}, fmt.Errorf("resolve project state %q: %w", group.Destination.Name, err)
		}
		state, err := p.project.Synthesize(ctx, group.Destination, existingState, group.Fragments, currentState, corpus)
		if err != nil {
			return KnowledgePipelineResult{}, fmt.Errorf("synthesize project %q: %w", group.Destination.Name, err)
		}
		set, err := BuildProjectChangeSet(group.Destination, group.ExistingProject, state)
		if err != nil {
			return KnowledgePipelineResult{}, fmt.Errorf("build project change %q: %w", group.Destination.Name, err)
		}
		set.BaseRevision, set.CheckBaseRevision = knowledgeIndex.ContentRevision(set.FilePath), true
		changeSets = append(changeSets, set)
	}

	result := KnowledgePipelineResult{Fragments: fragments, Groups: groups, ProjectGroups: projectGroups, ChangeSets: changeSets, Catalog: catalog}
	if err := p.writer.Apply(changeSets); err != nil {
		return KnowledgePipelineResult{}, fmt.Errorf("write Markdown changes: %w", err)
	}
	result.MarkdownCommitted = true
	changedPaths := make([]string, 0, len(changeSets))
	for _, set := range changeSets {
		changedPaths = append(changedPaths, set.FilePath)
	}
	if err := knowledgeIndex.RefreshPaths(changedPaths); err != nil {
		result.CatalogRepairNeeded = true
		return result, fmt.Errorf("Markdown committed but catalog index update failed: %w", err)
	}
	result.CatalogIndexUpdated = true
	updatedCatalog := knowledgeIndex.Catalog()
	result.Catalog = updatedCatalog
	if err := RebuildKnowledgeIndex(p.root, updatedCatalog); err != nil {
		return result, fmt.Errorf("rebuild readable knowledge index: %w", err)
	}
	return result, nil
}

func RebuildKnowledgeIndex(root string, catalog KnowledgeCatalog) error {
	if strings.TrimSpace(root) == "" {
		return fmt.Errorf("knowledge root is required")
	}
	var output strings.Builder
	output.WriteString("# 知识库索引\n\n## Topics\n")
	topics := append([]TopicCatalogEntry(nil), catalog.Topics...)
	sort.Slice(topics, func(i, j int) bool { return topics[i].TopicTitle < topics[j].TopicTitle })
	for _, topic := range topics {
		output.WriteString("\n- [" + topic.TopicTitle + "](" + topic.FilePath + ")\n")
	}
	output.WriteString("\n## Projects\n")
	projects := append([]ProjectCatalogEntry(nil), catalog.Projects...)
	sort.Slice(projects, func(i, j int) bool { return projects[i].ProjectTitle < projects[j].ProjectTitle })
	for _, project := range projects {
		output.WriteString("\n- [" + project.ProjectTitle + "](" + project.FilePath + ")\n")
	}
	output.WriteString("\n## Inbox\n")
	inbox := append([]InboxCatalogEntry(nil), catalog.Inbox...)
	sort.Slice(inbox, func(i, j int) bool { return inbox[i].Title < inbox[j].Title })
	for _, item := range inbox {
		output.WriteString("\n- [" + item.Title + "](" + item.FilePath + ")\n")
	}

	if err := os.MkdirAll(filepath.Clean(root), 0o755); err != nil {
		return err
	}
	temporary, err := os.CreateTemp(filepath.Clean(root), ".mycode-index-*.md")
	if err != nil {
		return err
	}
	temporaryPath := temporary.Name()
	defer os.Remove(temporaryPath)
	if _, err := temporary.WriteString(strings.TrimRight(output.String(), "\n") + "\n"); err != nil {
		_ = temporary.Close()
		return err
	}
	if err := temporary.Sync(); err != nil {
		_ = temporary.Close()
		return err
	}
	if err := temporary.Close(); err != nil {
		return err
	}
	return os.Rename(temporaryPath, filepath.Join(filepath.Clean(root), "index.md"))
}
