package processing

import (
	"fmt"
	"strings"
	"unicode/utf8"
)

const maxEvidenceQuoteRunes = 500

// validateEvidenceExtraction 校验证据提取阶段返回的完整结果。
// 它先确认六类顶层字段都是数组，再按目标、知识、进度、决策、任务和问题的顺序执行分类校验；
// 任一规则不满足时立即返回第一个错误，供上层将具体问题反馈给模型修复。
func validateEvidenceExtraction(extraction evidenceExtraction, conversation UnifiedConversation) error {
	if err := requireArray("destination_signals", extraction.DestinationSignals); err != nil {
		return err
	}
	if err := requireArray("knowledge", extraction.Knowledge); err != nil {
		return err
	}
	if err := requireArray("decisions", extraction.Decisions); err != nil {
		return err
	}
	if err := requireArray("tasks", extraction.Tasks); err != nil {
		return err
	}
	if err := requireArray("progress", extraction.Progress); err != nil {
		return err
	}
	if err := requireArray("questions", extraction.Questions); err != nil {
		return err
	}

	if err := validateDestinationSignals(extraction.DestinationSignals, conversation); err != nil {
		return err
	}
	if err := validateRawEvidenceItems("knowledge", extraction.Knowledge, conversation); err != nil {
		return err
	}
	if err := validateRawEvidenceItems("progress", extraction.Progress, conversation); err != nil {
		return err
	}
	if err := validateDecisionCandidates(extraction.Decisions, conversation); err != nil {
		return err
	}
	if err := validateTaskCandidates(extraction.Tasks, conversation); err != nil {
		return err
	}
	return validateQuestionCandidates(extraction.Questions, conversation)
}

// validateDestinationSignals 校验知识库目标信号。
// 每个信号必须包含非空名称、受支持的目标类型，以及至少一条能在原始对话中定位的证据引用。
func validateDestinationSignals(signals []rawDestinationSignal, conversation UnifiedConversation) error {
	for index, signal := range signals {
		if strings.TrimSpace(signal.Name) == "" {
			return fmt.Errorf("destination_signals[%d].name is required", index)
		}
		switch signal.Kind {
		case destinationProjectName, destinationProjectGoal, destinationTopic:
		default:
			return fmt.Errorf("destination_signals[%d] has unsupported kind %q", index, signal.Kind)
		}
		if err := validateEvidenceRefs(fmt.Sprintf("destination_signals[%d].refs", index), signal.Refs, conversation, true); err != nil {
			return err
		}
	}
	return nil
}

// validateRawEvidenceItems 批量校验知识或进度等通用证据条目。
// name 用于生成带数组下标的错误路径；具体的内容和引用规则由 validateRawEvidenceItem 统一处理。
func validateRawEvidenceItems(name string, items []rawEvidenceItem, conversation UnifiedConversation) error {
	for index, item := range items {
		if err := validateRawEvidenceItem(fmt.Sprintf("%s[%d]", name, index), item, conversation); err != nil {
			return err
		}
	}
	return nil
}

