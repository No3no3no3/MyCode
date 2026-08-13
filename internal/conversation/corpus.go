package conversation

import (
	"fmt"
	"reflect"
	"sort"
	"strings"
	"time"
)

// SourceTurnRef identifies one complete turn in the current processing batch.
// It is deliberately not persisted after the batch finishes.
type SourceTurnRef struct {
	Source         ConversationSource `json:"source"`
	ConversationID string             `json:"conversation_id"`
	TurnID         string             `json:"turn_id"`
}

func (r SourceTurnRef) Validate() error {
	if err := validateConversationSource(r.Source); err != nil {
		return err
	}
	if err := validateProviderID("conversation id", r.ConversationID); err != nil {
		return err
	}
	if strings.TrimSpace(r.TurnID) == "" || strings.TrimSpace(r.TurnID) != r.TurnID {
		return fmt.Errorf("turn id is required and must not contain surrounding whitespace")
	}
	return nil
}

func (r SourceTurnRef) Key() string {
	return string(r.Source) + "\x00" + r.ConversationID + "\x00" + r.TurnID
}

// ConversationExcerpt keeps turns from different provider conversations in
// separate sequences. Turns are always ordered as they appeared at the source.
type ConversationExcerpt struct {
	Source         ConversationSource `json:"source"`
	ConversationID string             `json:"conversation_id"`
	Turns          []ConversationTurn `json:"turns"`
}

type corpusTurn struct {
	turn  ConversationTurn
	order int
}

// BatchCorpus owns complete source turns for one run. Fragments carry only
// SourceTurnRefs, so model-facing composers can recover the exact context
// without copying conversation text through every intermediate contract.
type BatchCorpus struct {
	turns     map[string]corpusTurn
	nextOrder int
}

// TurnPosition exposes ordering metadata without leaking the corpus's mutable
// storage representation to downstream packages.
type TurnPosition struct {
	TurnIndex  int
	BatchOrder int
	OccurredAt time.Time
}

func NewBatchCorpus() *BatchCorpus {
	return &BatchCorpus{turns: make(map[string]corpusTurn)}
}

func (c *BatchCorpus) Position(ref SourceTurnRef) (TurnPosition, error) {
	if c == nil {
		return TurnPosition{}, fmt.Errorf("batch corpus is required")
	}
	if err := ref.Validate(); err != nil {
		return TurnPosition{}, err
	}
	entry, ok := c.turns[ref.Key()]
	if !ok {
		return TurnPosition{}, fmt.Errorf("turn %q is not present in the batch corpus", ref.TurnID)
	}
	return TurnPosition{TurnIndex: entry.turn.Index, BatchOrder: entry.order, OccurredAt: entry.turn.OccurredAt()}, nil
}

// AddConversation builds complete turns and registers them in source order.
func (c *BatchCorpus) AddConversation(conversation UnifiedConversation) ([]ConversationTurn, error) {
	turns, err := BuildConversationTurns(conversation)
	if err != nil {
		return nil, err
	}
	if err := c.AddTurns(conversation.Source, conversation.ID, turns); err != nil {
		return nil, err
	}
	return cloneConversationTurns(turns), nil
}

// AddTurns is idempotent for overlap windows. Reusing one identity for
// different content is rejected because it would make later resolution unsafe.
func (c *BatchCorpus) AddTurns(source ConversationSource, conversationID string, turns []ConversationTurn) error {
	if c == nil {
		return fmt.Errorf("batch corpus is required")
	}
	if c.turns == nil {
		c.turns = make(map[string]corpusTurn)
	}
	if len(turns) == 0 {
		return fmt.Errorf("turns are required")
	}
	for index, turn := range turns {
		ref := SourceTurnRef{Source: source, ConversationID: conversationID, TurnID: turn.ID}
		if err := ref.Validate(); err != nil {
			return fmt.Errorf("turns[%d]: %w", index, err)
		}
		if len(turn.Messages) < 2 || turn.Messages[0].Role != RoleUser {
			return fmt.Errorf("turns[%d] must contain one user message followed by assistant messages", index)
		}
		for messageIndex, item := range turn.Messages {
			expected := RoleAssistant
			if messageIndex == 0 {
				expected = RoleUser
			}
			if item.Role != expected || strings.TrimSpace(item.Content) == "" {
				return fmt.Errorf("turns[%d].messages[%d] is not a complete turn message", index, messageIndex)
			}
		}

		key := ref.Key()
		if existing, ok := c.turns[key]; ok {
			if !reflect.DeepEqual(existing.turn, turn) {
				return fmt.Errorf("turns[%d] conflicts with existing turn %q", index, turn.ID)
			}
			continue
		}
		c.turns[key] = corpusTurn{turn: cloneConversationTurn(turn), order: c.nextOrder}
		c.nextOrder++
	}
	return nil
}

