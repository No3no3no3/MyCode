package agenttools

import (
	"context"
	"testing"
	"time"

	"mycode/internal/conversation"
	"mycode/internal/tools"
)

type readerStub struct {
	query     conversation.ConversationQuery
	reads     []readInput
	page      conversation.ConversationPage
	pageInput conversation.ReadConversationPageRequest
}

type readInput struct {
	key    conversation.ConversationKey
	window conversation.TimeWindow
}

func (s *readerStub) List(_ context.Context, query conversation.ConversationQuery) ([]conversation.ConversationRef, error) {
	s.query = query
	return []conversation.ConversationRef{{
		Source: conversation.SourceCodex, ID: "thread-1", Title: "Reader", UpdatedAt: query.Window.Start, WorkspaceDir: "/workspace/mycode",
	}}, nil
}

func (s *readerStub) Read(_ context.Context, key conversation.ConversationKey, window conversation.TimeWindow) (conversation.UnifiedConversation, error) {
	s.reads = append(s.reads, readInput{key: key, window: window})
	return conversation.UnifiedConversation{
		ID: "thread-1", Source: conversation.SourceCodex, Title: "Reader",
		Messages: []conversation.ConversationMessage{
			{MessageID: "user-1", Role: conversation.RoleUser, Content: "问题"},
			{MessageID: "assistant-1", Role: conversation.RoleAssistant, Content: "回答"},
		},
	}, nil
}

func (s *readerStub) ReadPage(_ context.Context, request conversation.ReadConversationPageRequest) (conversation.ConversationPage, error) {
	s.pageInput = request
	return s.page, nil
}

type summarizerStub struct {
	focus string
}

func (s *summarizerStub) Summarize(_ context.Context, _ []conversation.UnifiedConversation, focus string) (conversation.ConversationSummary, error) {
	s.focus = focus
	return conversation.ConversationSummary{Summary: "摘要", KeyPoints: []string{}, Decisions: []string{}, NextSteps: []string{}, OpenQuestions: []string{}, Sources: []conversation.ConversationKey{}}, nil
}

func TestConversationAgentToolsListAndSummarizeByReference(t *testing.T) {
	reader := &readerStub{}
	summarizer := &summarizerStub{}
	definitions := append(ConversationReadTools(reader), ConversationSummaryTool(reader, summarizer))
	registry := tools.NewRegistry(definitions, tools.Metadata{})
	window := toolWindow()

	listed := registry.Execute(context.Background(), "list_ai_conversations", map[string]any{
		"sources": []any{"codex"}, "window": map[string]any{"start": window.Start, "end": window.End},
	}, tools.Context{})
	if !listed.OK || len(reader.query.Sources) != 1 || reader.query.Sources[0] != conversation.SourceCodex {
		t.Fatalf("unexpected list result: %#v query=%#v", listed, reader.query)
	}

	summarized := registry.Execute(context.Background(), "summarize_ai_conversations", map[string]any{
		"conversations": []any{map[string]any{"source": "codex", "id": "thread-1"}},
		"window":        map[string]any{"start": window.Start, "end": window.End},
		"focus":         "架构",
	}, tools.Context{})
	if !summarized.OK || len(reader.reads) != 1 || reader.reads[0].key.ID != "thread-1" ||
		!reader.reads[0].window.Start.Equal(window.Start) || !reader.reads[0].window.End.Equal(window.End) || summarizer.focus != "架构" {
		t.Fatalf("unexpected summary result: %#v reads=%#v", summarized, reader.reads)
	}
}

func TestReadAIConversationUsesFixedPageRequest(t *testing.T) {
	window := toolWindow()
	reader := &readerStub{page: conversation.ConversationPage{
		Conversation: conversation.ConversationKey{Source: conversation.SourceCodex, ID: "thread-1"},
		Messages:     []conversation.ConversationMessage{},
	}}
	registry := tools.NewRegistry(ConversationReadTools(reader), tools.Metadata{})
	result := registry.Execute(context.Background(), "read_ai_conversation", map[string]any{
		"conversation": map[string]any{"source": "codex", "id": "thread-1"},
		"window":       map[string]any{"start": window.Start, "end": window.End},
		"page_token":   "next-page",
	}, tools.Context{})
	if !result.OK || reader.pageInput.PageToken != "next-page" || reader.pageInput.Conversation.ID != "thread-1" {
		t.Fatalf("unexpected read result: %#v input=%#v", result, reader.pageInput)
	}
}

func toolWindow() conversation.TimeWindow {
	start := time.Date(2026, time.August, 16, 0, 0, 0, 0, time.FixedZone("CST", 8*60*60))
	return conversation.TimeWindow{Start: start, End: start.Add(24 * time.Hour)}
}
