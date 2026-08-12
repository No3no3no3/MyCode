package processing

import (
	"context"
	"errors"
	"strings"
	"testing"

	"mycode/internal/core/message"
)

func TestConversationStructurerProducesMultipleSourcedUnits(t *testing.T) {
	window := structurerTestWindow()
	output := rawStructurerOutput{Units: []rawUnitFragment{
		{
			Destination: Destination{Type: DestinationTopic, Name: "MySQL"}, UnitTitle: "索引", Summary: "讨论联合索引和最左前缀。",
			Knowledge: []rawStructurerText{{Content: "联合索引遵循最左前缀规则。", TurnIDs: []string{"codex:user-index"}}},
			Decisions: []rawStructurerDecision{}, Tasks: []rawStructurerTask{}, Progress: []rawStructurerText{}, Questions: []rawStructurerText{},
		},
		{
			Destination: Destination{Type: DestinationTopic, Name: "MySQL"}, UnitTitle: "事务", Summary: "讨论事务隔离级别。",
			Knowledge: []rawStructurerText{{Content: "MySQL 支持多个事务隔离级别。", TurnIDs: []string{"codex:user-transaction"}}},
			Decisions: []rawStructurerDecision{}, Tasks: []rawStructurerTask{}, Progress: []rawStructurerText{}, Questions: []rawStructurerText{},
		},
	}}
	generator := &fakeStructuredGenerator{responses: []message.StructuredResponse{completedStructuredResponse(t, output)}}
	structurer, err := NewConversationStructurer(generator)
	if err != nil {
		t.Fatal(err)
	}

	fragments, err := structurer.Structure(context.Background(), window)
	if err != nil {
		t.Fatalf("Structure failed: %v", err)
	}
	if structurer.Version() != ConversationStructurerVersion {
		t.Fatalf("Version = %q", structurer.Version())
	}
	if len(fragments) != 2 || fragments[0].UnitTitle != "索引" || fragments[1].UnitTitle != "事务" {
		t.Fatalf("unexpected fragments: %#v", fragments)
	}
	if fragments[0].FragmentID == "" || fragments[0].FragmentID == fragments[1].FragmentID {
		t.Fatalf("fragment IDs are not deterministic identities: %#v", fragments)
	}
	if got := fragments[0].Knowledge[0].TurnRefs[0]; got.Source != SourceCodex || got.ConversationID != window.ConversationID || got.TurnID != "codex:user-index" {
		t.Fatalf("turn id was not mapped to source identity: %#v", got)
	}
	if fragments[0].Knowledge[0].ItemID == "" {
		t.Fatal("item id was not assigned by code")
	}
	if len(generator.requests) != 1 || generator.requests[0].Schema.Name != "conversation_unit_fragments_v2" {
		t.Fatalf("unexpected structured request: %#v", generator.requests)
	}
	prompt := generator.requests[0].Messages[0].Content
	for _, required := range []string{"多个独立的 Unit Fragment", "MySQL/索引", "最小充分完整 Turn 集合", "不要生成 fragment_id 或 item_id"} {
		if !strings.Contains(prompt, required) {
			t.Fatalf("structurer prompt is missing %q", required)
		}
	}
	payload := generator.requests[0].Messages[1].Content
	for _, required := range []string{`"turn_id":"codex:user-index"`, `"message_id":"assistant-transaction"`} {
		if !strings.Contains(payload, required) {
			t.Fatalf("structurer input is missing %q: %s", required, payload)
		}
	}
	if strings.Contains(payload, "message_index") {
		t.Fatalf("legacy message_index leaked into V2 input: %s", payload)
	}
}

