package conversation

import (
	"errors"
	"testing"
	"time"
)

func TestTimeWindowIsHalfOpen(t *testing.T) {
	start := time.Date(2026, time.August, 3, 0, 0, 0, 0, time.FixedZone("CST", 8*60*60))
	window := TimeWindow{Start: start, End: start.Add(24 * time.Hour)}
	if err := window.Validate(); err != nil {
		t.Fatal(err)
	}
	if !window.Contains(start) {
		t.Fatal("expected window to contain its start")
	}
	if window.Contains(window.End) {
		t.Fatal("expected window to exclude its end")
	}
	if window.Overlaps(start.Add(-time.Minute), start) {
		t.Fatal("expected interval ending at the start not to overlap")
	}
	if window.Overlaps(window.End, window.End.Add(time.Minute)) {
		t.Fatal("expected interval starting at the end not to overlap")
	}
	if window.Overlaps(start.Add(time.Minute), start) {
		t.Fatal("expected an invalid reverse interval not to overlap")
	}
}

func TestConversationScopeValidate(t *testing.T) {
	start := time.Date(2026, time.August, 3, 0, 0, 0, 0, time.UTC)
	valid := ConversationScope{Window: TimeWindow{Start: start, End: start.Add(time.Hour)}, ProjectDir: "/workspace/project"}
	if err := valid.Validate(); err != nil {
		t.Fatal(err)
	}

	invalid := []ConversationScope{
		{},
		{Window: TimeWindow{Start: start, End: start}},
		{Window: valid.Window, ProjectDir: "relative/project"},
		{Window: valid.Window, ProjectDir: " "},
	}
	for index, scope := range invalid {
		if err := scope.Validate(); err == nil {
			t.Fatalf("case %d: expected validation error", index)
		}
	}
}

func TestConversationRefValidate(t *testing.T) {
	now := time.Date(2026, time.August, 3, 10, 0, 0, 0, time.UTC)
	valid := ConversationRef{Source: SourceClaudeCode, ID: "session-1", Title: "Reader design", UpdatedAt: now}
	if err := valid.Validate(); err != nil {
		t.Fatal(err)
	}

	invalid := []ConversationRef{
		{Source: "unknown", ID: "session-1", Title: "Reader design", UpdatedAt: now},
		{Source: SourceCodex, Title: "Reader design", UpdatedAt: now},
		{Source: SourceCodex, ID: "thread-1", UpdatedAt: now},
		{Source: SourceCodex, ID: "thread-1", Title: "Reader design"},
	}
	for index, ref := range invalid {
		if err := ref.Validate(); err == nil {
			t.Fatalf("case %d: expected validation error", index)
		}
	}
}

func TestErrNoMessagesInWindowCanBeMatched(t *testing.T) {
	if !errors.Is(ErrNoMessagesInWindow, ErrNoMessagesInWindow) {
		t.Fatal("expected sentinel error to match itself")
	}
}
