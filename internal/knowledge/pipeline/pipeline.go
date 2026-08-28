package pipeline

import (
	"context"
	"fmt"
	"path/filepath"
	"strings"

	"mycode/internal/core/message"
	knowledgeStore "mycode/internal/knowledge/store"
)

type KnowledgePipeline struct {
	root             string
	structurer       ConversationStructurer
	modelConcurrency int
	resolver         *UnitResolver
	projectResolver  *ProjectResolver
	stateResolver    *ProjectStateResolver
	topic            *TopicUnitComposer
	project          *ProjectStateSynthesizer
	reviser          *ProposalReviser
	store            knowledgeStore.KnowledgeStore
	closeStore       func() error
}

type KnowledgeProposal struct {
	ChangeSets []MarkdownChangeSet `json:"change_sets"`
}

type CommitResult struct {
	ChangedFiles []string `json:"changed_files"`
}

type KnowledgeAssimilation interface {
	Plan(context.Context, []UnifiedConversation) (KnowledgeProposal, error)
	Revise(context.Context, KnowledgeProposal, string) (KnowledgeProposal, error)
	Commit(context.Context, KnowledgeProposal) (CommitResult, error)
}

var _ KnowledgeAssimilation = (*KnowledgePipeline)(nil)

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
	backend, err := knowledgeStore.NewMarkdownKnowledgeStore(root)
	if err != nil {
		return nil, err
	}
	pipeline, err := newKnowledgePipeline(root, generator, backend)
	if err != nil {
		_ = backend.Close()
		return nil, err
	}
	pipeline.closeStore = backend.Close
	return pipeline, nil
}

func NewKnowledgeAssimilation(root string, generator message.StructuredGenerator, backend knowledgeStore.KnowledgeStore) (*KnowledgePipeline, error) {
	return newKnowledgePipeline(root, generator, backend)
}

func newKnowledgePipeline(root string, generator message.StructuredGenerator, backend knowledgeStore.KnowledgeStore) (*KnowledgePipeline, error) {
	if strings.TrimSpace(root) == "" {
		return nil, fmt.Errorf("knowledge root is required")
	}
	if backend == nil {
		return nil, fmt.Errorf("knowledge store is required")
	}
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
	reviser, err := NewProposalReviser(generator)
	if err != nil {
		return nil, err
	}
	return &KnowledgePipeline{
		root: filepath.Clean(root), structurer: structurer, modelConcurrency: defaultModelConcurrency,
		resolver: resolver, projectResolver: projectResolver,
		stateResolver: stateResolver, topic: topic, project: project, reviser: reviser, store: backend,
	}, nil
}

func (p *KnowledgePipeline) Close() error {
	if p == nil || p.closeStore == nil {
		return nil
	}
	return p.closeStore()
}

// Plan completes every semantic stage without modifying authoritative Markdown.
func (p *KnowledgePipeline) Plan(ctx context.Context, conversations []UnifiedConversation) (KnowledgeProposal, error) {
	result, err := p.plan(ctx, conversations)
	if err != nil {
		return KnowledgeProposal{}, err
	}
	return KnowledgeProposal{ChangeSets: result.ChangeSets}, nil
}

func (p *KnowledgePipeline) Revise(ctx context.Context, proposal KnowledgeProposal, instruction string) (KnowledgeProposal, error) {
	if p == nil || p.reviser == nil {
		return KnowledgeProposal{}, fmt.Errorf("knowledge assimilation is required")
	}
	return p.reviser.Revise(ctx, proposal, instruction)
}

func (p *KnowledgePipeline) Commit(ctx context.Context, proposal KnowledgeProposal) (CommitResult, error) {
	if p == nil || p.store == nil {
		return CommitResult{}, fmt.Errorf("knowledge assimilation is required")
	}
	if err := ctx.Err(); err != nil {
		return CommitResult{}, err
	}
	if len(proposal.ChangeSets) == 0 {
		return CommitResult{ChangedFiles: []string{}}, nil
	}
	if err := p.store.Apply(ctx, proposal.ChangeSets); err != nil {
		return CommitResult{}, err
	}
	changedFiles := make([]string, 0, len(proposal.ChangeSets))
	seen := make(map[string]struct{}, len(proposal.ChangeSets))
	for _, changeSet := range proposal.ChangeSets {
		if _, duplicate := seen[changeSet.FilePath]; duplicate {
			continue
		}
		seen[changeSet.FilePath] = struct{}{}
		changedFiles = append(changedFiles, changeSet.FilePath)
	}
	return CommitResult{ChangedFiles: changedFiles}, nil
}

// Run preserves the original one-call behavior for existing callers while the
// Agent integration moves to explicit Plan and Commit operations.
func (p *KnowledgePipeline) Run(ctx context.Context, conversations []UnifiedConversation) (KnowledgePipelineResult, error) {
	result, err := p.plan(ctx, conversations)
	if err != nil {
		return KnowledgePipelineResult{}, err
	}
	if len(result.ChangeSets) == 0 {
		return result, nil
	}
	if _, err := p.Commit(ctx, KnowledgeProposal{ChangeSets: result.ChangeSets}); err != nil {
		return result, fmt.Errorf("commit knowledge proposal: %w", err)
	}
	result.MarkdownCommitted = true
	result.CatalogIndexUpdated = true
	knowledgeIndex, err := knowledgeStore.OpenKnowledgeIndex(p.root)
	if err != nil {
		result.CatalogRepairNeeded = true
		return result, fmt.Errorf("load committed knowledge catalog: %w", err)
	}
	result.Catalog = knowledgeIndex.Catalog()
	return result, nil
}

