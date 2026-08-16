package agenttools

import (
	"context"
	"errors"
	"testing"

	knowledgePipeline "mycode/internal/knowledge/pipeline"
	"mycode/internal/tools"
)

func TestKnowledgeAssimilationToolsManagePendingProposal(t *testing.T) {
	initial := assimilationToolProposal("原始任务")
	revised := assimilationToolProposal("接入 Claude Reader")
	stub := &stubKnowledgeAssimilation{planned: initial, revised: revised, committed: knowledgePipeline.CommitResult{ChangedFiles: []string{"projects/mycode.md"}}}
	workspace := &knowledgePipeline.ProposalWorkspace{}
	registry := tools.NewRegistry(KnowledgeAssimilationTools(stub, workspace), tools.Metadata{})

	planResult := registry.Execute(context.Background(), "plan_knowledge_proposal", map[string]any{
		"conversations": []any{map[string]any{
			"id": "conversation-1", "source": "codex", "title": "MyCode",
			"messages": []any{
				map[string]any{"message_id": "user-1", "role": "user", "content": "整理项目状态"},
				map[string]any{"message_id": "assistant-1", "role": "assistant", "content": "好的"},
			},
		}},
	}, tools.Context{})
	if !planResult.OK || len(stub.conversations) != 1 {
		t.Fatalf("unexpected plan result: %#v conversations=%#v", planResult, stub.conversations)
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
	registry := tools.NewRegistry(KnowledgeAssimilationTools(stub, workspace), tools.Metadata{})

	result := registry.Execute(context.Background(), "commit_knowledge_proposal", map[string]any{}, tools.Context{})
	if result.OK || result.Output != "revision conflict" {
		t.Fatalf("unexpected commit failure: %#v", result)
	}
	if pending, err := workspace.Pending(); err != nil || assimilationToolTask(pending) != "保留任务" {
		t.Fatalf("pending proposal should survive failed commit: proposal=%#v err=%v", pending, err)
	}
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