// validateDecisionCandidates 校验模型提取的决策候选项。
// 除了检查内容和引用，它还约束决策状态与确认、原因、替代证据之间的关系，
// 并确保 superseded 决策声明的替代内容确实对应另一条有效的决策候选项。
func validateDecisionCandidates(candidates []rawDecisionCandidate, conversation UnifiedConversation) error {
	for index, candidate := range candidates {
		prefix := fmt.Sprintf("decisions[%d]", index)
		if strings.TrimSpace(candidate.Content) == "" {
			return fmt.Errorf("%s.content is required", prefix)
		}
		if err := validateEvidenceRefs(prefix+".content_refs", candidate.ContentRefs, conversation, true); err != nil {
			return err
		}
		if err := validateEvidenceRefs(prefix+".resolution_refs", candidate.ResolutionRefs, conversation, false); err != nil {
			return err
		}
		if err := validateEvidenceRefs(prefix+".reason_refs", candidate.ReasonRefs, conversation, false); err != nil {
			return err
		}
		if err := validateEvidenceRefs(prefix+".replacement_refs", candidate.ReplacementRefs, conversation, false); err != nil {
			return err
		}

		switch candidate.Signal {
		case decisionAccepted:
			if len(candidate.ResolutionRefs) == 0 {
				return fmt.Errorf("%s.resolution_refs are required for signal %q; a direct user-declared decision may reuse its user content_refs", prefix, candidate.Signal)
			}
			if !hasUserEvidence(candidate.ResolutionRefs, conversation) {
				return fmt.Errorf("%s requires a user resolution reference for signal %q", prefix, candidate.Signal)
			}
		case decisionRejected, decisionSuperseded, decisionRevoked:
			if len(candidate.ResolutionRefs) == 0 {
				return fmt.Errorf("%s.resolution_refs are required for signal %q", prefix, candidate.Signal)
			}
			if !hasUserEvidence(candidate.ResolutionRefs, conversation) {
				return fmt.Errorf("%s requires a user resolution reference for signal %q", prefix, candidate.Signal)
			}
		case decisionProposed, decisionUnclear:
			if len(candidate.ResolutionRefs) != 0 {
				return fmt.Errorf("%s.resolution_refs must be empty for signal %q", prefix, candidate.Signal)
			}
		default:
			return fmt.Errorf("%s has unsupported signal %q", prefix, candidate.Signal)
		}

		if candidate.Signal == decisionSuperseded {
			if strings.TrimSpace(candidate.ReplacementContent) == "" {
				return fmt.Errorf("%s.replacement_content is required for superseded decision", prefix)
			}
			if len(candidate.ReplacementRefs) == 0 {
				return fmt.Errorf("%s.replacement_refs are required for superseded decision", prefix)
			}
			if !hasUserEvidence(candidate.ReplacementRefs, conversation) {
				return fmt.Errorf("%s.replacement_refs require user replacement evidence", prefix)
			}
		} else {
			if candidate.ReplacementContent != "" {
				return fmt.Errorf("%s.replacement_content must be empty for signal %q", prefix, candidate.Signal)
			}
			if len(candidate.ReplacementRefs) != 0 {
				return fmt.Errorf("%s.replacement_refs must be empty for signal %q", prefix, candidate.Signal)
			}
		}

		if candidate.Reason == "" {
			if len(candidate.ReasonRefs) != 0 {
				return fmt.Errorf("%s.reason_refs must be empty when reason is empty", prefix)
			}
		} else {
			if strings.TrimSpace(candidate.Reason) == "" {
				return fmt.Errorf("%s.reason must not be blank", prefix)
			}
			if len(candidate.ReasonRefs) == 0 {
				return fmt.Errorf("%s.reason_refs are required when reason is present", prefix)
			}
			if !hasUserEvidence(candidate.ReasonRefs, conversation) {
				return fmt.Errorf("%s.reason requires a user causal reference", prefix)
			}
		}
	}
	for index, candidate := range candidates {
		if candidate.Signal == decisionSuperseded && !hasReplacementDecisionCandidate(candidates, index, candidate.ReplacementContent) {
			return fmt.Errorf("decisions[%d].replacement_content does not match another active-or-formerly-active decision candidate", index)
		}
	}
	return nil
}

// validateTaskCandidates 校验模型提取的任务候选项。
// 它检查任务内容、状态和持久性取值，并要求已承诺或已执行的状态携带状态证据；
// 对需要长期保存且可执行的任务，还必须能够找到用户请求或承诺的证据。
func validateTaskCandidates(candidates []rawTaskCandidate, conversation UnifiedConversation) error {
	for index, candidate := range candidates {
		prefix := fmt.Sprintf("tasks[%d]", index)
		if strings.TrimSpace(candidate.Content) == "" {
			return fmt.Errorf("%s.content is required", prefix)
		}
		if err := validateEvidenceRefs(prefix+".content_refs", candidate.ContentRefs, conversation, true); err != nil {
			return err
		}
		if err := validateEvidenceRefs(prefix+".status_refs", candidate.StatusRefs, conversation, false); err != nil {
			return err
		}
		switch candidate.Signal {
		case taskSuggested, taskConditional, taskUnclear:
		case taskCommitted, taskStarted, taskFinished, taskAbandoned:
			if len(candidate.StatusRefs) == 0 {
				return fmt.Errorf("%s.status_refs are required for signal %q", prefix, candidate.Signal)
			}
		default:
			return fmt.Errorf("%s has unsupported signal %q", prefix, candidate.Signal)
		}
		switch candidate.Durability {
		case taskDurable, taskConversationOnly, taskDurabilityUnclear:
		default:
			return fmt.Errorf("%s has unsupported durability %q", prefix, candidate.Durability)
		}
		if candidate.Durability == taskDurable && isActionableTaskSignal(candidate.Signal) &&
			!hasUserEvidence(candidate.ContentRefs, conversation) &&
			!hasUserEvidence(candidate.StatusRefs, conversation) {
			return fmt.Errorf("%s durable actionable task requires user request or commitment evidence", prefix)
		}
	}
	return nil
}

