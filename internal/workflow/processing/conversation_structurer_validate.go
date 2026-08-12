package processing

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"sort"
	"strings"
)

func validateStructurerWindow(window ConversationWindow) error {
	if err := validateConversationSource(window.Source); err != nil {
		return err
	}
	if err := validateProviderID("conversation id", window.ConversationID); err != nil {
		return err
	}
	if strings.TrimSpace(window.ConversationTitle) == "" {
		return fmt.Errorf("conversation title is required")
	}
	if window.Index < 0 {
		return fmt.Errorf("window index must not be negative")
	}
	if len(window.Turns) == 0 {
		return fmt.Errorf("turns are required")
	}
	seenTurns := make(map[string]struct{}, len(window.Turns))
	seenMessages := make(map[string]struct{})
	for turnIndex, turn := range window.Turns {
		if strings.TrimSpace(turn.ID) == "" {
			return fmt.Errorf("turns[%d].id is required", turnIndex)
		}
		if _, duplicate := seenTurns[turn.ID]; duplicate {
			return fmt.Errorf("turns[%d] duplicates turn id %q", turnIndex, turn.ID)
		}
		seenTurns[turn.ID] = struct{}{}
		if len(turn.Messages) < 2 || turn.Messages[0].Role != RoleUser {
			return fmt.Errorf("turns[%d] must contain one user message followed by assistant messages", turnIndex)
		}
		for messageIndex, item := range turn.Messages {
			expectedRole := RoleAssistant
			if messageIndex == 0 {
				expectedRole = RoleUser
			}
			if item.Role != expectedRole {
				return fmt.Errorf("turns[%d].messages[%d] has role %q, want %q", turnIndex, messageIndex, item.Role, expectedRole)
			}
			if strings.TrimSpace(item.Content) == "" {
				return fmt.Errorf("turns[%d].messages[%d].content is required", turnIndex, messageIndex)
			}
			ref := SourceMessageRef{Source: window.Source, ConversationID: window.ConversationID, MessageID: item.MessageID}
			if err := ref.Validate(); err != nil {
				return fmt.Errorf("turns[%d].messages[%d]: %w", turnIndex, messageIndex, err)
			}
			if _, exists := seenMessages[ref.Key()]; exists {
				return fmt.Errorf("turns[%d].messages[%d] duplicates source message %q", turnIndex, messageIndex, ref.Key())
			}
			seenMessages[ref.Key()] = struct{}{}
		}
	}
	return nil
}

