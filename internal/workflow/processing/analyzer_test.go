package processing

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"

	"mycode/internal/core/message"
)

type fakeStructuredGenerator struct {
	responses []message.StructuredResponse
	errors    []error
	requests  []message.StructuredRequest
}

func (f *fakeStructuredGenerator) GenerateStructured(_ context.Context, request message.StructuredRequest) (message.StructuredResponse, error) {
	f.requests = append(f.requests, request)
	if err := request.Validate(); err != nil {
		return message.StructuredResponse{}, fmt.Errorf("invalid structured request: %w", err)
	}
	index := len(f.requests) - 1
	if index < len(f.errors) && f.errors[index] != nil {
		return message.StructuredResponse{}, f.errors[index]
	}
	if index >= len(f.responses) {
		return message.StructuredResponse{}, fmt.Errorf("unexpected structured generation call %d", index+1)
	}
	return f.responses[index], nil
}

func TestAnalyzerTwoStageSuccess(t *testing.T) {
	conversation := analyzerTestConversation()
	extraction := emptyEvidenceExtraction()
	extraction.DestinationSignals = []rawDestinationSignal{{
		Kind: destinationProjectGoal,
		Name: "个人知识助手",
		Refs: []evidenceRef{{MessageIndex: 2, Quote: "个人知识助手"}},
	}}
	extraction.Knowledge = []rawEvidenceItem{{
		Content: "Decision 写入知识库需要保守。",
		Refs:    []evidenceRef{{MessageIndex: 1, Quote: "错误 Decision 会长期污染知识库"}},
	}}
	extraction.Decisions = []rawDecisionCandidate{{
		Content:            "采用两阶段 Analyzer。",
		Signal:             decisionAccepted,
		ContentRefs:        []evidenceRef{{MessageIndex: 1, Quote: "采用两阶段 Analyzer"}},
		ResolutionRefs:     []evidenceRef{{MessageIndex: 1, Quote: "可以，采用两阶段 Analyzer"}},
		Reason:             "错误 Decision 会长期污染知识库。",
		ReasonRefs:         []evidenceRef{{MessageIndex: 1, Quote: "因为错误 Decision 会长期污染知识库"}},
		ReplacementContent: "",
		ReplacementRefs:    []evidenceRef{},
	}}
	extraction.Tasks = []rawTaskCandidate{{
		Content:     "实现个人知识助手的 Analyzer。",
		Signal:      taskCommitted,
		Durability:  taskDurable,
		ContentRefs: []evidenceRef{{MessageIndex: 2, Quote: "实现个人知识助手的 Analyzer"}},
		StatusRefs:  []evidenceRef{{MessageIndex: 2, Quote: "下一步实现"}},
	}}
	extraction.Progress = []rawEvidenceItem{{
		Content: "T06 已经完成。",
		Refs:    []evidenceRef{{MessageIndex: 3, Quote: "T06 已经完成"}},
	}}
	extraction.Questions = []rawQuestionCandidate{{
		Content:    "如何评测 Decision Precision？",
		State:      questionUnresolved,
		AskRefs:    []evidenceRef{{MessageIndex: 4, Quote: "如何评测 Decision Precision"}},
		AnswerRefs: []evidenceRef{},
	}}

	grounded := groundedRecord{
		Title: "T07 两阶段 Analyzer",
		Summary: groundedText{
			Content:     "确定采用有证据约束的两阶段 Analyzer，并开始实现。",
			EvidenceIDs: []string{"decision-1", "task-1"},
		},
		Destination: groundedDestination{
			Type: DestinationProject, Name: "个人知识助手", EvidenceIDs: []string{"destination-1"},
		},
		Knowledge: []groundedText{{
			Content: "Decision 写入知识库需要保守。", EvidenceIDs: []string{"knowledge-1"},
		}},
		Decisions: []groundedDecision{{
			Content: "采用两阶段 Analyzer。", Reason: "错误 Decision 会长期污染知识库。", Status: DecisionActive,
			EvidenceIDs: []string{"decision-1"}, ReasonEvidenceIDs: []string{"decision-1"},
		}},
		Tasks: []groundedTask{{
			Content: "实现个人知识助手的 Analyzer。", Status: TaskTodo, EvidenceIDs: []string{"task-1"},
		}},
		Progress: []groundedText{{Content: "T06 已经完成。", EvidenceIDs: []string{"progress-1"}}},
		Questions: []groundedText{{
			Content: "如何评测 Decision Precision？", EvidenceIDs: []string{"question-1"},
		}},
	}

	evidenceGenerator := &fakeStructuredGenerator{responses: []message.StructuredResponse{completedStructuredResponse(t, extraction)}}
	synthesisGenerator := &fakeStructuredGenerator{responses: []message.StructuredResponse{completedStructuredResponse(t, grounded)}}
	analyzer, err := NewAnalyzer(evidenceGenerator, synthesisGenerator)
	if err != nil {
		t.Fatalf("NewAnalyzer failed: %v", err)
	}

	record, err := analyzer.Analyze(context.Background(), conversation)
	if err != nil {
		t.Fatalf("Analyze failed: %v", err)
	}
	if analyzer.Version() != AnalyzerVersion {
		t.Fatalf("Version = %q, want %q", analyzer.Version(), AnalyzerVersion)
	}
	if record.Destination.Type != DestinationProject || record.Destination.Name != "个人知识助手" {
		t.Fatalf("unexpected destination: %#v", record.Destination)
	}
	if len(record.Decisions) != 1 || record.Decisions[0].Reason == "" {
		t.Fatalf("unexpected decisions: %#v", record.Decisions)
	}
	if len(record.Tasks) != 1 || record.Tasks[0].Status != TaskTodo {
		t.Fatalf("unexpected tasks: %#v", record.Tasks)
	}
	encoded, err := json.Marshal(record)
	if err != nil {
		t.Fatalf("marshal final record: %v", err)
	}
	if strings.Contains(string(encoded), "evidence_ids") || strings.Contains(string(encoded), "message_index") {
		t.Fatalf("evidence leaked into public record: %s", encoded)
	}

	if len(evidenceGenerator.requests) != 1 || evidenceGenerator.requests[0].Schema.Name != "conversation_evidence_v1" {
		t.Fatalf("unexpected evidence requests: %#v", evidenceGenerator.requests)
	}
	if prompt := evidenceGenerator.requests[0].Messages[0].Content; !strings.Contains(prompt, "多个方案") || !strings.Contains(prompt, "conversation_only") {
		t.Fatalf("evidence prompt is missing precision boundary examples: %s", prompt)
	}
	if len(synthesisGenerator.requests) != 1 || synthesisGenerator.requests[0].Schema.Name != "conversation_record_synthesis_v1" {
		t.Fatalf("unexpected synthesis requests: %#v", synthesisGenerator.requests)
	}
	if prompt := synthesisGenerator.requests[0].Messages[0].Content; !strings.Contains(prompt, "不得提升为 active") || !strings.Contains(prompt, "User causal reason") {
		t.Fatalf("synthesis prompt is missing precision boundary examples: %s", prompt)
	}
	if !strings.Contains(synthesisGenerator.requests[0].Messages[1].Content, `"decision-1"`) {
		t.Fatalf("synthesis input did not contain deterministic evidence IDs: %s", synthesisGenerator.requests[0].Messages[1].Content)
	}
	rootSchema := evidenceGenerator.requests[0].Schema.Schema
	if rootSchema["additionalProperties"] != false {
		t.Fatalf("evidence schema must reject additional properties: %#v", rootSchema)
	}
}