// validateQuestionCandidates 校验模型提取的问题候选项。
// 每个问题必须有提问证据；如果问题被标记为已解决，还必须提供对应的回答证据。
func validateQuestionCandidates(candidates []rawQuestionCandidate, conversation UnifiedConversation) error {
	for index, candidate := range candidates {
		prefix := fmt.Sprintf("questions[%d]", index)
		if strings.TrimSpace(candidate.Content) == "" {
			return fmt.Errorf("%s.content is required", prefix)
		}
		if err := validateEvidenceRefs(prefix+".ask_refs", candidate.AskRefs, conversation, true); err != nil {
			return err
		}
		if err := validateEvidenceRefs(prefix+".answer_refs", candidate.AnswerRefs, conversation, false); err != nil {
			return err
		}
		switch candidate.State {
		case questionUnresolved, questionUnclear:
		case questionResolved:
			if len(candidate.AnswerRefs) == 0 {
				return fmt.Errorf("%s.answer_refs are required for a resolved question", prefix)
			}
		default:
			return fmt.Errorf("%s has unsupported state %q", prefix, candidate.State)
		}
	}

	return nil
}

func hasReplacementDecisionCandidate(candidates []rawDecisionCandidate, supersededIndex int, replacement string) bool {
	wanted := normalizeAnalyzedContent(replacement)
	for index, candidate := range candidates {
		if index == supersededIndex || normalizeAnalyzedContent(candidate.Content) != wanted {
			continue
		}
		switch candidate.Signal {
		case decisionAccepted, decisionSuperseded, decisionRevoked:
			return true
		}
	}
	return false
}

func validateRawEvidenceItem(prefix string, item rawEvidenceItem, conversation UnifiedConversation) error {
	if strings.TrimSpace(item.Content) == "" {
		return fmt.Errorf("%s.content is required", prefix)
	}
	return validateEvidenceRefs(prefix+".refs", item.Refs, conversation, true)
}

func validateEvidenceRefs(name string, refs []evidenceRef, conversation UnifiedConversation, requireNonEmpty bool) error {
	if refs == nil {
		return fmt.Errorf("%s must be an array", name)
	}
	if requireNonEmpty && len(refs) == 0 {
		return fmt.Errorf("%s must contain at least one reference", name)
	}
	seen := make(map[string]struct{}, len(refs))
	for index, ref := range refs {
		if ref.MessageIndex < 0 || ref.MessageIndex >= len(conversation.Messages) {
			return fmt.Errorf("%s[%d].message_index %d is out of range", name, index, ref.MessageIndex)
		}
		if strings.TrimSpace(ref.Quote) == "" {
			return fmt.Errorf("%s[%d].quote is required", name, index)
		}
		if utf8.RuneCountInString(ref.Quote) > maxEvidenceQuoteRunes {
			return fmt.Errorf("%s[%d].quote exceeds %d characters", name, index, maxEvidenceQuoteRunes)
		}
		message := conversation.Messages[ref.MessageIndex]
		if message.Role == RoleSystem {
			return fmt.Errorf("%s[%d] must not cite a system message", name, index)
		}
		if !strings.Contains(message.Content, ref.Quote) {
			return fmt.Errorf(
				"%s[%d].quote is not an exact substring of messages[%d]; quote=%q message_id=%q content_preview=%q",
				name,
				index,
				ref.MessageIndex,
				ref.Quote,
				message.MessageID,
				evidenceMessagePreview(message.Content),
			)
		}
		key := fmt.Sprintf("%d\x00%s", ref.MessageIndex, ref.Quote)
		if _, exists := seen[key]; exists {
			return fmt.Errorf("%s[%d] duplicates an earlier reference", name, index)
		}
		seen[key] = struct{}{}
	}
	return nil
}

