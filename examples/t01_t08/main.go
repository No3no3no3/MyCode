// Command t01_t08 runs the conversation-to-Markdown knowledge pipeline for
// today's Codex conversations.
package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"mycode/internal/config"
	"mycode/internal/conversation"
	"mycode/internal/conversation/readers/codex"
	knowledgepipeline "mycode/internal/knowledge/pipeline"
	"mycode/internal/model"
	"mycode/internal/tools"
	"mycode/internal/workflow"
)

const input = "帮我整理下今天codex的对话"

var conversationDate = flag.String("date", "", "conversation date in Asia/Shanghai (YYYY-MM-DD); defaults to today")

func main() {
	flag.Parse()
	if err := run(context.Background()); err != nil {
		fmt.Fprintln(os.Stderr, "t01_t08 example:", err)
		os.Exit(1)
	}
}

func run(ctx context.Context) error {
	cwd, err := os.Getwd()
	if err != nil {
		return err
	}
	location, err := time.LoadLocation("Asia/Shanghai")
	if err != nil {
		return fmt.Errorf("load timezone: %w", err)
	}
	now := time.Now().In(location)
	selectedDay := now
	if *conversationDate != "" {
		selectedDay, err = time.ParseInLocation("2006-01-02", *conversationDate, location)
		if err != nil {
			return fmt.Errorf("parse conversation date %q: %w", *conversationDate, err)
		}
	}
	start := time.Date(selectedDay.Year(), selectedDay.Month(), selectedDay.Day(), 0, 0, 0, 0, location)
	scope := conversation.ConversationScope{Window: conversation.TimeWindow{Start: start, End: start.AddDate(0, 0, 1)}}

	runtime, err := config.LoadRuntime(cwd)
	if err != nil {
		return fmt.Errorf("load model runtime: %w", err)
	}
	registry := tools.NewRegistry(nil, tools.Metadata{})
	defer func() { _ = registry.Dispose(context.Background()) }()
	runtimeModel, err := model.NewFromRuntime(runtime, registry)
	if err != nil {
		return fmt.Errorf("construct runtime model: %w", err)
	}

	decision, err := workflow.NewRouter(runtimeModel).Route(ctx, workflow.Request{Input: input})
	if err != nil {
		return fmt.Errorf("route input: %w", err)
	}
	if err := printStage("Route", map[string]any{"input": input, "decision": decision}); err != nil {
		return err
	}
	if decision.Workflow != workflow.ConversationProcessing {
		return fmt.Errorf("input was routed to %q", decision.Workflow)
	}

	client, err := codex.NewAppServerClient(ctx)
	if err != nil {
		return fmt.Errorf("start Codex App Server: %w", err)
	}
	defer client.Close()
	provider := codex.NewProvider(client)
	references, err := provider.List(ctx, scope)
	if err != nil {
		return fmt.Errorf("list today's Codex conversations: %w", err)
	}
	if len(references) == 0 {
		return fmt.Errorf("no Codex conversations found for today")
	}

	conversations := make([]conversation.UnifiedConversation, 0, len(references))
	for _, reference := range references {
		normalized, err := provider.Read(ctx, reference, scope)
		if errors.Is(err, conversation.ErrNoMessagesInWindow) {
			continue
		}
		if err != nil {
			return fmt.Errorf("read Codex conversation %q: %w", reference.ID, err)
		}
		if _, err := conversation.BuildConversationTurns(normalized); errors.Is(err, conversation.ErrNoCompleteTurns) {
			continue
		} else if err != nil {
			return fmt.Errorf("validate turns for conversation %q: %w", normalized.ID, err)
		}
		conversations = append(conversations, normalized)
	}
	if len(conversations) == 0 {
		return fmt.Errorf("today's conversations contain no complete turns")
	}

	knowledgeRoot := filepath.Join(cwd, "knowledge")
	pipeline, err := knowledgepipeline.NewKnowledgePipeline(knowledgeRoot, runtimeModel)
	if err != nil {
		return fmt.Errorf("construct knowledge pipeline: %w", err)
	}
	result, err := pipeline.Run(ctx, conversations)
	if err != nil {
		return fmt.Errorf("run knowledge pipeline: %w", err)
	}
	return printStage("Knowledge Pipeline Result", map[string]any{
		"knowledge_root":      knowledgeRoot,
		"selected_date":       start.Format("2006-01-02"),
		"conversation_count":  len(conversations),
		"fragment_count":      len(result.Fragments),
		"unit_group_count":    len(result.Groups),
		"project_group_count": len(result.ProjectGroups),
		"change_sets":         result.ChangeSets,
		"catalog":             result.Catalog,
	})
}

func printStage(name string, value any) error {
	fmt.Printf("\n===== %s =====\n", name)
	encoder := json.NewEncoder(os.Stdout)
	encoder.SetEscapeHTML(false)
	encoder.SetIndent("", "  ")
	if err := encoder.Encode(value); err != nil {
		return fmt.Errorf("print %s: %w", name, err)
	}
	return nil
}
