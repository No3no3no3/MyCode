package processing

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"

	"mycode/internal/core/message"
)

const ProjectStateResolverVersion = "project-state-resolver-v1"

type ResolvedProjectState struct {
	Decisions []SourcedDecision `json:"decisions"`
	Tasks     []SourcedTask     `json:"tasks"`
	Progress  []SourcedText     `json:"progress"`
	Questions []SourcedText     `json:"questions"`
}

func emptyResolvedProjectState() ResolvedProjectState {
	return ResolvedProjectState{Decisions: []SourcedDecision{}, Tasks: []SourcedTask{}, Progress: []SourcedText{}, Questions: []SourcedText{}}
}

func validateResolvedProjectState(state ResolvedProjectState) error {
	if state.Decisions == nil || state.Tasks == nil || state.Progress == nil || state.Questions == nil {
		return fmt.Errorf("all current state collections must be arrays")
	}
	seen := make(map[string]struct{})
	add := func(itemID, content string, refs []SourceTurnRef) error {
		if err := validateSourcedItem(itemID, content, refs); err != nil {
			return err
		}
		if _, duplicate := seen[itemID]; duplicate {
			return fmt.Errorf("item id %q is duplicated", itemID)
		}
		seen[itemID] = struct{}{}
		return nil
	}
	for index, item := range state.Decisions {
		if item.Status != DecisionActive {
			return fmt.Errorf("decisions[%d] is not active", index)
		}
		if err := add(item.ItemID, item.Content, item.TurnRefs); err != nil {
			return fmt.Errorf("decisions[%d]: %w", index, err)
		}
	}
	for index, item := range state.Tasks {
		if item.Status != TaskTodo && item.Status != TaskInProgress {
			return fmt.Errorf("tasks[%d] is not a current action", index)
		}
		if err := add(item.ItemID, item.Content, item.TurnRefs); err != nil {
			return fmt.Errorf("tasks[%d]: %w", index, err)
		}
	}
	for index, item := range state.Progress {
		if err := add(item.ItemID, item.Content, item.TurnRefs); err != nil {
			return fmt.Errorf("progress[%d]: %w", index, err)
		}
	}
	for index, item := range state.Questions {
		if err := add(item.ItemID, item.Content, item.TurnRefs); err != nil {
			return fmt.Errorf("questions[%d]: %w", index, err)
		}
	}
	return nil
}

type ProjectStateResolver struct{ generator message.StructuredGenerator }

func NewProjectStateResolver(generator message.StructuredGenerator) (*ProjectStateResolver, error) {
	if generator == nil {
		return nil, errors.New("project state resolver generator is required")
	}
	return &ProjectStateResolver{generator: generator}, nil
}

func (r *ProjectStateResolver) Version() string { return ProjectStateResolverVersion }

type projectStateItemKind string

const (
	projectStateDecision projectStateItemKind = "decision"
	projectStateTask     projectStateItemKind = "task"
	projectStateProgress projectStateItemKind = "progress"
	projectStateQuestion projectStateItemKind = "question"
)

type projectStateItemPosition struct {
	Source          ConversationSource `json:"source"`
	ConversationID  string             `json:"conversation_id"`
	LatestTurnIndex int                `json:"latest_turn_index"`
	LatestAt        string             `json:"latest_at"`
	globalOrder     int
}

type projectStateCandidate struct {
	ItemID   string                   `json:"item_id"`
	Kind     projectStateItemKind     `json:"kind"`
	Content  string                   `json:"content"`
	Reason   string                   `json:"reason"`
	Status   string                   `json:"status"`
	TurnRefs []SourceTurnRef          `json:"turn_refs"`
	Position projectStateItemPosition `json:"position"`
}

type projectStateResolverInput struct {
	Destination Destination             `json:"destination"`
	Candidates  []projectStateCandidate `json:"candidates"`
	Sources     []ConversationExcerpt   `json:"sources"`
}

type rawProjectStateLineage struct {
	MemberItemIDs []string `json:"member_item_ids"`
	CurrentItemID string   `json:"current_item_id"`
}