// Resolve returns complete turns in reference order and rejects unknown refs.
func (c *BatchCorpus) Resolve(refs []SourceTurnRef) ([]ConversationTurn, error) {
	if c == nil {
		return nil, fmt.Errorf("batch corpus is required")
	}
	turns := make([]ConversationTurn, 0, len(refs))
	seen := make(map[string]struct{}, len(refs))
	for index, ref := range refs {
		if err := ref.Validate(); err != nil {
			return nil, fmt.Errorf("turn refs[%d]: %w", index, err)
		}
		key := ref.Key()
		if _, duplicate := seen[key]; duplicate {
			continue
		}
		seen[key] = struct{}{}
		entry, ok := c.turns[key]
		if !ok {
			return nil, fmt.Errorf("turn refs[%d] %q is not present in the batch corpus", index, ref.TurnID)
		}
		turns = append(turns, cloneConversationTurn(entry.turn))
	}
	return turns, nil
}

// Excerpts groups selected turns by source conversation and restores their
// original order. Conversations never get interleaved into a synthetic dialog.
func (c *BatchCorpus) Excerpts(refs []SourceTurnRef) ([]ConversationExcerpt, error) {
	if c == nil {
		return nil, fmt.Errorf("batch corpus is required")
	}
	type selectedTurn struct {
		ref   SourceTurnRef
		entry corpusTurn
	}
	selected := make([]selectedTurn, 0, len(refs))
	seen := make(map[string]struct{}, len(refs))
	for index, ref := range refs {
		if err := ref.Validate(); err != nil {
			return nil, fmt.Errorf("turn refs[%d]: %w", index, err)
		}
		key := ref.Key()
		if _, duplicate := seen[key]; duplicate {
			continue
		}
		seen[key] = struct{}{}
		entry, ok := c.turns[key]
		if !ok {
			return nil, fmt.Errorf("turn refs[%d] %q is not present in the batch corpus", index, ref.TurnID)
		}
		selected = append(selected, selectedTurn{ref: ref, entry: entry})
	}
	sort.SliceStable(selected, func(i, j int) bool { return selected[i].entry.order < selected[j].entry.order })

	type orderedExcerpt struct {
		excerpt    ConversationExcerpt
		firstOrder int
		latestAt   time.Time
	}
	excerpts := make([]orderedExcerpt, 0)
	byConversation := make(map[string]int)
	for _, item := range selected {
		conversationKey := string(item.ref.Source) + "\x00" + item.ref.ConversationID
		excerptIndex, exists := byConversation[conversationKey]
		if !exists {
			excerptIndex = len(excerpts)
			byConversation[conversationKey] = excerptIndex
			excerpts = append(excerpts, orderedExcerpt{excerpt: ConversationExcerpt{Source: item.ref.Source, ConversationID: item.ref.ConversationID}, firstOrder: item.entry.order})
		}
		excerpts[excerptIndex].excerpt.Turns = append(excerpts[excerptIndex].excerpt.Turns, cloneConversationTurn(item.entry.turn))
		if occurredAt := item.entry.turn.OccurredAt(); occurredAt.After(excerpts[excerptIndex].latestAt) {
			excerpts[excerptIndex].latestAt = occurredAt
		}
	}
	for index := range excerpts {
		sort.SliceStable(excerpts[index].excerpt.Turns, func(i, j int) bool {
			return excerpts[index].excerpt.Turns[i].Index < excerpts[index].excerpt.Turns[j].Index
		})
	}
	sort.SliceStable(excerpts, func(i, j int) bool {
		leftKnown, rightKnown := !excerpts[i].latestAt.IsZero(), !excerpts[j].latestAt.IsZero()
		if leftKnown && rightKnown && !excerpts[i].latestAt.Equal(excerpts[j].latestAt) {
			return excerpts[i].latestAt.Before(excerpts[j].latestAt)
		}
		if leftKnown != rightKnown {
			return !leftKnown
		}
		return excerpts[i].firstOrder < excerpts[j].firstOrder
	})
	result := make([]ConversationExcerpt, len(excerpts))
	for index := range excerpts {
		result[index] = excerpts[index].excerpt
	}
	return result, nil
}

func cloneConversationTurns(turns []ConversationTurn) []ConversationTurn {
	result := make([]ConversationTurn, len(turns))
	for index, turn := range turns {
		result[index] = cloneConversationTurn(turn)
	}
	return result
}

func cloneConversationTurn(turn ConversationTurn) ConversationTurn {
	return ConversationTurn{ID: turn.ID, Index: turn.Index, Messages: append([]ConversationMessage(nil), turn.Messages...)}
}