func TestConversationStructurerKeepsMultiTurnContextPerItem(t *testing.T) {
	window := structurerTestWindow()
	output := rawStructurerOutput{Units: []rawUnitFragment{{
		Destination: Destination{Type: DestinationTopic, Name: "MySQL"}, UnitTitle: "索引", Summary: "综合两轮讨论。",
		Knowledge: []rawStructurerText{{Content: "事务讨论澄清了索引边界。", TurnIDs: []string{"codex:user-index", "codex:user-transaction"}}},
		Decisions: []rawStructurerDecision{}, Tasks: []rawStructurerTask{}, Progress: []rawStructurerText{}, Questions: []rawStructurerText{},
	}}}
	structurer, _ := NewConversationStructurer(&fakeStructuredGenerator{responses: []message.StructuredResponse{completedStructuredResponse(t, output)}})
	fragments, err := structurer.Structure(context.Background(), window)
	if err != nil {
		t.Fatalf("Structure failed: %v", err)
	}
	if got := len(fragments[0].Knowledge[0].TurnRefs); got != 2 {
		t.Fatalf("turn refs = %d, want 2", got)
	}
}

func TestStableFragmentIDIncludesTypedContentAndTurnRefs(t *testing.T) {
	window := structurerTestWindow()
	base := rawUnitFragment{
		Destination: Destination{Type: DestinationTopic, Name: "MySQL"}, UnitTitle: "索引", Summary: "摘要。",
		Knowledge: []rawStructurerText{{Content: "内容一", TurnIDs: []string{"codex:user-index"}}},
		Decisions: []rawStructurerDecision{}, Tasks: []rawStructurerTask{}, Progress: []rawStructurerText{}, Questions: []rawStructurerText{},
	}
	first := unitFragmentsFromRaw(window, []rawUnitFragment{base})[0]
	repeated := unitFragmentsFromRaw(window, []rawUnitFragment{base})[0]
	changed := base
	changed.Knowledge = []rawStructurerText{{Content: "内容二", TurnIDs: []string{"codex:user-index"}}}
	second := unitFragmentsFromRaw(window, []rawUnitFragment{changed})[0]
	if first.FragmentID != repeated.FragmentID {
		t.Fatalf("same extraction produced different IDs: %q %q", first.FragmentID, repeated.FragmentID)
	}
	if first.FragmentID == second.FragmentID {
		t.Fatal("different item content produced the same fragment ID")
	}
}

func TestConversationStructurerAcceptsDirectUserDecision(t *testing.T) {
	window := ConversationWindow{Source: SourceCodex, ConversationID: "conversation-decision", ConversationTitle: "Analyzer", Index: 0, Turns: []ConversationTurn{{
		ID: "codex:user-decision", Messages: []ConversationMessage{{MessageID: "user-decision", Role: RoleUser, Content: "就采用 ConversationWindow 作为 Structurer 输入。"}, {MessageID: "assistant-decision", Role: RoleAssistant, Content: "明白。"}},
	}}}
	output := rawStructurerOutput{Units: []rawUnitFragment{{
		Destination: Destination{Type: DestinationProject, Name: "个人 AI 对话知识库助手"}, UnitTitle: "Conversation Structurer", Summary: "确定 Structurer 的输入边界。",
		Knowledge: []rawStructurerText{}, Decisions: []rawStructurerDecision{{Content: "采用 ConversationWindow 作为 Structurer 输入。", Status: DecisionActive, Reason: "", TurnIDs: []string{"codex:user-decision"}}},
		Tasks: []rawStructurerTask{}, Progress: []rawStructurerText{}, Questions: []rawStructurerText{},
	}}}
	structurer, _ := NewConversationStructurer(&fakeStructuredGenerator{responses: []message.StructuredResponse{completedStructuredResponse(t, output)}})
	fragments, err := structurer.Structure(context.Background(), window)
	if err != nil {
		t.Fatalf("Structure failed: %v", err)
	}
	if len(fragments) != 1 || len(fragments[0].Decisions) != 1 || fragments[0].Decisions[0].Status != DecisionActive {
		t.Fatalf("direct user decision was not retained: %#v", fragments)
	}
}

