package pipeline

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"mycode/internal/core/message"
)

func TestKnowledgeAssimilationPlansBeforeCommitAndRebuildsIndexes(t *testing.T) {
	root := t.TempDir()
	conversation := UnifiedConversation{ID: "conversation-topic", Source: SourceCodex, Title: "MySQL", Messages: []ConversationMessage{
		{MessageID: "user-1", Role: RoleUser, Content: "联合索引为什么有最左前缀？"},
		{MessageID: "assistant-1", Role: RoleAssistant, Content: "索引按列顺序组织，查询要从最左列开始匹配。"},
	}}
	windows, err := BuildDefaultConversationWindows(conversation)
	if err != nil {
		t.Fatal(err)
	}
	rawUnits := rawStructurerOutput{Units: []rawUnitFragment{{
		Destination: Destination{Type: DestinationTopic, Name: "MySQL"}, UnitTitle: "联合索引", Summary: "最左前缀。",
		Knowledge: []rawStructurerText{{Content: "查询从联合索引最左列开始匹配。", TurnIDs: []string{windows[0].Turns[0].ID}}},
		Decisions: []rawStructurerDecision{}, Tasks: []rawStructurerTask{}, Progress: []rawStructurerText{}, Questions: []rawStructurerText{},
	}}}
	fragments := unitFragmentsFromRaw(windows[0], rawUnits.Units)
	resolution := rawUnitResolverOutput{Resolutions: []rawUnitResolution{{FragmentIDs: []string{fragments[0].FragmentID}, Destination: Destination{Type: DestinationTopic, Name: "MySQL"}, UnitTitle: "联合索引", Category: "索引", ExistingUnitID: ""}}}
	draft := topicUnitComposerModelOutput{BodyMarkdown: "联合索引按列顺序组织，查询通常从最左列开始匹配。", UnresolvedQuestions: []string{}}
	generator := &fakeStructuredGenerator{responses: []message.StructuredResponse{completedStructuredResponse(t, rawUnits), completedStructuredResponse(t, resolution), completedStructuredResponse(t, draft)}}
	pipeline, err := NewKnowledgePipeline(root, generator)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = pipeline.Close() })
	proposal, err := pipeline.Plan(context.Background(), []UnifiedConversation{conversation})
	if err != nil {
		t.Fatal(err)
	}
	if len(proposal.ChangeSets) != 1 || proposal.ChangeSets[0].FilePath != "topics/mysql.md" {
		t.Fatalf("unexpected proposal: %#v", proposal)
	}
	if _, err := os.Stat(filepath.Join(root, "topics", "mysql.md")); !os.IsNotExist(err) {
		t.Fatalf("Plan must not write Markdown, stat error=%v", err)
	}
	committed, err := pipeline.Commit(context.Background(), proposal)
	if err != nil {
		t.Fatal(err)
	}
	if len(committed.ChangedFiles) != 1 || committed.ChangedFiles[0] != "topics/mysql.md" {
		t.Fatalf("unexpected commit result: %#v", committed)
	}
	note, err := os.ReadFile(filepath.Join(root, "topics", "mysql.md"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(note), "### 联合索引") || !strings.Contains(string(note), draft.BodyMarkdown) {
		t.Fatalf("unexpected topic note:\n%s", note)
	}
	index, err := os.ReadFile(filepath.Join(root, "index.md"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(index), "[MySQL](topics/mysql.md)") {
		t.Fatalf("index was not rebuilt:\n%s", index)
	}
	catalogCache, err := os.ReadFile(filepath.Join(root, ".mycode", "catalog-v1.json"))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(catalogCache), draft.BodyMarkdown) {
		t.Fatalf("derived catalog cache contains composed body:\n%s", catalogCache)
	}
}