type rawProjectStateResolverOutput struct {
	DecisionLineages []rawProjectStateLineage `json:"decision_lineages"`
	TaskLineages     []rawProjectStateLineage `json:"task_lineages"`
	ProgressLineages []rawProjectStateLineage `json:"progress_lineages"`
	QuestionLineages []rawProjectStateLineage `json:"question_lineages"`
}

const projectStateResolverPrompt = `你是个人 AI 对话知识库的 Project State Resolver。

输入是一项真实 Project 在当前批次中的 Decision、Task、Progress、Question 条目，以及这些条目引用的完整 Turns。Sources 保持 Conversation 边界；Conversation 内按 Turn Index 排序，不同 Conversation 按已知时间从旧到新排列。latest_at 为空表示来源没有可靠时间。

你的任务是按语义把同一项方案、任务、进度或问题组成 lineage，并为每个 lineage 选择当前条目。

规则：
- 每个 candidate item_id 必须且只能出现在同 kind 的一个 lineage 的 member_item_ids 中。
- current_item_id 必须是 member_item_ids 中语义和时间上最新的当前表达。
- Decision：后来的用户明确采用、替换、拒绝或撤销可以更新早期方案；AI 单方面建议不能覆盖用户决定。
- Task：同一任务的 todo、in_progress、completed、cancelled 属于同一 lineage，选择最新状态。
- Progress：语义重复的完成结果合并为一个 lineage；不同实际结果保持分开。
- Question：仍未解决则选择最新表达；已被后续明确结论解决时 current_item_id 使用空字符串。
- 不同 Conversation 缺少可靠时间且无法确认先后时，不要假设覆盖关系，保持为不同 lineage。
- 不改写条目内容，不创造 ItemID，不生成 Markdown，不使用外部知识。

只返回符合 Schema 的 JSON。`

func (r *ProjectStateResolver) Resolve(ctx context.Context, destination Destination, fragments []UnitFragment, corpus *BatchCorpus) (ResolvedProjectState, error) {
	if err := destination.Validate(); err != nil {
		return ResolvedProjectState{}, err
	}
	if destination.Type != DestinationProject {
		return ResolvedProjectState{}, fmt.Errorf("project destination is required")
	}
	input, candidatesByID, err := buildProjectStateResolverInput(destination, fragments, corpus)
	if err != nil {
		return ResolvedProjectState{}, err
	}
	if len(input.Candidates) == 0 {
		return emptyResolvedProjectState(), nil
	}
	payload, err := json.Marshal(input)
	if err != nil {
		return ResolvedProjectState{}, fmt.Errorf("project state resolver input: %w", err)
	}
	request := message.StructuredRequest{Messages: []message.Message{message.SystemMessage(projectStateResolverPrompt), message.UserMessage(string(payload))}, Schema: projectStateResolverOutputSchema()}
	raw, err := generateProjectStateResolverStage(ctx, r.generator, request)
	if err != nil {
		return ResolvedProjectState{}, err
	}
	resolved, validationErr := decodeAndValidateProjectStateResolution(raw, input.Candidates, candidatesByID)
	if validationErr != nil {
		repair := request
		repair.Messages = append(append([]message.Message(nil), request.Messages...), message.AssistantMessage(string(raw)), message.UserMessage("上一个 JSON 未通过确定性校验："+validationErr.Error()+"。请只使用输入中的 ItemID，保证每个候选在同 kind 中恰好分组一次，并返回完整 JSON。"))
		raw, err = generateProjectStateResolverStage(ctx, r.generator, repair)
		if err != nil {
			return ResolvedProjectState{}, err
		}
		resolved, validationErr = decodeAndValidateProjectStateResolution(raw, input.Candidates, candidatesByID)
		if validationErr != nil {
			return ResolvedProjectState{}, fmt.Errorf("project state resolver remained invalid after one repair: %w", validationErr)
		}
	}
	return resolved, nil
}