func evidenceMessagePreview(content string) string {
	const maxRunes = 160
	trimmed := strings.TrimSpace(content)
	runes := []rune(trimmed)
	if len(runes) <= maxRunes {
		return trimmed
	}
	return string(runes[:maxRunes]) + "…"
}

func hasUserEvidence(refs []evidenceRef, conversation UnifiedConversation) bool {
	for _, ref := range refs {
		if ref.MessageIndex >= 0 && ref.MessageIndex < len(conversation.Messages) &&
			conversation.Messages[ref.MessageIndex].Role == RoleUser {
			return true
		}
	}
	return false
}

func buildEvidenceBundle(extraction evidenceExtraction) evidenceBundle {
	bundle := evidenceBundle{
		DestinationSignals: make([]destinationSignal, len(extraction.DestinationSignals)),
		Knowledge:          make([]evidenceItem, len(extraction.Knowledge)),
		Decisions:          make([]decisionCandidate, len(extraction.Decisions)),
		Tasks:              make([]taskCandidate, len(extraction.Tasks)),
		Progress:           make([]evidenceItem, len(extraction.Progress)),
		Questions:          make([]questionCandidate, len(extraction.Questions)),
	}
	for index, item := range extraction.DestinationSignals {
		bundle.DestinationSignals[index] = destinationSignal{
			ID: fmt.Sprintf("destination-%d", index+1), Kind: item.Kind, Name: item.Name, Refs: item.Refs,
		}
	}
	for index, item := range extraction.Knowledge {
		bundle.Knowledge[index] = evidenceItem{
			ID: fmt.Sprintf("knowledge-%d", index+1), Content: item.Content, Refs: item.Refs,
		}
	}
	for index, item := range extraction.Decisions {
		bundle.Decisions[index] = decisionCandidate{
			ID: fmt.Sprintf("decision-%d", index+1), Content: item.Content, Signal: item.Signal,
			ContentRefs: item.ContentRefs, ResolutionRefs: item.ResolutionRefs,
			Reason: item.Reason, ReasonRefs: item.ReasonRefs,
			ReplacementContent: item.ReplacementContent, ReplacementRefs: item.ReplacementRefs,
		}
	}
	for index, item := range extraction.Tasks {
		bundle.Tasks[index] = taskCandidate{
			ID: fmt.Sprintf("task-%d", index+1), Content: item.Content, Signal: item.Signal,
			Durability: item.Durability, ContentRefs: item.ContentRefs, StatusRefs: item.StatusRefs,
		}
	}
	for index, item := range extraction.Progress {
		bundle.Progress[index] = evidenceItem{
			ID: fmt.Sprintf("progress-%d", index+1), Content: item.Content, Refs: item.Refs,
		}
	}
	for index, item := range extraction.Questions {
		bundle.Questions[index] = questionCandidate{
			ID: fmt.Sprintf("question-%d", index+1), Content: item.Content, State: item.State,
			AskRefs: item.AskRefs, AnswerRefs: item.AnswerRefs,
		}
	}
	return bundle
}

func evidenceBundleHasExtractableContent(bundle evidenceBundle) bool {
	if len(bundle.Knowledge) > 0 || len(bundle.Progress) > 0 {
		return true
	}
	for _, decision := range bundle.Decisions {
		if isConclusiveDecisionSignal(decision.Signal) {
			return true
		}
	}
	for _, task := range bundle.Tasks {
		if task.Durability == taskDurable && isActionableTaskSignal(task.Signal) {
			return true
		}
	}
	for _, question := range bundle.Questions {
		if question.State == questionUnresolved {
			return true
		}
	}
	return false
}

func isConclusiveDecisionSignal(signal decisionSignal) bool {
	switch signal {
	case decisionAccepted, decisionRejected, decisionSuperseded, decisionRevoked:
		return true
	default:
		return false
	}
}

