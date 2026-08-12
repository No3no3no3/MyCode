package processing

import (
	"fmt"
	"strings"
)

type SourcedText struct {
	ItemID   string          `json:"item_id"`
	Content  string          `json:"content"`
	TurnRefs []SourceTurnRef `json:"turn_refs"`
}

type SourcedDecision struct {
	ItemID   string          `json:"item_id"`
	Content  string          `json:"content"`
	Reason   string          `json:"reason,omitempty"`
	Status   DecisionStatus  `json:"status"`
	TurnRefs []SourceTurnRef `json:"turn_refs"`
}

type SourcedTask struct {
	ItemID   string          `json:"item_id"`
	Content  string          `json:"content"`
	Status   TaskStatus      `json:"status"`
	TurnRefs []SourceTurnRef `json:"turn_refs"`
}

// UnitFragment is the concise result extracted from one conversation window
// for one semantic Unit. FragmentID is assigned by processing code after model
// output validation; it is never trusted as a model-generated identity.
type UnitFragment struct {
	FragmentID  string      `json:"fragment_id"`
	Destination Destination `json:"destination"`
	UnitTitle   string      `json:"unit_title"`
	Summary     string      `json:"summary"`

	Knowledge []SourcedText     `json:"knowledge"`
	Decisions []SourcedDecision `json:"decisions"`
	Tasks     []SourcedTask     `json:"tasks"`
	Progress  []SourcedText     `json:"progress"`
	Questions []SourcedText     `json:"questions"`
}

func (f UnitFragment) Validate() error {
	if strings.TrimSpace(f.FragmentID) == "" {
		return fmt.Errorf("fragment id is required")
	}
	if err := f.Destination.Validate(); err != nil {
		return fmt.Errorf("destination: %w", err)
	}
	if strings.TrimSpace(f.UnitTitle) == "" {
		return fmt.Errorf("unit title is required")
	}
	if strings.TrimSpace(f.Summary) == "" {
		return fmt.Errorf("summary is required")
	}
	groups := []struct {
		name  string
		items []SourcedText
	}{{"knowledge", f.Knowledge}, {"progress", f.Progress}, {"questions", f.Questions}}
	total := len(f.Decisions) + len(f.Tasks)
	for _, group := range groups {
		if group.items == nil {
			return fmt.Errorf("%s must be an array", group.name)
		}
		for index, item := range group.items {
			if err := validateSourcedItem(item.ItemID, item.Content, item.TurnRefs); err != nil {
				return fmt.Errorf("%s[%d]: %w", group.name, index, err)
			}
		}
		total += len(group.items)
	}
	if f.Decisions == nil || f.Tasks == nil {
		return fmt.Errorf("decisions and tasks must be arrays")
	}
	for index, decision := range f.Decisions {
		if err := (Decision{Content: decision.Content, Reason: decision.Reason, Status: decision.Status}).Validate(); err != nil {
			return fmt.Errorf("decisions[%d]: %w", index, err)
		}
		if err := validateSourcedItem(decision.ItemID, decision.Content, decision.TurnRefs); err != nil {
			return fmt.Errorf("decisions[%d]: %w", index, err)
		}
	}
	for index, task := range f.Tasks {
		if err := (Task{Content: task.Content, Status: task.Status}).Validate(); err != nil {
			return fmt.Errorf("tasks[%d]: %w", index, err)
		}
		if err := validateSourcedItem(task.ItemID, task.Content, task.TurnRefs); err != nil {
			return fmt.Errorf("tasks[%d]: %w", index, err)
		}
	}
	if total == 0 {
		return fmt.Errorf("fragment must contain at least one extracted item")
	}
	seenItems := make(map[string]struct{}, total)
	for _, itemID := range fragmentItemIDs(f) {
		if _, exists := seenItems[itemID]; exists {
			return fmt.Errorf("item id %q is duplicated", itemID)
		}
		seenItems[itemID] = struct{}{}
	}
	refs := UnitFragmentTurnRefs(f)
	if len(refs) == 0 {
		return fmt.Errorf("fragment turn refs are required")
	}
	for index := 1; index < len(refs); index++ {
		if refs[index].Source != refs[0].Source || refs[index].ConversationID != refs[0].ConversationID {
			return fmt.Errorf("turn ref %q belongs to a different source conversation", refs[index].TurnID)
		}
	}
	return nil
}

func validateSourcedItem(itemID, content string, refs []SourceTurnRef) error {
	if strings.TrimSpace(itemID) == "" {
		return fmt.Errorf("item id is required")
	}
	if strings.TrimSpace(content) == "" {
		return fmt.Errorf("content is required")
	}
	if len(refs) == 0 {
		return fmt.Errorf("turn refs are required")
	}
	seen := make(map[string]struct{}, len(refs))
	for index, ref := range refs {
		if err := ref.Validate(); err != nil {
			return fmt.Errorf("turn_refs[%d]: %w", index, err)
		}
		if _, duplicate := seen[ref.Key()]; duplicate {
			return fmt.Errorf("turn_refs[%d] is duplicated", index)
		}
		seen[ref.Key()] = struct{}{}
	}
	return nil
}

func fragmentItemIDs(fragment UnitFragment) []string {
	ids := make([]string, 0, len(fragment.Knowledge)+len(fragment.Decisions)+len(fragment.Tasks)+len(fragment.Progress)+len(fragment.Questions))
	for _, item := range fragment.Knowledge {
		ids = append(ids, item.ItemID)
	}
	for _, item := range fragment.Decisions {
		ids = append(ids, item.ItemID)
	}
	for _, item := range fragment.Tasks {
		ids = append(ids, item.ItemID)
	}
	for _, item := range fragment.Progress {
		ids = append(ids, item.ItemID)
	}
	for _, item := range fragment.Questions {
		ids = append(ids, item.ItemID)
	}
	return ids
}

// UnitFragmentTurnRefs deterministically derives all context needed by a
// fragment. The contract intentionally has no separate Evidence field.
func UnitFragmentTurnRefs(fragment UnitFragment) []SourceTurnRef {
	refs := make([]SourceTurnRef, 0)
	seen := make(map[string]struct{})
	add := func(items []SourceTurnRef) {
		for _, ref := range items {
			if _, exists := seen[ref.Key()]; exists {
				continue
			}
			seen[ref.Key()] = struct{}{}
			refs = append(refs, ref)
		}
	}
	for _, item := range fragment.Knowledge {
		add(item.TurnRefs)
	}
	for _, item := range fragment.Decisions {
		add(item.TurnRefs)
	}
	for _, item := range fragment.Tasks {
		add(item.TurnRefs)
	}
	for _, item := range fragment.Progress {
		add(item.TurnRefs)
	}
	for _, item := range fragment.Questions {
		add(item.TurnRefs)
	}
	return refs
}