func TestAnalyzerSkipsProposalOnlyEvidence(t *testing.T) {
	conversation := UnifiedConversation{
		ID: "conversation-1", Source: SourceCodex, Title: "方案建议",
		Messages: []ConversationMessage{{Role: RoleAssistant, Content: "我建议使用两阶段 Analyzer。"}},
	}
	extraction := emptyEvidenceExtraction()
	extraction.Decisions = []rawDecisionCandidate{{
		Content: "使用两阶段 Analyzer。", Signal: decisionProposed,
		ContentRefs:    []evidenceRef{{MessageIndex: 0, Quote: "建议使用两阶段 Analyzer"}},
		ResolutionRefs: []evidenceRef{}, Reason: "", ReasonRefs: []evidenceRef{},
		ReplacementContent: "", ReplacementRefs: []evidenceRef{},
	}}
	evidenceGenerator := &fakeStructuredGenerator{responses: []message.StructuredResponse{completedStructuredResponse(t, extraction)}}
	synthesisGenerator := &fakeStructuredGenerator{}
	analyzer, _ := NewAnalyzer(evidenceGenerator, synthesisGenerator)

	_, err := analyzer.Analyze(context.Background(), conversation)
	if !errors.Is(err, ErrNoExtractableContent) {
		t.Fatalf("Analyze error = %v, want ErrNoExtractableContent", err)
	}
	if len(synthesisGenerator.requests) != 0 {
		t.Fatalf("synthesis should not run for proposal-only evidence, got %d calls", len(synthesisGenerator.requests))
	}
}

func TestAnalyzerAcceptsDirectUserDeclaredDecision(t *testing.T) {
	conversation := UnifiedConversation{
		ID: "conversation-1", Source: SourceCodex, Title: "Analyzer 决策",
		Messages: []ConversationMessage{{Role: RoleUser, Content: "就采用两阶段 Analyzer，后续都按这个约束实现。"}},
	}
	declarationRef := evidenceRef{MessageIndex: 0, Quote: "就采用两阶段 Analyzer，后续都按这个约束实现"}
	extraction := emptyEvidenceExtraction()
	extraction.Decisions = []rawDecisionCandidate{{
		Content: "就采用两阶段 Analyzer，后续都按这个约束实现。", Signal: decisionAccepted,
		ContentRefs: []evidenceRef{declarationRef}, ResolutionRefs: []evidenceRef{declarationRef},
		Reason: "", ReasonRefs: []evidenceRef{}, ReplacementContent: "", ReplacementRefs: []evidenceRef{},
	}}
	grounded := inboxGroundedRecord(
		"Analyzer 决策",
		groundedText{Content: "确定采用两阶段 Analyzer。", EvidenceIDs: []string{"decision-1"}},
	)
	grounded.Decisions = []groundedDecision{{
		Content: "就采用两阶段 Analyzer，后续都按这个约束实现。", Status: DecisionActive,
		EvidenceIDs: []string{"decision-1"}, ReasonEvidenceIDs: []string{},
	}}

	evidenceGenerator := &fakeStructuredGenerator{responses: []message.StructuredResponse{completedStructuredResponse(t, extraction)}}
	synthesisGenerator := &fakeStructuredGenerator{responses: []message.StructuredResponse{completedStructuredResponse(t, grounded)}}
	analyzer, _ := NewAnalyzer(evidenceGenerator, synthesisGenerator)

	record, err := analyzer.Analyze(context.Background(), conversation)
	if err != nil {
		t.Fatalf("Analyze failed: %v", err)
	}
	if len(record.Decisions) != 1 || record.Decisions[0].Status != DecisionActive {
		t.Fatalf("direct user declaration was not retained as active decision: %#v", record.Decisions)
	}
	prompt := evidenceGenerator.requests[0].Messages[0].Content
	if !strings.Contains(prompt, "同一个 User evidenceRef") || !strings.Contains(prompt, "状态描述") {
		t.Fatalf("evidence prompt is missing direct-declaration boundaries: %s", prompt)
	}
}

