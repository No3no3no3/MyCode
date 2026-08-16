package agenttools

import (
	"context"
	"encoding/json"

	knowledgePipeline "mycode/internal/knowledge/pipeline"
	"mycode/internal/tools"
)

func KnowledgeAssimilationTools(assimilation knowledgePipeline.KnowledgeAssimilation, workspace *knowledgePipeline.ProposalWorkspace) []tools.Definition {
	return []tools.Definition{
		newPlanKnowledgeProposalTool(assimilation, workspace),
		newReviseKnowledgeProposalTool(assimilation, workspace),
		newCommitKnowledgeProposalTool(assimilation, workspace),
	}
}

func newPlanKnowledgeProposalTool(assimilation knowledgePipeline.KnowledgeAssimilation, workspace *knowledgePipeline.ProposalWorkspace) tools.Definition {
	messageSchema := strictObjectSchema(map[string]any{
		"message_id":  map[string]any{"type": "string", "minLength": 1},
		"role":        map[string]any{"type": "string", "enum": []any{"user", "assistant", "system"}},
		"content":     map[string]any{"type": "string", "minLength": 1},
		"occurred_at": map[string]any{"type": "string"},
	}, []string{"message_id", "role", "content"})
	conversationSchema := strictObjectSchema(map[string]any{
		"id":       map[string]any{"type": "string", "minLength": 1},
		"source":   map[string]any{"type": "string", "enum": []any{"codex", "chatgpt", "claude_code"}},
		"title":    map[string]any{"type": "string", "minLength": 1},
		"messages": map[string]any{"type": "array", "minItems": 1, "items": messageSchema},
	}, []string{"id", "source", "title", "messages"})
	return tools.Definition{
		Name:        "plan_knowledge_proposal",
		Description: "Compile normalized AI conversations into a pending knowledge proposal without modifying Markdown.",
		InputSchema: strictObjectSchema(map[string]any{
			"conversations": map[string]any{"type": "array", "minItems": 1, "items": conversationSchema},
		}, []string{"conversations"}),
		Run: func(ctx context.Context, raw json.RawMessage, _ tools.Context) tools.Result {
			if assimilation == nil || workspace == nil {
				return tools.Error("knowledge assimilation and proposal workspace are required")
			}
			var input struct {
				Conversations []knowledgePipeline.UnifiedConversation `json:"conversations"`
			}
			if err := json.Unmarshal(raw, &input); err != nil {
				return tools.Error(err.Error())
			}
			proposal, err := assimilation.Plan(ctx, input.Conversations)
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
