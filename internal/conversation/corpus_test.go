package conversation

import (
	"strings"
	"testing"
	"time"
)

func TestBatchCorpusRestoresTurnsAndKeepsConversationsSeparate(t *testing.T) {
	corpus := NewBatchCorpus()
	codex := testCorpusConversation(SourceCodex, "conversation-codex", "codex")
	claude := testCorpusConversation(SourceClaudeCode, "conversation-claude", "claude")
	codexTurns, err := corpus.AddConversation(codex)
	if err != nil {
		t.Fatal(err)
	}
	claudeTurns, err := corpus.AddConversation(claude)
	if err != nil {
		t.Fatal(err)
	}

	refs := []SourceTurnRef{
		{Source: SourceClaudeCode, ConversationID: claude.ID, TurnID: claudeTurns[1].ID},
		{Source: SourceCodex, ConversationID: codex.ID, TurnID: codexTurns[1].ID},
		{Source: SourceCodex, ConversationID: codex.ID, TurnID: codexTurns[0].ID},
		{Source: SourceCodex, ConversationID: codex.ID, TurnID: codexTurns[1].ID},
	}
	excerpts, err := corpus.Excerpts(refs)
	if err != nil {
		t.Fatal(err)
	}
	if len(excerpts) != 2 {
		t.Fatalf("excerpts = %#v", excerpts)
	}
	if excerpts[0].Source != SourceCodex || len(excerpts[0].Turns) != 2 || excerpts[0].Turns[0].ID != codexTurns[0].ID {
		t.Fatalf("Codex turns were not restored in source order: %#v", excerpts[0])
	}
	if excerpts[1].Source != SourceClaudeCode || len(excerpts[1].Turns) != 1 {
		t.Fatalf("Claude conversation was not kept separate: %#v", excerpts[1])
	}
	position, err := corpus.Position(refs[1])
	if err != nil {
		t.Fatal(err)
	}
	if position.TurnIndex != codexTurns[1].Index || position.BatchOrder != 1 {
		t.Fatalf("unexpected source turn position: %#v", position)
	}
}

func TestBatchCorpusOrdersConversationBundlesFromOldToNew(t *testing.T) {
	corpus := NewBatchCorpus()
	newer := testCorpusConversation(SourceCodex, "conversation-new", "new")
	older := testCorpusConversation(SourceClaudeCode, "conversation-old", "old")
	newer.Messages[0].OccurredAt = time.Date(2026, 8, 9, 15, 0, 0, 0, time.UTC)
	newer.Messages[2].OccurredAt = time.Date(2026, 8, 9, 16, 0, 0, 0, time.UTC)
	older.Messages[0].OccurredAt = time.Date(2026, 8, 9, 9, 0, 0, 0, time.UTC)
	older.Messages[2].OccurredAt = time.Date(2026, 8, 9, 10, 0, 0, 0, time.UTC)
	newTurns, err := corpus.AddConversation(newer)
	if err != nil {
		t.Fatal(err)
	}
	oldTurns, err := corpus.AddConversation(older)
	if err != nil {
		t.Fatal(err)
	}
	refs := []SourceTurnRef{
		{Source: newer.Source, ConversationID: newer.ID, TurnID: newTurns[1].ID},
		{Source: older.Source, ConversationID: older.ID, TurnID: oldTurns[1].ID},
	}
	excerpts, err := corpus.Excerpts(refs)
	if err != nil {
		t.Fatal(err)
	}
	if len(excerpts) != 2 || excerpts[0].ConversationID != older.ID || excerpts[1].ConversationID != newer.ID {
		t.Fatalf("conversation bundles are not ordered old to new: %#v", excerpts)
	}
}

func TestBatchCorpusAcceptsOverlapAndRejectsUnknownOrConflictingTurn(t *testing.T) {
	corpus := NewBatchCorpus()
	conversation := testCorpusConversation(SourceCodex, "conversation-1", "codex")
	turns, err := corpus.AddConversation(conversation)
	if err != nil {
		t.Fatal(err)
	}
	if err := corpus.AddTurns(conversation.Source, conversation.ID, turns[1:]); err != nil {
		t.Fatalf("overlap registration should be idempotent: %v", err)
	}

	conflict := cloneConversationTurn(turns[0])
	conflict.Messages[1].Content = "different"
	if err := corpus.AddTurns(conversation.Source, conversation.ID, []ConversationTurn{conflict}); err == nil || !strings.Contains(err.Error(), "conflicts") {
		t.Fatalf("expected identity conflict, got %v", err)
	}
	_, err = corpus.Resolve([]SourceTurnRef{{Source: SourceCodex, ConversationID: conversation.ID, TurnID: "missing"}})
	if err == nil || !strings.Contains(err.Error(), "not present") {
		t.Fatalf("expected unknown ref error, got %v", err)
	}
	if _, err := corpus.Position(SourceTurnRef{Source: SourceCodex, ConversationID: conversation.ID, TurnID: "missing"}); err == nil {
		t.Fatal("expected an unknown position lookup to fail")
	}
}

func testCorpusConversation(source ConversationSource, id, prefix string) UnifiedConversation {
	return UnifiedConversation{
		ID: id, Source: source, Title: "Corpus",
		Messages: []ConversationMessage{
			{MessageID: prefix + "-user-1", Role: RoleUser, Content: "question 1"},
			{MessageID: prefix + "-assistant-1", Role: RoleAssistant, Content: "answer 1"},
			{MessageID: prefix + "-user-2", Role: RoleUser, Content: "question 2"},
			{MessageID: prefix + "-assistant-2", Role: RoleAssistant, Content: "answer 2"},
		},
	}
}