func TestAnalyzerRepairExplainsAcceptedDecisionEvidenceOptions(t *testing.T) {
	conversation := UnifiedConversation{
		ID: "conversation-1", Source: SourceCodex, Title: "Analyzer 决策",
		Messages: []ConversationMessage{{Role: RoleUser, Content: "就采用两阶段 Analyzer。"}},
	}
	invalid := emptyEvidenceExtraction()
	invalid.Decisions = []rawDecisionCandidate{{
		Content: "就采用两阶段 Analyzer。", Signal: decisionAccepted,
		ContentRefs: []evidenceRef{{MessageIndex: 0, Quote: "就采用两阶段 Analyzer"}}, ResolutionRefs: []evidenceRef{},
		Reason: "", ReasonRefs: []evidenceRef{}, ReplacementContent: "", ReplacementRefs: []evidenceRef{},
	}}
	repaired := invalid
	repaired.Decisions = append([]rawDecisionCandidate(nil), invalid.Decisions...)
	repaired.Decisions[0].ResolutionRefs = []evidenceRef{{MessageIndex: 0, Quote: "就采用两阶段 Analyzer"}}
	grounded := inboxGroundedRecord(
		"Analyzer 决策",
		groundedText{Content: "确定采用两阶段 Analyzer。", EvidenceIDs: []string{"decision-1"}},
	)
	grounded.Decisions = []groundedDecision{{
		Content: "就采用两阶段 Analyzer。", Status: DecisionActive,
		EvidenceIDs: []string{"decision-1"}, ReasonEvidenceIDs: []string{},
	}}

	evidenceGenerator := &fakeStructuredGenerator{responses: []message.StructuredResponse{
		completedStructuredResponse(t, invalid),
		completedStructuredResponse(t, repaired),
	}}
	synthesisGenerator := &fakeStructuredGenerator{responses: []message.StructuredResponse{completedStructuredResponse(t, grounded)}}
	analyzer, _ := NewAnalyzer(evidenceGenerator, synthesisGenerator)

	if _, err := analyzer.Analyze(context.Background(), conversation); err != nil {
		t.Fatalf("Analyze failed after repair: %v", err)
	}
	if len(evidenceGenerator.requests) != 2 {
		t.Fatalf("evidence calls = %d, want initial call and repair", len(evidenceGenerator.requests))
	}
	repairPrompt := evidenceGenerator.requests[1].Messages[3].Content
	for _, required := range []string{"direct user-declared decision", "同一个 User evidenceRef", "proposed/unclear", "不得机械补引用"} {
		if !strings.Contains(repairPrompt, required) {
			t.Fatalf("repair prompt is missing %q: %s", required, repairPrompt)
		}
	}
}

func TestAnalyzerRepairsAssistantOnlyDecisionReason(t *testing.T) {
	conversation := UnifiedConversation{
		ID: "conversation-1", Source: SourceClaudeCode, Title: "Analyzer 选择",
		Messages: []ConversationMessage{
			{Role: RoleAssistant, Content: "我建议两阶段，因为它更加可靠。"},
			{Role: RoleUser, Content: "可以，就采用两阶段。"},
		},
	}
	invalid := emptyEvidenceExtraction()
	invalid.Decisions = []rawDecisionCandidate{{
		Content: "采用两阶段。", Signal: decisionAccepted,
		ContentRefs:        []evidenceRef{{MessageIndex: 0, Quote: "建议两阶段"}},
		ResolutionRefs:     []evidenceRef{{MessageIndex: 1, Quote: "可以，就采用两阶段"}},
		Reason:             "它更加可靠。",
		ReasonRefs:         []evidenceRef{{MessageIndex: 0, Quote: "因为它更加可靠"}},
		ReplacementContent: "",
		ReplacementRefs:    []evidenceRef{},
	}}
	repaired := invalid
	repaired.Decisions = append([]rawDecisionCandidate(nil), invalid.Decisions...)
	repaired.Decisions[0].Reason = ""
	repaired.Decisions[0].ReasonRefs = []evidenceRef{}
	grounded := inboxGroundedRecord(
		"Analyzer 选择",
		groundedText{Content: "采用两阶段。", EvidenceIDs: []string{"decision-1"}},
	)
	grounded.Decisions = []groundedDecision{{
		Content: "采用两阶段。", Reason: "", Status: DecisionActive,
		EvidenceIDs: []string{"decision-1"}, ReasonEvidenceIDs: []string{},
	}}

	evidenceGenerator := &fakeStructuredGenerator{responses: []message.StructuredResponse{
		completedStructuredResponse(t, invalid),
		completedStructuredResponse(t, repaired),
	}}
	synthesisGenerator := &fakeStructuredGenerator{responses: []message.StructuredResponse{completedStructuredResponse(t, grounded)}}
	analyzer, _ := NewAnalyzer(evidenceGenerator, synthesisGenerator)

	record, err := analyzer.Analyze(context.Background(), conversation)
	if err != nil {
		t.Fatalf("Analyze failed: %v", err)
	}
	if len(evidenceGenerator.requests) != 2 {
		t.Fatalf("evidence calls = %d, want one initial call and one repair", len(evidenceGenerator.requests))
	}
	if len(record.Decisions) != 1 || record.Decisions[0].Reason != "" {
		t.Fatalf("assistant-only reason must not survive: %#v", record.Decisions)
	}
	if len(evidenceGenerator.requests[1].Messages) != 4 ||
		!strings.Contains(evidenceGenerator.requests[1].Messages[3].Content, "user causal reference") {
		t.Fatalf("repair prompt did not contain deterministic reason failure: %#v", evidenceGenerator.requests[1].Messages)
	}
}

func TestAnalyzerRepairsPromotionOfProposedDecision(t *testing.T) {
	conversation := UnifiedConversation{
		ID: "conversation-1", Source: SourceCodex, Title: "Analyzer 知识",
		Messages: []ConversationMessage{{Role: RoleAssistant, Content: "证据引用可以提高可审计性。我建议以后加入 Reviewer。"}},
	}
	extraction := emptyEvidenceExtraction()
	extraction.Knowledge = []rawEvidenceItem{{
		Content: "证据引用可以提高可审计性。",
		Refs:    []evidenceRef{{MessageIndex: 0, Quote: "证据引用可以提高可审计性"}},
	}}
	extraction.Decisions = []rawDecisionCandidate{{
		Content: "以后加入 Reviewer。", Signal: decisionProposed,
		ContentRefs:    []evidenceRef{{MessageIndex: 0, Quote: "建议以后加入 Reviewer"}},
		ResolutionRefs: []evidenceRef{}, Reason: "", ReasonRefs: []evidenceRef{},
		ReplacementContent: "", ReplacementRefs: []evidenceRef{},
	}}
	invalid := inboxGroundedRecord(
		"Analyzer 知识",
		groundedText{Content: "证据引用可以提高可审计性。", EvidenceIDs: []string{"knowledge-1"}},
	)
	invalid.Knowledge = []groundedText{{Content: "证据引用可以提高可审计性。", EvidenceIDs: []string{"knowledge-1"}}}
	invalid.Decisions = []groundedDecision{{
		Content: "以后加入 Reviewer。", Reason: "", Status: DecisionActive,
		EvidenceIDs: []string{"decision-1"}, ReasonEvidenceIDs: []string{},
	}}
	repaired := invalid
	repaired.Decisions = []groundedDecision{}

	evidenceGenerator := &fakeStructuredGenerator{responses: []message.StructuredResponse{completedStructuredResponse(t, extraction)}}
	synthesisGenerator := &fakeStructuredGenerator{responses: []message.StructuredResponse{
		completedStructuredResponse(t, invalid),
		completedStructuredResponse(t, repaired),
	}}
	analyzer, _ := NewAnalyzer(evidenceGenerator, synthesisGenerator)

	record, err := analyzer.Analyze(context.Background(), conversation)
	if err != nil {
		t.Fatalf("Analyze failed: %v", err)
	}
	if len(synthesisGenerator.requests) != 2 {
		t.Fatalf("synthesis calls = %d, want 2", len(synthesisGenerator.requests))
	}
	if len(record.Decisions) != 0 || len(record.Knowledge) != 1 {
		t.Fatalf("proposed decision was not removed: %#v", record)
	}
}