func buildProjectStateResolverInput(destination Destination, fragments []UnitFragment, corpus *BatchCorpus) (projectStateResolverInput, map[string]any, error) {
	if corpus == nil {
		return projectStateResolverInput{}, nil, fmt.Errorf("batch corpus is required")
	}
	candidates := make([]projectStateCandidate, 0)
	itemsByID := make(map[string]any)
	refs := make([]SourceTurnRef, 0)
	seenRefs := make(map[string]struct{})
	addRefs := func(values []SourceTurnRef) {
		for _, ref := range values {
			if _, duplicate := seenRefs[ref.Key()]; duplicate {
				continue
			}
			seenRefs[ref.Key()] = struct{}{}
			refs = append(refs, ref)
		}
	}
	add := func(id string, kind projectStateItemKind, content, reason, status string, turnRefs []SourceTurnRef, value any) error {
		if _, duplicate := itemsByID[id]; duplicate {
			return fmt.Errorf("state item %q is duplicated", id)
		}
		position, err := latestProjectStateItemPosition(corpus, turnRefs)
		if err != nil {
			return fmt.Errorf("state item %q position: %w", id, err)
		}
		itemsByID[id] = value
		candidates = append(candidates, projectStateCandidate{ItemID: id, Kind: kind, Content: content, Reason: reason, Status: status, TurnRefs: append([]SourceTurnRef(nil), turnRefs...), Position: position})
		addRefs(turnRefs)
		return nil
	}

	for fragmentIndex, fragment := range fragments {
		if err := fragment.Validate(); err != nil {
			return projectStateResolverInput{}, nil, fmt.Errorf("fragments[%d]: %w", fragmentIndex, err)
		}
		if fragment.Destination.Type != DestinationProject {
			return projectStateResolverInput{}, nil, fmt.Errorf("fragments[%d] is not a project fragment", fragmentIndex)
		}
		for _, item := range fragment.Decisions {
			if err := add(item.ItemID, projectStateDecision, item.Content, item.Reason, string(item.Status), item.TurnRefs, item); err != nil {
				return projectStateResolverInput{}, nil, err
			}
		}
		for _, item := range fragment.Tasks {
			if err := add(item.ItemID, projectStateTask, item.Content, "", string(item.Status), item.TurnRefs, item); err != nil {
				return projectStateResolverInput{}, nil, err
			}
		}
		for _, item := range fragment.Progress {
			if err := add(item.ItemID, projectStateProgress, item.Content, "", "", item.TurnRefs, item); err != nil {
				return projectStateResolverInput{}, nil, err
			}
		}
		for _, item := range fragment.Questions {
			if err := add(item.ItemID, projectStateQuestion, item.Content, "", "", item.TurnRefs, item); err != nil {
				return projectStateResolverInput{}, nil, err
			}
		}
	}
	sort.SliceStable(candidates, func(i, j int) bool { return projectStateCandidateLess(candidates[i], candidates[j]) })
	sources, err := corpus.Excerpts(refs)
	if err != nil {
		return projectStateResolverInput{}, nil, fmt.Errorf("restore project state turns: %w", err)
	}
	return projectStateResolverInput{Destination: destination, Candidates: candidates, Sources: sources}, itemsByID, nil
}

func latestProjectStateItemPosition(corpus *BatchCorpus, refs []SourceTurnRef) (projectStateItemPosition, error) {
	if len(refs) == 0 {
		return projectStateItemPosition{}, fmt.Errorf("turn refs are required")
	}
	position := projectStateItemPosition{Source: refs[0].Source, ConversationID: refs[0].ConversationID, LatestTurnIndex: -1, globalOrder: -1}
	var latestAt time.Time
	for index, ref := range refs {
		if ref.Source != position.Source || ref.ConversationID != position.ConversationID {
			return projectStateItemPosition{}, fmt.Errorf("turn_refs[%d] belongs to a different conversation", index)
		}
		entry, ok := corpus.turns[ref.Key()]
		if !ok {
			return projectStateItemPosition{}, fmt.Errorf("turn_refs[%d] %q is not present in the batch corpus", index, ref.TurnID)
		}
		if entry.turn.Index > position.LatestTurnIndex {
			position.LatestTurnIndex = entry.turn.Index
		}
		if entry.order > position.globalOrder {
			position.globalOrder = entry.order
		}
		if occurredAt := entry.turn.OccurredAt(); occurredAt.After(latestAt) {
			latestAt = occurredAt
		}
	}
	if !latestAt.IsZero() {
		position.LatestAt = latestAt.UTC().Format(time.RFC3339Nano)
	}
	return position, nil
}

