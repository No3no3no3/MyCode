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
	seenMessages := make(map[string]struct{})
	for turnIndex, turn := range window.Turns {
		if strings.TrimSpace(turn.ID) == "" {
			return fmt.Errorf("turns[%d].id is required", turnIndex)
		}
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
	conversation := conversationFromStructurerWindow(window)
	seenUnits := make(map[string]struct{}, len(output.Units))
	seenEvidence := make(map[string]string)
	for unitIndex, unit := range output.Units {
		prefix := fmt.Sprintf("units[%d]", unitIndex)
		if err := unit.Destination.Validate(); err != nil {
			return fmt.Errorf("%s.destination: %w", prefix, err)
		}
		if strings.TrimSpace(unit.UnitTitle) == "" {
			return fmt.Errorf("%s.unit_title is required", prefix)
		}
		if strings.TrimSpace(unit.Summary) == "" {
			return fmt.Errorf("%s.summary is required", prefix)
		}
		unitKey := string(unit.Destination.Type) + "\x00" + normalizeStructurerContent(unit.Destination.Name) + "\x00" + normalizeStructurerContent(unit.UnitTitle)
		if _, exists := seenUnits[unitKey]; exists {
			return fmt.Errorf("%s duplicates an earlier destination/unit", prefix)
		}
		seenUnits[unitKey] = struct{}{}

		arrays := []struct {
			name string
			nil  bool
		}{
			{"knowledge", unit.Knowledge == nil},
			{"decisions", unit.Decisions == nil},
			{"tasks", unit.Tasks == nil},
			{"progress", unit.Progress == nil},
			{"questions", unit.Questions == nil},
		}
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
			if err := validateStructurerText(fmt.Sprintf("%s.knowledge[%d]", prefix, itemIndex), item, conversation); err != nil {
				return err
			}
			if err := trackStructurerEvidence(prefix, item.Refs, seenEvidence); err != nil {
				return err
			}
		}
		for itemIndex, item := range unit.Progress {
			if err := validateStructurerText(fmt.Sprintf("%s.progress[%d]", prefix, itemIndex), item, conversation); err != nil {
				return err
			}
			if err := trackStructurerEvidence(prefix, item.Refs, seenEvidence); err != nil {
				return err
			}
		}
		for itemIndex, item := range unit.Questions {
			if err := validateStructurerText(fmt.Sprintf("%s.questions[%d]", prefix, itemIndex), item, conversation); err != nil {
				return err
			}
			if err := trackStructurerEvidence(prefix, item.Refs, seenEvidence); err != nil {
				return err
			}
		}
		for itemIndex, item := range unit.Decisions {
			if err := validateStructurerDecision(fmt.Sprintf("%s.decisions[%d]", prefix, itemIndex), item, conversation); err != nil {
				return err
			}
			if err := trackStructurerEvidence(prefix, appendStructurerRefs(item.ContentRefs, item.StatusRefs, item.ReasonRefs), seenEvidence); err != nil {
				return err
			}
		}
		for itemIndex, item := range unit.Tasks {
			if err := validateStructurerTask(fmt.Sprintf("%s.tasks[%d]", prefix, itemIndex), item, conversation); err != nil {
				return err
			}
			if err := trackStructurerEvidence(prefix, appendStructurerRefs(item.ContentRefs, item.StatusRefs), seenEvidence); err != nil {
				return err
			}
		}
	}
	return nil
}

func validateStructurerText(prefix string, item rawStructurerText, conversation UnifiedConversation) error {
	if strings.TrimSpace(item.Content) == "" {
		return fmt.Errorf("%s.content is required", prefix)
	}
	return validateStructurerEvidenceRefs(prefix+".refs", item.Refs, conversation, true)
}

func validateStructurerDecision(prefix string, item rawStructurerDecision, conversation UnifiedConversation) error {
	if err := (Decision{Content: item.Content, Reason: item.Reason, Status: item.Status}).Validate(); err != nil {
		return fmt.Errorf("%s: %w", prefix, err)
	}
	if err := validateStructurerEvidenceRefs(prefix+".content_refs", item.ContentRefs, conversation, true); err != nil {
		return err
	}
	if err := validateStructurerEvidenceRefs(prefix+".status_refs", item.StatusRefs, conversation, true); err != nil {
		return err
	}
	if err := validateStructurerEvidenceRefs(prefix+".reason_refs", item.ReasonRefs, conversation, false); err != nil {
		return err
	}
	if !hasUserStructurerEvidence(item.StatusRefs, conversation) {
		return fmt.Errorf("%s.status_refs require user decision-state evidence", prefix)
	}
	if item.Reason == "" {
		if len(item.ReasonRefs) != 0 {
			return fmt.Errorf("%s.reason_refs must be empty when reason is empty", prefix)
		}
	} else {
		if len(item.ReasonRefs) == 0 {
			return fmt.Errorf("%s.reason_refs must contain user causal evidence when reason is present", prefix)
		}
		if !hasUserStructurerEvidence(item.ReasonRefs, conversation) {
			return fmt.Errorf("%s.reason_refs require user causal evidence", prefix)
		}
	}
	return nil
}