func TestAnalyzerRejectsConversationOnlyTask(t *testing.T) {
	conversation := UnifiedConversation{
		ID: "conversation-1", Source: SourceClaudeCode, Title: "当前回合控制动作",
		Messages: []ConversationMessage{{Role: RoleAssistant, Content: "Structured Output 需要 JSON Schema。我先检查文件。"}},
	}
	extraction := emptyEvidenceExtraction()
	extraction.Knowledge = []rawEvidenceItem{{
		Content: "Structured Output 需要 JSON Schema。",
		Refs:    []evidenceRef{{MessageIndex: 0, Quote: "Structured Output 需要 JSON Schema"}},
	}}
	extraction.Tasks = []rawTaskCandidate{{
		Content: "检查文件。", Signal: taskStarted, Durability: taskConversationOnly,
		ContentRefs: []evidenceRef{{MessageIndex: 0, Quote: "我先检查文件"}},
		StatusRefs:  []evidenceRef{{MessageIndex: 0, Quote: "我先检查文件"}},
	}}
	invalid := inboxGroundedRecord(
		"当前回合控制动作",
		groundedText{Content: "Structured Output 需要 JSON Schema。", EvidenceIDs: []string{"knowledge-1"}},
	)
	invalid.Knowledge = []groundedText{{
		Content: "Structured Output 需要 JSON Schema。", EvidenceIDs: []string{"knowledge-1"},
	}}
	invalid.Tasks = []groundedTask{{Content: "检查文件。", Status: TaskInProgress, EvidenceIDs: []string{"task-1"}}}
	repaired := invalid
	repaired.Tasks = []groundedTask{}

	evidenceGenerator := &fakeStructuredGenerator{responses: []message.StructuredResponse{completedStructuredResponse(t, extraction)}}
	synthesisGenerator := &fakeStructuredGenerator{responses: []message.StructuredResponse{
		completedStructuredResponse(t, invalid), completedStructuredResponse(t, repaired),
	}}
	analyzer, _ := NewAnalyzer(evidenceGenerator, synthesisGenerator)

	record, err := analyzer.Analyze(context.Background(), conversation)
	if err != nil {
		t.Fatalf("Analyze failed: %v", err)
	}
	if len(record.Tasks) != 0 {
		t.Fatalf("conversation-only action leaked into tasks: %#v", record.Tasks)
	}
}

func TestAnalyzerRepairsTopicWithTaskToInbox(t *testing.T) {
	conversation := UnifiedConversation{
		ID: "conversation-1", Source: SourceCodex, Title: "Analyzer",
		Messages: []ConversationMessage{{Role: RoleUser, Content: "下一步实现 Analyzer，并继续研究 Analyzer 主题。"}},
	}
	extraction := emptyEvidenceExtraction()
	extraction.DestinationSignals = []rawDestinationSignal{{
		Kind: destinationTopic, Name: "Analyzer",
		Refs: []evidenceRef{{MessageIndex: 0, Quote: "Analyzer 主题"}},
	}}
	extraction.Tasks = []rawTaskCandidate{{
		Content: "实现 Analyzer。", Signal: taskCommitted, Durability: taskDurable,
		ContentRefs: []evidenceRef{{MessageIndex: 0, Quote: "实现 Analyzer"}},
		StatusRefs:  []evidenceRef{{MessageIndex: 0, Quote: "下一步实现 Analyzer"}},
	}}
	invalid := groundedRecord{
		Title:       "Analyzer",
		Summary:     groundedText{Content: "下一步实现 Analyzer。", EvidenceIDs: []string{"task-1"}},
		Destination: groundedDestination{Type: DestinationTopic, Name: "Analyzer", EvidenceIDs: []string{"destination-1"}},
		Knowledge:   []groundedText{}, Decisions: []groundedDecision{},
		Tasks:    []groundedTask{{Content: "实现 Analyzer。", Status: TaskTodo, EvidenceIDs: []string{"task-1"}}},
		Progress: []groundedText{}, Questions: []groundedText{},
	}
	repaired := invalid
	repaired.Destination = groundedDestination{Type: DestinationInbox, Name: "Analyzer", EvidenceIDs: []string{}}

	evidenceGenerator := &fakeStructuredGenerator{responses: []message.StructuredResponse{completedStructuredResponse(t, extraction)}}
	synthesisGenerator := &fakeStructuredGenerator{responses: []message.StructuredResponse{
		completedStructuredResponse(t, invalid), completedStructuredResponse(t, repaired),
	}}
	analyzer, _ := NewAnalyzer(evidenceGenerator, synthesisGenerator)

	record, err := analyzer.Analyze(context.Background(), conversation)
	if err != nil {
		t.Fatalf("Analyze failed: %v", err)
	}
	if record.Destination.Type != DestinationInbox || len(record.Tasks) != 1 {
		t.Fatalf("unexpected repaired record: %#v", record)
	}
}

