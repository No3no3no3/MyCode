package codex

import (
	"context"
	"errors"
	"reflect"
	"strings"
	"testing"
	"time"

	conversation "mycode/internal/conversation"
)

type fakeClient struct {
	list func(context.Context, ListThreadsRequest) (ThreadPage, error)
	read func(context.Context, string, bool) (Thread, error)
}

func (f *fakeClient) ListThreads(ctx context.Context, request ListThreadsRequest) (ThreadPage, error) {
	if f.list == nil {
		return ThreadPage{}, errors.New("unexpected ListThreads call")
	}
	return f.list(ctx, request)
}

func (f *fakeClient) ReadThread(ctx context.Context, id string, includeTurns bool) (Thread, error) {
	if f.read == nil {
		return Thread{}, errors.New("unexpected ReadThread call")
	}
	return f.read(ctx, id, includeTurns)
}

func TestProviderListPaginatesActiveAndArchivedThreads(t *testing.T) {
	scope := testScope(1_000, 2_000)
	scope.ProjectDir = "/workspace/mycode"
	var calls []ListThreadsRequest
	client := &fakeClient{list: func(_ context.Context, request ListThreadsRequest) (ThreadPage, error) {
		calls = append(calls, request)
		switch {
		case !request.Archived && request.Cursor == "":
			return ThreadPage{
				Threads: []Thread{
					{ID: "active-new", Preview: "Today work", CreatedAt: 100, UpdatedAt: 1_800},
					{ID: "subagent", Preview: "Internal worker", ParentThreadID: "active-new", CreatedAt: 200, UpdatedAt: 1_700},
				},
				NextCursor: "active-page-2",
			}, nil
		case !request.Archived && request.Cursor == "active-page-2":
			return ThreadPage{
				Threads: []Thread{
					{ID: "active-continued", Name: "Named task", CreatedAt: 50, UpdatedAt: 1_500},
					{ID: "at-window-start", Preview: "Boundary task", CreatedAt: 50, UpdatedAt: 1_000},
					{ID: "too-old", Preview: "Yesterday", CreatedAt: 50, UpdatedAt: 999},
				},
				NextCursor: "must-not-be-read",
			}, nil
		case request.Archived && request.Cursor == "":
			return ThreadPage{
				Threads:    []Thread{{ID: "archived", CreatedAt: 80, UpdatedAt: 1_700}},
				NextCursor: "archive-page-2",
			}, nil
		case request.Archived && request.Cursor == "archive-page-2":
			return ThreadPage{Threads: []Thread{{ID: "archived-old", Preview: "Old", CreatedAt: 60, UpdatedAt: 900}}}, nil
		default:
			t.Fatalf("unexpected list request: %#v", request)
			return ThreadPage{}, nil
		}
	}}

	refs, err := NewProvider(client).List(context.Background(), scope)
	if err != nil {
		t.Fatal(err)
	}
	if got, want := refIDs(refs), []string{"active-new", "archived", "active-continued", "at-window-start"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("reference ids = %#v, want %#v", got, want)
	}
	if refs[0].Title != "Today work" || refs[1].Title != "archived" || refs[2].Title != "Named task" || refs[3].Title != "Boundary task" {
		t.Fatalf("unexpected title fallbacks: %#v", refs)
	}
	if len(calls) != 4 {
		t.Fatalf("list calls = %d, want 4", len(calls))
	}
	for _, call := range calls {
		if call.ProjectDir != scope.ProjectDir || call.Limit != listPageSize {
			t.Fatalf("scope was not forwarded: %#v", call)
		}
	}
}

func TestProviderListRejectsRepeatedCursor(t *testing.T) {
	client := &fakeClient{list: func(_ context.Context, request ListThreadsRequest) (ThreadPage, error) {
		return ThreadPage{NextCursor: "same"}, nil
	}}
	_, err := NewProvider(client).List(context.Background(), testScope(1_000, 2_000))
	if err == nil || !strings.Contains(err.Error(), "repeated pagination cursor") {
		t.Fatalf("expected repeated cursor error, got %v", err)
	}
}

