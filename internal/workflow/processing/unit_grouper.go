package processing

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
)

const UnitGrouperVersion = "unit-grouper-v1"

// UnitGroup contains all distinct fragments from the current processing batch
// that share one normalized Destination and Unit title.
type UnitGroup struct {
	ID          string         `json:"id"`
	Destination Destination    `json:"destination"`
	UnitTitle   string         `json:"unit_title"`
	Fragments   []UnitFragment `json:"fragments"`
}

func (g UnitGroup) Validate() error {
	if g.ID == "" {
		return fmt.Errorf("unit group id is required")
	}
	if err := g.Destination.Validate(); err != nil {
		return fmt.Errorf("destination: %w", err)
	}
	if err := validateUnitTitle(g.UnitTitle); err != nil {
		return err
	}
	if expected := stableUnitGroupID(unitGroupKey(g.Destination, g.UnitTitle)); g.ID != expected {
		return fmt.Errorf("unit group id %q does not match stable id %q", g.ID, expected)
	}
	if len(g.Fragments) == 0 {
		return fmt.Errorf("unit group fragments are required")
	}
	seen := make(map[string]struct{}, len(g.Fragments))
	key := unitGroupKey(g.Destination, g.UnitTitle)
	for index, fragment := range g.Fragments {
		if err := fragment.Validate(); err != nil {
			return fmt.Errorf("fragments[%d]: %w", index, err)
		}
		if unitGroupKey(fragment.Destination, fragment.UnitTitle) != key {
			return fmt.Errorf("fragments[%d] belongs to a different unit", index)
		}
		if _, exists := seen[fragment.FragmentID]; exists {
			return fmt.Errorf("fragments[%d] duplicates fragment %q", index, fragment.FragmentID)
		}
		seen[fragment.FragmentID] = struct{}{}
	}
	return nil
}

// GroupUnitFragments first removes exact overlap duplicates by FragmentID and
// then groups the remaining fragments by a deterministic normalized Unit key.
// Semantic alias matching belongs to the Evidence Note lookup stage.
func GroupUnitFragments(fragments []UnitFragment) ([]UnitGroup, error) {
	groups := make([]UnitGroup, 0)
	groupByKey := make(map[string]int)
	seenFragments := make(map[string]struct{}, len(fragments))
	for index, fragment := range fragments {
		if err := fragment.Validate(); err != nil {
			return nil, fmt.Errorf("fragments[%d]: %w", index, err)
		}
		if _, duplicate := seenFragments[fragment.FragmentID]; duplicate {
			continue
		}
		seenFragments[fragment.FragmentID] = struct{}{}

		key := unitGroupKey(fragment.Destination, fragment.UnitTitle)
		groupIndex, exists := groupByKey[key]
		if !exists {
			groupIndex = len(groups)
			groupByKey[key] = groupIndex
			groups = append(groups, UnitGroup{
				ID:          stableUnitGroupID(key),
				Destination: fragment.Destination,
				UnitTitle:   fragment.UnitTitle,
			})
		}
		groups[groupIndex].Fragments = append(groups[groupIndex].Fragments, fragment)
	}
	for index := range groups {
		if err := groups[index].Validate(); err != nil {
			return nil, fmt.Errorf("groups[%d]: %w", index, err)
		}
	}
	return groups, nil
}

func unitGroupKey(destination Destination, unitTitle string) string {
	return string(destination.Type) + "\x00" + normalizeStructurerContent(destination.Name) + "\x00" + normalizeStructurerContent(unitTitle)
}

func stableUnitGroupID(key string) string {
	digest := sha256.Sum256([]byte(key))
	return "unit-" + hex.EncodeToString(digest[:8])
}
