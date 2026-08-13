package pipeline

import (
	"context"
	"strings"
	"testing"
	"time"

	"mycode/internal/core/message"
)

func TestProjectStateResolverKeepsOnlyCurrentState(t *testing.T) {
	destination, fragments, corpus := projectStateResolverFixture(t)
	output := currentProjectStateResolution()
	generator := &fakeStructuredGenerator{responses: []message.StructuredResponse{completedStructuredResponse(t, output)}}
	resolver, err := NewProjectStateResolver(generator)
	if err != nil {
		t.Fatal(err)
	}

	state, err := resolver.Resolve(context.Background(), destination, emptyProjectState(), fragments, corpus)
	if err != nil {
		t.Fatal(err)
	}
	if resolver.Version() != ProjectStateResolverVersion || len(state.Decisions) != 1 || state.Decisions[0].Content != "采用 TurnRefs 方案" {
		t.Fatalf("stale decision was not removed: %#v", state)
	}
	if len(state.Tasks) != 0 {
		t.Fatalf("completed task remained in next actions: %#v", state.Tasks)
	}
	if len(state.Progress) != 1 || state.Progress[0].Content != "example 已运行完成" || len(state.Questions) != 0 {
		t.Fatalf("unexpected current progress/questions: %#v", state)
	}
	payload := generator.requests[0].Messages[1].Content
	if strings.Index(payload, "decision-old") >= strings.Index(payload, "decision-new") || !strings.Contains(payload, "2026-08-09T11:00:00Z") {
		t.Fatalf("state candidates were not presented from old to new: %s", payload)
	}
}

func TestProjectStateResolverRepairsOlderCurrentItem(t *testing.T) {
	destination, fragments, corpus := projectStateResolverFixture(t)
	invalid := currentProjectStateResolution()
	invalid.DecisionLineages[0].CurrentItemID = "decision-old"
	valid := currentProjectStateResolution()
	generator := &fakeStructuredGenerator{responses: []message.StructuredResponse{completedStructuredResponse(t, invalid), completedStructuredResponse(t, valid)}}
	resolver, _ := NewProjectStateResolver(generator)

	state, err := resolver.Resolve(context.Background(), destination, emptyProjectState(), fragments, corpus)
	if err != nil {
		t.Fatal(err)
	}
	if len(generator.requests) != 2 || len(state.Decisions) != 1 || state.Decisions[0].Content != "采用 TurnRefs 方案" {
		t.Fatalf("unexpected repaired state: state=%#v calls=%d", state, len(generator.requests))
	}
}

func TestProjectStateResolverSkipsModelWithoutStateItems(t *testing.T) {
	destination := Destination{Type: DestinationProject, Name: "知识库"}
	fragment := projectResolverFragment("fragment-knowledge", destination.Name)
	conversation := UnifiedConversation{ID: "conversation-fragment-knowledge", Source: SourceCodex, Title: "知识库", Messages: []ConversationMessage{
		{MessageID: "turn-fragment-knowledge", Role: RoleUser, Content: "知识", OccurredAt: time.Unix(100, 0).UTC()},
		{MessageID: "answer", Role: RoleAssistant, Content: "回答", OccurredAt: time.Unix(101, 0).UTC()},
	}}
	corpus := NewBatchCorpus()
	if _, err := corpus.AddConversation(conversation); err != nil {
		t.Fatal(err)
	}
	fragment.Knowledge[0].TurnRefs = []SourceTurnRef{{Source: SourceCodex, ConversationID: conversation.ID, TurnID: "codex:turn-fragment-knowledge"}}
	generator := &fakeStructuredGenerator{}
	resolver, _ := NewProjectStateResolver(generator)

	state, err := resolver.Resolve(context.Background(), destination, emptyProjectState(), []UnitFragment{fragment}, corpus)
	if err != nil {
		t.Fatal(err)
	}
	if len(generator.requests) != 0 || state.Decisions == nil || state.Tasks == nil || state.Progress == nil || state.Questions == nil {
		t.Fatalf("unexpected empty state: %#v calls=%d", state, len(generator.requests))
	}
}

