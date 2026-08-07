package processing

import (
	"strings"
	"testing"
	"time"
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

func TestUnitFragmentAndFragmentStoreRecordValidate(t *testing.T) {
	fragment := UnitFragment{
		FragmentID:  "fragment-1",
		Destination: Destination{Type: DestinationTopic, Name: "MySQL"},
		UnitTitle:   "索引",
		Summary:     "讨论联合索引和覆盖索引。",
		Knowledge:   []string{"联合索引遵循最左前缀规则。"},
		Evidence: []EvidenceRef{{
			Message: SourceMessageRef{Source: SourceCodex, ConversationID: "conversation-1", MessageID: "message-1"},
			Quote:   "联合索引遵循最左前缀规则",
		}},
	}
	if err := (FragmentStoreRecord{ProcessingKey: "codex:conversation-1:batch-1", Fragment: fragment}).Validate(); err != nil {
		t.Fatal(err)
	}

	mixed := fragment
	mixed.Evidence = append([]EvidenceRef(nil), fragment.Evidence...)
	mixed.Evidence = append(mixed.Evidence, EvidenceRef{
		Message: SourceMessageRef{Source: SourceClaudeCode, ConversationID: "conversation-2", MessageID: "message-2"},
		Quote:   "覆盖索引可以减少回表",
	})
	if err := mixed.Validate(); err == nil || !strings.Contains(err.Error(), "different source conversation") {
		t.Fatalf("expected mixed source conversation error, got %v", err)
	}
}

func TestEvidenceNoteIndexEntryUsesComputedContentHash(t *testing.T) {
	content := []byte("# 索引\n\n## 摘要\n")
	entry := EvidenceNoteIndexEntry{
		NoteID:      "eu-mysql-index",
		FilePath:    "topics/MySQL/索引.md",
		Destination: Destination{Type: DestinationTopic, Name: "MySQL"},
		UnitTitle:   "索引",
		ContentHash: ComputeNoteContentHash(content),
	}
	if err := entry.Validate(); err != nil {
		t.Fatal(err)
	}
	if entry.ContentHash != ComputeNoteContentHash(content) {
		t.Fatal("same note content did not produce a stable hash")
	}

	invalidPaths := []string{"/absolute.md", "../escape.md", "topics/../escape.md", `topics\escape.md`, "topics/no-extension"}
	for _, filePath := range invalidPaths {
		invalid := entry
		invalid.FilePath = filePath
		if err := invalid.Validate(); err == nil {
			t.Fatalf("path %q: expected validation error", filePath)
		}
	}
}

func TestProcessingVersionsValidate(t *testing.T) {
	versions := ProcessingVersions{
		Structurer:  "conversation-structurer-v1",
		Grouper:     "unit-grouper-v1",
		Updater:     "evidence-note-updater-v1",
		Synthesizer: "record-synthesizer-v1",
	}
	if err := versions.Validate(); err != nil {
		t.Fatal(err)
	}
	versions.Updater = ""
	if err := versions.Validate(); err == nil || !strings.Contains(err.Error(), "updater") {
		t.Fatalf("expected missing updater version error, got %v", err)
	}

	receipt := ProcessingReceipt{
		ProcessingKey: "codex:conversation-1:batch-1",
		Status:        ProcessingCompleted,
		Versions: ProcessingVersions{
			Structurer:  "conversation-structurer-v1",
			Grouper:     "unit-grouper-v1",
			Updater:     "evidence-note-updater-v1",
			Synthesizer: "record-synthesizer-v1",
		},
		ProcessedAt: time.Date(2026, time.August, 6, 12, 0, 0, 0, time.UTC),
	}
	if err := receipt.Validate(); err != nil {
		t.Fatalf("receipt with pipeline versions failed validation: %v", err)
	}
	receipt.Versions.Synthesizer = ""
	if err := receipt.Validate(); err == nil || !strings.Contains(err.Error(), "versions:") {
		t.Fatalf("expected partial receipt versions to fail, got %v", err)
	}
}
