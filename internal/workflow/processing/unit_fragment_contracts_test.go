package processing

import (
	"strings"
	"testing"
)

func TestSourceMessageRefUsesSourceAndProviderMessageID(t *testing.T) {
	ref := SourceMessageRef{Source: SourceCodex, ConversationID: "conversation-1", MessageID: "message-1"}
	if err := ref.Validate(); err != nil {
		t.Fatal(err)
	}
	if got := ref.Key(); got != "codex:message-1" {
		t.Fatalf("key = %q, want %q", got, "codex:message-1")
	}
}

func TestUnifiedConversationValidateMessageIdentity(t *testing.T) {
	conversation := UnifiedConversation{
		ID:     "conversation-1",
		Source: SourceClaudeCode,
		Title:  "Identity",
		Messages: []ConversationMessage{
			{MessageID: "uuid-user", Role: RoleUser, Content: "question"},
			{MessageID: "uuid-assistant", Role: RoleAssistant, Content: "answer"},
		},
	}
	if err := conversation.ValidateMessageIdentity(); err != nil {
		t.Fatal(err)
	}

	missing := conversation
	missing.Messages = append([]ConversationMessage(nil), conversation.Messages...)
	missing.Messages[0].MessageID = ""
	if err := missing.ValidateMessageIdentity(); err == nil || !strings.Contains(err.Error(), "messages[0]") {
		t.Fatalf("expected indexed missing ID error, got %v", err)
	}

	duplicate := conversation
	duplicate.Messages = append([]ConversationMessage(nil), conversation.Messages...)
	duplicate.Messages[1].MessageID = duplicate.Messages[0].MessageID
	if err := duplicate.ValidateMessageIdentity(); err == nil || !strings.Contains(err.Error(), "duplicates source message key") {
		t.Fatalf("expected duplicate source-message key error, got %v", err)
	}
}

func TestUnitFragmentValidate(t *testing.T) {
	fragment := UnitFragment{
		FragmentID:  "fragment-1",
		Destination: Destination{Type: DestinationTopic, Name: "MySQL"},
		UnitTitle:   "索引",
		Summary:     "讨论联合索引和覆盖索引。",
		Knowledge: []SourcedText{{
			ItemID: "item-1", Content: "联合索引遵循最左前缀规则。",
			TurnRefs: []SourceTurnRef{{Source: SourceCodex, ConversationID: "conversation-1", TurnID: "codex:user-1"}},
		}},
		Decisions: []SourcedDecision{}, Tasks: []SourcedTask{}, Progress: []SourcedText{}, Questions: []SourcedText{},
	}
	if err := fragment.Validate(); err != nil {
		t.Fatal(err)
	}

	mixed := fragment
	mixed.Knowledge = append([]SourcedText(nil), fragment.Knowledge...)
	mixed.Knowledge = append(mixed.Knowledge, SourcedText{
		ItemID: "item-2", Content: "覆盖索引可以减少回表。",
		TurnRefs: []SourceTurnRef{{Source: SourceClaudeCode, ConversationID: "conversation-2", TurnID: "claude_code:user-2"}},
	})
	if err := mixed.Validate(); err == nil || !strings.Contains(err.Error(), "different source conversation") {
		t.Fatalf("expected mixed source conversation error, got %v", err)
	}
}