func TestProjectStateResolverMergesExistingSnapshotWithBatchDelta(t *testing.T) {
	destination, fragments, corpus := projectStateResolverFixture(t)
	fragments[0].Decisions = []SourcedDecision{{ItemID: "decision-new", Content: "采用 TurnRefs 方案", Status: DecisionActive, TurnRefs: fragments[0].Decisions[1].TurnRefs}}
	fragments[0].Tasks = []SourcedTask{{ItemID: "task-done", Content: "运行 example", Status: TaskCompleted, TurnRefs: fragments[0].Tasks[1].TurnRefs}}
	fragments[0].Progress = []SourcedText{{ItemID: "progress-new", Content: "增量合并已实现", TurnRefs: fragments[0].Progress[0].TurnRefs}}
	fragments[0].Questions = []SourcedText{}
	existing := ProjectState{
		Overview:  "旧概述。",
		Knowledge: []ProjectKnowledge{},
		Decisions: []Decision{{Content: "Markdown 是唯一权威状态", Status: DecisionActive}},
		Tasks:     []Task{{Content: "运行 example", Status: TaskTodo}},
		Progress:  []ProjectProgress{{Content: "Conversation Reader 已完成"}},
		Questions: []string{"是否继续使用 Evidence？"}, UsedItemIDs: []string{},
	}
	oldDecisionID := existingProjectStateItemID(projectStateDecision, 0)
	oldTaskID := existingProjectStateItemID(projectStateTask, 0)
	oldProgressID := existingProjectStateItemID(projectStateProgress, 0)
	oldQuestionID := existingProjectStateItemID(projectStateQuestion, 0)
	output := rawProjectStateResolverOutput{
		DecisionLineages: []rawProjectStateLineage{
			{MemberItemIDs: []string{oldDecisionID}, CurrentItemID: oldDecisionID},
			{MemberItemIDs: []string{"decision-new"}, CurrentItemID: "decision-new"},
		},
		TaskLineages: []rawProjectStateLineage{{MemberItemIDs: []string{oldTaskID, "task-done"}, CurrentItemID: "task-done"}},
		ProgressLineages: []rawProjectStateLineage{
			{MemberItemIDs: []string{oldProgressID}, CurrentItemID: oldProgressID},
			{MemberItemIDs: []string{"progress-new"}, CurrentItemID: "progress-new"},
		},
		QuestionLineages: []rawProjectStateLineage{{MemberItemIDs: []string{oldQuestionID}, CurrentItemID: ""}},
	}
	generator := &fakeStructuredGenerator{responses: []message.StructuredResponse{completedStructuredResponse(t, output)}}
	resolver, _ := NewProjectStateResolver(generator)

	state, err := resolver.Resolve(context.Background(), destination, existing, fragments, corpus)
	if err != nil {
		t.Fatal(err)
	}
	if len(state.Decisions) != 2 || state.Decisions[0].Content != "Markdown 是唯一权威状态" || state.Decisions[1].Content != "采用 TurnRefs 方案" {
		t.Fatalf("unchanged and new decisions were not merged: %#v", state.Decisions)
	}
	if len(state.Tasks) != 0 {
		t.Fatalf("completed batch task did not close existing task: %#v", state.Tasks)
	}
	if len(state.Progress) != 2 || len(state.Questions) != 0 {
		t.Fatalf("progress or resolved questions were merged incorrectly: %#v", state)
	}
	payload := generator.requests[0].Messages[1].Content
	for _, expected := range []string{oldDecisionID, oldTaskID, "\"origin\":\"existing\"", "\"origin\":\"batch\""} {
		if !strings.Contains(payload, expected) {
			t.Fatalf("incremental resolver input is missing %q: %s", expected, payload)
		}
	}
}

