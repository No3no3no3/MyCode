package processing

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"mycode/internal/core/message"
	knowledge "mycode/internal/knowledge/markdown"
)

type staticNoteCatalog map[knowledge.NoteType][]NoteSnapshot

func (c staticNoteCatalog) List(_ context.Context, noteType knowledge.NoteType) ([]NoteSnapshot, error) {
	return append([]NoteSnapshot(nil), c[noteType]...), nil
}

func TestPlannerCreatesNewProjectDeterministically(t *testing.T) {
	generator := &fakeStructuredGenerator{}
	planner, err := NewPlanner(staticNoteCatalog{}, generator, nil)
	if err != nil {
		t.Fatal(err)
	}
	analyzed := plannerProjectFixture()

	first, err := planner.Plan(context.Background(), analyzed)
	if err != nil {
		t.Fatal(err)
	}
	second, err := planner.Plan(context.Background(), analyzed)
	if err != nil {
		t.Fatal(err)
	}
	if len(generator.requests) != 0 {
		t.Fatalf("new note should not require model matching, got %d calls", len(generator.requests))
	}
	if first.Plan.FilePath != "projects/个人-ai-知识助手.md" || first.Plan.CreateTitle != "个人 AI 知识助手" {
		t.Fatalf("unexpected new-note identity: %#v", first.Plan)
	}
	if len(first.Plan.Operations) != 6 {
		t.Fatalf("expected summary and five items, got %#v", first.Plan.Operations)
	}
	wantSections := []knowledge.MarkdownSection{
		knowledge.SectionOverview, knowledge.SectionKnowledge, knowledge.SectionDecisions,
		knowledge.SectionProgress, knowledge.SectionTasks, knowledge.SectionQuestions,
	}
	for index, section := range wantSections {
		if first.Plan.Operations[index].Section != section {
			t.Fatalf("operation %d: expected section %q, got %q", index, section, first.Plan.Operations[index].Section)
		}
		if section != knowledge.SectionOverview && first.Plan.Operations[index].Subheading != "Markdown Planner" {
			t.Fatalf("operation %d lost Unit subheading: %#v", index, first.Plan.Operations[index])
		}
	}
	decision := first.Plan.Operations[2]
	if decision.Reason != "避免错误决定污染知识库。" || decision.DecisionStatus != DecisionActive {
		t.Fatalf("decision semantics were not preserved: %#v", decision)
	}
	if first.Plan.Operations[4].TaskStatus != TaskTodo {
		t.Fatalf("task status was not preserved: %#v", first.Plan.Operations[4])
	}
	if first.Plan.Operations[1].ItemID != second.Plan.Operations[1].ItemID {
		t.Fatalf("same input produced unstable IDs: %q != %q", first.Plan.Operations[1].ItemID, second.Plan.Operations[1].ItemID)
	}
	if err := first.Plan.Validate(); err != nil {
		t.Fatalf("generated plan is invalid: %v", err)
	}
}

func TestPlannerUsesExactPathAndPlansExistingItems(t *testing.T) {
	note := NoteSnapshot{
		FilePath: "projects/个人-ai-知识助手.md",
		Title:    "个人 AI 知识助手",
		Summary:  "已完成 T08。",
		Items: []ManagedNoteItem{
			{ID: "knowledge-old", Section: knowledge.SectionKnowledge, Subheading: "Markdown Planner", Body: "- Analyzer 使用两阶段。"},
			{ID: "decision-old", Section: knowledge.SectionDecisions, Subheading: "Markdown Planner", Body: "- **决定**：使用结构化输出。"},
		},
	}
	response := operationsStageOutput{
		Summary: "已完成 T08，正在规划 T09。",
		Items: []plannedItem{
			{SourceID: "source-2", Action: plannedReplace, TargetItemID: "decision-old"},
			{SourceID: "source-1", Action: plannedSkip, TargetItemID: "knowledge-old"},
			{SourceID: "source-3", Action: plannedAppend},
			{SourceID: "source-4", Action: plannedAppend},
			{SourceID: "source-5", Action: plannedAppend},
		},
	}
	generator := &fakeStructuredGenerator{responses: []message.StructuredResponse{completedStructuredResponse(t, response)}}
	planner, _ := NewPlanner(staticNoteCatalog{knowledge.NoteProject: {note}}, generator, nil)

	result, err := planner.Plan(context.Background(), plannerProjectFixture())
	if err != nil {
		t.Fatal(err)
	}
	if len(generator.requests) != 1 || generator.requests[0].Schema.Name != "markdown_operations_v1" {
		t.Fatalf("exact path should skip target selection: %#v", generator.requests)
	}
	if result.Plan.CreateTitle != "" {
		t.Fatalf("existing note must not carry create_title: %#v", result.Plan)
	}
	if len(result.Plan.Operations) != 5 {
		t.Fatalf("expected summary plus four changed items, got %#v", result.Plan.Operations)
	}
	if result.Plan.Operations[1].Section != knowledge.SectionDecisions || result.Plan.Operations[1].Action != MarkdownReplace {
		t.Fatalf("model output order must not change canonical section order: %#v", result.Plan.Operations)
	}
	if result.Plan.Operations[1].DecisionStatus != DecisionActive || result.Plan.Operations[1].Reason == "" {
		t.Fatalf("replacement lost analyzer semantics: %#v", result.Plan.Operations[1])
	}
}