func TestProviderReadKeepsOnlySupportedMessagesFromCompletedOverlappingTurns(t *testing.T) {
	client := &fakeClient{read: func(_ context.Context, id string, includeTurns bool) (Thread, error) {
		if id != "old-thread" || !includeTurns {
			t.Fatalf("ReadThread(%q, %t)", id, includeTurns)
		}
		return Thread{ID: id, CreatedAt: 100, UpdatedAt: 1_500, Turns: []Turn{
			{
				Status:      "completed",
				StartedAt:   int64Pointer(900),
				CompletedAt: int64Pointer(1_100),
				Items: []ThreadItem{
					{ID: "user-1", Type: "userMessage", Content: []UserInput{{Type: "text", Text: " First question "}, {Type: "image"}, {Type: "text", Text: "second paragraph"}}},
					{Type: "agentMessage", Phase: "commentary", Text: "progress update"},
					{Type: "reasoning", Text: "private reasoning"},
					{Type: "commandExecution", Text: "tool output"},
					{ID: "assistant-1", Type: "agentMessage", Phase: "final_answer", Text: " Final answer "},
					{ID: "assistant-legacy-1", Type: "agentMessage", Text: "Legacy final answer"},
				},
			},
			{Status: "inProgress", StartedAt: int64Pointer(1_200), Items: []ThreadItem{{Type: "userMessage", Content: []UserInput{{Type: "text", Text: "unfinished"}}}}},
			{Status: "failed", StartedAt: int64Pointer(1_300), CompletedAt: int64Pointer(1_400), Items: []ThreadItem{{Type: "agentMessage", Text: "failed"}}},
			{Status: "completed", StartedAt: int64Pointer(800), CompletedAt: int64Pointer(999), Items: []ThreadItem{{Type: "agentMessage", Text: "before window"}}},
			{Status: "completed", StartedAt: nil, CompletedAt: int64Pointer(1_500), Items: []ThreadItem{{Type: "agentMessage", Text: "unknown start"}}},
		}}, nil
	}}
	ref := conversation.ConversationRef{
		Source:    conversation.SourceCodex,
		ID:        "old-thread",
		Title:     "Long-lived task",
		CreatedAt: time.Unix(100, 0),
		UpdatedAt: time.Unix(1_500, 0),
	}

	normalized, err := NewProvider(client).Read(context.Background(), ref, testScope(1_000, 2_000))
	if err != nil {
		t.Fatal(err)
	}
	want := []conversation.ConversationMessage{
		{MessageID: "old-thread/user-1", Role: conversation.RoleUser, Content: "First question\n\nsecond paragraph", OccurredAt: time.Unix(900, 0).UTC()},
		{MessageID: "old-thread/assistant-1", Role: conversation.RoleAssistant, Content: "Final answer", OccurredAt: time.Unix(1_100, 0).UTC()},
		{MessageID: "old-thread/assistant-legacy-1", Role: conversation.RoleAssistant, Content: "Legacy final answer", OccurredAt: time.Unix(1_100, 0).UTC()},
	}
	if !reflect.DeepEqual(normalized.Messages, want) {
		t.Fatalf("messages = %#v, want %#v", normalized.Messages, want)
	}
	if normalized.ID != ref.ID || normalized.Title != ref.Title || normalized.Source != conversation.SourceCodex {
		t.Fatalf("unexpected normalized conversation: %#v", normalized)
	}
}

func TestProviderReadReturnsNoMessagesSentinel(t *testing.T) {
	client := &fakeClient{read: func(context.Context, string, bool) (Thread, error) {
		return Thread{Turns: []Turn{{
			Status:      "completed",
			StartedAt:   int64Pointer(1_100),
			CompletedAt: int64Pointer(1_200),
			Items:       []ThreadItem{{Type: "agentMessage", Phase: "commentary", Text: "working"}},
		}}}, nil
	}}
	_, err := NewProvider(client).Read(context.Background(), validRef(), testScope(1_000, 2_000))
	if !errors.Is(err, conversation.ErrNoMessagesInWindow) {
		t.Fatalf("expected ErrNoMessagesInWindow, got %v", err)
	}
}

func TestProviderReadRequiresAppServerMessageID(t *testing.T) {
	client := &fakeClient{read: func(context.Context, string, bool) (Thread, error) {
		return Thread{Turns: []Turn{{
			Status:      "completed",
			StartedAt:   int64Pointer(1_100),
			CompletedAt: int64Pointer(1_200),
			Items: []ThreadItem{{
				Type:    "userMessage",
				Content: []UserInput{{Type: "text", Text: "question"}},
			}},
		}}}, nil
	}}
	_, err := NewProvider(client).Read(context.Background(), validRef(), testScope(1_000, 2_000))
	if err == nil || !strings.Contains(err.Error(), "without an App Server item id") {
		t.Fatalf("expected missing provider message ID error, got %v", err)
	}
}

func TestProviderValidatesBeforeCallingClient(t *testing.T) {
	client := &fakeClient{}
	provider := NewProvider(client)
	invalidScope := conversation.ConversationScope{}
	if _, err := provider.List(context.Background(), invalidScope); err == nil {
		t.Fatal("expected invalid List scope to fail")
	}
	if _, err := provider.Read(context.Background(), validRef(), invalidScope); err == nil {
		t.Fatal("expected invalid Read scope to fail")
	}

	invalidRef := validRef()
	invalidRef.ID = " "
	if _, err := provider.Read(context.Background(), invalidRef, testScope(1_000, 2_000)); err == nil {
		t.Fatal("expected invalid reference to fail")
	}

	wrongSource := validRef()
	wrongSource.Source = conversation.SourceClaudeCode
	if _, err := provider.Read(context.Background(), wrongSource, testScope(1_000, 2_000)); err == nil || !strings.Contains(err.Error(), "cannot read source") {
		t.Fatalf("expected source mismatch error, got %v", err)
	}
}

func testScope(start, end int64) conversation.ConversationScope {
	return conversation.ConversationScope{Window: conversation.TimeWindow{
		Start: time.Unix(start, 0).UTC(),
		End:   time.Unix(end, 0).UTC(),
	}}
}

func validRef() conversation.ConversationRef {
	return conversation.ConversationRef{
		Source:    conversation.SourceCodex,
		ID:        "thread-1",
		Title:     "Reader design",
		UpdatedAt: time.Unix(1_500, 0).UTC(),
	}
}

func int64Pointer(value int64) *int64 {
	return &value
}

func refIDs(refs []conversation.ConversationRef) []string {
	ids := make([]string, 0, len(refs))
	for _, ref := range refs {
		ids = append(ids, ref.ID)
	}
	return ids
}