func currentProjectStateResolution() rawProjectStateResolverOutput {
	return rawProjectStateResolverOutput{
		DecisionLineages: []rawProjectStateLineage{{MemberItemIDs: []string{"decision-old", "decision-new"}, CurrentItemID: "decision-new"}},
		TaskLineages:     []rawProjectStateLineage{{MemberItemIDs: []string{"task-old", "task-done"}, CurrentItemID: "task-done"}},
		ProgressLineages: []rawProjectStateLineage{{MemberItemIDs: []string{"progress-done"}, CurrentItemID: "progress-done"}},
		QuestionLineages: []rawProjectStateLineage{{MemberItemIDs: []string{"question-old"}, CurrentItemID: ""}},
	}
}

func projectStateResolverFixture(t *testing.T) (Destination, []UnitFragment, *BatchCorpus) {
	t.Helper()
	destination := Destination{Type: DestinationProject, Name: "个人 AI 对话知识库助手"}
	conversation := UnifiedConversation{ID: "state-conversation", Source: SourceCodex, Title: destination.Name, Messages: []ConversationMessage{
		{MessageID: "user-1", Role: RoleUser, Content: "先采用 Evidence 方案，并准备运行 example。", OccurredAt: time.Date(2026, 8, 9, 9, 0, 0, 0, time.UTC)},
		{MessageID: "assistant-1", Role: RoleAssistant, Content: "已记录。", OccurredAt: time.Date(2026, 8, 9, 9, 1, 0, 0, time.UTC)},
		{MessageID: "user-2", Role: RoleUser, Content: "删除 Evidence，改用 TurnRefs；example 已运行完成。", OccurredAt: time.Date(2026, 8, 9, 10, 0, 0, 0, time.UTC)},
		{MessageID: "assistant-2", Role: RoleAssistant, Content: "新方案和完成状态已确认。", OccurredAt: time.Date(2026, 8, 9, 10, 1, 0, 0, time.UTC)},
		{MessageID: "user-3", Role: RoleUser, Content: "这个结果作为当前进度，旧问题已经解决。", OccurredAt: time.Date(2026, 8, 9, 11, 0, 0, 0, time.UTC)},
		{MessageID: "assistant-3", Role: RoleAssistant, Content: "明白。", OccurredAt: time.Date(2026, 8, 9, 11, 1, 0, 0, time.UTC)},
	}}
	corpus := NewBatchCorpus()
	turns, err := corpus.AddConversation(conversation)
	if err != nil {
		t.Fatal(err)
	}
	ref := func(index int) []SourceTurnRef {
		return []SourceTurnRef{{Source: conversation.Source, ConversationID: conversation.ID, TurnID: turns[index].ID}}
	}
	fragment := UnitFragment{
		FragmentID: "fragment-state", Destination: destination, UnitTitle: "状态归并", Summary: "方案和任务发生变化。",
		Knowledge: []SourcedText{},
		Decisions: []SourcedDecision{
			{ItemID: "decision-old", Content: "采用 Evidence 方案", Status: DecisionActive, TurnRefs: ref(0)},
			{ItemID: "decision-new", Content: "采用 TurnRefs 方案", Status: DecisionActive, TurnRefs: ref(1)},
		},
		Tasks: []SourcedTask{
			{ItemID: "task-old", Content: "运行 example", Status: TaskTodo, TurnRefs: ref(0)},
			{ItemID: "task-done", Content: "运行 example", Status: TaskCompleted, TurnRefs: ref(1)},
		},
		Progress:  []SourcedText{{ItemID: "progress-done", Content: "example 已运行完成", TurnRefs: ref(2)}},
		Questions: []SourcedText{{ItemID: "question-old", Content: "是否运行 example？", TurnRefs: ref(0)}},
	}
	return destination, []UnitFragment{fragment}, corpus
}