func TestPlannerCanReuseSemanticAliasWithoutChangingCanonicalPath(t *testing.T) {
	note := NoteSnapshot{
		FilePath: "projects/mycode.md", Title: "MyCode", Summary: "个人 AI 对话知识助手。",
		Items: []ManagedNoteItem{},
	}
	selection := targetSelectionOutput{Decision: targetExisting, CandidateID: "candidate-1"}
	operations := operationsStageOutput{Summary: "个人 AI 对话知识助手正在规划 T09。", Items: []plannedItem{
		{SourceID: "source-1", Action: plannedAppend},
		{SourceID: "source-2", Action: plannedAppend},
		{SourceID: "source-3", Action: plannedAppend},
		{SourceID: "source-4", Action: plannedAppend},
		{SourceID: "source-5", Action: plannedAppend},
	}}
	generator := &fakeStructuredGenerator{responses: []message.StructuredResponse{
		completedStructuredResponse(t, selection), completedStructuredResponse(t, operations),
	}}
	planner, _ := NewPlanner(staticNoteCatalog{knowledge.NoteProject: {note}}, generator, nil)

	result, err := planner.Plan(context.Background(), plannerProjectFixture())
	if err != nil {
		t.Fatal(err)
	}
	if result.Plan.FilePath != "projects/mycode.md" || result.Plan.CreateTitle != "" {
		t.Fatalf("semantic alias must retain the existing canonical path: %#v", result.Plan)
	}
	if len(generator.requests) != 2 || generator.requests[0].Schema.Name != "markdown_note_target_v1" || generator.requests[1].Schema.Name != "markdown_operations_v1" {
		t.Fatalf("unexpected structured stages: %#v", generator.requests)
	}
}

func TestPlannerAmbiguousTargetFallsBackToInbox(t *testing.T) {
	projects := []NoteSnapshot{
		{FilePath: "projects/ai-助手.md", Title: "AI 助手", Summary: "通用助手", Items: []ManagedNoteItem{}},
		{FilePath: "projects/个人知识助手.md", Title: "个人知识助手", Summary: "个人知识整理", Items: []ManagedNoteItem{}},
	}
	ambiguous := completedStructuredResponse(t, targetSelectionOutput{Decision: targetAmbiguous})
	generator := &fakeStructuredGenerator{responses: []message.StructuredResponse{ambiguous, ambiguous}}
	planner, _ := NewPlanner(staticNoteCatalog{knowledge.NoteProject: projects}, generator, nil)
	input := plannerProjectFixture()
	input.Record.Destination.Name = "MyCode 知识助手"

	result, err := planner.Plan(context.Background(), input)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(result.Plan.FilePath, "inbox/record-") || result.Plan.CreateTitle != input.Record.Title {
		t.Fatalf("expected a new stable inbox note, got %#v", result.Plan)
	}
	if result.Notice == nil || result.Notice.Code != NoticeAmbiguousNoteTarget || len(result.Notice.Candidates) != 2 {
		t.Fatalf("missing ambiguity notice: %#v", result.Notice)
	}
	second, err := planner.Plan(context.Background(), input)
	if err != nil {
		t.Fatal(err)
	}
	if second.Plan.FilePath != result.Plan.FilePath {
		t.Fatalf("inbox fallback path is unstable: %q != %q", second.Plan.FilePath, result.Plan.FilePath)
	}
}

func TestPlannerReturnsNoChangesForUnchangedExistingNote(t *testing.T) {
	note := NoteSnapshot{
		FilePath: "projects/个人-ai-知识助手.md", Title: "个人 AI 知识助手", Summary: "规划 T09。",
		Items: []ManagedNoteItem{
			{ID: "knowledge-1", Section: knowledge.SectionKnowledge, Subheading: "Markdown Planner", Body: "knowledge"},
			{ID: "decision-1", Section: knowledge.SectionDecisions, Subheading: "Markdown Planner", Body: "decision"},
			{ID: "progress-1", Section: knowledge.SectionProgress, Subheading: "Markdown Planner", Body: "progress"},
			{ID: "task-1", Section: knowledge.SectionTasks, Subheading: "Markdown Planner", Body: "task"},
			{ID: "question-1", Section: knowledge.SectionQuestions, Subheading: "Markdown Planner", Body: "question"},
		},
	}
	output := operationsStageOutput{Summary: note.Summary, Items: []plannedItem{
		{SourceID: "source-1", Action: plannedSkip, TargetItemID: "knowledge-1"},
		{SourceID: "source-2", Action: plannedSkip, TargetItemID: "decision-1"},
		{SourceID: "source-3", Action: plannedSkip, TargetItemID: "progress-1"},
		{SourceID: "source-4", Action: plannedSkip, TargetItemID: "task-1"},
		{SourceID: "source-5", Action: plannedSkip, TargetItemID: "question-1"},
	}}
	generator := &fakeStructuredGenerator{responses: []message.StructuredResponse{completedStructuredResponse(t, output)}}
	planner, _ := NewPlanner(staticNoteCatalog{knowledge.NoteProject: {note}}, generator, nil)

	_, err := planner.Plan(context.Background(), plannerProjectFixture())
	if !errors.Is(err, ErrNoMarkdownChanges) {
		t.Fatalf("expected ErrNoMarkdownChanges, got %v", err)
	}
}

