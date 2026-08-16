package pipeline

import (
	"context"
	"strings"
	"testing"

	"mycode/internal/core/message"
)

func TestProposalReviserChangesOnlyRequestedText(t *testing.T) {
	generator := &fakeStructuredGenerator{responses: []message.StructuredResponse{completedStructuredResponse(t, proposalRevisionOutput{
		Replacements: []proposalTextReplacement{{Find: "先拆分 Pipeline", Replace: "先接入 Claude Reader"}},
	})}}
	reviser, err := NewProposalReviser(generator)
	if err != nil {
		t.Fatal(err)
	}
	original := testProjectProposal("先拆分 Pipeline")

	revised, err := reviser.Revise(context.Background(), original, "把下一步改成先接入 Claude Reader")
	if err != nil {
		t.Fatal(err)
	}
	change := revised.ChangeSets[0]
	if got := change.Changes[0].ProjectState.Tasks[0].Content; got != "先接入 Claude Reader" {
		t.Fatalf("unexpected revised task: %q", got)
	}
	if change.FilePath != "projects/mycode.md" || change.BaseRevision != "sha256:old" || change.Changes[0].Kind != ChangeProjectState {
		t.Fatalf("proposal identity changed: %#v", change)
	}
	if got := original.ChangeSets[0].Changes[0].ProjectState.Tasks[0].Content; got != "先拆分 Pipeline" {
		t.Fatalf("original proposal was mutated: %q", got)
	}
	if len(generator.requests) != 1 || generator.requests[0].Schema.Name != "knowledge_proposal_revision_v1" || !strings.Contains(generator.requests[0].Messages[1].Content, "把下一步改成") {
		t.Fatalf("unexpected revision request: %#v", generator.requests)
	}
}

func TestProposalReviserRejectsAmbiguousReplacement(t *testing.T) {
	proposal := testProjectProposal("重复文本")
	proposal.ChangeSets[0].Changes[0].ProjectState.Questions = []string{"重复文本"}
	generator := &fakeStructuredGenerator{responses: []message.StructuredResponse{completedStructuredResponse(t, proposalRevisionOutput{
		Replacements: []proposalTextReplacement{{Find: "重复文本", Replace: "新文本"}},
	})}}
	reviser, _ := NewProposalReviser(generator)

	if _, err := reviser.Revise(context.Background(), proposal, "修改重复文本"); err == nil || !strings.Contains(err.Error(), "matched 2 locations") {
		t.Fatalf("expected ambiguous replacement error, got %v", err)
	}
}
