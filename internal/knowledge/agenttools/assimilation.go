package agenttools

import (
	"context"
	"encoding/json"

	"mycode/internal/conversation"
	knowledgePipeline "mycode/internal/knowledge/pipeline"
	"mycode/internal/tools"
)

type ConversationReader interface {
	Read(context.Context, conversation.ConversationKey, conversation.TimeWindow) (conversation.UnifiedConversation, error)
}

func KnowledgeAssimilationTools(reader ConversationReader, assimilation knowledgePipeline.KnowledgeAssimilation, workspace *knowledgePipeline.ProposalWorkspace) []tools.Definition {
	return []tools.Definition{
		newPlanKnowledgeProposalTool(reader, assimilation, workspace),
		newReviseKnowledgeProposalTool(assimilation, workspace),
		newCommitKnowledgeProposalTool(assimilation, workspace),
	}
}

func newPlanKnowledgeProposalTool(reader ConversationReader, assimilation knowledgePipeline.KnowledgeAssimilation, workspace *knowledgePipeline.ProposalWorkspace) tools.Definition {
	conversationKeySchema := strictObjectSchema(map[string]any{
		"source": map[string]any{"type": "string", "enum": []any{"codex", "claude_code"}},
		"id":     map[string]any{"type": "string", "minLength": 1},
	}, []string{"source", "id"})
	windowSchema := strictObjectSchema(map[string]any{
		"start": map[string]any{"type": "string", "minLength": 1},
		"end":   map[string]any{"type": "string", "minLength": 1},
	}, []string{"start", "end"})
	return tools.Definition{
		Name:        "plan_knowledge_proposal",
		Description: "Use only when the user asks to organize AI conversations into knowledge. Read selected conversations internally and compile a pending proposal without returning raw messages or modifying Markdown. For an ordinary summary use summarize_ai_conversations instead. Select source and id values from list_ai_conversations first.",
		InputSchema: strictObjectSchema(map[string]any{
			"conversations": map[string]any{"type": "array", "minItems": 1, "items": conversationKeySchema},
			"window":        windowSchema,
		}, []string{"conversations", "window"}),
		Run: func(ctx context.Context, raw json.RawMessage, _ tools.Context) tools.Result {
			if reader == nil || assimilation == nil || workspace == nil {
				return tools.Error("conversation reader, knowledge assimilation, and proposal workspace are required")
			}
			var input conversation.ConversationSelection
			if err := json.Unmarshal(raw, &input); err != nil {
				return tools.Error(err.Error())
			}
			conversations, err := conversation.LoadSelection(ctx, reader, input)
			if err != nil {
				return tools.Error(err.Error())
			}
			proposal, err := assimilation.Plan(ctx, conversations)
			if err != nil {
				return tools.Error(err.Error())
			}
			workspace.Save(proposal)
			return marshalResult(proposal)
		},
	}
}

func newReviseKnowledgeProposalTool(assimilation knowledgePipeline.KnowledgeAssimilation, workspace *knowledgePipeline.ProposalWorkspace) tools.Definition {
	return tools.Definition{
		Name:        "revise_knowledge_proposal",
		Description: "Revise the current pending knowledge proposal from explicit user feedback without modifying Markdown.",
		InputSchema: strictObjectSchema(map[string]any{
			"instruction": map[string]any{"type": "string", "minLength": 1},
		}, []string{"instruction"}),
		Run: func(ctx context.Context, raw json.RawMessage, _ tools.Context) tools.Result {
			if assimilation == nil || workspace == nil {
				return tools.Error("knowledge assimilation and proposal workspace are required")
			}
			var input struct {
				Instruction string `json:"instruction"`
			}
			if err := json.Unmarshal(raw, &input); err != nil {
				return tools.Error(err.Error())
			}
			pending, err := workspace.Pending()
			if err != nil {
				return tools.Error(err.Error())
			}
			revised, err := assimilation.Revise(ctx, pending, input.Instruction)
			if err != nil {
				return tools.Error(err.Error())
			}
			workspace.Save(revised)
			return marshalResult(revised)
		},
	}
}

func newCommitKnowledgeProposalTool(assimilation knowledgePipeline.KnowledgeAssimilation, workspace *knowledgePipeline.ProposalWorkspace) tools.Definition {
	return tools.Definition{
		Name:        "commit_knowledge_proposal",
		Description: "Commit the current pending knowledge proposal only when the user explicitly asks to update the knowledge base. Uses KnowledgeStore.Apply and clears the proposal after success.",
		InputSchema: strictObjectSchema(map[string]any{}, nil),
		Run: func(ctx context.Context, _ json.RawMessage, _ tools.Context) tools.Result {
			if assimilation == nil || workspace == nil {
				return tools.Error("knowledge assimilation and proposal workspace are required")
			}
			pending, err := workspace.Pending()
			if err != nil {
				return tools.Error(err.Error())
			}
			committed, err := assimilation.Commit(ctx, pending)
			if err != nil {
				return tools.Error(err.Error())
			}
			workspace.Clear()
			return marshalResult(committed)
		},
	}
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