func isActionableTaskSignal(signal taskSignal) bool {
	switch signal {
	case taskCommitted, taskStarted, taskFinished, taskAbandoned:
		return true
	default:
		return false
	}
}

type evidenceKind string

const (
	evidenceDestination evidenceKind = "destination"
	evidenceKnowledge   evidenceKind = "knowledge"
	evidenceDecision    evidenceKind = "decision"
	evidenceTask        evidenceKind = "task"
	evidenceProgress    evidenceKind = "progress"
	evidenceQuestion    evidenceKind = "question"
)

type evidenceIndex struct {
	kinds        map[string]evidenceKind
	contents     map[string]string
	destinations map[string]destinationSignal
	decisions    map[string]decisionCandidate
	tasks        map[string]taskCandidate
	questions    map[string]questionCandidate
}

func indexEvidence(bundle evidenceBundle) evidenceIndex {
	index := evidenceIndex{
		kinds:        make(map[string]evidenceKind),
		contents:     make(map[string]string),
		destinations: make(map[string]destinationSignal),
		decisions:    make(map[string]decisionCandidate),
		tasks:        make(map[string]taskCandidate),
		questions:    make(map[string]questionCandidate),
	}
	for _, item := range bundle.DestinationSignals {
		index.kinds[item.ID] = evidenceDestination
		index.destinations[item.ID] = item
	}
	for _, item := range bundle.Knowledge {
		index.kinds[item.ID] = evidenceKnowledge
		index.contents[item.ID] = item.Content
	}
	for _, item := range bundle.Decisions {
		index.kinds[item.ID] = evidenceDecision
		index.contents[item.ID] = item.Content
		index.decisions[item.ID] = item
	}
	for _, item := range bundle.Tasks {
		index.kinds[item.ID] = evidenceTask
		index.contents[item.ID] = item.Content
		index.tasks[item.ID] = item
	}
	for _, item := range bundle.Progress {
		index.kinds[item.ID] = evidenceProgress
		index.contents[item.ID] = item.Content
	}
	for _, item := range bundle.Questions {
		index.kinds[item.ID] = evidenceQuestion
		index.contents[item.ID] = item.Content
		index.questions[item.ID] = item
	}
	return index
}

func validateGroundedRecord(record groundedRecord, bundle evidenceBundle, conversationTitle string) error {
	if strings.TrimSpace(record.Title) == "" {
		return fmt.Errorf("title is required")
	}
	if err := requireArray("knowledge", record.Knowledge); err != nil {
		return err
	}
	if err := requireArray("decisions", record.Decisions); err != nil {
		return err
	}
	if err := requireArray("tasks", record.Tasks); err != nil {
		return err
	}
	if err := requireArray("progress", record.Progress); err != nil {
		return err
	}
	if err := requireArray("questions", record.Questions); err != nil {
		return err
	}
	if groundedItemCount(record) == 0 {
		return fmt.Errorf("synthesis must retain at least one extractable item")
	}

	index := indexEvidence(bundle)
	allKinds := map[evidenceKind]bool{
		evidenceDestination: true, evidenceKnowledge: true, evidenceDecision: true,
		evidenceTask: true, evidenceProgress: true, evidenceQuestion: true,
	}
	if err := validateGroundedText("summary", record.Summary, index, allKinds, false); err != nil {
		return err
	}

	if err := (Destination{Type: record.Destination.Type, Name: record.Destination.Name}).Validate(); err != nil {
		return err
	}
	if record.Destination.EvidenceIDs == nil {
		return fmt.Errorf("destination.evidence_ids must be an array")
	}
	destinationOnly := map[evidenceKind]bool{evidenceDestination: true}
	if err := validateEvidenceIDs("destination.evidence_ids", record.Destination.EvidenceIDs, index, destinationOnly, false); err != nil {
		return err
	}
	if err := validateDestinationCandidateName(record.Destination, index, conversationTitle); err != nil {
		return err
	}

	knowledgeOnly := map[evidenceKind]bool{evidenceKnowledge: true}
	for itemIndex, item := range record.Knowledge {
		if err := validateGroundedText(fmt.Sprintf("knowledge[%d]", itemIndex), item, index, knowledgeOnly, true); err != nil {
			return err
		}
	}
	progressOnly := map[evidenceKind]bool{evidenceProgress: true}
	for itemIndex, item := range record.Progress {
		if err := validateGroundedText(fmt.Sprintf("progress[%d]", itemIndex), item, index, progressOnly, true); err != nil {
			return err
		}
	}
	questionOnly := map[evidenceKind]bool{evidenceQuestion: true}
	for itemIndex, item := range record.Questions {
		prefix := fmt.Sprintf("questions[%d]", itemIndex)
		if err := validateGroundedText(prefix, item, index, questionOnly, true); err != nil {
			return err
		}
		for _, id := range item.EvidenceIDs {
			if index.questions[id].State != questionUnresolved {
				return fmt.Errorf("%s cites question %q with state %q", prefix, id, index.questions[id].State)
			}
		}
	}

	for itemIndex, decision := range record.Decisions {
		if err := validateGroundedDecision(fmt.Sprintf("decisions[%d]", itemIndex), decision, index); err != nil {
			return err
		}
	}
	for itemIndex, task := range record.Tasks {
		if err := validateGroundedTask(fmt.Sprintf("tasks[%d]", itemIndex), task, index); err != nil {
			return err
		}
	}

	if err := validateDestinationTypeComposition(record); err != nil {
		return err
	}
	if err := validateFinalDuplicates(record); err != nil {
		return err
	}
	return nil
}