func TestPlannerRepairsInvalidModelReferencesOnce(t *testing.T) {
	note := NoteSnapshot{
		FilePath: "topics/agent.md", Title: "Agent", Summary: "旧摘要",
		Items: []ManagedNoteItem{{ID: "knowledge-old", Section: knowledge.SectionKnowledge, Subheading: "Agent 运行策略", Body: "旧知识"}},
	}
	invalid := operationsStageOutput{Summary: "新摘要", Items: []plannedItem{{SourceID: "source-1", Action: plannedReplace, TargetItemID: "missing"}}}
	valid := operationsStageOutput{Summary: "新摘要", Items: []plannedItem{{SourceID: "source-1", Action: plannedReplace, TargetItemID: "knowledge-old"}}}
	generator := &fakeStructuredGenerator{responses: []message.StructuredResponse{completedStructuredResponse(t, invalid), completedStructuredResponse(t, valid)}}
	planner, _ := NewPlanner(staticNoteCatalog{knowledge.NoteTopic: {note}}, generator, nil)
	analyzed := plannerTopicFixture()

	result, err := planner.Plan(context.Background(), analyzed)
	if err != nil {
		t.Fatal(err)
	}
	if len(generator.requests) != 2 || len(generator.requests[1].Messages) != 4 {
		t.Fatalf("expected exactly one repair request, got %#v", generator.requests)
	}
	if result.Plan.Operations[1].TargetItemID != "knowledge-old" {
		t.Fatalf("repair result not applied: %#v", result.Plan)
	}
}

func TestDirectoryNoteCatalogReadsOnlyManagedEntries(t *testing.T) {
	root := t.TempDir()
	projectDir := filepath.Join(root, "projects")
	if err := os.MkdirAll(projectDir, 0o755); err != nil {
		t.Fatal(err)
	}
	content := `# 个人 AI 知识助手

## 项目概述

<!-- mycode:id=summary -->
T09 正在规划。

这段用户内容不属于摘要。

## 核心知识

普通用户内容。

### Markdown Planner

<!-- mycode:id=knowledge-abc123 -->
- Planner 不写 Markdown。

另一段用户内容。

## 已确定方案

### Markdown Planner

<!-- mycode:id=decision-def456 status=active -->
- **决定**：模糊目标转 Inbox。
  - **原因**：避免误写已有笔记。

## 当前进度

## 下一步

## 待解决问题
`
	if err := os.WriteFile(filepath.Join(projectDir, "个人-ai-知识助手.md"), []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	catalog, err := NewDirectoryNoteCatalog(root)
	if err != nil {
		t.Fatal(err)
	}
	notes, err := catalog.List(context.Background(), knowledge.NoteProject)
	if err != nil {
		t.Fatal(err)
	}
	if len(notes) != 1 || notes[0].Summary != "T09 正在规划。" || len(notes[0].Items) != 2 {
		t.Fatalf("unexpected catalog result: %#v", notes)
	}
	if strings.Contains(notes[0].Items[0].Body, "用户内容") || !strings.Contains(notes[0].Items[1].Body, "避免误写") {
		t.Fatalf("managed boundary parsing failed: %#v", notes[0].Items)
	}
	if notes[0].Items[0].Subheading != "Markdown Planner" || notes[0].Items[1].Subheading != "Markdown Planner" {
		t.Fatalf("dynamic H3 was not retained: %#v", notes[0].Items)
	}
}

func plannerProjectFixture() PlanningInput {
	return PlanningInput{
		FallbackKey: "unit:t09-markdown-planner",
		Record: StructuredKnowledgeRecord{
			Title: "T09 Markdown Planner", Summary: "规划 T09。",
			Destination: Destination{Type: DestinationProject, Name: "个人 AI 知识助手"},
			UnitTitle:   "Markdown Planner",
			Knowledge:   []string{"Planner 只生成写入计划。"},
			Decisions:   []Decision{{Content: "模糊目标转 Inbox。", Reason: "避免错误决定污染知识库。", Status: DecisionActive}},
			Progress:    []string{"T08 已完成。"},
			Tasks:       []Task{{Content: "实现 Markdown Planner。", Status: TaskTodo}},
			Questions:   []string{"T10 如何保证原子写入？"},
		},
	}
}

func plannerTopicFixture() PlanningInput {
	return PlanningInput{
		FallbackKey: "unit:agent-runtime-strategy",
		Record: StructuredKnowledgeRecord{
			Title: "Agent 设计", Summary: "新摘要", Destination: Destination{Type: DestinationTopic, Name: "Agent"},
			UnitTitle: "Agent 运行策略",
			Knowledge: []string{"Agent 可以按执行策略选择 Runner。"},
		},
	}
}
