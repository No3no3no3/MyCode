package pipeline

import (
	"context"
	"strings"
	"testing"

	"mycode/internal/core/message"
)

func TestProjectStateSynthesizerUpdatesWholeProjectOnce(t *testing.T) {
	destination, fragments, corpus := projectCompositionFixture(t)
	itemIDs := compositionItemIDs(fragments)
	currentState := ResolvedProjectState{
		Decisions: []Decision{{Content: fragments[0].Decisions[0].Content, Reason: fragments[0].Decisions[0].Reason, Status: fragments[0].Decisions[0].Status}},
		Tasks:     []Task{{Content: fragments[0].Tasks[0].Content, Status: fragments[0].Tasks[0].Status}},
		Progress:  []ProjectProgress{}, Questions: []string{},
		SourceRefs: UnitFragmentTurnRefs(fragments[0]),
	}
	existing := ProjectState{Overview: "旧概述。", Knowledge: []ProjectKnowledge{{UnitTitle: "旧知识", BodyMarkdown: "旧正文。"}}, Decisions: []Decision{}, Tasks: []Task{}, Progress: []ProjectProgress{}, Questions: []string{}, UsedItemIDs: []string{}}
	output := projectStateModelOutput{
		Overview:  "项目正在从 Evidence 链迁移到基于 TurnRefs 的 Markdown 管线。",
		Knowledge: []ProjectKnowledge{{UnitTitle: "语料选择", BodyMarkdown: "每条知识条目绑定理解它所需的完整 Turn。"}},
	}
	generator := &fakeStructuredGenerator{responses: []message.StructuredResponse{completedStructuredResponse(t, output)}}
	synthesizer, err := NewProjectStateSynthesizer(generator)
	if err != nil {
		t.Fatal(err)
	}
	state, err := synthesizer.Synthesize(context.Background(), destination, existing, fragments, currentState, corpus)
	if err != nil {
		t.Fatal(err)
	}
	if synthesizer.Version() != ProjectStateSynthesizerVersion || len(state.Decisions) != 1 || state.Tasks[0].Status != TaskInProgress {
		t.Fatalf("unexpected state: %#v", state)
	}
	if strings.Join(state.UsedItemIDs, ",") != strings.Join(itemIDs, ",") {
		t.Fatalf("code-owned used item IDs = %v, want %v", state.UsedItemIDs, itemIDs)
	}
	payload := generator.requests[0].Messages[1].Content
	for _, expected := range []string{"旧概述", "旧知识", "删掉 Evidence", "按新方案开始实现", "current_state"} {
		if !strings.Contains(payload, expected) {
			t.Fatalf("project input missing %q", expected)
		}
	}
	if strings.Contains(payload, fragments[0].Summary) {
		t.Fatalf("project input must not include fragment summary that can reintroduce stale state: %s", payload)
	}
}

func TestProjectStateSynthesizerRepairsInvalidKnowledgeBoundary(t *testing.T) {
	destination, fragments, corpus := projectCompositionFixture(t)
	currentState := ResolvedProjectState{
		Decisions: []Decision{{Content: fragments[0].Decisions[0].Content, Reason: fragments[0].Decisions[0].Reason, Status: fragments[0].Decisions[0].Status}},
		Tasks:     []Task{{Content: fragments[0].Tasks[0].Content, Status: fragments[0].Tasks[0].Status}},
		Progress:  []ProjectProgress{}, Questions: []string{}, SourceRefs: UnitFragmentTurnRefs(fragments[0]),
	}
	invalid := projectStateModelOutput{Overview: "状态", Knowledge: []ProjectKnowledge{{UnitTitle: "迁移", BodyMarkdown: "### 越界"}}}
	valid := projectStateModelOutput{Overview: "状态", Knowledge: []ProjectKnowledge{{UnitTitle: "迁移", BodyMarkdown: "正文。"}}}
	generator := &fakeStructuredGenerator{responses: []message.StructuredResponse{completedStructuredResponse(t, invalid), completedStructuredResponse(t, valid)}}
	synthesizer, _ := NewProjectStateSynthesizer(generator)
	state, err := synthesizer.Synthesize(context.Background(), destination, emptyProjectState(), fragments, currentState, corpus)
	if err != nil {
		t.Fatal(err)
	}
	if state.Knowledge[0].BodyMarkdown != "正文。" || len(generator.requests) != 2 {
		t.Fatalf("unexpected repaired state: %#v", state)
	}
}

func projectCompositionFixture(t *testing.T) (Destination, []UnitFragment, *BatchCorpus) {
	t.Helper()
	destination := Destination{Type: DestinationProject, Name: "个人知识库"}
	conversation := UnifiedConversation{ID: "project-conversation", Source: SourceCodex, Title: "管线", Messages: []ConversationMessage{
		{MessageID: "user-1", Role: RoleUser, Content: "删掉 Evidence，改成每条知识绑定完整 TurnRefs。"},
		{MessageID: "assistant-1", Role: RoleAssistant, Content: "这样能保留追问和纠正上下文。"},
		{MessageID: "user-2", Role: RoleUser, Content: "好，按新方案开始实现。"},
		{MessageID: "assistant-2", Role: RoleAssistant, Content: "会先迁移 Structurer。"},
	}}
	corpus := NewBatchCorpus()
	turns, err := corpus.AddConversation(conversation)
	if err != nil {
		t.Fatal(err)
	}
	ref1 := SourceTurnRef{Source: conversation.Source, ConversationID: conversation.ID, TurnID: turns[0].ID}
	ref2 := SourceTurnRef{Source: conversation.Source, ConversationID: conversation.ID, TurnID: turns[1].ID}
	fragments := []UnitFragment{{
		FragmentID: "fragment-project", Destination: destination, UnitTitle: "语料选择", Summary: "迁移语料引用。",
		Knowledge: []SourcedText{{ItemID: "item-k", Content: "完整 Turn 保留上下文。", TurnRefs: []SourceTurnRef{ref1}}},
		Decisions: []SourcedDecision{{ItemID: "item-d", Content: "采用 TurnRefs", Reason: "", Status: DecisionActive, TurnRefs: []SourceTurnRef{ref1, ref2}}},
		Tasks:     []SourcedTask{{ItemID: "item-t", Content: "实现新管线", Status: TaskInProgress, TurnRefs: []SourceTurnRef{ref2}}},
		Progress:  []SourcedText{}, Questions: []SourcedText{},
	}}
	return destination, fragments, corpus
}
