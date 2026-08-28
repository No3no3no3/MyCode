package pipeline

import (
	"context"
	"fmt"
	"sync"
	"testing"
	"time"

	"mycode/internal/core/message"
)

func TestKnowledgePipelineComposesTopicsAndProjectsConcurrentlyInOrder(t *testing.T) {
	root := t.TempDir()
	conversation := UnifiedConversation{ID: "conversation-concurrency", Source: SourceCodex, Title: "并发规划", Messages: []ConversationMessage{
		{MessageID: "user-1", Role: RoleUser, Content: "整理两个主题和两个项目。"},
		{MessageID: "assistant-1", Role: RoleAssistant, Content: "分别生成四份知识。"},
	}}
	windows, err := BuildDefaultConversationWindows(conversation)
	if err != nil {
		t.Fatal(err)
	}
	turnID := windows[0].Turns[0].ID
	emptyDecisions := []rawStructurerDecision{}
	emptyTasks := []rawStructurerTask{}
	emptyTexts := []rawStructurerText{}
	rawUnits := rawStructurerOutput{Units: []rawUnitFragment{
		{Destination: Destination{Type: DestinationTopic, Name: "MySQL"}, UnitTitle: "索引", Summary: "MySQL 索引。", Knowledge: []rawStructurerText{{Content: "索引知识。", TurnIDs: []string{turnID}}}, Decisions: emptyDecisions, Tasks: emptyTasks, Progress: emptyTexts, Questions: emptyTexts},
		{Destination: Destination{Type: DestinationTopic, Name: "Redis"}, UnitTitle: "缓存", Summary: "Redis 缓存。", Knowledge: []rawStructurerText{{Content: "缓存知识。", TurnIDs: []string{turnID}}}, Decisions: emptyDecisions, Tasks: emptyTasks, Progress: emptyTexts, Questions: emptyTexts},
		{Destination: Destination{Type: DestinationProject, Name: "Project A"}, UnitTitle: "架构", Summary: "项目 A。", Knowledge: []rawStructurerText{{Content: "项目 A 知识。", TurnIDs: []string{turnID}}}, Decisions: emptyDecisions, Tasks: emptyTasks, Progress: emptyTexts, Questions: emptyTexts},
		{Destination: Destination{Type: DestinationProject, Name: "Project B"}, UnitTitle: "实现", Summary: "项目 B。", Knowledge: []rawStructurerText{{Content: "项目 B 知识。", TurnIDs: []string{turnID}}}, Decisions: emptyDecisions, Tasks: emptyTasks, Progress: emptyTexts, Questions: emptyTexts},
	}}
	fragments := unitFragmentsFromRaw(windows[0], rawUnits.Units)
	unitResolution := rawUnitResolverOutput{Resolutions: []rawUnitResolution{
		{FragmentIDs: []string{fragments[0].FragmentID}, Destination: fragments[0].Destination, UnitTitle: fragments[0].UnitTitle, Category: "数据库"},
		{FragmentIDs: []string{fragments[1].FragmentID}, Destination: fragments[1].Destination, UnitTitle: fragments[1].UnitTitle, Category: "缓存"},
	}}
	projectResolution := rawProjectResolverOutput{Resolutions: []rawProjectResolution{
		{FragmentIDs: []string{fragments[2].FragmentID}, CanonicalTitle: "Project A"},
		{FragmentIDs: []string{fragments[3].FragmentID}, CanonicalTitle: "Project B"},
	}}
	topicGate := newGenerationGate(2)
	projectGate := newGenerationGate(2)
	generator := &controlledCompositionGenerator{
		responses: map[string]message.StructuredResponse{
			"conversation_unit_fragments_v2": completedStructuredResponse(t, rawUnits),
			"unit_resolutions_v2":            completedStructuredResponse(t, unitResolution),
			"project_resolutions_v1":         completedStructuredResponse(t, projectResolution),
			"topic_unit_draft_v2":            completedStructuredResponse(t, topicUnitComposerModelOutput{BodyMarkdown: "主题正文。", UnresolvedQuestions: []string{}}),
			"project_state_v3":               completedStructuredResponse(t, projectStateModelOutput{Overview: "项目概述。", Knowledge: []ProjectKnowledge{}}),
		},
		gates: map[string]*generationGate{
			"topic_unit_draft_v2": topicGate,
			"project_state_v3":    projectGate,
		},
		active:    make(map[string]int),
		maxActive: make(map[string]int),
	}
	pipeline, err := NewKnowledgePipeline(root, generator)
	if err != nil {
		t.Fatal(err)
	}
	pipeline.modelConcurrency = 2
	t.Cleanup(func() { _ = pipeline.Close() })

	type outcome struct {
		proposal KnowledgeProposal
		err      error
	}
	done := make(chan outcome, 1)
	go func() {
		proposal, err := pipeline.Plan(context.Background(), []UnifiedConversation{conversation})
		done <- outcome{proposal: proposal, err: err}
	}()

	waitForGenerationStarts(t, topicGate, 2)
	close(topicGate.release)
	waitForGenerationStarts(t, projectGate, 2)
	close(projectGate.release)

	var result outcome
	select {
	case result = <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("knowledge plan did not finish")
	}
	if result.err != nil {
		t.Fatal(result.err)
	}
	if generator.maxConcurrency("topic_unit_draft_v2") != 2 || generator.maxConcurrency("project_state_v3") != 2 {
		t.Fatalf("max concurrency: topics=%d projects=%d, want 2 for both", generator.maxConcurrency("topic_unit_draft_v2"), generator.maxConcurrency("project_state_v3"))
	}
	if len(result.proposal.ChangeSets) != 4 {
		t.Fatalf("change sets = %d, want 4", len(result.proposal.ChangeSets))
	}
	wantTitles := []string{"MySQL", "Redis", "Project A", "Project B"}
	for index, want := range wantTitles {
		got := result.proposal.ChangeSets[index].Changes[0].DocumentTitle
		if got != want {
			t.Fatalf("change set order = index %d title %q, want %q", index, got, want)
		}
	}
}

