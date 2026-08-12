package processing

import "testing"

func TestDeduplicateUnitFragmentsRemovesOnlyExactOverlap(t *testing.T) {
	first := testUnitFragment("fragment-1", "MySQL", "索引", "最左前缀", "message-1")
	second := testUnitFragment("fragment-2", "mysql", "索引", "覆盖索引", "message-2")
	fragments, err := DeduplicateUnitFragments([]UnitFragment{first, first, second})
	if err != nil {
		t.Fatal(err)
	}
	if len(fragments) != 2 || fragments[0].FragmentID != first.FragmentID || fragments[1].FragmentID != second.FragmentID {
		t.Fatalf("unexpected fragments: %#v", fragments)
	}
}

func TestDeduplicateUnitFragmentsDoesNotMergeEqualTitles(t *testing.T) {
	fragments, err := DeduplicateUnitFragments([]UnitFragment{
		testUnitFragment("fragment-1", "MySQL", "索引", "B+ Tree 索引", "message-1"),
		testUnitFragment("fragment-2", "MySQL", "索引", "全文索引", "message-2"),
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(fragments) != 2 {
		t.Fatalf("got %d fragments, want 2: %#v", len(fragments), fragments)
	}
}

func testUnitFragment(id, destinationName, unitTitle, knowledge, messageID string) UnitFragment {
	return UnitFragment{
		FragmentID:  id,
		Destination: Destination{Type: DestinationTopic, Name: destinationName},
		UnitTitle:   unitTitle,
		Summary:     knowledge,
		Knowledge: []SourcedText{{
			ItemID: "item-" + messageID, Content: knowledge,
			TurnRefs: []SourceTurnRef{{Source: SourceCodex, ConversationID: "conversation-1", TurnID: "codex:" + messageID}},
		}},
		Decisions: []SourcedDecision{},
		Tasks:     []SourcedTask{},
		Progress:  []SourcedText{},
		Questions: []SourcedText{},
	}
}
