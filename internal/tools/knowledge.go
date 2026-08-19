package tools

import (
	"context"
	"encoding/json"

	knowledgeStore "mycode/internal/knowledge/store"
)

// KnowledgeReadTools exposes the read-only KnowledgeStore operations to the
// Agent tool loop.
func KnowledgeReadTools(store knowledgeStore.KnowledgeStore) []Definition {
	return []Definition{
		NewSearchKnowledgeTool(store),
		NewReadProjectTool(store),
		NewReadUnitTool(store),
	}
}

func NewSearchKnowledgeTool(store knowledgeStore.KnowledgeStore) Definition {
	return Definition{
		Name:        "search_knowledge",
		Description: "Search the current project's long-term knowledge. Always preserve the user's original request in query. When the intent is clear, also provide concise distinctive keywords without question filler words; the search uses them for precise matching and falls back to broader recall. Use the returned project or unit reference with read_project or read_unit for the authoritative content.",
		InputSchema: strictObjectSchema(map[string]any{
			"query": map[string]any{
				"type":        "string",
				"minLength":   1,
				"description": "The user's original search question or request.",
			},
			"keywords": map[string]any{
				"type":        "array",
				"minItems":    1,
				"items":       map[string]any{"type": "string", "minLength": 1},
				"description": "Optional concise search concepts extracted from query, without question filler words.",
			},
		}, []string{"query"}),
		Run: func(ctx context.Context, raw json.RawMessage, _ Context) Result {
			if store == nil {
				return Error("knowledge store is required")
			}
			var input knowledgeStore.SearchRequest
			if err := json.Unmarshal(raw, &input); err != nil {
				return Error(err.Error())
			}
			hits, err := store.Search(ctx, input)
			if err != nil {
				return Error(err.Error())
			}
			return marshalToolResult(hits)
		},
	}
}

func NewReadProjectTool(store knowledgeStore.KnowledgeStore) Definition {
	return Definition{
		Name:        "read_project",
		Description: "Read the authoritative project state using a project file_path returned by search_knowledge.",
		InputSchema: strictObjectSchema(map[string]any{
			"file_path": map[string]any{
				"type":        "string",
				"minLength":   1,
				"description": "Project Markdown path relative to the knowledge directory.",
			},
		}, []string{"file_path"}),
		Run: func(ctx context.Context, raw json.RawMessage, _ Context) Result {
			if store == nil {
				return Error("knowledge store is required")
			}
			var input knowledgeStore.ProjectRef
			if err := json.Unmarshal(raw, &input); err != nil {
				return Error(err.Error())
			}
			project, err := store.ReadProject(ctx, input)
			if err != nil {
				return Error(err.Error())
			}
			return marshalToolResult(project)
		},
	}
}

func NewReadUnitTool(store knowledgeStore.KnowledgeStore) Definition {
	return Definition{
		Name:        "read_unit",
		Description: "Read one authoritative H3 knowledge unit using the file_path, h2, and h3 reference returned by search_knowledge.",
		InputSchema: strictObjectSchema(map[string]any{
			"file_path": map[string]any{
				"type":        "string",
				"minLength":   1,
				"description": "Markdown path relative to the knowledge directory.",
			},
			"h2": map[string]any{
				"type":        "string",
				"minLength":   1,
				"description": "Exact H2 section title.",
			},
			"h3": map[string]any{
				"type":        "string",
				"minLength":   1,
				"description": "Exact H3 unit title.",
			},
		}, []string{"file_path", "h2", "h3"}),
		Run: func(ctx context.Context, raw json.RawMessage, _ Context) Result {
			if store == nil {
				return Error("knowledge store is required")
			}
			var input knowledgeStore.UnitRef
			if err := json.Unmarshal(raw, &input); err != nil {
				return Error(err.Error())
			}
			unit, err := store.ReadUnit(ctx, input)
			if err != nil {
				return Error(err.Error())
			}
			return marshalToolResult(unit)
		},
	}
}

func strictObjectSchema(properties map[string]any, required []string) map[string]any {
	schema := objectSchema(properties, required)
	schema["additionalProperties"] = false
	return schema
}

func marshalToolResult(value any) Result {
	encoded, err := json.Marshal(value)
	if err != nil {
		return Error(err.Error())
	}
	return Success(string(encoded))
}
