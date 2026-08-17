package claudecode

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"mycode/internal/conversation"
)

type fakeSessionClient struct {
	sessions []Session
	messages []SessionMessage
	requests []SessionMessagesRequest
}

func (f *fakeSessionClient) ListSessions(context.Context) ([]Session, error) {
	return f.sessions, nil
}

func (f *fakeSessionClient) GetSessionMessages(_ context.Context, _ string, request SessionMessagesRequest) ([]SessionMessage, error) {
	f.requests = append(f.requests, request)
	return f.messages, nil
}

type fakeTranscriptIndex map[string]TranscriptEntry

func (f fakeTranscriptIndex) Load(context.Context, string) (map[string]TranscriptEntry, error) {
	return f, nil
}

type failingTranscriptIndex struct{}

func (failingTranscriptIndex) Load(context.Context, string) (map[string]TranscriptEntry, error) {
	return nil, errors.New("must not load transcript")
}

func TestProviderListsLongLivedSessionModifiedAfterWindowStart(t *testing.T) {
	window := testWindow()
	client := &fakeSessionClient{sessions: []Session{
		{ID: "active", Summary: "Daily work", CWD: "/workspace/project", CreatedAt: window.Start.Add(-30 * 24 * time.Hour), LastModified: window.Start.Add(time.Hour)},
		// A past-window query must keep sessions modified after the window end:
		// their transcript can still contain messages inside the requested day.
		{ID: "modified-later", Summary: "Continued later", CreatedAt: window.Start.Add(-time.Hour), LastModified: window.End.Add(time.Hour)},
		{ID: "old", Summary: "Old work", LastModified: window.Start.Add(-time.Nanosecond)},
	}}
	provider := NewProvider(client, fakeTranscriptIndex{})
	scope := conversation.ConversationScope{Window: window}

	refs, err := provider.List(context.Background(), scope)
	if err != nil {
		t.Fatal(err)
	}
	if len(refs) != 2 || refs[0].ID != "modified-later" || refs[1].ID != "active" {
		t.Fatalf("unexpected refs: %#v", refs)
	}
	if refs[1].Title != "Daily work" {
		t.Fatalf("unexpected title: %q", refs[1].Title)
	}
	if refs[1].WorkspaceDir != "/workspace/project" {
		t.Fatalf("Claude cwd was not preserved: %#v", refs[1])
	}
}

func TestProviderReadFiltersByTimestampAndMessageKind(t *testing.T) {
	window := testWindow()
	client := &fakeSessionClient{messages: []SessionMessage{
		message("before", "user", "before start"),
		message("start", "user", "at start"),
		message("thinking", "assistant", ""),
		message("tool", "user", "tool output"),
		message("sidechain", "assistant", "side work"),
		message("indexed-subagent", "assistant", "indexed subagent work"),
		messageWithParent("subagent", "assistant", "subagent work", "tool-1"),
		message("answer", "assistant", "answer"),
		message("end", "user", "at end"),
	}}
	index := fakeTranscriptIndex{
		"before":           {Timestamp: window.Start.Add(-time.Nanosecond)},
		"start":            {Timestamp: window.Start},
		"thinking":         {Timestamp: window.Start.Add(time.Minute)},
		"tool":             {Timestamp: window.Start.Add(2 * time.Minute), HasToolResult: true},
		"sidechain":        {Timestamp: window.Start.Add(3 * time.Minute), IsSidechain: true},
		"indexed-subagent": {Timestamp: window.Start.Add(4 * time.Minute), ParentToolUseID: "tool-1"},
		"subagent":         {Timestamp: window.Start.Add(5 * time.Minute)},
		"answer":           {Timestamp: window.End.Add(-time.Nanosecond)},
		"end":              {Timestamp: window.End},
	}
	provider := NewProvider(client, index)
	ref := conversation.ConversationRef{Source: conversation.SourceClaudeCode, ID: "session-1", Title: "Session", UpdatedAt: window.Start.Add(time.Hour)}
	scope := conversation.ConversationScope{Window: window}

	conversation, err := provider.Read(context.Background(), ref, scope)
	if err != nil {
		t.Fatal(err)
	}
	if len(conversation.Messages) != 2 {
		t.Fatalf("unexpected messages: %#v", conversation.Messages)
	}
	if conversation.Messages[0].MessageID != "start" || conversation.Messages[0].Content != "at start" ||
		conversation.Messages[1].MessageID != "answer" || conversation.Messages[1].Content != "answer" {
		t.Fatalf("unexpected messages: %#v", conversation.Messages)
	}
	if !conversation.Messages[0].OccurredAt.Equal(window.Start) || !conversation.Messages[1].OccurredAt.Equal(window.End.Add(-time.Nanosecond)) {
		t.Fatalf("source message times were not preserved: %#v", conversation.Messages)
	}
}

