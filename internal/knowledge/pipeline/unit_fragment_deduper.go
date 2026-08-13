package pipeline

import "fmt"

const UnitFragmentDeduperVersion = "unit-fragment-deduper-v1"

// DeduplicateUnitFragments 按 FragmentID 去重，保留首次出现的 Fragment。
// UnitTitle 和内容相同不足以证明两个 Fragment 属于同一个 Unit。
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