func TestAnalyzerHandlesStructuredTerminalStatusesWithoutRepair(t *testing.T) {
	t.Run("evidence refusal", func(t *testing.T) {
		evidenceGenerator := &fakeStructuredGenerator{responses: []message.StructuredResponse{{
			Status: message.StructuredOutputRefused, Refusal: "cannot process",
		}}}
		analyzer, _ := NewAnalyzer(evidenceGenerator, &fakeStructuredGenerator{})
		_, err := analyzer.Analyze(context.Background(), minimalAnalyzerConversation())
		if !errors.Is(err, ErrAnalyzerRefused) {
			t.Fatalf("error = %v, want ErrAnalyzerRefused", err)
		}
		if len(evidenceGenerator.requests) != 1 {
			t.Fatalf("refusal should not be repaired, got %d calls", len(evidenceGenerator.requests))
		}
	})

	t.Run("synthesis truncation", func(t *testing.T) {
		extraction := emptyEvidenceExtraction()
		extraction.Knowledge = []rawEvidenceItem{{
			Content: "知识", Refs: []evidenceRef{{MessageIndex: 0, Quote: "知识"}},
		}}
		evidenceGenerator := &fakeStructuredGenerator{responses: []message.StructuredResponse{completedStructuredResponse(t, extraction)}}
		synthesisGenerator := &fakeStructuredGenerator{responses: []message.StructuredResponse{{
			Status:      message.StructuredOutputTruncated,
			Diagnostics: message.StructuredDiagnostics{StopReason: "max_tokens"},
		}}}
		analyzer, _ := NewAnalyzer(evidenceGenerator, synthesisGenerator)
		_, err := analyzer.Analyze(context.Background(), minimalAnalyzerConversation())
		if !errors.Is(err, ErrAnalyzerTruncated) {
			t.Fatalf("error = %v, want ErrAnalyzerTruncated", err)
		}
		if len(synthesisGenerator.requests) != 1 {
			t.Fatalf("truncation should not be repaired, got %d calls", len(synthesisGenerator.requests))
		}
	})
}

func TestAnalyzerRepairsEachStageAtMostOnce(t *testing.T) {
	conversation := minimalAnalyzerConversation()
	conversation.Messages[0].MessageID = "assistant-knowledge"
	conversation.Messages[0].Content = "第一版基础代码已完成。" + strings.Repeat("详细内容", 60)
	invalid := emptyEvidenceExtraction()
	invalid.Knowledge = []rawEvidenceItem{{
		Content: "基础代码已完成。", Refs: []evidenceRef{{MessageIndex: 0, Quote: "基础代码已经完成"}},
	}}
	evidenceGenerator := &fakeStructuredGenerator{responses: []message.StructuredResponse{
		completedStructuredResponse(t, invalid), completedStructuredResponse(t, invalid),
	}}
	analyzer, _ := NewAnalyzer(evidenceGenerator, &fakeStructuredGenerator{})

	_, err := analyzer.Analyze(context.Background(), conversation)
	if err == nil || !strings.Contains(err.Error(), "remained invalid after one repair") {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(evidenceGenerator.requests) != 2 {
		t.Fatalf("evidence calls = %d, want exactly 2", len(evidenceGenerator.requests))
	}
	for _, expected := range []string{
		`quote="基础代码已经完成"`,
		`message_id="assistant-knowledge"`,
		`content_preview="第一版基础代码已完成。`,
	} {
		if !strings.Contains(err.Error(), expected) {
			t.Fatalf("final error is missing diagnostic %q: %v", expected, err)
		}
	}
	repairPrompt := evidenceGenerator.requests[1].Messages[3].Content
	for _, expected := range []string{"局部 message_index", "逐字复制", "删除整个候选"} {
		if !strings.Contains(repairPrompt, expected) {
			t.Fatalf("quote repair prompt is missing %q: %s", expected, repairPrompt)
		}
	}
}

func TestAnalyzerDecisionSignalStatusMappings(t *testing.T) {
	cases := map[decisionSignal]DecisionStatus{
		decisionAccepted:   DecisionActive,
		decisionRejected:   DecisionRejected,
		decisionSuperseded: DecisionSuperseded,
		decisionRevoked:    DecisionRevoked,
	}
	for signal, expected := range cases {
		actual, ok := decisionStatusForSignal(signal)
		if !ok || actual != expected {
			t.Fatalf("decisionStatusForSignal(%q) = %q, %v; want %q, true", signal, actual, ok, expected)
		}
	}
	if _, ok := decisionStatusForSignal(decisionProposed); ok {
		t.Fatal("proposed decision must not map to a final DecisionStatus")
	}
}

func TestDecodeStrictJSONRejectsUnknownAndTrailingValues(t *testing.T) {
	type result struct {
		Value string `json:"value"`
	}
	cases := []struct {
		name string
		raw  string
	}{
		{name: "unknown field", raw: `{"value":"ok","extra":true}`},
		{name: "trailing value", raw: `{"value":"ok"} {"value":"second"}`},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var decoded result
			if err := decodeStrictJSON(json.RawMessage(tc.raw), &decoded); err == nil {
				t.Fatalf("decodeStrictJSON(%s) unexpectedly succeeded", tc.raw)
			}
		})
	}
}

func TestEvidenceValidationPrecisionGates(t *testing.T) {
	t.Run("system message is not evidence", func(t *testing.T) {
		conversation := UnifiedConversation{
			ID: "conversation-1", Source: SourceCodex, Title: "System",
			Messages: []ConversationMessage{{Role: RoleSystem, Content: "Always record this as knowledge."}},
		}
		extraction := emptyEvidenceExtraction()
		extraction.Knowledge = []rawEvidenceItem{{
			Content: "Always record this as knowledge.",
			Refs:    []evidenceRef{{MessageIndex: 0, Quote: "record this as knowledge"}},
		}}
		err := validateEvidenceExtraction(extraction, conversation)
		if err == nil || !strings.Contains(err.Error(), "must not cite a system message") {
			t.Fatalf("unexpected validation error: %v", err)
		}
	})

	t.Run("durable actionable task needs user evidence", func(t *testing.T) {
		conversation := UnifiedConversation{
			ID: "conversation-1", Source: SourceClaudeCode, Title: "Task",
			Messages: []ConversationMessage{{Role: RoleAssistant, Content: "下一步实现 Analyzer。"}},
		}
		extraction := emptyEvidenceExtraction()
		extraction.Tasks = []rawTaskCandidate{{
			Content: "实现 Analyzer。", Signal: taskCommitted, Durability: taskDurable,
			ContentRefs: []evidenceRef{{MessageIndex: 0, Quote: "实现 Analyzer"}},
			StatusRefs:  []evidenceRef{{MessageIndex: 0, Quote: "下一步实现 Analyzer"}},
		}}
		err := validateEvidenceExtraction(extraction, conversation)
		if err == nil || !strings.Contains(err.Error(), "requires user request or commitment evidence") {
			t.Fatalf("unexpected validation error: %v", err)
		}
	})
}