type generationGate struct {
	started chan struct{}
	release chan struct{}
}

func newGenerationGate(capacity int) *generationGate {
	return &generationGate{started: make(chan struct{}, capacity), release: make(chan struct{})}
}

type controlledCompositionGenerator struct {
	responses map[string]message.StructuredResponse
	gates     map[string]*generationGate

	mu        sync.Mutex
	active    map[string]int
	maxActive map[string]int
}

func (g *controlledCompositionGenerator) GenerateStructured(ctx context.Context, request message.StructuredRequest) (message.StructuredResponse, error) {
	if err := request.Validate(); err != nil {
		return message.StructuredResponse{}, err
	}
	schema := request.Schema.Name
	if gate := g.gates[schema]; gate != nil {
		g.mu.Lock()
		g.active[schema]++
		if g.active[schema] > g.maxActive[schema] {
			g.maxActive[schema] = g.active[schema]
		}
		g.mu.Unlock()
		defer func() {
			g.mu.Lock()
			g.active[schema]--
			g.mu.Unlock()
		}()

		select {
		case gate.started <- struct{}{}:
		case <-ctx.Done():
			return message.StructuredResponse{}, ctx.Err()
		}
		select {
		case <-gate.release:
		case <-ctx.Done():
			return message.StructuredResponse{}, ctx.Err()
		}
	}
	response, ok := g.responses[schema]
	if !ok {
		return message.StructuredResponse{}, fmt.Errorf("unexpected structured schema %q", schema)
	}
	return response, nil
}

func (g *controlledCompositionGenerator) maxConcurrency(schema string) int {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.maxActive[schema]
}

func waitForGenerationStarts(t *testing.T, gate *generationGate, count int) {
	t.Helper()
	for range count {
		select {
		case <-gate.started:
		case <-time.After(time.Second):
			t.Fatal("timed out waiting for concurrent generation calls")
		}
	}
}