func TestKnowledgePipelineSynthesizesProjectOnlyOncePerBatch(t *testing.T) {
	root := t.TempDir()
	conversation := UnifiedConversation{ID: "conversation-project", Source: SourceCodex, Title: "知识库项目", Messages: []ConversationMessage{
		{MessageID: "user-1", Role: RoleUser, Content: "采用 TurnRefs，并开始改 Structurer。"},
		{MessageID: "assistant-1", Role: RoleAssistant, Content: "会先完成新契约。"},
	}}
	windows, err := BuildDefaultConversationWindows(conversation)
	if err != nil {
		t.Fatal(err)
	}
	turnID := windows[0].Turns[0].ID
	rawUnits := rawStructurerOutput{Units: []rawUnitFragment{
		{Destination: Destination{Type: DestinationProject, Name: "个人知识库"}, UnitTitle: "语料契约", Summary: "采用 TurnRefs。", Knowledge: []rawStructurerText{{Content: "条目绑定完整 Turn。", TurnIDs: []string{turnID}}}, Decisions: []rawStructurerDecision{{Content: "采用 TurnRefs", Reason: "", Status: DecisionActive, TurnIDs: []string{turnID}}}, Tasks: []rawStructurerTask{}, Progress: []rawStructurerText{}, Questions: []rawStructurerText{}},
		{Destination: Destination{Type: DestinationProject, Name: "个人知识库"}, UnitTitle: "实现进度", Summary: "开始实现。", Knowledge: []rawStructurerText{}, Decisions: []rawStructurerDecision{}, Tasks: []rawStructurerTask{{Content: "改造 Structurer", Status: TaskInProgress, TurnIDs: []string{turnID}}}, Progress: []rawStructurerText{}, Questions: []rawStructurerText{}},
	}}
	fragments := unitFragmentsFromRaw(windows[0], rawUnits.Units)
	projectResolution := rawProjectResolverOutput{Resolutions: []rawProjectResolution{{FragmentIDs: []string{fragments[0].FragmentID, fragments[1].FragmentID}, CanonicalTitle: "个人知识库", ExistingProjectID: ""}}}
	stateResolution := rawProjectStateResolverOutput{
		DecisionLineages: []rawProjectStateLineage{{MemberItemIDs: []string{fragments[0].Decisions[0].ItemID}, CurrentItemID: fragments[0].Decisions[0].ItemID}},
		TaskLineages:     []rawProjectStateLineage{{MemberItemIDs: []string{fragments[1].Tasks[0].ItemID}, CurrentItemID: fragments[1].Tasks[0].ItemID}},
		ProgressLineages: []rawProjectStateLineage{}, QuestionLineages: []rawProjectStateLineage{},
	}
	state := projectStateModelOutput{Overview: "项目正在迁移到 TurnRefs。", Knowledge: []ProjectKnowledge{{UnitTitle: "语料契约", BodyMarkdown: "条目绑定完整 Turn。"}}}
	generator := &fakeStructuredGenerator{responses: []message.StructuredResponse{
		completedStructuredResponse(t, rawUnits), completedStructuredResponse(t, projectResolution), completedStructuredResponse(t, stateResolution), completedStructuredResponse(t, state),
	}}
	pipeline, err := NewKnowledgePipeline(root, generator)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = pipeline.Close() })
	result, err := pipeline.Run(context.Background(), []UnifiedConversation{conversation})
	if err != nil {
		t.Fatal(err)
	}
	if len(result.Groups) != 0 || len(result.ProjectGroups) != 1 || len(result.ChangeSets) != 1 {
		t.Fatalf("project was not consolidated once: %#v", result.ChangeSets)
	}
	projectResolverCalls := 0
	stateResolverCalls := 0
	projectCalls := 0
	for _, request := range generator.requests {
		if request.Schema.Name == "project_resolutions_v1" {
			projectResolverCalls++
		}
		if request.Schema.Name == "project_state_resolution_v1" {
			stateResolverCalls++
		}
		if request.Schema.Name == "project_state_v3" {
			projectCalls++
		}
	}
	if projectResolverCalls != 1 || stateResolverCalls != 1 || projectCalls != 1 {
		t.Fatalf("project resolver calls=%d state resolver calls=%d project composer calls=%d", projectResolverCalls, stateResolverCalls, projectCalls)
	}
	contents, err := os.ReadFile(filepath.Join(root, "projects", "个人知识库.md"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(contents), "[in_progress] 改造 Structurer") {
		t.Fatalf("unexpected project note:\n%s", contents)
	}
}