func TestConversationStructurerRepairsUnknownTurnID(t *testing.T) {
	window := structurerTestWindow()
	invalid := rawStructurerOutput{Units: []rawUnitFragment{{
		Destination: Destination{Type: DestinationTopic, Name: "MySQL"}, UnitTitle: "索引", Summary: "讨论联合索引。",
		Knowledge: []rawStructurerText{{Content: "联合索引遵循最左前缀规则。", TurnIDs: []string{"invented-turn"}}},
		Decisions: []rawStructurerDecision{}, Tasks: []rawStructurerTask{}, Progress: []rawStructurerText{}, Questions: []rawStructurerText{},
	}}}
	repaired := invalid
	repaired.Units = append([]rawUnitFragment(nil), invalid.Units...)
	repaired.Units[0].Knowledge = append([]rawStructurerText(nil), invalid.Units[0].Knowledge...)
	repaired.Units[0].Knowledge[0].TurnIDs = []string{"codex:user-index"}
	generator := &fakeStructuredGenerator{responses: []message.StructuredResponse{completedStructuredResponse(t, invalid), completedStructuredResponse(t, repaired)}}
	structurer, _ := NewConversationStructurer(generator)
	fragments, err := structurer.Structure(context.Background(), window)
	if err != nil {
		t.Fatalf("Structure failed after repair: %v", err)
	}
	if len(fragments) != 1 || len(generator.requests) != 2 {
		t.Fatalf("unexpected repaired result: fragments=%#v calls=%d", fragments, len(generator.requests))
	}
	for _, required := range []string{"turn_ids", "当前 Window 原样复制", "删除整个 Unit"} {
		if !strings.Contains(generator.requests[1].Messages[3].Content, required) {
			t.Fatalf("repair prompt is missing %q", required)
		}
	}
}

func TestConversationStructurerRejectsTopicExecutionState(t *testing.T) {
	window := structurerTestWindow()
	output := rawStructurerOutput{Units: []rawUnitFragment{{
		Destination: Destination{Type: DestinationTopic, Name: "MySQL"}, UnitTitle: "索引", Summary: "错误的 Topic。",
		Knowledge: []rawStructurerText{}, Decisions: []rawStructurerDecision{}, Tasks: []rawStructurerTask{},
		Progress: []rawStructurerText{{Content: "代码已经完成。", TurnIDs: []string{"codex:user-index"}}}, Questions: []rawStructurerText{},
	}}}
	if err := validateRawStructurerOutput(output, window); err == nil || !strings.Contains(err.Error(), "topic must not contain") {
		t.Fatalf("unexpected validation error: %v", err)
	}
}

func TestConversationStructurerAllowsOneTurnToSupportDifferentUnits(t *testing.T) {
	window := structurerTestWindow()
	sharedTurn := []string{"codex:user-index"}
	output := rawStructurerOutput{Units: []rawUnitFragment{
		{Destination: Destination{Type: DestinationTopic, Name: "MySQL"}, UnitTitle: "索引", Summary: "索引。", Knowledge: []rawStructurerText{{Content: "知识一", TurnIDs: sharedTurn}}, Decisions: []rawStructurerDecision{}, Tasks: []rawStructurerTask{}, Progress: []rawStructurerText{}, Questions: []rawStructurerText{}},
		{Destination: Destination{Type: DestinationProject, Name: "项目"}, UnitTitle: "实现", Summary: "实现。", Knowledge: []rawStructurerText{{Content: "知识二", TurnIDs: sharedTurn}}, Decisions: []rawStructurerDecision{}, Tasks: []rawStructurerTask{}, Progress: []rawStructurerText{}, Questions: []rawStructurerText{}},
	}}
	if err := validateRawStructurerOutput(output, window); err != nil {
		t.Fatalf("shared context turn should be valid: %v", err)
	}
}

func TestConversationStructurerReturnsNoFragmentsOutcome(t *testing.T) {
	structurer, _ := NewConversationStructurer(&fakeStructuredGenerator{responses: []message.StructuredResponse{completedStructuredResponse(t, rawStructurerOutput{Units: []rawUnitFragment{}})}})
	_, err := structurer.Structure(context.Background(), structurerTestWindow())
	if !errors.Is(err, ErrNoUnitFragments) {
		t.Fatalf("error = %v, want ErrNoUnitFragments", err)
	}
}

