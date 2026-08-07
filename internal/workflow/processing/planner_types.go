package processing

import (
	"context"
	"errors"
	"fmt"
	"strings"

	knowledge "mycode/internal/knowledge/markdown"
)

const PlannerVersion = "markdown-planner-v1"

var (
	ErrNoMarkdownChanges = errors.New("markdown planner found no changes")
	ErrPlannerRefused    = errors.New("markdown planner structured output refused")
	ErrPlannerTruncated  = errors.New("markdown planner structured output truncated")
)

type PlanningNoticeCode string

const NoticeAmbiguousNoteTarget PlanningNoticeCode = "ambiguous_note_target"

// PlanningNotice is returned to the workflow/UI. It is deliberately not part
// of MarkdownUpdatePlan and must not be written into a note or receipt.
type PlanningNotice struct {
	Code       PlanningNoticeCode `json:"code"`
	Candidates []NoteCandidate    `json:"candidates,omitempty"`
}

type NoteCandidate struct {
	FilePath string `json:"file_path"`
	Title    string `json:"title"`
}

type PlanningResult struct {
	Plan   MarkdownUpdatePlan `json:"plan"`
	Notice *PlanningNotice    `json:"notice,omitempty"`
}

// PlanningInput separates one synthesized semantic record from the stable key
// used when the Planner must fall back to an Inbox file.
type PlanningInput struct {
	Record      StructuredKnowledgeRecord `json:"record"`
	FallbackKey string                    `json:"fallback_key"`
}

func (i PlanningInput) Validate() error {
	if err := i.Record.Validate(); err != nil {
		return fmt.Errorf("record: %w", err)
	}
	if strings.TrimSpace(i.FallbackKey) == "" {
		return fmt.Errorf("fallback key is required")
	}
	if strings.TrimSpace(i.FallbackKey) != i.FallbackKey || strings.ContainsAny(i.FallbackKey, "\r\n") {
		return fmt.Errorf("fallback key must be a trimmed single line")
	}
	return nil
}

// MarkdownPlanner turns synthesized knowledge semantics into a deterministic,
// validated write plan. It reads through NoteCatalog but never writes.
type MarkdownPlanner interface {
	Version() string
	Plan(context.Context, PlanningInput) (PlanningResult, error)
}

// NoteCatalog is the Planner's read-only view of system-managed Markdown data.
type NoteCatalog interface {
	List(context.Context, knowledge.NoteType) ([]NoteSnapshot, error)
}

type NoteSnapshot struct {
	FilePath string            `json:"file_path"`
	Title    string            `json:"title"`
	Summary  string            `json:"summary"`
	Items    []ManagedNoteItem `json:"items"`
}

type ManagedNoteItem struct {
	ID         string                    `json:"id"`
	Section    knowledge.MarkdownSection `json:"section"`
	Subheading string                    `json:"subheading"`
	Body       string                    `json:"body"`
	Status     string                    `json:"status,omitempty"`
}

func (n NoteSnapshot) Validate(noteType knowledge.NoteType) error {
	if err := knowledge.ValidateNoteRelativePath(noteType, n.FilePath); err != nil {
		return fmt.Errorf("file_path: %w", err)
	}
	if strings.TrimSpace(n.Title) == "" {
		return fmt.Errorf("title is required")
	}
	seen := make(map[string]struct{}, len(n.Items))
	for index, item := range n.Items {
		if err := validateManagedItemID(item.ID); err != nil {
			return fmt.Errorf("items[%d]: %w", index, err)
		}
		if item.ID == knowledge.SummaryItemID {
			return fmt.Errorf("items[%d]: summary belongs in the summary field", index)
		}
		if err := knowledge.ValidateSection(noteType, item.Section); err != nil {
			return fmt.Errorf("items[%d]: %w", index, err)
		}
		if item.Section == knowledge.SectionOverview {
			return fmt.Errorf("items[%d]: overview item is not allowed", index)
		}
		if err := validateUnitTitle(item.Subheading); err != nil {
			return fmt.Errorf("items[%d].subheading: %w", index, err)
		}
		if strings.TrimSpace(item.Body) == "" {
			return fmt.Errorf("items[%d]: body is required", index)
		}
		switch item.Section {
		case knowledge.SectionDecisions:
			if item.Status != "" {
				if err := (Decision{Content: item.Body, Status: DecisionStatus(item.Status)}).Validate(); err != nil {
					return fmt.Errorf("items[%d]: %w", index, err)
				}
			}
		case knowledge.SectionTasks:
			if item.Status != "" {
				if err := (Task{Content: item.Body, Status: TaskStatus(item.Status)}).Validate(); err != nil {
					return fmt.Errorf("items[%d]: %w", index, err)
				}
			}
		default:
			if item.Status != "" {
				return fmt.Errorf("items[%d]: status is not allowed for section %q", index, item.Section)
			}
		}
		if _, exists := seen[item.ID]; exists {
			return fmt.Errorf("items[%d]: duplicate id %q", index, item.ID)
		}
		seen[item.ID] = struct{}{}
	}
	return nil
}

// ItemIDGenerator owns stable IDs; the model never gets to invent them.
type ItemIDGenerator interface {
	Generate(filePath string, section knowledge.MarkdownSection, subheading, content string) (string, error)
}