// validateDestinationTypeComposition 执行可以确定性检查的 Type 规则。
// Project、Topic、Inbox 的语义意图由 Final Synthesis 分类并由 T08 专项数据集评测；
// 代码在这里强制 Topic 只能承载长期知识和未解决问题。
func validateDestinationTypeComposition(record groundedRecord) error {
	if record.Destination.Type == DestinationTopic &&
		(len(record.Decisions) > 0 || len(record.Tasks) > 0 || len(record.Progress) > 0) {
		return fmt.Errorf("topic destination does not allow decisions, tasks, or progress")
	}
	return nil
}

func validateGroundedText(name string, item groundedText, index evidenceIndex, allowed map[evidenceKind]bool, requireContentMatch bool) error {
	if strings.TrimSpace(item.Content) == "" {
		return fmt.Errorf("%s.content is required", name)
	}
	if err := validateEvidenceIDs(name+".evidence_ids", item.EvidenceIDs, index, allowed, true); err != nil {
		return err
	}
	if requireContentMatch {
		return validateContentMatchesEvidence(name+".content", item.Content, item.EvidenceIDs, index)
	}
	return nil
}

func validateContentMatchesEvidence(name, content string, ids []string, index evidenceIndex) error {
	wanted := normalizeAnalyzedContent(content)
	for _, id := range ids {
		if normalizeAnalyzedContent(index.contents[id]) != wanted {
			return fmt.Errorf("%s does not match cited evidence %q", name, id)
		}
	}
	return nil
}

func validateEvidenceIDs(name string, ids []string, index evidenceIndex, allowed map[evidenceKind]bool, requireNonEmpty bool) error {
	if ids == nil {
		return fmt.Errorf("%s must be an array", name)
	}
	if requireNonEmpty && len(ids) == 0 {
		return fmt.Errorf("%s must contain at least one id", name)
	}
	seen := make(map[string]struct{}, len(ids))
	for position, id := range ids {
		kind, exists := index.kinds[id]
		if !exists {
			return fmt.Errorf("%s[%d] references unknown evidence %q", name, position, id)
		}
		if !allowed[kind] {
			return fmt.Errorf("%s[%d] references %s evidence %q", name, position, kind, id)
		}
		if _, exists := seen[id]; exists {
			return fmt.Errorf("%s[%d] duplicates evidence %q", name, position, id)
		}
		seen[id] = struct{}{}
	}
	return nil
}

