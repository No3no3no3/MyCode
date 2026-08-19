package conversation

import (
	"context"
	"testing"

	"mycode/internal/core/message"
)

type summaryGenerator struct {
	requests []message.StructuredRequest
}

func (g *summaryGenerator) GenerateStructured(_ context.Context, request message.StructuredRequest) (message.StructuredResponse, error) {
	g.requests = append(g.requests, request)
	return message.StructuredResponse{Status: message.StructuredOutputCompleted, JSON: []byte(`{
		"summary":"汇总结果","key_points":["重点"]
	}`)}, nil
}

func TestConversationSummarizerUsesWindowsAndReturnsTrustedSources(t *testing.T) {
	generator := &summaryGenerator{}
	summarizer, err := NewConversationSummarizer(generator)
	if err != nil {
		t.Fatal(err)
	}
	conversation := UnifiedConversation{
		ID: "thread-1", Source: SourceCodex, Title: "Reader",
		Messages: []ConversationMessage{
			{MessageID: "user-1", Role: RoleUser, Content: "怎么设计？"},
			{MessageID: "assistant-1", Role: RoleAssistant, Content: "使用轻量列表。"},
		},
	}
	result, err := summarizer.Summarize(context.Background(), []UnifiedConversation{conversation}, "架构")
	if err != nil {
		t.Fatal(err)
	}
	if len(generator.requests) != 1 || result.Summary != "汇总结果" || len(result.Sources) != 1 || result.Sources[0].ID != conversation.ID {
		t.Fatalf("unexpected summary: %#v requests=%d", result, len(generator.requests))
	}
	properties := generator.requests[0].Schema.Schema["properties"].(map[string]any)
	for _, forbidden := range []string{"decisions", "next_steps", "open_questions"} {
		if _, exists := properties[forbidden]; exists {
			t.Fatalf("ordinary summary schema contains strong semantic field %q", forbidden)
		}
	}
}
