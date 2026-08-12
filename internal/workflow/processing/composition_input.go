package processing

import (
	"errors"
	"fmt"
	"unicode/utf8"
)

var ErrCompositionInputOverflow = errors.New("unit composition source exceeds context budget")

type UnitCompositionInput struct {
	Destination  Destination           `json:"destination"`
	UnitTitle    string                `json:"unit_title"`
	ExistingBody string                `json:"existing_body"`
	Fragments    []UnitFragment        `json:"fragments"`
	Sources      []ConversationExcerpt `json:"sources"`
}

// BuildUnitCompositionInput restores every referenced complete Turn. It never
// truncates a conversation silently; callers keep the old Markdown unchanged
// when the configured source budget is exceeded.
func BuildUnitCompositionInput(group UnitGroup, corpus *BatchCorpus, maxSourceRunes int) (UnitCompositionInput, error) {
	if err := group.Validate(); err != nil {
		return UnitCompositionInput{}, err
	}
	refs := make([]SourceTurnRef, 0)
	seen := make(map[string]struct{})
	for _, fragment := range group.Fragments {
		for _, ref := range UnitFragmentTurnRefs(fragment) {
			if _, duplicate := seen[ref.Key()]; duplicate {
				continue
			}
			seen[ref.Key()] = struct{}{}
			refs = append(refs, ref)
		}
	}
	excerpts, err := corpus.Excerpts(refs)
	if err != nil {
		return UnitCompositionInput{}, fmt.Errorf("restore composition turns: %w", err)
	}
	if maxSourceRunes > 0 {
		total := 0
		for _, excerpt := range excerpts {
			for _, turn := range excerpt.Turns {
				for _, item := range turn.Messages {
					total += utf8.RuneCountInString(item.Content)
				}
			}
		}
		if total > maxSourceRunes {
			return UnitCompositionInput{}, fmt.Errorf("%w: got %d runes, limit %d", ErrCompositionInputOverflow, total, maxSourceRunes)
		}
	}
	existingBody := ""
	if group.ExistingUnit != nil {
		existingBody = group.ExistingUnit.BodyMarkdown
	}
	return UnitCompositionInput{Destination: group.Destination, UnitTitle: group.UnitTitle, ExistingBody: existingBody, Fragments: append([]UnitFragment(nil), group.Fragments...), Sources: excerpts}, nil
}

func compositionItemIDs(fragments []UnitFragment) []string {
	result := make([]string, 0)
	seen := make(map[string]struct{})
	for _, fragment := range fragments {
		for _, id := range fragmentItemIDs(fragment) {
			if _, duplicate := seen[id]; duplicate {
				continue
			}
			seen[id] = struct{}{}
			result = append(result, id)
		}
	}
	return result
}