// validateDestinationCandidateName 只校验候选名称来源，不判断已有 Markdown canonical name。
// Destination.Type 由 Analyzer 的语义分类规则决定；候选名可以直接来自会话标题，
// 或来自模型引用的、类型相容且正文有证据的 Destination Signal。
func validateDestinationCandidateName(destination groundedDestination, index evidenceIndex, conversationTitle string) error {
	wantedName := normalizeAnalyzedContent(destination.Name)
	if wantedName == normalizeAnalyzedContent(conversationTitle) {
		return nil
	}
	if destination.Type == DestinationInbox {
		return fmt.Errorf("inbox destination name %q must match conversation title %q", destination.Name, conversationTitle)
	}
	wanted := destinationTopic
	if destination.Type == DestinationProject {
		wanted = destinationProjectName
	}
	for _, id := range destination.EvidenceIDs {
		signal, exists := index.destinations[id]
		if !exists {
			continue
		}
		if destination.Type == DestinationTopic && signal.Kind == destinationTopic &&
			normalizeAnalyzedContent(signal.Name) == wantedName {
			return nil
		}
		if destination.Type == DestinationProject &&
			(signal.Kind == destinationProjectName || signal.Kind == destinationProjectGoal) &&
			normalizeAnalyzedContent(signal.Name) == wantedName {
			return nil
		}
	}
	return fmt.Errorf("destination %q name %q lacks matching %q evidence", destination.Type, destination.Name, wanted)
}

func validateGroundedDecision(prefix string, decision groundedDecision, index evidenceIndex) error {
	if err := (Decision{Content: decision.Content, Reason: decision.Reason, Status: decision.Status}).Validate(); err != nil {
		return fmt.Errorf("%s: %w", prefix, err)
	}
	decisionOnly := map[evidenceKind]bool{evidenceDecision: true}
	if err := validateEvidenceIDs(prefix+".evidence_ids", decision.EvidenceIDs, index, decisionOnly, true); err != nil {
		return err
	}
	for _, id := range decision.EvidenceIDs {
		candidate := index.decisions[id]
		if expected, ok := decisionStatusForSignal(candidate.Signal); !ok || expected != decision.Status {
			return fmt.Errorf("%s status %q is not supported by decision evidence %q with signal %q", prefix, decision.Status, id, candidate.Signal)
		}
	}
	if err := validateContentMatchesEvidence(prefix+".content", decision.Content, decision.EvidenceIDs, index); err != nil {
		return err
	}
	if decision.Reason == "" {
		if decision.ReasonEvidenceIDs == nil {
			return fmt.Errorf("%s.reason_evidence_ids must be an array", prefix)
		}
		if len(decision.ReasonEvidenceIDs) != 0 {
			return fmt.Errorf("%s.reason_evidence_ids must be empty when reason is empty", prefix)
		}
		return nil
	}
	if err := validateEvidenceIDs(prefix+".reason_evidence_ids", decision.ReasonEvidenceIDs, index, decisionOnly, true); err != nil {
		return err
	}
	decisionSet := make(map[string]struct{}, len(decision.EvidenceIDs))
	for _, id := range decision.EvidenceIDs {
		decisionSet[id] = struct{}{}
	}
	for _, id := range decision.ReasonEvidenceIDs {
		if _, exists := decisionSet[id]; !exists {
			return fmt.Errorf("%s reason evidence %q is not decision evidence for the same item", prefix, id)
		}
		candidate := index.decisions[id]
		if strings.TrimSpace(candidate.Reason) == "" || len(candidate.ReasonRefs) == 0 {
			return fmt.Errorf("%s reason is not supported by candidate %q", prefix, id)
		}
		if normalizeAnalyzedContent(candidate.Reason) != normalizeAnalyzedContent(decision.Reason) {
			return fmt.Errorf("%s.reason does not match cited evidence %q", prefix, id)
		}
	}
	return nil
}

func decisionStatusForSignal(signal decisionSignal) (DecisionStatus, bool) {
	switch signal {
	case decisionAccepted:
		return DecisionActive, true
	case decisionRejected:
		return DecisionRejected, true
	case decisionSuperseded:
		return DecisionSuperseded, true
	case decisionRevoked:
		return DecisionRevoked, true
	default:
		return "", false
	}
}