func TestConversationStructurerHandlesTerminalStatuses(t *testing.T) {
	t.Run("refused", func(t *testing.T) {
		generator := &fakeStructuredGenerator{responses: []message.StructuredResponse{{Status: message.StructuredOutputRefused, Refusal: "cannot process"}}}
		structurer, _ := NewConversationStructurer(generator)
		_, err := structurer.Structure(context.Background(), structurerTestWindow())
		if !errors.Is(err, ErrStructurerRefused) || len(generator.requests) != 1 {
			t.Fatalf("error=%v calls=%d", err, len(generator.requests))
		}
	})
	t.Run("truncated", func(t *testing.T) {
		generator := &fakeStructuredGenerator{responses: []message.StructuredResponse{{Status: message.StructuredOutputTruncated, Diagnostics: message.StructuredDiagnostics{StopReason: "length"}}}}
		structurer, _ := NewConversationStructurer(generator)
		_, err := structurer.Structure(context.Background(), structurerTestWindow())
		if !errors.Is(err, ErrStructurerTruncated) || len(generator.requests) != 1 {
			t.Fatalf("error=%v calls=%d", err, len(generator.requests))
		}
	})
}

func TestConversationStructurerRepairsAtMostOnce(t *testing.T) {
	invalid := rawStructurerOutput{Units: []rawUnitFragment{{
		Destination: Destination{Type: DestinationTopic, Name: "MySQL"}, UnitTitle: "索引", Summary: "",
		Knowledge: []rawStructurerText{{Content: "内容", TurnIDs: []string{"codex:user-index"}}}, Decisions: []rawStructurerDecision{}, Tasks: []rawStructurerTask{}, Progress: []rawStructurerText{}, Questions: []rawStructurerText{},
	}}}
	generator := &fakeStructuredGenerator{responses: []message.StructuredResponse{completedStructuredResponse(t, invalid), completedStructuredResponse(t, invalid)}}
	structurer, _ := NewConversationStructurer(generator)
	_, err := structurer.Structure(context.Background(), structurerTestWindow())
	if err == nil || !strings.Contains(err.Error(), "remained invalid after one repair") || len(generator.requests) != 2 {
		t.Fatalf("error=%v calls=%d", err, len(generator.requests))
	}
}

func TestConversationStructurerSalvagesTurnIDsAfterOneRepair(t *testing.T) {
	window := structurerTestWindow()
	invalid := rawStructurerOutput{Units: []rawUnitFragment{{
		Destination: Destination{Type: DestinationTopic, Name: "MySQL"}, UnitTitle: "索引", Summary: "索引。",
		Knowledge: []rawStructurerText{{Content: "联合索引知识。", TurnIDs: []string{"codex:user-index", "outside-window", "codex:user-index"}}},
		Decisions: []rawStructurerDecision{}, Tasks: []rawStructurerTask{}, Progress: []rawStructurerText{}, Questions: []rawStructurerText{},
	}}}
	generator := &fakeStructuredGenerator{responses: []message.StructuredResponse{completedStructuredResponse(t, invalid), completedStructuredResponse(t, invalid)}}
	structurer, _ := NewConversationStructurer(generator)
	fragments, err := structurer.Structure(context.Background(), window)
	if err != nil {
		t.Fatal(err)
	}
	if len(generator.requests) != 2 || len(fragments) != 1 || len(fragments[0].Knowledge[0].TurnRefs) != 1 || fragments[0].Knowledge[0].TurnRefs[0].TurnID != "codex:user-index" {
		t.Fatalf("unexpected salvaged fragments: %#v calls=%d", fragments, len(generator.requests))
	}
}

func structurerTestWindow() ConversationWindow {
	return ConversationWindow{Source: SourceCodex, ConversationID: "conversation-structurer", ConversationTitle: "MySQL 知识", Index: 0, Turns: []ConversationTurn{
		{ID: "codex:user-index", Messages: []ConversationMessage{{MessageID: "user-index", Role: RoleUser, Content: "MySQL 联合索引是什么？"}, {MessageID: "assistant-index", Role: RoleAssistant, Content: "联合索引遵循最左前缀规则。"}}},
		{ID: "codex:user-transaction", Messages: []ConversationMessage{{MessageID: "user-transaction", Role: RoleUser, Content: "MySQL 事务隔离级别有哪些？"}, {MessageID: "assistant-transaction", Role: RoleAssistant, Content: "MySQL 支持多个事务隔离级别。"}}},
	}}
}