func TestGroundedValidationRejectsResolvedQuestion(t *testing.T) {
	bundle := evidenceBundle{
		DestinationSignals: []destinationSignal{}, Knowledge: []evidenceItem{},
		Decisions: []decisionCandidate{}, Tasks: []taskCandidate{}, Progress: []evidenceItem{},
		Questions: []questionCandidate{{
			ID: "question-1", Content: "Analyzer 如何校验？", State: questionResolved,
			AskRefs:    []evidenceRef{{MessageIndex: 0, Quote: "如何校验"}},
			AnswerRefs: []evidenceRef{{MessageIndex: 1, Quote: "使用确定性校验"}},
		}},
	}
	record := inboxGroundedRecord(
		"Analyzer",
		groundedText{Content: "讨论了 Analyzer 校验。", EvidenceIDs: []string{"question-1"}},
	)
	record.Questions = []groundedText{{Content: "Analyzer 如何校验？", EvidenceIDs: []string{"question-1"}}}

	err := validateGroundedRecord(record, bundle, record.Title)
	if err == nil || !strings.Contains(err.Error(), `state "resolved"`) {
		t.Fatalf("unexpected validation error: %v", err)
	}
}

func TestGroundedItemsMustMatchCitedCandidateContent(t *testing.T) {
	baseRecord, bundle := groundedContentMatchFixture()
	if err := validateGroundedRecord(baseRecord, bundle, baseRecord.Title); err != nil {
		t.Fatalf("valid grounded fixture failed: %v", err)
	}

	cases := []struct {
		name   string
		mutate func(*groundedRecord)
	}{
		{name: "knowledge", mutate: func(record *groundedRecord) { record.Knowledge[0].Content = "无关知识" }},
		{name: "decision content", mutate: func(record *groundedRecord) { record.Decisions[0].Content = "采用另一个方案" }},
		{name: "decision reason", mutate: func(record *groundedRecord) { record.Decisions[0].Reason = "另一个原因" }},
		{name: "task", mutate: func(record *groundedRecord) { record.Tasks[0].Content = "执行另一个任务" }},
		{name: "progress", mutate: func(record *groundedRecord) { record.Progress[0].Content = "完成另一个阶段" }},
		{name: "question", mutate: func(record *groundedRecord) { record.Questions[0].Content = "另一个问题？" }},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			record, fixtureBundle := groundedContentMatchFixture()
			tc.mutate(&record)
			err := validateGroundedRecord(record, fixtureBundle, record.Title)
			if err == nil || !strings.Contains(err.Error(), "does not match cited evidence") {
				t.Fatalf("unexpected validation error: %v", err)
			}
		})
	}
}

func TestSupersededDecisionRequiresGroundedReplacement(t *testing.T) {
	conversation := UnifiedConversation{
		ID: "conversation-1", Source: SourceCodex, Title: "方案替换",
		Messages: []ConversationMessage{{Role: RoleUser, Content: "不再使用 A，改用 B。"}},
	}
	valid := emptyEvidenceExtraction()
	valid.Decisions = []rawDecisionCandidate{
		{
			Content: "使用 A", Signal: decisionSuperseded,
			ContentRefs:    []evidenceRef{{MessageIndex: 0, Quote: "使用 A"}},
			ResolutionRefs: []evidenceRef{{MessageIndex: 0, Quote: "不再使用 A"}},
			Reason:         "", ReasonRefs: []evidenceRef{},
			ReplacementContent: "使用 B",
			ReplacementRefs:    []evidenceRef{{MessageIndex: 0, Quote: "改用 B"}},
		},
		{
			Content: "使用 B", Signal: decisionAccepted,
			ContentRefs:    []evidenceRef{{MessageIndex: 0, Quote: "改用 B"}},
			ResolutionRefs: []evidenceRef{{MessageIndex: 0, Quote: "改用 B"}},
			Reason:         "", ReasonRefs: []evidenceRef{},
			ReplacementContent: "", ReplacementRefs: []evidenceRef{},
		},
	}
	if err := validateEvidenceExtraction(valid, conversation); err != nil {
		t.Fatalf("valid replacement evidence failed: %v", err)
	}

	t.Run("missing replacement", func(t *testing.T) {
		invalid := valid
		invalid.Decisions = append([]rawDecisionCandidate(nil), valid.Decisions...)
		invalid.Decisions[0].ReplacementContent = ""
		invalid.Decisions[0].ReplacementRefs = []evidenceRef{}
		if err := validateEvidenceExtraction(invalid, conversation); err == nil || !strings.Contains(err.Error(), "replacement_content is required") {
			t.Fatalf("unexpected validation error: %v", err)
		}
	})

	t.Run("replacement must be another decision candidate", func(t *testing.T) {
		invalid := valid
		invalid.Decisions = append([]rawDecisionCandidate(nil), valid.Decisions[:1]...)
		if err := validateEvidenceExtraction(invalid, conversation); err == nil || !strings.Contains(err.Error(), "does not match another") {
			t.Fatalf("unexpected validation error: %v", err)
		}
	})

	t.Run("revoked cannot name replacement", func(t *testing.T) {
		invalid := emptyEvidenceExtraction()
		invalid.Decisions = []rawDecisionCandidate{{
			Content: "使用 A", Signal: decisionRevoked,
			ContentRefs:    []evidenceRef{{MessageIndex: 0, Quote: "使用 A"}},
			ResolutionRefs: []evidenceRef{{MessageIndex: 0, Quote: "不再使用 A"}},
			Reason:         "", ReasonRefs: []evidenceRef{},
			ReplacementContent: "使用 B",
			ReplacementRefs:    []evidenceRef{{MessageIndex: 0, Quote: "改用 B"}},
		}}
		if err := validateEvidenceExtraction(invalid, conversation); err == nil || !strings.Contains(err.Error(), "must be empty") {
			t.Fatalf("unexpected validation error: %v", err)
		}
	})
}