func projectStateCandidateLess(left, right projectStateCandidate) bool {
	if left.Position.Source == right.Position.Source && left.Position.ConversationID == right.Position.ConversationID {
		if left.Position.LatestTurnIndex != right.Position.LatestTurnIndex {
			return left.Position.LatestTurnIndex < right.Position.LatestTurnIndex
		}
	}
	leftTime, leftKnown := parsePositionTime(left.Position.LatestAt)
	rightTime, rightKnown := parsePositionTime(right.Position.LatestAt)
	if leftKnown && rightKnown && !leftTime.Equal(rightTime) {
		return leftTime.Before(rightTime)
	}
	if leftKnown != rightKnown {
		return !leftKnown
	}
	return left.Position.globalOrder < right.Position.globalOrder
}

func parsePositionTime(value string) (time.Time, bool) {
	if value == "" {
		return time.Time{}, false
	}
	parsed, err := time.Parse(time.RFC3339Nano, value)
	return parsed, err == nil
}

func projectStateResolverOutputSchema() message.JSONSchema {
	lineage := objectSchema(map[string]any{"member_item_ids": arraySchema(stringSchema()), "current_item_id": stringSchema()}, "member_item_ids", "current_item_id")
	return message.JSONSchema{Name: "project_state_resolution_v1", Description: "Semantic state lineages and current items for one real project.", Schema: objectSchema(map[string]any{
		"decision_lineages": arraySchema(lineage), "task_lineages": arraySchema(lineage), "progress_lineages": arraySchema(lineage), "question_lineages": arraySchema(lineage),
	}, "decision_lineages", "task_lineages", "progress_lineages", "question_lineages")}
}

func generateProjectStateResolverStage(ctx context.Context, generator message.StructuredGenerator, request message.StructuredRequest) (json.RawMessage, error) {
	response, err := generator.GenerateStructured(ctx, request)
	if err != nil {
		return nil, fmt.Errorf("project state resolver structured generation: %w", err)
	}
	switch response.Status {
	case message.StructuredOutputCompleted:
		return response.JSON, nil
	case message.StructuredOutputRefused:
		return nil, fmt.Errorf("project state resolver output refused: %s", strings.TrimSpace(response.Refusal))
	case message.StructuredOutputTruncated:
		return nil, fmt.Errorf("project state resolver output truncated: %s", strings.TrimSpace(response.Diagnostics.StopReason))
	default:
		return nil, fmt.Errorf("project state resolver returned unsupported output status %q", response.Status)
	}
}

func decodeAndValidateProjectStateResolution(raw json.RawMessage, candidates []projectStateCandidate, itemsByID map[string]any) (ResolvedProjectState, error) {
	var output rawProjectStateResolverOutput
	if err := decodeStrictJSON(raw, &output); err != nil {
		return ResolvedProjectState{}, fmt.Errorf("decode JSON: %w", err)
	}
	if output.DecisionLineages == nil || output.TaskLineages == nil || output.ProgressLineages == nil || output.QuestionLineages == nil {
		return ResolvedProjectState{}, fmt.Errorf("all lineage collections must be arrays")
	}
	candidateByID := make(map[string]projectStateCandidate, len(candidates))
	byKind := make(map[projectStateItemKind][]string)
	for _, candidate := range candidates {
		candidateByID[candidate.ItemID] = candidate
		byKind[candidate.Kind] = append(byKind[candidate.Kind], candidate.ItemID)
	}

	resolved := emptyResolvedProjectState()
	selected := make(map[projectStateItemKind][]string)
	groups := []struct {
		kind     projectStateItemKind
		lineages []rawProjectStateLineage
	}{
		{projectStateDecision, output.DecisionLineages},
		{projectStateTask, output.TaskLineages},
		{projectStateProgress, output.ProgressLineages},
		{projectStateQuestion, output.QuestionLineages},
	}
	for _, group := range groups {
		current, err := validateProjectStateLineages(group.kind, group.lineages, byKind[group.kind], candidateByID)
		if err != nil {
			return ResolvedProjectState{}, err
		}
		selected[group.kind] = current
	}

	for _, id := range selected[projectStateDecision] {
		item, ok := itemsByID[id].(SourcedDecision)
		if !ok {
			return ResolvedProjectState{}, fmt.Errorf("current decision %q has invalid source type", id)
		}
		if item.Status == DecisionActive {
			resolved.Decisions = append(resolved.Decisions, item)
		}
	}
	for _, id := range selected[projectStateTask] {
		item, ok := itemsByID[id].(SourcedTask)
		if !ok {
			return ResolvedProjectState{}, fmt.Errorf("current task %q has invalid source type", id)
		}
		if item.Status == TaskTodo || item.Status == TaskInProgress {
			resolved.Tasks = append(resolved.Tasks, item)
		}
	}
	for _, id := range selected[projectStateProgress] {
		item, ok := itemsByID[id].(SourcedText)
		if !ok {
			return ResolvedProjectState{}, fmt.Errorf("current progress %q has invalid source type", id)
		}
		resolved.Progress = append(resolved.Progress, item)
	}
	for _, id := range selected[projectStateQuestion] {
		item, ok := itemsByID[id].(SourcedText)
		if !ok {
			return ResolvedProjectState{}, fmt.Errorf("current question %q has invalid source type", id)
		}
		resolved.Questions = append(resolved.Questions, item)
	}
	return resolved, nil
}