func validateRawStructurerOutput(output rawStructurerOutput, window ConversationWindow) error {
	if err := requireArray("units", output.Units); err != nil {
		return err
	}
	allowedTurns := make(map[string]struct{}, len(window.Turns))
	for _, turn := range window.Turns {
		allowedTurns[turn.ID] = struct{}{}
	}
	seenUnits := make(map[string]struct{}, len(output.Units))
	for unitIndex, unit := range output.Units {
		prefix := fmt.Sprintf("units[%d]", unitIndex)
		if err := unit.Destination.Validate(); err != nil {
			return fmt.Errorf("%s.destination: %w", prefix, err)
		}
		if err := validateUnitTitle(strings.TrimSpace(unit.UnitTitle)); err != nil {
			return fmt.Errorf("%s: %w", prefix, err)
		}
		if strings.TrimSpace(unit.Summary) == "" {
			return fmt.Errorf("%s.summary is required", prefix)
		}
		unitKey := unitGroupKey(unit.Destination, unit.UnitTitle)
		if _, exists := seenUnits[unitKey]; exists {
			return fmt.Errorf("%s duplicates an earlier destination/unit", prefix)
		}
		seenUnits[unitKey] = struct{}{}

		arrays := []struct {
			name string
			nil  bool
		}{{"knowledge", unit.Knowledge == nil}, {"decisions", unit.Decisions == nil}, {"tasks", unit.Tasks == nil}, {"progress", unit.Progress == nil}, {"questions", unit.Questions == nil}}
		for _, array := range arrays {
			if array.nil {
				return fmt.Errorf("%s.%s must be an array", prefix, array.name)
			}
		}
		if unit.Destination.Type == DestinationTopic && (len(unit.Decisions) > 0 || len(unit.Tasks) > 0 || len(unit.Progress) > 0) {
			return fmt.Errorf("%s topic must not contain decisions, tasks, or progress", prefix)
		}
		if len(unit.Knowledge)+len(unit.Decisions)+len(unit.Tasks)+len(unit.Progress)+len(unit.Questions) == 0 {
			return fmt.Errorf("%s must contain at least one extracted item", prefix)
		}

		for itemIndex, item := range unit.Knowledge {
			if err := validateRawSourcedItem(fmt.Sprintf("%s.knowledge[%d]", prefix, itemIndex), item.Content, item.TurnIDs, allowedTurns); err != nil {
				return err
			}
		}
		for itemIndex, item := range unit.Progress {
			if err := validateRawSourcedItem(fmt.Sprintf("%s.progress[%d]", prefix, itemIndex), item.Content, item.TurnIDs, allowedTurns); err != nil {
				return err
			}
		}
		for itemIndex, item := range unit.Questions {
			if err := validateRawSourcedItem(fmt.Sprintf("%s.questions[%d]", prefix, itemIndex), item.Content, item.TurnIDs, allowedTurns); err != nil {
				return err
			}
		}
		for itemIndex, item := range unit.Decisions {
			itemPrefix := fmt.Sprintf("%s.decisions[%d]", prefix, itemIndex)
			if err := (Decision{Content: item.Content, Reason: item.Reason, Status: item.Status}).Validate(); err != nil {
				return fmt.Errorf("%s: %w", itemPrefix, err)
			}
			if err := validateRawSourcedItem(itemPrefix, item.Content, item.TurnIDs, allowedTurns); err != nil {
				return err
			}
		}
		for itemIndex, item := range unit.Tasks {
			itemPrefix := fmt.Sprintf("%s.tasks[%d]", prefix, itemIndex)
			if err := (Task{Content: item.Content, Status: item.Status}).Validate(); err != nil {
				return fmt.Errorf("%s: %w", itemPrefix, err)
			}
			if err := validateRawSourcedItem(itemPrefix, item.Content, item.TurnIDs, allowedTurns); err != nil {
				return err
			}
		}
	}
	return nil
}

func validateRawSourcedItem(prefix, content string, turnIDs []string, allowed map[string]struct{}) error {
	if strings.TrimSpace(content) == "" {
		return fmt.Errorf("%s.content is required", prefix)
	}
	if turnIDs == nil {
		return fmt.Errorf("%s.turn_ids must be an array", prefix)
	}
	if len(turnIDs) == 0 {
		return fmt.Errorf("%s.turn_ids must contain at least one turn id", prefix)
	}
	seen := make(map[string]struct{}, len(turnIDs))
	for index, turnID := range turnIDs {
		if _, ok := allowed[turnID]; !ok {
			return fmt.Errorf("%s.turn_ids[%d] %q is not present in the current window", prefix, index, turnID)
		}
		if _, duplicate := seen[turnID]; duplicate {
			return fmt.Errorf("%s.turn_ids[%d] duplicates an earlier turn id", prefix, index)
		}
		seen[turnID] = struct{}{}
	}
	return nil
}

