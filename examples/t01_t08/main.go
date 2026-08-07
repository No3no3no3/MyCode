// Command t01_t08 shows the current chain triggered by one user request.
package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"mycode/internal/config"
	"mycode/internal/model"
	"mycode/internal/tools"
	"mycode/internal/workflow"
	"mycode/internal/workflow/processing"
	"mycode/internal/workflow/processing/readers/codex"
)

const input = "帮我整理下今天codex的对话"

func main() {
	if err := run(context.Background()); err != nil {
		fmt.Fprintln(os.Stderr, "t01_t08 example:", err)
		os.Exit(1)
	}
}

func run(ctx context.Context) error {
	// cwd is only used to load the model configuration. It must not be used to
	// filter conversations: this request asks for every Codex conversation today.
	cwd, err := os.Getwd()
	if err != nil {
		return err
	}

	location, err := time.LoadLocation("Asia/Shanghai")
	if err != nil {
		return fmt.Errorf("load timezone: %w", err)
	}
	now := time.Now().In(location)
	start := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, location)
	scope := processing.ConversationScope{
		Window: processing.TimeWindow{
			Start: start,
			End:   start.AddDate(0, 0, 1),
		},
	}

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

	// 根据输出进行分类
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
	//todo 需要解决下 是有什么来读去会话， 会话窗口范围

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
	if err := printStage("ConversationRefs", references); err != nil {
		return err
	}

	structurer, err := processing.NewConversationStructurer(runtimeModel)
	if err != nil {
		return fmt.Errorf("construct Conversation Structurer: %w", err)
	}
	allFragments := make([]processing.UnitFragment, 0)

	for _, reference := range references {
		// T04/T06: each provider result uses the common conversation contract
		// with stable provider-backed MessageID values.
		conversation, err := provider.Read(ctx, reference, scope)
		if errors.Is(err, processing.ErrNoMessagesInWindow) {
			continue
		}
		if err != nil {
			return fmt.Errorf("read Codex conversation %q: %w", reference.ID, err)
		}
		if err := printStage("UnifiedConversation", map[string]any{
			"id":            conversation.ID,
			"source":        conversation.Source,
			"title":         conversation.Title,
			"message_count": len(conversation.Messages),
		}); err != nil {
			return err
		}

		// Every conversation is split into six complete turns with one-turn overlap.
		turns, err := processing.BuildConversationTurns(conversation)
		if errors.Is(err, processing.ErrNoCompleteTurns) {
			continue
		}
		if err != nil {
			return fmt.Errorf("build turns for conversation %q: %w", conversation.ID, err)
		}
		windows, err := processing.BuildDefaultConversationWindows(conversation)
		if errors.Is(err, processing.ErrNoCompleteTurns) {
			continue
		}
		if err != nil {
			return fmt.Errorf("build windows for conversation %q: %w", conversation.ID, err)
		}
		if err := printStage("Conversation Windows", map[string]any{
			"conversation_id":     conversation.ID,
			"complete_turn_count": len(turns),
			"window_count":        len(windows),
			"windows":             windows,
		}); err != nil {
			return err
		}

		// T07/T08: each bounded window becomes zero or more independent semantic
		// UnitFragments. Every conversation must finish before batch grouping starts.
		for _, window := range windows {
			fragments, err := structurer.Structure(ctx, window)
			if errors.Is(err, processing.ErrNoUnitFragments) {
				if err := printStage("Conversation Structurer Result", map[string]any{
					"conversation_id": conversation.ID,
					"window_index":    window.Index,
					"outcome":         "no_unit_fragments",
				}); err != nil {
					return err
				}
				continue
			}
			if err != nil {
				return fmt.Errorf("structure conversation %q window %d: %w", conversation.ID, window.Index, err)
			}
			allFragments = append(allFragments, fragments...)
			if err := printStage("Conversation Structurer Result", map[string]any{
				"conversation_id": conversation.ID,
				"window_index":    window.Index,
				"fragments":       fragments,
			}); err != nil {
				return err
			}
		}
	}
	if err := printStage("Collected Unit Fragments", map[string]any{
		"fragment_count": len(allFragments),
		"fragments":      allFragments,
	}); err != nil {
		return err
	}
	if len(allFragments) == 0 {
		return nil
	}

	// T08A: exact overlap duplicates are removed before same-Unit fragments are
	// grouped across every conversation in this processing batch.
	groups, err := processing.GroupUnitFragments(allFragments)
	if err != nil {
		return fmt.Errorf("group unit fragments: %w", err)
	}
	if err := printStage("Unit Groups", groups); err != nil {
		return err
	}

	// Internal Evidence Notes are deliberately stored outside the user-facing
	// knowledge root. The final Topic/Project/Inbox notes remain under knowledge/.
	evidenceRoot := filepath.Join(config.MyCodeDir(), "evidence")
	knowledgeRoot := filepath.Join(config.MyCodeDir(), "knowledge")
	evidenceStore, err := processing.NewDirectoryEvidenceNoteStore(evidenceRoot)
	if err != nil {
		return fmt.Errorf("construct evidence note store: %w", err)
	}
	evidenceUpdater, err := processing.NewEvidenceNoteUpdater(evidenceStore, runtimeModel)
	if err != nil {
		return fmt.Errorf("construct evidence note updater: %w", err)
	}
	synthesizer, err := processing.NewRecordSynthesizer(runtimeModel)
	if err != nil {
		return fmt.Errorf("construct record synthesizer: %w", err)
	}
	catalog, err := processing.NewDirectoryNoteCatalog(knowledgeRoot)
	if err != nil {
		return fmt.Errorf("construct note catalog: %w", err)
	}
	planner, err := processing.NewPlanner(catalog, runtimeModel, nil)
	if err != nil {
		return fmt.Errorf("construct Markdown Planner: %w", err)
	}

	planningResults := make([]map[string]any, 0, len(groups))
	for _, group := range groups {
		// T08B: each affected Unit searches and updates its Evidence Note once.
		note, err := evidenceUpdater.Update(ctx, group)
		if err != nil {
			return fmt.Errorf("update evidence note for unit %q: %w", group.ID, err)
		}
		related, err := evidenceStore.Related(ctx, group.Destination, group.UnitTitle)
		if err != nil {
			return fmt.Errorf("retrieve related evidence for unit %q: %w", group.ID, err)
		}

		// T08C: the updated Unit Note and related historical Unit Notes become one
		// planner-ready semantic record.
		record, err := synthesizer.Synthesize(ctx, note, related)
		if err != nil {
			return fmt.Errorf("synthesize record for unit %q: %w", group.ID, err)
		}

		// T09 intervenes here. FallbackKey replaces the old single-conversation
		// ProcessingContext and gives Inbox a stable code-owned identity.
		result, err := planner.Plan(ctx, processing.PlanningInput{
			Record:      record,
			FallbackKey: group.ID,
		})
		if errors.Is(err, processing.ErrNoMarkdownChanges) {
			planningResults = append(planningResults, map[string]any{
				"unit_id": group.ID,
				"record":  record,
				"outcome": "no_markdown_changes",
			})
			continue
		}
		if err != nil {
			return fmt.Errorf("plan Markdown for unit %q: %w", group.ID, err)
		}
		planningResults = append(planningResults, map[string]any{
			"unit_id": group.ID,
			"record":  record,
			"result":  result,
		})
	}

	return printStage("Markdown Planning Results", map[string]any{
		"knowledge_root": knowledgeRoot,
		"evidence_root":  evidenceRoot,
		"results":        planningResults,
		"next_stage":     "T10 Markdown Writer is not implemented; plans are not applied",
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