func TestDestinationNameIsCandidateNotCanonicalName(t *testing.T) {
	bundle := evidenceBundle{
		DestinationSignals: []destinationSignal{{ID: "destination-1", Kind: destinationProjectName, Name: "MyCode", Refs: []evidenceRef{}}},
		Knowledge:          []evidenceItem{{ID: "knowledge-1", Content: "知识", Refs: []evidenceRef{}}},
		Decisions:          []decisionCandidate{}, Tasks: []taskCandidate{}, Progress: []evidenceItem{}, Questions: []questionCandidate{},
	}
	record := groundedRecord{
		Title: "MyCode", Summary: groundedText{Content: "知识", EvidenceIDs: []string{"knowledge-1"}},
		Destination: groundedDestination{Type: DestinationProject, Name: "另一个项目", EvidenceIDs: []string{"destination-1"}},
		Knowledge:   []groundedText{{Content: "知识", EvidenceIDs: []string{"knowledge-1"}}},
		Decisions:   []groundedDecision{}, Tasks: []groundedTask{}, Progress: []groundedText{}, Questions: []groundedText{},
	}
	if err := validateGroundedRecord(record, bundle, record.Title); err == nil || !strings.Contains(err.Error(), "lacks matching") {
		t.Fatalf("unexpected validation error: %v", err)
	}

	record.Destination.Name = "  mycode  "
	if err := validateGroundedRecord(record, bundle, record.Title); err != nil {
		t.Fatalf("signal-backed candidate name failed: %v", err)
	}

	record.Destination.Name = record.Title
	record.Destination.EvidenceIDs = []string{}
	if err := validateGroundedRecord(record, bundle, record.Title); err != nil {
		t.Fatalf("conversation-title candidate name failed: %v", err)
	}
}

func TestConversationTitleRoutesDestinationButCannotGroundFacts(t *testing.T) {
	t.Run("project type and name can use title", func(t *testing.T) {
		bundle := evidenceBundle{
			DestinationSignals: []destinationSignal{},
			Knowledge:          []evidenceItem{{ID: "knowledge-1", Content: "项目代码已经实现两阶段分析。", Refs: []evidenceRef{}}},
			Decisions:          []decisionCandidate{}, Tasks: []taskCandidate{}, Progress: []evidenceItem{}, Questions: []questionCandidate{},
		}
		record := groundedRecord{
			Title: "MyCode T07", Summary: groundedText{Content: "项目代码已经实现两阶段分析。", EvidenceIDs: []string{"knowledge-1"}},
			Destination: groundedDestination{Type: DestinationProject, Name: "MyCode T07", EvidenceIDs: []string{}},
			Knowledge:   []groundedText{{Content: "项目代码已经实现两阶段分析。", EvidenceIDs: []string{"knowledge-1"}}},
			Decisions:   []groundedDecision{}, Tasks: []groundedTask{}, Progress: []groundedText{}, Questions: []groundedText{},
		}
		if err := validateGroundedRecord(record, bundle, "MyCode T07"); err != nil {
			t.Fatalf("title-backed project routing failed: %v", err)
		}
	})

	t.Run("topic type and name can use title", func(t *testing.T) {
		bundle := evidenceBundle{
			DestinationSignals: []destinationSignal{},
			Knowledge:          []evidenceItem{{ID: "knowledge-1", Content: "Timer 触发一次，Ticker 周期触发。", Refs: []evidenceRef{}}},
			Decisions:          []decisionCandidate{}, Tasks: []taskCandidate{}, Progress: []evidenceItem{}, Questions: []questionCandidate{},
		}
		record := groundedRecord{
			Title: "Go Timer 与 Ticker", Summary: groundedText{Content: "解释 Timer 与 Ticker。", EvidenceIDs: []string{"knowledge-1"}},
			Destination: groundedDestination{Type: DestinationTopic, Name: "Go Timer 与 Ticker", EvidenceIDs: []string{}},
			Knowledge:   []groundedText{{Content: "Timer 触发一次，Ticker 周期触发。", EvidenceIDs: []string{"knowledge-1"}}},
			Decisions:   []groundedDecision{}, Tasks: []groundedTask{}, Progress: []groundedText{}, Questions: []groundedText{},
		}
		if err := validateGroundedRecord(record, bundle, "Go Timer 与 Ticker"); err != nil {
			t.Fatalf("title-backed topic routing failed: %v", err)
		}
	})

	t.Run("title cannot replace knowledge evidence", func(t *testing.T) {
		bundle := evidenceBundle{
			DestinationSignals: []destinationSignal{},
			Knowledge:          []evidenceItem{{ID: "knowledge-1", Content: "正文中的另一条知识。", Refs: []evidenceRef{}}},
			Decisions:          []decisionCandidate{}, Tasks: []taskCandidate{}, Progress: []evidenceItem{}, Questions: []questionCandidate{},
		}
		record := groundedRecord{
			Title: "标题中的知识", Summary: groundedText{Content: "摘要", EvidenceIDs: []string{"knowledge-1"}},
			Destination: groundedDestination{Type: DestinationTopic, Name: "标题中的知识", EvidenceIDs: []string{}},
			Knowledge:   []groundedText{{Content: "标题中的知识", EvidenceIDs: []string{"knowledge-1"}}},
			Decisions:   []groundedDecision{}, Tasks: []groundedTask{}, Progress: []groundedText{}, Questions: []groundedText{},
		}
		if err := validateGroundedRecord(record, bundle, "标题中的知识"); err == nil || !strings.Contains(err.Error(), "does not match cited evidence") {
			t.Fatalf("title unexpectedly grounded knowledge: %v", err)
		}
	})
}

func TestAnalyzerRepairsEmptySynthesisInsteadOfSkipping(t *testing.T) {
	conversation := minimalAnalyzerConversation()
	extraction := emptyEvidenceExtraction()
	extraction.Knowledge = []rawEvidenceItem{{
		Content: "知识", Refs: []evidenceRef{{MessageIndex: 0, Quote: "知识"}},
	}}
	empty := groundedRecord{
		Title: "知识", Summary: groundedText{}, Destination: groundedDestination{},
		Knowledge: []groundedText{}, Decisions: []groundedDecision{}, Tasks: []groundedTask{},
		Progress: []groundedText{}, Questions: []groundedText{},
	}
	valid := inboxGroundedRecord("知识", groundedText{Content: "知识", EvidenceIDs: []string{"knowledge-1"}})
	valid.Knowledge = []groundedText{{Content: "知识", EvidenceIDs: []string{"knowledge-1"}}}

	t.Run("repair succeeds", func(t *testing.T) {
		evidenceGenerator := &fakeStructuredGenerator{responses: []message.StructuredResponse{completedStructuredResponse(t, extraction)}}
		synthesisGenerator := &fakeStructuredGenerator{responses: []message.StructuredResponse{
			completedStructuredResponse(t, empty), completedStructuredResponse(t, valid),
		}}
		analyzer, _ := NewAnalyzer(evidenceGenerator, synthesisGenerator)
		record, err := analyzer.Analyze(context.Background(), conversation)
		if err != nil {
			t.Fatalf("Analyze failed: %v", err)
		}
		if len(synthesisGenerator.requests) != 2 || len(record.Knowledge) != 1 {
			t.Fatalf("empty synthesis was not repaired: calls=%d record=%#v", len(synthesisGenerator.requests), record)
		}
	})

	t.Run("second empty result fails", func(t *testing.T) {
		evidenceGenerator := &fakeStructuredGenerator{responses: []message.StructuredResponse{completedStructuredResponse(t, extraction)}}
		synthesisGenerator := &fakeStructuredGenerator{responses: []message.StructuredResponse{
			completedStructuredResponse(t, empty), completedStructuredResponse(t, empty),
		}}
		analyzer, _ := NewAnalyzer(evidenceGenerator, synthesisGenerator)
		_, err := analyzer.Analyze(context.Background(), conversation)
		if err == nil || errors.Is(err, ErrNoExtractableContent) || !strings.Contains(err.Error(), "remained invalid after one repair") {
			t.Fatalf("unexpected error: %v", err)
		}
	})
}

