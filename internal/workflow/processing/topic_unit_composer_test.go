package processing

import (
	"context"
	"errors"
	"strings"
	"testing"

	"mycode/internal/core/message"
)

func TestTopicUnitComposerUsesCompleteTurnsAndCoversItems(t *testing.T) {
	group, corpus := topicCompositionFixture(t)
	itemIDs := compositionItemIDs(group.Fragments)
	output := topicUnitComposerModelOutput{BodyMarkdown: "联合索引遵循最左前缀。\n\n#### 边界\n\n范围查询需要结合具体索引顺序理解。", UnresolvedQuestions: []string{}}
	generator := &fakeStructuredGenerator{responses: []message.StructuredResponse{completedStructuredResponse(t, output)}}
	composer, err := NewTopicUnitComposer(generator)
	if err != nil {
		t.Fatal(err)
	}

	draft, err := composer.Compose(context.Background(), group, corpus)
	if err != nil {
		t.Fatal(err)
	}
	if composer.Version() != TopicUnitComposerVersion || !strings.Contains(draft.BodyMarkdown, "#### 边界") {
		t.Fatalf("unexpected draft: %#v", draft)
	}
	if strings.Join(draft.UsedItemIDs, ",") != strings.Join(itemIDs, ",") {
		t.Fatalf("code-owned used item IDs = %v, want %v", draft.UsedItemIDs, itemIDs)
	}
	payload := generator.requests[0].Messages[1].Content
	for _, expected := range []string{"为什么范围查询没有命中？", "需要看联合索引的列顺序", "旧正文"} {
		if !strings.Contains(payload, expected) {
			t.Fatalf("composer input is missing %q: %s", expected, payload)
		}
	}
}

func TestTopicUnitComposerRepairsHeadingEscape(t *testing.T) {
	group, corpus := topicCompositionFixture(t)
	invalid := topicUnitComposerModelOutput{BodyMarkdown: "## 越界", UnresolvedQuestions: []string{}}
	valid := topicUnitComposerModelOutput{BodyMarkdown: "修正后的正文。", UnresolvedQuestions: []string{}}
	generator := &fakeStructuredGenerator{responses: []message.StructuredResponse{completedStructuredResponse(t, invalid), completedStructuredResponse(t, valid)}}
	composer, _ := NewTopicUnitComposer(generator)
	draft, err := composer.Compose(context.Background(), group, corpus)
	if err != nil {
		t.Fatal(err)
	}
	if draft.BodyMarkdown != "修正后的正文。" || len(generator.requests) != 2 {
		t.Fatalf("unexpected repaired draft: %#v calls=%d", draft, len(generator.requests))
	}
}

func TestBuildUnitCompositionInputFailsWithoutTruncating(t *testing.T) {
	group, corpus := topicCompositionFixture(t)
	_, err := BuildUnitCompositionInput(group, corpus, 5)
	if !errors.Is(err, ErrCompositionInputOverflow) {
		t.Fatalf("error = %v, want overflow", err)
	}
}

func topicCompositionFixture(t *testing.T) (UnitGroup, *BatchCorpus) {
	t.Helper()
	conversation := UnifiedConversation{ID: "conversation-1", Source: SourceCodex, Title: "MySQL", Messages: []ConversationMessage{
		{MessageID: "message-1", Role: RoleUser, Content: "为什么范围查询没有命中？"},
		{MessageID: "answer-1", Role: RoleAssistant, Content: "需要看联合索引的列顺序。"},
		{MessageID: "message-2", Role: RoleUser, Content: "所以要遵循最左前缀？"},
		{MessageID: "answer-2", Role: RoleAssistant, Content: "对，还要考虑范围条件。"},
	}}
	corpus := NewBatchCorpus()
	turns, err := corpus.AddConversation(conversation)
	if err != nil {
		t.Fatal(err)
	}
	fragment := UnitFragment{
		FragmentID: "fragment-1", Destination: Destination{Type: DestinationTopic, Name: "MySQL"}, UnitTitle: "联合索引", Summary: "联合索引匹配边界。",
		Knowledge: []SourcedText{
			{ItemID: "item-1", Content: "联合索引遵循最左前缀。", TurnRefs: []SourceTurnRef{{Source: SourceCodex, ConversationID: conversation.ID, TurnID: turns[0].ID}, {Source: SourceCodex, ConversationID: conversation.ID, TurnID: turns[1].ID}}},
			{ItemID: "item-2", Content: "范围条件影响后续列匹配。", TurnRefs: []SourceTurnRef{{Source: SourceCodex, ConversationID: conversation.ID, TurnID: turns[1].ID}}},
		}, Decisions: []SourcedDecision{}, Tasks: []SourcedTask{}, Progress: []SourcedText{}, Questions: []SourcedText{},
	}
	existing := ExistingUnitRef{ID: "catalog-unit-1", FilePath: "topics/mysql.md", TopicTitle: "MySQL", Category: "索引", UnitTitle: "联合索引", BodyMarkdown: "旧正文"}
	return UnitGroup{Destination: fragment.Destination, UnitTitle: fragment.UnitTitle, Category: "索引", ExistingUnit: &existing, Fragments: []UnitFragment{fragment}}, corpus
}
