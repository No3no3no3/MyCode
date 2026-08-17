package agenttools

import (
	"context"
	"errors"
	"testing"
	"time"

	"mycode/internal/conversation"
	knowledgePipeline "mycode/internal/knowledge/pipeline"
	"mycode/internal/tools"
)

func TestKnowledgeAssimilationToolsManagePendingProposal(t *testing.T) {
	initial := assimilationToolProposal("原始任务")
	revised := assimilationToolProposal("接入 Claude Reader")
	stub := &stubKnowledgeAssimilation{planned: initial, revised: revised, committed: knowledgePipeline.CommitResult{ChangedFiles: []string{"projects/mycode.md"}}}
	reader := &assimilationReaderStub{}
	workspace := &knowledgePipeline.ProposalWorkspace{}
	registry := tools.NewRegistry(KnowledgeAssimilationTools(reader, stub, workspace), tools.Metadata{})
	window := assimilationWindow()

	planResult := registry.Execute(context.Background(), "plan_knowledge_proposal", map[string]any{
		"conversations": []any{map[string]any{"id": "conversation-1", "source": "codex"}},
		"window":        map[string]any{"start": window.Start, "end": window.End},
	}, tools.Context{})
	if !planResult.OK || len(stub.conversations) != 1 || len(reader.reads) != 1 || reader.reads[0].key.ID != "conversation-1" {
		t.Fatalf("unexpected plan result: %#v conversations=%#v reads=%#v", planResult, stub.conversations, reader.reads)
	}

	reviseResult := registry.Execute(context.Background(), "revise_knowledge_proposal", map[string]any{"instruction": "改成接入 Claude Reader"}, tools.Context{})
	if !reviseResult.OK || stub.reviseInstruction != "改成接入 Claude Reader" || assimilationToolTask(stub.reviseInput) != "原始任务" {
		t.Fatalf("unexpected revise result: %#v input=%#v", reviseResult, stub.reviseInput)
	}

	commitResult := registry.Execute(context.Background(), "commit_knowledge_proposal", map[string]any{}, tools.Context{})
	if !commitResult.OK || assimilationToolTask(stub.commitInput) != "接入 Claude Reader" {
		t.Fatalf("unexpected commit result: %#v input=%#v", commitResult, stub.commitInput)
	}
	if _, err := workspace.Pending(); !errors.Is(err, knowledgePipeline.ErrNoPendingProposal) {
		t.Fatalf("workspace should be clear after commit, got %v", err)
	}
}

func TestCommitKnowledgeProposalKeepsPendingProposalOnFailure(t *testing.T) {
	workspace := &knowledgePipeline.ProposalWorkspace{}
	workspace.Save(assimilationToolProposal("保留任务"))
	stub := &stubKnowledgeAssimilation{commitErr: errors.New("revision conflict")}
	registry := tools.NewRegistry(KnowledgeAssimilationTools(&assimilationReaderStub{}, stub, workspace), tools.Metadata{})

	result := registry.Execute(context.Background(), "commit_knowledge_proposal", map[string]any{}, tools.Context{})
	if result.OK || result.Output != "revision conflict" {
		t.Fatalf("unexpected commit failure: %#v", result)
	}
	if pending, err := workspace.Pending(); err != nil || assimilationToolTask(pending) != "保留任务" {
		t.Fatalf("pending proposal should survive failed commit: proposal=%#v err=%v", pending, err)
	}
}

type assimilationReaderStub struct {
	reads []assimilationReadInput
}

type assimilationReadInput struct {
	key    conversation.ConversationKey
	window conversation.TimeWindow
}

func (s *assimilationReaderStub) Read(_ context.Context, key conversation.ConversationKey, window conversation.TimeWindow) (conversation.UnifiedConversation, error) {
	s.reads = append(s.reads, assimilationReadInput{key: key, window: window})
	return conversation.UnifiedConversation{
		ID: "conversation-1", Source: conversation.SourceCodex, Title: "MyCode",
		Messages: []conversation.ConversationMessage{
			{MessageID: "user-1", Role: conversation.RoleUser, Content: "整理项目状态"},
			{MessageID: "assistant-1", Role: conversation.RoleAssistant, Content: "好的"},
		},
	}, nil
}

type stubKnowledgeAssimilation struct {
	planned           knowledgePipeline.KnowledgeProposal
	revised           knowledgePipeline.KnowledgeProposal
	committed         knowledgePipeline.CommitResult
	conversations     []knowledgePipeline.UnifiedConversation
	reviseInput       knowledgePipeline.KnowledgeProposal
	reviseInstruction string
	commitInput       knowledgePipeline.KnowledgeProposal
	commitErr         error
}

func (s *stubKnowledgeAssimilation) Plan(_ context.Context, conversations []knowledgePipeline.UnifiedConversation) (knowledgePipeline.KnowledgeProposal, error) {
	s.conversations = conversations
	return s.planned, nil
}

func (s *stubKnowledgeAssimilation) Revise(_ context.Context, proposal knowledgePipeline.KnowledgeProposal, instruction string) (knowledgePipeline.KnowledgeProposal, error) {
	s.reviseInput = proposal
	s.reviseInstruction = instruction
	return s.revised, nil
}

func (s *stubKnowledgeAssimilation) Commit(_ context.Context, proposal knowledgePipeline.KnowledgeProposal) (knowledgePipeline.CommitResult, error) {
	s.commitInput = proposal
	return s.committed, s.commitErr
}

func assimilationToolProposal(task string) knowledgePipeline.KnowledgeProposal {
	state := knowledgePipeline.ProjectState{
		Overview: "MyCode", Knowledge: []knowledgePipeline.ProjectKnowledge{}, Decisions: []knowledgePipeline.Decision{},
		Tasks:    []knowledgePipeline.Task{{Content: task, Status: knowledgePipeline.TaskTodo}},
		Progress: []knowledgePipeline.ProjectProgress{}, Questions: []string{}, UsedItemIDs: []string{},
	}
	return knowledgePipeline.KnowledgeProposal{ChangeSets: []knowledgePipeline.MarkdownChangeSet{{
		FilePath: "projects/mycode.md",
		Changes:  []knowledgePipeline.MarkdownChange{{Kind: knowledgePipeline.ChangeProjectState, DocumentTitle: "MyCode", ProjectState: &state}},
	}}}
}

func assimilationToolTask(proposal knowledgePipeline.KnowledgeProposal) string {
	return proposal.ChangeSets[0].Changes[0].ProjectState.Tasks[0].Content
}

func assimilationWindow() conversation.TimeWindow {
	start := time.Date(2026, time.August, 16, 0, 0, 0, 0, time.FixedZone("CST", 8*60*60))
	return conversation.TimeWindow{Start: start, End: start.Add(24 * time.Hour)}
}