func validateGroundedTask(prefix string, task groundedTask, index evidenceIndex) error {
	if err := (Task{Content: task.Content, Status: task.Status}).Validate(); err != nil {
		return fmt.Errorf("%s: %w", prefix, err)
	}
	taskOnly := map[evidenceKind]bool{evidenceTask: true}
	if err := validateEvidenceIDs(prefix+".evidence_ids", task.EvidenceIDs, index, taskOnly, true); err != nil {
		return err
	}
	for _, id := range task.EvidenceIDs {
		candidate := index.tasks[id]
		if candidate.Durability != taskDurable {
			return fmt.Errorf("%s cites non-durable task evidence %q", prefix, id)
		}
		if expected, ok := taskStatusForSignal(candidate.Signal); !ok || expected != task.Status {
			return fmt.Errorf("%s status %q is not supported by task evidence %q with signal %q", prefix, task.Status, id, candidate.Signal)
		}
	}
	if err := validateContentMatchesEvidence(prefix+".content", task.Content, task.EvidenceIDs, index); err != nil {
		return err
	}
	return nil
}

func taskStatusForSignal(signal taskSignal) (TaskStatus, bool) {
	switch signal {
	case taskCommitted:
		return TaskTodo, true
	case taskStarted:
		return TaskInProgress, true
	case taskFinished:
		return TaskCompleted, true
	case taskAbandoned:
		return TaskCancelled, true
	default:
		return "", false
	}
}

func validateFinalDuplicates(record groundedRecord) error {
	seen := make(map[string]string)
	groups := []struct {
		name  string
		items []groundedText
	}{
		{name: "knowledge", items: record.Knowledge},
		{name: "progress", items: record.Progress},
		{name: "questions", items: record.Questions},
	}
	for _, group := range groups {
		for index, item := range group.items {
			key := normalizeAnalyzedContent(item.Content)
			if previous, exists := seen[key]; exists {
				return fmt.Errorf("%s[%d] duplicates %s", group.name, index, previous)
			}
			seen[key] = fmt.Sprintf("%s[%d]", group.name, index)
		}
	}
	for index, item := range record.Decisions {
		key := normalizeAnalyzedContent(item.Content)
		if previous, exists := seen[key]; exists {
			return fmt.Errorf("decisions[%d] duplicates %s", index, previous)
		}
		seen[key] = fmt.Sprintf("decisions[%d]", index)
	}
	for index, item := range record.Tasks {
		key := normalizeAnalyzedContent(item.Content)
		if previous, exists := seen[key]; exists {
			return fmt.Errorf("tasks[%d] duplicates %s", index, previous)
		}
		seen[key] = fmt.Sprintf("tasks[%d]", index)
	}
	return nil
}

func normalizeAnalyzedContent(content string) string {
	return strings.ToLower(strings.Join(strings.Fields(content), " "))
}

func groundedItemCount(record groundedRecord) int {
	return len(record.Knowledge) + len(record.Decisions) + len(record.Tasks) + len(record.Progress) + len(record.Questions)
}

func recordFromGrounded(record groundedRecord) StructuredConversationRecord {
	result := StructuredConversationRecord{
		Title:       strings.TrimSpace(record.Title),
		Summary:     strings.TrimSpace(record.Summary.Content),
		Destination: Destination{Type: record.Destination.Type, Name: strings.TrimSpace(record.Destination.Name)},
		Knowledge:   make([]string, len(record.Knowledge)),
		Decisions:   make([]Decision, len(record.Decisions)),
		Tasks:       make([]Task, len(record.Tasks)),
		Progress:    make([]string, len(record.Progress)),
		Questions:   make([]string, len(record.Questions)),
	}
	for index, item := range record.Knowledge {
		result.Knowledge[index] = strings.TrimSpace(item.Content)
	}
	for index, item := range record.Decisions {
		result.Decisions[index] = Decision{
			Content: strings.TrimSpace(item.Content), Reason: strings.TrimSpace(item.Reason), Status: item.Status,
		}
	}
	for index, item := range record.Tasks {
		result.Tasks[index] = Task{Content: strings.TrimSpace(item.Content), Status: item.Status}
	}
	for index, item := range record.Progress {
		result.Progress[index] = strings.TrimSpace(item.Content)
	}
	for index, item := range record.Questions {
		result.Questions[index] = strings.TrimSpace(item.Content)
	}
	return result
}

func requireArray[T any](name string, value []T) error {
	if value == nil {
		return fmt.Errorf("%s must be an array", name)
	}
	return nil
}
