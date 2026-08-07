package processing

import "testing"

func TestGroupUnitFragmentsDeduplicatesOverlapAndMergesSameUnit(t *testing.T) {
	first := testUnitFragment("fragment-1", "MySQL", "索引", "最左前缀", "message-1")
	second := testUnitFragment("fragment-2", "mysql", "索引", "覆盖索引", "message-2")
	groups, err := GroupUnitFragments([]UnitFragment{first, first, second})
	if err != nil {
		t.Fatal(err)
	}
	if len(groups) != 1 || len(groups[0].Fragments) != 2 {
		t.Fatalf("unexpected groups: %#v", groups)
	}
	if groups[0].ID == "" || groups[0].Destination.Name != "MySQL" || groups[0].UnitTitle != "索引" {
		t.Fatalf("unexpected group identity: %#v", groups[0])
	}
}

func TestGroupUnitFragmentsKeepsDifferentUnitsSeparate(t *testing.T) {
	groups, err := GroupUnitFragments([]UnitFragment{
		testUnitFragment("fragment-1", "MySQL", "索引", "知识一", "message-1"),
		testUnitFragment("fragment-2", "MySQL", "事务", "知识二", "message-2"),
		testUnitFragment("fragment-3", "Redis", "一致性", "知识三", "message-3"),
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(groups) != 3 {
		t.Fatalf("got %d groups, want 3: %#v", len(groups), groups)
	}
}

func testUnitFragment(id, destinationName, unitTitle, knowledge, messageID string) UnitFragment {
	return UnitFragment{
		FragmentID:  id,
		Destination: Destination{Type: DestinationTopic, Name: destinationName},
		UnitTitle:   unitTitle,
		Summary:     knowledge,
		Knowledge:   []string{knowledge},
		Decisions:   []Decision{},
		Tasks:       []Task{},
		Progress:    []string{},
		Questions:   []string{},
		Evidence: []EvidenceRef{{
			Message: SourceMessageRef{Source: SourceCodex, ConversationID: "conversation-1", MessageID: messageID},
			Quote:   knowledge,
		}},
	}
}
