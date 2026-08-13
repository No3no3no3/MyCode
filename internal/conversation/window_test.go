package conversation

import (
	"errors"
	"fmt"
	"testing"
	"time"
)

func TestBuildConversationTurnsUsesProviderMessageIdentity(t *testing.T) {
	conversation := UnifiedConversation{
		ID:     "conversation-1",
		Source: SourceCodex,
		Title:  "Windowing",
		Messages: []ConversationMessage{
			{MessageID: "orphan", Role: RoleAssistant, Content: "outside the first complete turn"},
			{MessageID: "user-1", Role: RoleUser, Content: "question one", OccurredAt: time.Unix(100, 0).UTC()},
			{MessageID: "system-1", Role: RoleSystem, Content: "not evidence"},
			{MessageID: "assistant-1", Role: RoleAssistant, Content: "answer one"},
			{MessageID: "assistant-1b", Role: RoleAssistant, Content: "answer continuation"},
			{MessageID: "user-2", Role: RoleUser, Content: "unfinished question"},
		},
	}

	turns, err := BuildConversationTurns(conversation)
	if err != nil {
		t.Fatal(err)
	}
	if len(turns) != 1 {
		t.Fatalf("turn count = %d, want 1", len(turns))
	}
	if turns[0].ID != "codex:user-1" {
		t.Fatalf("turn ID = %q, want provider source-message key", turns[0].ID)
	}
	if turns[0].Index != 0 || !turns[0].OccurredAt().Equal(time.Unix(100, 0).UTC()) {
		t.Fatalf("turn position was not derived from the source conversation: %#v", turns[0])
	}
	if len(turns[0].Messages) != 3 {
		t.Fatalf("complete turn messages = %#v", turns[0].Messages)
	}
	for _, message := range turns[0].Messages {
		if message.Role == RoleSystem {
			t.Fatalf("system message leaked into structurer turn: %#v", turns[0])
		}
	}
}

func TestBuildDefaultConversationWindowsUsesSixTurnsWithOneOverlap(t *testing.T) {
	conversation := conversationWithTurns(16)
	windows, err := BuildDefaultConversationWindows(conversation)
	if err != nil {
		t.Fatal(err)
	}
	if len(windows) != 3 {
		t.Fatalf("window count = %d, want 3", len(windows))
	}
	for index, window := range windows {
		if err := window.Validate(); err != nil {
			t.Fatalf("windows[%d] failed validation: %v", index, err)
		}
		if len(window.Turns) != 6 {
			t.Fatalf("windows[%d] turn count = %d, want 6", index, len(window.Turns))
		}
		if window.Index != index || window.Source != SourceCodex || window.ConversationID != conversation.ID {
			t.Fatalf("unexpected window metadata: %#v", window)
		}
	}
	if windows[0].Turns[5].ID != windows[1].Turns[0].ID {
		t.Fatal("turn 6 is not retained as the first overlap turn of window 2")
	}
	if windows[1].Turns[5].ID != windows[2].Turns[0].ID {
		t.Fatal("turn 11 is not retained as the first overlap turn of window 3")
	}
}

func TestBuildConversationWindowsKeepsFinalPartialWindow(t *testing.T) {
	windows, err := BuildDefaultConversationWindows(conversationWithTurns(7))
	if err != nil {
		t.Fatal(err)
	}
	if len(windows) != 2 || len(windows[0].Turns) != 6 || len(windows[1].Turns) != 2 {
		t.Fatalf("unexpected windows: %#v", windows)
	}
}

func TestBuildConversationWindowsUsesRuneBudgetAndOverlap(t *testing.T) {
	conversation := conversationWithTurns(4)
	for index := range conversation.Messages {
		conversation.Messages[index].Content = "12345"
	}
	windows, err := BuildConversationWindowsWithRuneLimit(conversation, 6, 1, 21)
	if err != nil {
		t.Fatal(err)
	}
	if len(windows) != 3 || len(windows[0].Turns) != 2 || len(windows[1].Turns) != 2 || len(windows[2].Turns) != 2 {
		t.Fatalf("unexpected rune-bounded windows: %#v", windows)
	}
	if windows[0].Turns[1].ID != windows[1].Turns[0].ID || windows[1].Turns[1].ID != windows[2].Turns[0].ID {
		t.Fatalf("rune-bounded windows lost overlap: %#v", windows)
	}
}

func TestBuildConversationWindowsKeepsOversizedTurnWholeWithoutDuplicateOverlap(t *testing.T) {
	conversation := conversationWithTurns(3)
	conversation.Messages[1].Content = "12345678901234567890"
	windows, err := BuildConversationWindowsWithRuneLimit(conversation, 6, 1, 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(windows) != 3 {
		t.Fatalf("window count = %d, want 3: %#v", len(windows), windows)
	}
	for index, window := range windows {
		if len(window.Turns) != 1 || window.Turns[0].ID != fmt.Sprintf("codex:user-%02d", index+1) {
			t.Fatalf("windows[%d] duplicated or split a Turn: %#v", index, window)
		}
	}
}

func TestBuildConversationWindowsRejectsInvalidInput(t *testing.T) {
	conversation := conversationWithTurns(1)
	for _, values := range [][2]int{{0, 0}, {6, -1}, {6, 6}, {6, 7}} {
		if _, err := BuildConversationWindows(conversation, values[0], values[1]); err == nil {
			t.Fatalf("size=%d overlap=%d: expected error", values[0], values[1])
		}
	}
	if _, err := BuildConversationWindowsWithRuneLimit(conversation, 6, 1, -1); err == nil {
		t.Fatal("expected negative rune limit to fail")
	}

	conversation.Messages[0].MessageID = ""
	if _, err := BuildDefaultConversationWindows(conversation); err == nil {
		t.Fatal("expected missing provider message ID to fail")
	}

	if _, err := BuildConversationTurns(UnifiedConversation{
		ID:       "conversation-2",
		Source:   SourceCodex,
		Title:    "Incomplete",
		Messages: []ConversationMessage{{MessageID: "user-only", Role: RoleUser, Content: "question"}},
	}); !errors.Is(err, ErrNoCompleteTurns) {
		t.Fatalf("expected ErrNoCompleteTurns, got %v", err)
	}
}

func conversationWithTurns(count int) UnifiedConversation {
	messages := make([]ConversationMessage, 0, count*2)
	for number := 1; number <= count; number++ {
		messages = append(messages,
			ConversationMessage{MessageID: fmt.Sprintf("user-%02d", number), Role: RoleUser, Content: fmt.Sprintf("question %d", number)},
			ConversationMessage{MessageID: fmt.Sprintf("assistant-%02d", number), Role: RoleAssistant, Content: fmt.Sprintf("answer %d", number)},
		)
	}
	return UnifiedConversation{ID: "conversation-windows", Source: SourceCodex, Title: "Window test", Messages: messages}
}
