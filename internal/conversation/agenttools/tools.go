package agenttools

import (
	"context"
	"encoding/json"

	"mycode/internal/conversation"
	"mycode/internal/tools"
)

type ConversationReader interface {
	List(context.Context, conversation.ConversationQuery) ([]conversation.ConversationRef, error)
	Read(context.Context, conversation.ConversationKey, conversation.TimeWindow) (conversation.UnifiedConversation, error)
	ReadPage(context.Context, conversation.ReadConversationPageRequest) (conversation.ConversationPage, error)
}

func ConversationReadTools(reader ConversationReader) []tools.Definition {
	return []tools.Definition{newListAIConversationsTool(reader), newReadAIConversationTool(reader)}
}

func ConversationSummaryTool(reader ConversationReader, summarizer conversation.ConversationSummarizer) tools.Definition {
	return tools.Definition{
		Name:        "summarize_ai_conversations",
		Description: "Compress selected AI conversations into an ordinary summary and key points. This tool does not classify project decisions, tasks, progress, or open questions and does not create a knowledge proposal or modify the knowledge base. Use focus to emphasize an aspect while preserving the source's uncertainty. Select conversation source and id values from list_ai_conversations first.",
		InputSchema: strictObjectSchema(map[string]any{
			"conversations": map[string]any{"type": "array", "minItems": 1, "items": conversationKeySchema()},
			"window":        timeWindowSchema(),
			"focus":         map[string]any{"type": "string", "maxLength": 2000},
		}, []string{"conversations", "window"}),
		Run: func(ctx context.Context, raw json.RawMessage, _ tools.Context) tools.Result {
			if reader == nil || summarizer == nil {
				return tools.Error("conversation reader and summarizer are required")
			}
			var input struct {
				Conversations []conversation.ConversationKey `json:"conversations"`
				Window        conversation.TimeWindow        `json:"window"`
				Focus         string                         `json:"focus"`
			}
			if err := json.Unmarshal(raw, &input); err != nil {
				return tools.Error(err.Error())
			}
			items, err := conversation.LoadSelection(ctx, reader, conversation.ConversationSelection{Conversations: input.Conversations, Window: input.Window})
			if err != nil {
				return tools.Error(err.Error())
			}
			summary, err := summarizer.Summarize(ctx, items, input.Focus)
			if err != nil {
				return tools.Error(err.Error())
			}
			return marshalResult(summary)
		},
	}
}

func newListAIConversationsTool(reader ConversationReader) tools.Definition {
	return tools.Definition{
		Name:        "list_ai_conversations",
		Description: "List lightweight Codex or Claude Code conversation candidates in an explicit time window. Returns source, id, title, updated_at, and workspace_dir when available, but never message bodies. Do not infer a project solely from an ambiguous title or directory; ask the user when candidate selection is uncertain.",
		InputSchema: strictObjectSchema(map[string]any{
			"sources": map[string]any{
				"type": "array", "minItems": 1,
				"items": map[string]any{"type": "string", "enum": []any{"codex", "claude_code"}},
			},
			"window": timeWindowSchema(),
		}, []string{"sources", "window"}),
		Run: func(ctx context.Context, raw json.RawMessage, _ tools.Context) tools.Result {
			if reader == nil {
				return tools.Error("conversation reader is required")
			}
			var input conversation.ConversationQuery
			if err := json.Unmarshal(raw, &input); err != nil {
				return tools.Error(err.Error())
			}
			refs, err := reader.List(ctx, input)
			if err != nil {
				return tools.Error(err.Error())
			}
			return marshalResult(refs)
		},
	}
}

func newReadAIConversationTool(reader ConversationReader) tools.Definition {
	return tools.Definition{
		Name:        "read_ai_conversation",
		Description: "Read one selected AI conversation as raw messages for inspection or quotation. Returns at most 100 messages and a next_page_token when more remain. Pass that token back unchanged to continue. Do not use this tool as the main path for knowledge planning or multi-conversation summaries.",
		InputSchema: strictObjectSchema(map[string]any{
			"conversation": conversationKeySchema(),
			"window":       timeWindowSchema(),
			"page_token":   map[string]any{"type": "string"},
		}, []string{"conversation", "window"}),
		Run: func(ctx context.Context, raw json.RawMessage, _ tools.Context) tools.Result {
			if reader == nil {
				return tools.Error("conversation reader is required")
			}
			var input conversation.ReadConversationPageRequest
			if err := json.Unmarshal(raw, &input); err != nil {
				return tools.Error(err.Error())
			}
			page, err := reader.ReadPage(ctx, input)
			if err != nil {
				return tools.Error(err.Error())
			}
			return marshalResult(page)
		},
	}
}

func conversationKeySchema() map[string]any {
	return strictObjectSchema(map[string]any{
		"source": map[string]any{"type": "string", "enum": []any{"codex", "claude_code"}},
		"id":     map[string]any{"type": "string", "minLength": 1},
	}, []string{"source", "id"})
}

func timeWindowSchema() map[string]any {
	return strictObjectSchema(map[string]any{
		"start": map[string]any{"type": "string", "minLength": 1, "description": "Inclusive RFC3339 start time."},
		"end":   map[string]any{"type": "string", "minLength": 1, "description": "Exclusive RFC3339 end time."},
	}, []string{"start", "end"})
}

func strictObjectSchema(properties map[string]any, required []string) map[string]any {
	schema := map[string]any{"type": "object", "properties": properties, "additionalProperties": false}
	if required != nil {
		schema["required"] = required
	}
	return schema
}

func marshalResult(value any) tools.Result {
	encoded, err := json.Marshal(value)
	if err != nil {
		return tools.Error(err.Error())
	}
	return tools.Success(string(encoded))
}