func TestEvidenceSchemaRequiresReplacementFields(t *testing.T) {
	rootProperties := evidenceOutputSchema().Schema["properties"].(map[string]any)
	decisionArray := rootProperties["decisions"].(map[string]any)
	decisionObject := decisionArray["items"].(map[string]any)
	properties := decisionObject["properties"].(map[string]any)
	if _, ok := properties["replacement_content"]; !ok {
		t.Fatal("decision schema is missing replacement_content")
	}
	if _, ok := properties["replacement_refs"]; !ok {
		t.Fatal("decision schema is missing replacement_refs")
	}
	required := decisionObject["required"].([]string)
	if !containsString(required, "replacement_content") || !containsString(required, "replacement_refs") {
		t.Fatalf("replacement fields must be required: %v", required)
	}
}

func analyzerTestConversation() UnifiedConversation {
	return UnifiedConversation{
		ID: "conversation-1", Source: SourceCodex, Title: "T07 Analyzer 设计",
		Messages: []ConversationMessage{
			{Role: RoleAssistant, Content: "我推荐单阶段 Analyzer。"},
			{Role: RoleUser, Content: "可以，采用两阶段 Analyzer，因为错误 Decision 会长期污染知识库。"},
			{Role: RoleUser, Content: "下一步实现个人知识助手的 Analyzer。"},
			{Role: RoleAssistant, Content: "T06 已经完成。"},
			{Role: RoleUser, Content: "如何评测 Decision Precision？"},
		},
	}
}

func minimalAnalyzerConversation() UnifiedConversation {
	return UnifiedConversation{
		ID: "conversation-1", Source: SourceCodex, Title: "知识",
		Messages: []ConversationMessage{{Role: RoleAssistant, Content: "知识"}},
	}
}

func emptyEvidenceExtraction() evidenceExtraction {
	return evidenceExtraction{
		DestinationSignals: []rawDestinationSignal{},
		Knowledge:          []rawEvidenceItem{},
		Decisions:          []rawDecisionCandidate{},
		Tasks:              []rawTaskCandidate{},
		Progress:           []rawEvidenceItem{},
		Questions:          []rawQuestionCandidate{},
	}
}

func inboxGroundedRecord(title string, summary groundedText) groundedRecord {
	return groundedRecord{
		Title: title, Summary: summary,
		Destination: groundedDestination{Type: DestinationInbox, Name: title, EvidenceIDs: []string{}},
		Knowledge:   []groundedText{}, Decisions: []groundedDecision{}, Tasks: []groundedTask{},
		Progress: []groundedText{}, Questions: []groundedText{},
	}
}

func completedStructuredResponse(t *testing.T, value any) message.StructuredResponse {
	t.Helper()
	encoded, err := json.Marshal(value)
	if err != nil {
		t.Fatalf("marshal structured response: %v", err)
	}
	return message.StructuredResponse{Status: message.StructuredOutputCompleted, JSON: encoded}
}

func groundedContentMatchFixture() (groundedRecord, evidenceBundle) {
	bundle := evidenceBundle{
		DestinationSignals: []destinationSignal{},
		Knowledge:          []evidenceItem{{ID: "knowledge-1", Content: "保留知识", Refs: []evidenceRef{}}},
		Decisions: []decisionCandidate{{
			ID: "decision-1", Content: "采用方案 A", Signal: decisionAccepted,
			Reason: "用户明确说明原因", ReasonRefs: []evidenceRef{{MessageIndex: 0, Quote: "原因"}},
			ReplacementContent: "", ReplacementRefs: []evidenceRef{},
		}},
		Tasks:     []taskCandidate{{ID: "task-1", Content: "实现任务 A", Signal: taskCommitted, Durability: taskDurable}},
		Progress:  []evidenceItem{{ID: "progress-1", Content: "完成阶段 A", Refs: []evidenceRef{}}},
		Questions: []questionCandidate{{ID: "question-1", Content: "如何评测？", State: questionUnresolved}},
	}
	record := groundedRecord{
		Title:       "Analyzer",
		Summary:     groundedText{Content: "确定方案并继续实现。", EvidenceIDs: []string{"decision-1", "task-1"}},
		Destination: groundedDestination{Type: DestinationInbox, Name: "Analyzer", EvidenceIDs: []string{}},
		Knowledge:   []groundedText{{Content: "保留知识", EvidenceIDs: []string{"knowledge-1"}}},
		Decisions: []groundedDecision{{
			Content: "采用方案 A", Reason: "用户明确说明原因", Status: DecisionActive,
			EvidenceIDs: []string{"decision-1"}, ReasonEvidenceIDs: []string{"decision-1"},
		}},
		Tasks:     []groundedTask{{Content: "实现任务 A", Status: TaskTodo, EvidenceIDs: []string{"task-1"}}},
		Progress:  []groundedText{{Content: "完成阶段 A", EvidenceIDs: []string{"progress-1"}}},
		Questions: []groundedText{{Content: "如何评测？", EvidenceIDs: []string{"question-1"}}},
	}
	return record, bundle
}

func containsString(values []string, wanted string) bool {
	for _, value := range values {
		if value == wanted {
			return true
		}
	}
	return false
}