func unitFragmentsFromRaw(window ConversationWindow, units []rawUnitFragment) []UnitFragment {
	fragments := make([]UnitFragment, len(units))
	for unitIndex, unit := range units {
		fragment := UnitFragment{
			Destination: unit.Destination,
			UnitTitle:   strings.TrimSpace(unit.UnitTitle),
			Summary:     strings.TrimSpace(unit.Summary),
			Knowledge:   make([]SourcedText, len(unit.Knowledge)),
			Decisions:   make([]SourcedDecision, len(unit.Decisions)),
			Tasks:       make([]SourcedTask, len(unit.Tasks)),
			Progress:    make([]SourcedText, len(unit.Progress)),
			Questions:   make([]SourcedText, len(unit.Questions)),
		}
		refs := func(turnIDs []string) []SourceTurnRef {
			result := make([]SourceTurnRef, len(turnIDs))
			for index, turnID := range turnIDs {
				result[index] = SourceTurnRef{Source: window.Source, ConversationID: window.ConversationID, TurnID: turnID}
			}
			return result
		}
		for index, item := range unit.Knowledge {
			fragment.Knowledge[index] = SourcedText{Content: strings.TrimSpace(item.Content), TurnRefs: refs(item.TurnIDs)}
		}
		for index, item := range unit.Decisions {
			fragment.Decisions[index] = SourcedDecision{Content: strings.TrimSpace(item.Content), Reason: strings.TrimSpace(item.Reason), Status: item.Status, TurnRefs: refs(item.TurnIDs)}
		}
		for index, item := range unit.Tasks {
			fragment.Tasks[index] = SourcedTask{Content: strings.TrimSpace(item.Content), Status: item.Status, TurnRefs: refs(item.TurnIDs)}
		}
		for index, item := range unit.Progress {
			fragment.Progress[index] = SourcedText{Content: strings.TrimSpace(item.Content), TurnRefs: refs(item.TurnIDs)}
		}
		for index, item := range unit.Questions {
			fragment.Questions[index] = SourcedText{Content: strings.TrimSpace(item.Content), TurnRefs: refs(item.TurnIDs)}
		}

		assignStableItemIDs(&fragment)
		fragment.FragmentID = stableFragmentID(fragment)
		fragments[unitIndex] = fragment
	}
	return fragments
}

func assignStableItemIDs(fragment *UnitFragment) {
	set := func(kind, content, detail string, refs []SourceTurnRef) string {
		parts := []string{string(fragment.Destination.Type), normalizeStructurerContent(fragment.Destination.Name), normalizeStructurerContent(fragment.UnitTitle), kind, normalizeStructurerContent(content), normalizeStructurerContent(detail)}
		refKeys := make([]string, len(refs))
		for index, ref := range refs {
			refKeys[index] = ref.Key()
		}
		sort.Strings(refKeys)
		parts = append(parts, refKeys...)
		digest := sha256.Sum256([]byte(strings.Join(parts, "\x1f")))
		return "item-" + hex.EncodeToString(digest[:8])
	}
	for index := range fragment.Knowledge {
		item := &fragment.Knowledge[index]
		item.ItemID = set("knowledge", item.Content, "", item.TurnRefs)
	}
	for index := range fragment.Decisions {
		item := &fragment.Decisions[index]
		item.ItemID = set("decision", item.Content, item.Reason+"\x00"+string(item.Status), item.TurnRefs)
	}
	for index := range fragment.Tasks {
		item := &fragment.Tasks[index]
		item.ItemID = set("task", item.Content, string(item.Status), item.TurnRefs)
	}
	for index := range fragment.Progress {
		item := &fragment.Progress[index]
		item.ItemID = set("progress", item.Content, "", item.TurnRefs)
	}
	for index := range fragment.Questions {
		item := &fragment.Questions[index]
		item.ItemID = set("question", item.Content, "", item.TurnRefs)
	}
}

func stableFragmentID(fragment UnitFragment) string {
	parts := []string{string(fragment.Destination.Type), normalizeStructurerContent(fragment.Destination.Name), normalizeStructurerContent(fragment.UnitTitle)}
	add := func(kind, content, detail string, refs []SourceTurnRef) {
		refKeys := make([]string, len(refs))
		for index, ref := range refs {
			refKeys[index] = ref.Key()
		}
		sort.Strings(refKeys)
		parts = append(parts, kind+"\x00"+normalizeStructurerContent(content)+"\x00"+normalizeStructurerContent(detail)+"\x00"+strings.Join(refKeys, "\x1e"))
	}
	for _, item := range fragment.Knowledge {
		add("knowledge", item.Content, "", item.TurnRefs)
	}
	for _, item := range fragment.Decisions {
		add("decision", item.Content, item.Reason+"\x00"+string(item.Status), item.TurnRefs)
	}
	for _, item := range fragment.Tasks {
		add("task", item.Content, string(item.Status), item.TurnRefs)
	}
	for _, item := range fragment.Progress {
		add("progress", item.Content, "", item.TurnRefs)
	}
	for _, item := range fragment.Questions {
		add("question", item.Content, "", item.TurnRefs)
	}
	sort.Strings(parts[3:])
	digest := sha256.Sum256([]byte(strings.Join(parts, "\x1f")))
	return "fragment-" + hex.EncodeToString(digest[:8])
}