func validateStructurerTask(prefix string, item rawStructurerTask, conversation UnifiedConversation) error {
	if err := (Task{Content: item.Content, Status: item.Status}).Validate(); err != nil {
		return fmt.Errorf("%s: %w", prefix, err)
	}
	if err := validateStructurerEvidenceRefs(prefix+".content_refs", item.ContentRefs, conversation, true); err != nil {
		return err
	}
	if err := validateStructurerEvidenceRefs(prefix+".status_refs", item.StatusRefs, conversation, true); err != nil {
		return err
	}
	allRefs := appendStructurerRefs(item.ContentRefs, item.StatusRefs)
	if !hasUserStructurerEvidence(allRefs, conversation) {
		return fmt.Errorf("%s requires user request or commitment evidence", prefix)
	}
	return nil
}

func trackStructurerEvidence(unitPrefix string, refs []evidenceRef, seen map[string]string) error {
	local := make(map[string]struct{}, len(refs))
	for _, ref := range refs {
		key := fmt.Sprintf("%d\x00%s", ref.MessageIndex, ref.Quote)
		if _, duplicateInsideItem := local[key]; duplicateInsideItem {
			continue
		}
		local[key] = struct{}{}
		if previousUnit, exists := seen[key]; exists && previousUnit != unitPrefix {
			return fmt.Errorf("%s reuses concrete evidence already assigned to %s", unitPrefix, previousUnit)
		}
		seen[key] = unitPrefix
	}
	return nil
}

func appendStructurerRefs(groups ...[]evidenceRef) []evidenceRef {
	total := 0
	for _, group := range groups {
		total += len(group)
	}
	result := make([]evidenceRef, 0, total)
	for _, group := range groups {
		result = append(result, group...)
	}
	return result
}

func conversationFromStructurerWindow(window ConversationWindow) UnifiedConversation {
	messages := make([]ConversationMessage, 0)
	for _, turn := range window.Turns {
		messages = append(messages, turn.Messages...)
	}
	return UnifiedConversation{
		ID: window.ConversationID, Source: window.Source, Title: window.ConversationTitle, Messages: messages,
	}
}

func unitFragmentsFromRaw(window ConversationWindow, units []rawUnitFragment) []UnitFragment {
	conversation := conversationFromStructurerWindow(window)
	fragments := make([]UnitFragment, len(units))
	for unitIndex, unit := range units {
		fragment := UnitFragment{
			Destination: unit.Destination,
			UnitTitle:   strings.TrimSpace(unit.UnitTitle),
			Summary:     strings.TrimSpace(unit.Summary),
			Knowledge:   make([]string, len(unit.Knowledge)),
			Decisions:   make([]Decision, len(unit.Decisions)),
			Tasks:       make([]Task, len(unit.Tasks)),
			Progress:    make([]string, len(unit.Progress)),
			Questions:   make([]string, len(unit.Questions)),
			Evidence:    []EvidenceRef{},
		}
		seenEvidence := make(map[string]struct{})
		addRefs := func(refs []evidenceRef) {
			for _, ref := range refs {
				message := conversation.Messages[ref.MessageIndex]
				evidence := EvidenceRef{
					Message: SourceMessageRef{Source: window.Source, ConversationID: window.ConversationID, MessageID: message.MessageID},
					Quote:   ref.Quote,
				}
				key := evidence.Message.Key() + "\x00" + evidence.Quote
				if _, exists := seenEvidence[key]; exists {
					continue
				}
				seenEvidence[key] = struct{}{}
				fragment.Evidence = append(fragment.Evidence, evidence)
			}
		}
		for index, item := range unit.Knowledge {
			fragment.Knowledge[index] = strings.TrimSpace(item.Content)
			addRefs(item.Refs)
		}
		for index, item := range unit.Decisions {
			fragment.Decisions[index] = Decision{Content: strings.TrimSpace(item.Content), Reason: strings.TrimSpace(item.Reason), Status: item.Status}
			addRefs(appendStructurerRefs(item.ContentRefs, item.StatusRefs, item.ReasonRefs))
		}
		for index, item := range unit.Tasks {
			fragment.Tasks[index] = Task{Content: strings.TrimSpace(item.Content), Status: item.Status}
			addRefs(appendStructurerRefs(item.ContentRefs, item.StatusRefs))
		}
		for index, item := range unit.Progress {
			fragment.Progress[index] = strings.TrimSpace(item.Content)
			addRefs(item.Refs)
		}
		for index, item := range unit.Questions {
			fragment.Questions[index] = strings.TrimSpace(item.Content)
			addRefs(item.Refs)
		}
		fragment.FragmentID = stableFragmentID(fragment)
		fragments[unitIndex] = fragment
	}
	return fragments
}

func stableFragmentID(fragment UnitFragment) string {
	parts := []string{
		string(fragment.Destination.Type),
		normalizeStructurerContent(fragment.Destination.Name),
		normalizeStructurerContent(fragment.UnitTitle),
	}
	for _, evidence := range fragment.Evidence {
		parts = append(parts, string(evidence.Message.Source)+"\x00"+evidence.Message.ConversationID+"\x00"+evidence.Message.MessageID+"\x00"+evidence.Quote)
	}
	sort.Strings(parts[3:])
	digest := sha256.Sum256([]byte(strings.Join(parts, "\x1f")))
	return "fragment-" + hex.EncodeToString(digest[:8])
}