func (p *KnowledgePipeline) plan(ctx context.Context, conversations []UnifiedConversation) (KnowledgePipelineResult, error) {
	if p == nil {
		return KnowledgePipelineResult{}, fmt.Errorf("knowledge pipeline is required")
	}
	if len(conversations) == 0 {
		return KnowledgePipelineResult{}, fmt.Errorf("conversations are required")
	}
	knowledgeIndex, err := knowledgeStore.OpenKnowledgeIndex(p.root)
	if err != nil {
		return KnowledgePipelineResult{}, fmt.Errorf("open knowledge catalog index: %w", err)
	}
	catalog := knowledgeIndex.Catalog()
	corpus := NewBatchCorpus()
	structureJobs := make([]structureWindowJob, 0)
	for conversationIndex, conversation := range conversations {
		if _, err := corpus.AddConversation(conversation); err != nil {
			return KnowledgePipelineResult{}, fmt.Errorf("conversations[%d]: %w", conversationIndex, err)
		}
		windows, err := BuildDefaultConversationWindows(conversation)
		if err != nil {
			return KnowledgePipelineResult{}, fmt.Errorf("conversations[%d] windows: %w", conversationIndex, err)
		}
		for windowIndex, window := range windows {
			structureJobs = append(structureJobs, structureWindowJob{
				conversationIndex: conversationIndex,
				windowIndex:       windowIndex,
				window:            window,
			})
		}
	}
	fragments, err := p.structureWindows(ctx, structureJobs)
	if err != nil {
		return KnowledgePipelineResult{}, err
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
	// 读取已存在的 Unit 和 Project，按需加载已经存在的正文
	groups, existingBodies, err := p.loadResolvedUnits(ctx, unitFragments, groups, knowledgeIndex)
	if err != nil {
		return KnowledgePipelineResult{}, err
	}
	projectGroups, existingProjects, err := p.loadResolvedProjects(ctx, projectFragments, projectGroups, knowledgeIndex)
	if err != nil {
		return KnowledgePipelineResult{}, err
	}
	catalog = knowledgeIndex.Catalog()

	unitChangeSets, err := runOrderedJobs(ctx, p.modelConcurrency, groups, func(ctx context.Context, index int, group UnitGroup) (MarkdownChangeSet, error) {
		switch group.Destination.Type {
		case DestinationTopic:
			existingBody := ""
			if group.ExistingUnit != nil {
				existingBody = existingBodies[group.ExistingUnit.ID]
			}
			draft, err := p.topic.Compose(ctx, group, existingBody, corpus)
			if err != nil {
				return MarkdownChangeSet{}, fmt.Errorf("compose topic unit %d: %w", index, err)
			}
			set, err := BuildTopicChangeSet(group, draft)
			if err != nil {
				return MarkdownChangeSet{}, fmt.Errorf("build topic change %d: %w", index, err)
			}
			set.BaseRevision, set.CheckBaseRevision = knowledgeIndex.ContentRevision(set.FilePath), true
			return set, nil
		case DestinationInbox:
			set, err := BuildInboxChangeSet(group)
			if err != nil {
				return MarkdownChangeSet{}, fmt.Errorf("build inbox change %d: %w", index, err)
			}
			set.BaseRevision, set.CheckBaseRevision = knowledgeIndex.ContentRevision(set.FilePath), true
			return set, nil
		default:
			return MarkdownChangeSet{}, fmt.Errorf("build unit change %d: unsupported destination type %q", index, group.Destination.Type)
		}
	})
	if err != nil {
		return KnowledgePipelineResult{}, err
	}

	projectChangeSets, err := runOrderedJobs(ctx, p.modelConcurrency, projectGroups, func(ctx context.Context, _ int, group ProjectGroup) (MarkdownChangeSet, error) {
		existingState := emptyProjectState()
		if group.ExistingProject != nil {
			existingState = cloneProjectState(existingProjects[group.ExistingProject.ID])
		}
		currentState, err := p.stateResolver.Resolve(ctx, group.Destination, existingState, group.Fragments, corpus)
		if err != nil {
			return MarkdownChangeSet{}, fmt.Errorf("resolve project state %q: %w", group.Destination.Name, err)
		}
		state, err := p.project.Synthesize(ctx, group.Destination, existingState, group.Fragments, currentState, corpus)
		if err != nil {
			return MarkdownChangeSet{}, fmt.Errorf("synthesize project %q: %w", group.Destination.Name, err)
		}
		set, err := BuildProjectChangeSet(group.Destination, group.ExistingProject, state)
		if err != nil {
			return MarkdownChangeSet{}, fmt.Errorf("build project change %q: %w", group.Destination.Name, err)
		}
		set.BaseRevision, set.CheckBaseRevision = knowledgeIndex.ContentRevision(set.FilePath), true
		return set, nil
	})
	if err != nil {
		return KnowledgePipelineResult{}, err
	}

	changeSets := make([]MarkdownChangeSet, 0, len(unitChangeSets)+len(projectChangeSets))
	changeSets = append(changeSets, unitChangeSets...)
	changeSets = append(changeSets, projectChangeSets...)

	return KnowledgePipelineResult{Fragments: fragments, Groups: groups, ProjectGroups: projectGroups, ChangeSets: changeSets, Catalog: catalog}, nil
}