func validateProjectStateLineages(kind projectStateItemKind, lineages []rawProjectStateLineage, allowedIDs []string, candidates map[string]projectStateCandidate) ([]string, error) {
	allowed := make(map[string]struct{}, len(allowedIDs))
	for _, id := range allowedIDs {
		allowed[id] = struct{}{}
	}
	seen := make(map[string]struct{}, len(allowedIDs))
	currentIDs := make([]string, 0, len(lineages))
	for lineageIndex, lineage := range lineages {
		prefix := fmt.Sprintf("%s_lineages[%d]", kind, lineageIndex)
		if len(lineage.MemberItemIDs) == 0 {
			return nil, fmt.Errorf("%s.member_item_ids are required", prefix)
		}
		members := make(map[string]struct{}, len(lineage.MemberItemIDs))
		for itemIndex, id := range lineage.MemberItemIDs {
			if _, ok := allowed[id]; !ok {
				return nil, fmt.Errorf("%s.member_item_ids[%d] %q is unknown or has a different kind", prefix, itemIndex, id)
			}
			if _, duplicate := seen[id]; duplicate {
				return nil, fmt.Errorf("%s.member_item_ids[%d] duplicates an assigned item", prefix, itemIndex)
			}
			seen[id] = struct{}{}
			members[id] = struct{}{}
		}
		if lineage.CurrentItemID == "" {
			if kind != projectStateQuestion {
				return nil, fmt.Errorf("%s.current_item_id is required", prefix)
			}
			continue
		}
		if _, ok := members[lineage.CurrentItemID]; !ok {
			return nil, fmt.Errorf("%s.current_item_id must belong to member_item_ids", prefix)
		}
		current := candidates[lineage.CurrentItemID]
		for _, memberID := range lineage.MemberItemIDs {
			member := candidates[memberID]
			if projectStateCandidateIsComparablyOlder(current, member) {
				return nil, fmt.Errorf("%s.current_item_id is older than member %q", prefix, memberID)
			}
		}
		currentIDs = append(currentIDs, lineage.CurrentItemID)
	}
	if len(seen) != len(allowed) {
		return nil, fmt.Errorf("every %s item must be assigned exactly once", kind)
	}
	return currentIDs, nil
}

func projectStateCandidateIsComparablyOlder(current, other projectStateCandidate) bool {
	if current.Position.Source == other.Position.Source && current.Position.ConversationID == other.Position.ConversationID {
		return current.Position.LatestTurnIndex < other.Position.LatestTurnIndex
	}
	currentTime, currentKnown := parsePositionTime(current.Position.LatestAt)
	otherTime, otherKnown := parsePositionTime(other.Position.LatestAt)
	return currentKnown && otherKnown && currentTime.Before(otherTime)
}
