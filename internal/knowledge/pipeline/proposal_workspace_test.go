package pipeline

import (
	"errors"
	"testing"
)

func TestProposalWorkspaceStoresIndependentPendingProposal(t *testing.T) {
	workspace := &ProposalWorkspace{}
	proposal := testProjectProposal("先拆分 Pipeline")
	workspace.Save(proposal)

	proposal.ChangeSets[0].Changes[0].ProjectState.Tasks[0].Content = "mutated outside workspace"
	pending, err := workspace.Pending()
	if err != nil {
		t.Fatal(err)
	}
	if got := pending.ChangeSets[0].Changes[0].ProjectState.Tasks[0].Content; got != "先拆分 Pipeline" {
		t.Fatalf("workspace did not preserve proposal: %q", got)
	}

	pending.ChangeSets[0].Changes[0].ProjectState.Tasks[0].Content = "mutated returned copy"
	again, err := workspace.Pending()
	if err != nil {
		t.Fatal(err)
	}
	if got := again.ChangeSets[0].Changes[0].ProjectState.Tasks[0].Content; got != "先拆分 Pipeline" {
		t.Fatalf("workspace returned mutable internal state: %q", got)
	}

	workspace.Clear()
	if _, err := workspace.Pending(); !errors.Is(err, ErrNoPendingProposal) {
		t.Fatalf("expected no pending proposal after clear, got %v", err)
	}
}

func testProjectProposal(task string) KnowledgeProposal {
	state := ProjectState{
		Overview:  "MyCode 项目",
		Knowledge: []ProjectKnowledge{}, Decisions: []Decision{},
		Tasks:    []Task{{Content: task, Status: TaskTodo}},
		Progress: []ProjectProgress{}, Questions: []string{}, UsedItemIDs: []string{},
	}
	return KnowledgeProposal{ChangeSets: []MarkdownChangeSet{{
		FilePath: "projects/mycode.md", BaseRevision: "sha256:old", CheckBaseRevision: true,
		Changes: []MarkdownChange{{Kind: ChangeProjectState, DocumentTitle: "MyCode", ProjectState: &state}},
	}}}
}