func TestKnowledgePipelinePreservesExistingProjectStateDuringIncrementalKnowledgeUpdate(t *testing.T) {
	root := t.TempDir()
	projectPath := filepath.Join(root, "projects", "个人知识库.md")
	if err := os.MkdirAll(filepath.Dir(projectPath), 0o755); err != nil {
		t.Fatal(err)
	}
	existing := `# 个人知识库

## 项目概述

旧的完整项目概述。

## 核心知识

### 旧知识

旧知识正文。

## 已确定方案

- [active] Markdown 是唯一权威状态

## 当前进度

- Conversation Reader 已完成

## 下一步

- [todo] 增加 ChatGPT Reader

## 待解决问题

- 是否持久化跨批 TurnRefs
`
	if err := os.WriteFile(projectPath, []byte(existing), 0o644); err != nil {
		t.Fatal(err)
	}
	conversation := UnifiedConversation{ID: "conversation-increment", Source: SourceCodex, Title: "个人知识库", Messages: []ConversationMessage{
		{MessageID: "user-1", Role: RoleUser, Content: "补充 FragmentID 是批内精确指纹。"},
		{MessageID: "assistant-1", Role: RoleAssistant, Content: "会写入核心知识。"},
	}}
	windows, err := BuildDefaultConversationWindows(conversation)
	if err != nil {
		t.Fatal(err)
	}
	rawUnits := rawStructurerOutput{Units: []rawUnitFragment{{
		Destination: Destination{Type: DestinationProject, Name: "个人知识库"}, UnitTitle: "FragmentID", Summary: "明确批内身份。",
		Knowledge: []rawStructurerText{{Content: "FragmentID 是批内精确指纹。", TurnIDs: []string{windows[0].Turns[0].ID}}},
		Decisions: []rawStructurerDecision{}, Tasks: []rawStructurerTask{}, Progress: []rawStructurerText{}, Questions: []rawStructurerText{},
	}}}
	composed := projectStateModelOutput{Overview: "旧的完整项目概述，并补充了 FragmentID 语义。", Knowledge: []ProjectKnowledge{
		{UnitTitle: "旧知识", BodyMarkdown: "旧知识正文。"},
		{UnitTitle: "FragmentID", BodyMarkdown: "FragmentID 是批内精确指纹。"},
	}}
	generator := &fakeStructuredGenerator{responses: []message.StructuredResponse{
		completedStructuredResponse(t, rawUnits), completedStructuredResponse(t, composed),
	}}
	pipeline, err := NewKnowledgePipeline(root, generator)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = pipeline.Close() })
	if _, err := pipeline.Run(context.Background(), []UnifiedConversation{conversation}); err != nil {
		t.Fatal(err)
	}

	contents, err := os.ReadFile(projectPath)
	if err != nil {
		t.Fatal(err)
	}
	got := string(contents)
	for _, retained := range []string{"旧的完整项目概述", "旧知识正文", "Markdown 是唯一权威状态", "Conversation Reader 已完成", "增加 ChatGPT Reader", "是否持久化跨批 TurnRefs"} {
		if !strings.Contains(got, retained) {
			t.Fatalf("existing project state %q was lost:\n%s", retained, got)
		}
	}
	payload := generator.requests[len(generator.requests)-1].Messages[1].Content
	if !strings.Contains(payload, "旧的完整项目概述") {
		t.Fatalf("existing overview was not passed to project composer: %s", payload)
	}
}