func TestProviderReadReportsMissingTranscriptUUID(t *testing.T) {
	window := testWindow()
	client := &fakeSessionClient{messages: []SessionMessage{message("missing", "user", "hello")}}
	provider := NewProvider(client, fakeTranscriptIndex{})
	ref := conversation.ConversationRef{Source: conversation.SourceClaudeCode, ID: "session-1", Title: "Session", UpdatedAt: window.Start}

	_, err := provider.Read(context.Background(), ref, conversation.ConversationScope{Window: window})
	if err == nil || !strings.Contains(err.Error(), "has no transcript timestamp") {
		t.Fatalf("expected timestamp compatibility error, got %v", err)
	}
}

func TestProviderReadReturnsNoMessagesSentinel(t *testing.T) {
	window := testWindow()
	client := &fakeSessionClient{messages: []SessionMessage{message("old", "user", "hello")}}
	provider := NewProvider(client, fakeTranscriptIndex{"old": {Timestamp: window.Start.Add(-time.Hour)}})
	ref := conversation.ConversationRef{Source: conversation.SourceClaudeCode, ID: "session-1", Title: "Session", UpdatedAt: window.Start}

	_, err := provider.Read(context.Background(), ref, conversation.ConversationScope{Window: window})
	if !errors.Is(err, conversation.ErrNoMessagesInWindow) {
		t.Fatalf("expected ErrNoMessagesInWindow, got %v", err)
	}
}

func TestProviderReadEmptySDKResultReturnsSentinelWithoutTranscriptLookup(t *testing.T) {
	window := testWindow()
	provider := NewProvider(&fakeSessionClient{}, failingTranscriptIndex{})
	ref := conversation.ConversationRef{Source: conversation.SourceClaudeCode, ID: "session-1", Title: "Session", UpdatedAt: window.Start}

	_, err := provider.Read(context.Background(), ref, conversation.ConversationScope{Window: window})
	if !errors.Is(err, conversation.ErrNoMessagesInWindow) {
		t.Fatalf("expected ErrNoMessagesInWindow, got %v", err)
	}
}

func TestProviderReadPagePassesLimitAndOffsetToSDK(t *testing.T) {
	window := testWindow()
	messages := make([]SessionMessage, 100)
	index := make(fakeTranscriptIndex, len(messages))
	for position := range messages {
		id := fmt.Sprintf("message-%d", position)
		messages[position] = message(id, "user", "content")
		index[id] = TranscriptEntry{Timestamp: window.Start.Add(time.Duration(position) * time.Second)}
	}
	client := &fakeSessionClient{messages: messages}
	provider := NewProvider(client, index)
	ref := conversation.ConversationRef{Source: conversation.SourceClaudeCode, ID: "session-1", Title: "Session", UpdatedAt: window.Start}

	page, err := provider.ReadPage(context.Background(), ref, conversation.ConversationScope{Window: window}, conversation.ProviderPageRequest{
		PageToken: "200",
		Limit:     100,
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(client.requests) != 1 || client.requests[0].Limit != 100 || client.requests[0].Offset != 200 {
		t.Fatalf("unexpected SDK request: %#v", client.requests)
	}
	if len(page.Messages) != 100 || page.NextPageToken != "300" {
		t.Fatalf("unexpected page: messages=%d next=%q", len(page.Messages), page.NextPageToken)
	}
}

func TestProviderRejectsOtherSource(t *testing.T) {
	window := testWindow()
	provider := NewProvider(&fakeSessionClient{}, fakeTranscriptIndex{})
	ref := conversation.ConversationRef{Source: conversation.SourceCodex, ID: "session-1", Title: "Session", UpdatedAt: window.Start}
	_, err := provider.Read(context.Background(), ref, conversation.ConversationScope{Window: window})
	if err == nil || !strings.Contains(err.Error(), "cannot read source") {
		t.Fatalf("expected source error, got %v", err)
	}
}

func TestSessionTitleFallbackOrder(t *testing.T) {
	cases := []struct {
		session Session
		want    string
	}{
		{Session{ID: "id", CustomTitle: " Custom ", Summary: "summary"}, "Custom"},
		{Session{ID: "id", Summary: "summary", FirstPrompt: "prompt"}, "summary"},
		{Session{ID: "id", FirstPrompt: "prompt"}, "prompt"},
		{Session{ID: "id"}, "id"},
	}
	for _, test := range cases {
		if got := sessionTitle(test.session); got != test.want {
			t.Fatalf("sessionTitle(%#v) = %q, want %q", test.session, got, test.want)
		}
	}
}

func message(uuid, kind, text string) SessionMessage {
	blocks := []ContentBlock{{Type: "thinking", Text: "hidden"}}
	if text != "" {
		blocks = append(blocks, ContentBlock{Type: "text", Text: text})
	}
	return SessionMessage{Type: kind, UUID: uuid, Message: MessageBody{Role: kind, Content: blocks}}
}

func messageWithParent(uuid, kind, text, parent string) SessionMessage {
	value := message(uuid, kind, text)
	value.ParentToolUseID = parent
	return value
}

func testWindow() conversation.TimeWindow {
	start := time.Date(2026, time.August, 3, 0, 0, 0, 0, time.FixedZone("CST", 8*60*60))
	return conversation.TimeWindow{Start: start, End: start.Add(24 * time.Hour)}
}
