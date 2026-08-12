package processing

import "fmt"

const UnitFragmentDeduperVersion = "unit-fragment-deduper-v1"

// DeduplicateUnitFragments removes only exact overlap duplicates. UnitTitle is
// model output and is not treated as proof that two fragments are one Unit.
func DeduplicateUnitFragments(fragments []UnitFragment) ([]UnitFragment, error) {
	result := make([]UnitFragment, 0, len(fragments))
	seenFragments := make(map[string]struct{}, len(fragments))
	for index, fragment := range fragments {
		if err := fragment.Validate(); err != nil {
			return nil, fmt.Errorf("fragments[%d]: %w", index, err)
		}
		if _, duplicate := seenFragments[fragment.FragmentID]; duplicate {
			continue
		}
		seenFragments[fragment.FragmentID] = struct{}{}
		result = append(result, fragment)
	}
	return result, nil
}

func unitGroupKey(destination Destination, unitTitle string) string {
	return string(destination.Type) + "\x00" + normalizeStructurerContent(destination.Name) + "\x00" + normalizeStructurerContent(unitTitle)
}
