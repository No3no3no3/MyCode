package pipeline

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

const ProjectStateResolverVersion = "project-state-resolver-v2"

type ResolvedProjectState struct {
	Decisions  []Decision        `json:"decisions"`
	Tasks      []Task            `json:"tasks"`
	Progress   []ProjectProgress `json:"progress"`
	Questions  []string          `json:"questions"`
	SourceRefs []SourceTurnRef   `json:"-"`
}

func emptyResolvedProjectState() ResolvedProjectState {
	return ResolvedProjectState{Decisions: []Decision{}, Tasks: []Task{}, Progress: []ProjectProgress{}, Questions: []string{}, SourceRefs: []SourceTurnRef{}}
}

func validateResolvedProjectState(state ResolvedProjectState) error {
	if state.Decisions == nil || state.Tasks == nil || state.Progress == nil || state.Questions == nil {
		return fmt.Errorf("all current state collections must be arrays")
	}
	for index, item := range state.Decisions {
		if item.Status != DecisionActive {
			return fmt.Errorf("decisions[%d] is not active", index)
		}
		if err := item.Validate(); err != nil {
			return fmt.Errorf("decisions[%d]: %w", index, err)
		}
	}
	for index, item := range state.Tasks {
		if item.Status != TaskTodo && item.Status != TaskInProgress {
			return fmt.Errorf("tasks[%d] is not a current action", index)
		}
		if err := item.Validate(); err != nil {
			return fmt.Errorf("tasks[%d]: %w", index, err)
		}
	}
	for index, item := range state.Progress {
		if strings.TrimSpace(item.Content) == "" {
			return fmt.Errorf("progress[%d].content is required", index)
		}
	}
	for index, item := range state.Questions {
		if strings.TrimSpace(item) == "" {
			return fmt.Errorf("questions[%d] is blank", index)
		}
	}
	seenRefs := make(map[string]struct{}, len(state.SourceRefs))
	for index, ref := range state.SourceRefs {
		if err := ref.Validate(); err != nil {
			return fmt.Errorf("source_refs[%d]: %w", index, err)
		}
		if _, duplicate := seenRefs[ref.Key()]; duplicate {
			return fmt.Errorf("source_refs[%d] is duplicated", index)
		}
		seenRefs[ref.Key()] = struct{}{}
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
	Origin   string                   `json:"origin"`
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

输入包含一项真实 Project 的已有 Markdown 当前状态（origin=existing）和本批增量状态（origin=batch）。existing 是上次成功批次的基线，时间上一定早于 batch；batch 条目附带完整 Turns。Sources 保持 Conversation 边界；Conversation 内按 Turn Index 排序，不同 Conversation 按已知时间从旧到新排列。latest_at 为空表示来源没有可靠时间。

你的任务是按语义把同一项方案、任务、进度或问题组成 lineage，并为每个 lineage 选择当前条目。

规则：
- 每个 candidate item_id 必须且只能出现在同 kind 的一个 lineage 的 member_item_ids 中。
- current_item_id 必须是 member_item_ids 中语义和时间上最新的当前表达。
- 未被本批提及或改变的 existing 状态必须保留为当前项，不能因为本批没有重复陈述而删除。
- 同一 lineage 同时包含 existing 和 batch 时，batch 是更新表达；不得选择 existing 覆盖 batch。
- Decision：后来的用户明确采用、替换、拒绝或撤销可以更新早期方案；AI 单方面建议不能覆盖用户决定。
- Task：同一任务的 todo、in_progress、completed、cancelled 属于同一 lineage，选择最新状态。
- Progress：语义重复的完成结果合并为一个 lineage；不同实际结果保持分开。
- Question：仍未解决则选择最新表达；已被后续明确结论解决时 current_item_id 使用空字符串。
- 不同 Conversation 缺少可靠时间且无法确认先后时，不要假设覆盖关系，保持为不同 lineage。
- 不改写条目内容，不创造 ItemID，不生成 Markdown，不使用外部知识。

只返回符合 Schema 的 JSON。`

// 从本批 fragments 中找出当前仍有效的决策、任务、进度和问题。
func (r *ProjectStateResolver) Resolve(ctx context.Context, destination Destination, existing ProjectState, fragments []UnitFragment, corpus *BatchCorpus) (ResolvedProjectState, error) {
	if err := destination.Validate(); err != nil {
		return ResolvedProjectState{}, err
	}
	if destination.Type != DestinationProject {
		return ResolvedProjectState{}, fmt.Errorf("project destination is required")
	}
	input, candidatesByID, err := buildProjectStateResolverInput(destination, existing, fragments, corpus)
	if err != nil {
		return ResolvedProjectState{}, err
	}
	if batchProjectStateItemCount(fragments) == 0 {
		return resolvedProjectStateFromExisting(existing), nil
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

// buildProjectStateResolverInput 从同一真实 Project 的 Fragments 中提取状态条目，
// 恢复其引用的完整 Turn，并构造 State Resolver 的候选输入和条目索引。
func buildProjectStateResolverInput(destination Destination, existing ProjectState, fragments []UnitFragment, corpus *BatchCorpus) (projectStateResolverInput, map[string]any, error) {
	if corpus == nil {
		return projectStateResolverInput{}, nil, fmt.Errorf("batch corpus is required")
	}
	if err := validateResolvedProjectState(resolvedProjectStateFromExisting(existing)); err != nil {
		return projectStateResolverInput{}, nil, fmt.Errorf("existing project state: %w", err)
	}
	candidates := make([]projectStateCandidate, 0)
	itemsByID := make(map[string]any)
	refs := make([]SourceTurnRef, 0)
	seenRefs := make(map[string]struct{})
	//  收集证据引用
	addRefs := func(values []SourceTurnRef) {
		for _, ref := range values {
			if _, duplicate := seenRefs[ref.Key()]; duplicate {
				continue
			}
			seenRefs[ref.Key()] = struct{}{}
			refs = append(refs, ref)
		}
	}
	// addExisting 添加旧状态
	addExisting := func(id string, kind projectStateItemKind, content, reason, status string, value any) error {
		if _, duplicate := itemsByID[id]; duplicate {
			return fmt.Errorf("state item %q is duplicated", id)
		}
		itemsByID[id] = value
		candidates = append(candidates, projectStateCandidate{ItemID: id, Kind: kind, Origin: "existing", Content: content, Reason: reason, Status: status, TurnRefs: []SourceTurnRef{}, Position: projectStateItemPosition{LatestTurnIndex: -1, globalOrder: len(candidates)}})
		return nil
	}
	// 添加本批增量
	addBatch := func(id string, kind projectStateItemKind, content, reason, status string, turnRefs []SourceTurnRef, value any) error {
		if _, duplicate := itemsByID[id]; duplicate {
			return fmt.Errorf("state item %q is duplicated", id)
		}
		position, err := latestProjectStateItemPosition(corpus, turnRefs)
		if err != nil {
			return fmt.Errorf("state item %q position: %w", id, err)
		}
		itemsByID[id] = value
		candidates = append(candidates, projectStateCandidate{ItemID: id, Kind: kind, Origin: "batch", Content: content, Reason: reason, Status: status, TurnRefs: append([]SourceTurnRef(nil), turnRefs...), Position: position})
		addRefs(turnRefs)
		return nil
	}
	for index, item := range existing.Decisions {
		if err := addExisting(existingProjectStateItemID(projectStateDecision, index), projectStateDecision, item.Content, item.Reason, string(item.Status), item); err != nil {
			return projectStateResolverInput{}, nil, err
		}
	}
	for index, item := range existing.Tasks {
		if err := addExisting(existingProjectStateItemID(projectStateTask, index), projectStateTask, item.Content, "", string(item.Status), item); err != nil {
			return projectStateResolverInput{}, nil, err
		}
	}
	for index, item := range existing.Progress {
		if err := addExisting(existingProjectStateItemID(projectStateProgress, index), projectStateProgress, item.Content, "", "", item); err != nil {
			return projectStateResolverInput{}, nil, err
		}
	}
	for index, item := range existing.Questions {
		if err := addExisting(existingProjectStateItemID(projectStateQuestion, index), projectStateQuestion, item, "", "", item); err != nil {
			return projectStateResolverInput{}, nil, err
		}
	}

	for fragmentIndex, fragment := range fragments {
		if err := fragment.Validate(); err != nil {
			return projectStateResolverInput{}, nil, fmt.Errorf("fragments[%d]: %w", fragmentIndex, err)
		}
		if fragment.Destination.Type != DestinationProject {
			return projectStateResolverInput{}, nil, fmt.Errorf("fragments[%d] is not a project fragment", fragmentIndex)
		}
		for _, item := range fragment.Decisions {
			if err := addBatch(item.ItemID, projectStateDecision, item.Content, item.Reason, string(item.Status), item.TurnRefs, item); err != nil {
				return projectStateResolverInput{}, nil, err
			}
		}
		for _, item := range fragment.Tasks {
			if err := addBatch(item.ItemID, projectStateTask, item.Content, "", string(item.Status), item.TurnRefs, item); err != nil {
				return projectStateResolverInput{}, nil, err
			}
		}
		for _, item := range fragment.Progress {
			if err := addBatch(item.ItemID, projectStateProgress, item.Content, "", "", item.TurnRefs, item); err != nil {
				return projectStateResolverInput{}, nil, err
			}
		}
		for _, item := range fragment.Questions {
			if err := addBatch(item.ItemID, projectStateQuestion, item.Content, "", "", item.TurnRefs, item); err != nil {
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

// 这个状态条目的“最新证据坐标”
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
		turnPosition, err := corpus.Position(ref)
		if err != nil {
			return projectStateItemPosition{}, fmt.Errorf("turn_refs[%d]: %w", index, err)
		}
		if turnPosition.TurnIndex > position.LatestTurnIndex {
			position.LatestTurnIndex = turnPosition.TurnIndex
		}
		if turnPosition.BatchOrder > position.globalOrder {
			position.globalOrder = turnPosition.BatchOrder
		}
		if occurredAt := turnPosition.OccurredAt; occurredAt.After(latestAt) {
			latestAt = occurredAt
		}
	}
	if !latestAt.IsZero() {
		position.LatestAt = latestAt.UTC().Format(time.RFC3339Nano)
	}
	return position, nil
}

func projectStateCandidateLess(left, right projectStateCandidate) bool {
	if left.Origin != right.Origin {
		return left.Origin == "existing"
	}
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
	//根据 ID 查 Candidate 的来源和时间位置；
	candidateByID := make(map[string]projectStateCandidate, len(candidates))
	// 确定每种类型允许出现哪些 ID。
	byKind := make(map[projectStateItemKind][]string)
	for _, candidate := range candidates {
		candidateByID[candidate.ItemID] = candidate
		byKind[candidate.Kind] = append(byKind[candidate.Kind], candidate.ItemID)
	}

	resolved := emptyResolvedProjectState()
	seenSourceRefs := make(map[string]struct{})
	addSourceRefs := func(id string) {
		for _, ref := range candidateByID[id].TurnRefs {
			if _, duplicate := seenSourceRefs[ref.Key()]; duplicate {
				continue
			}
			seenSourceRefs[ref.Key()] = struct{}{}
			resolved.SourceRefs = append(resolved.SourceRefs, ref)
		}
	}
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
		var item Decision
		switch value := itemsByID[id].(type) {
		case Decision:
			item = value
		case SourcedDecision:
			item = Decision{Content: value.Content, Reason: value.Reason, Status: value.Status}
		default:
			return ResolvedProjectState{}, fmt.Errorf("current decision %q has invalid source type", id)
		}
		if item.Status == DecisionActive {
			resolved.Decisions = append(resolved.Decisions, item)
			addSourceRefs(id)
		}
	}
	for _, id := range selected[projectStateTask] {
		var item Task
		switch value := itemsByID[id].(type) {
		case Task:
			item = value
		case SourcedTask:
			item = Task{Content: value.Content, Status: value.Status}
		default:
			return ResolvedProjectState{}, fmt.Errorf("current task %q has invalid source type", id)
		}
		if item.Status == TaskTodo || item.Status == TaskInProgress {
			resolved.Tasks = append(resolved.Tasks, item)
			addSourceRefs(id)
		}
	}
	for _, id := range selected[projectStateProgress] {
		var item ProjectProgress
		switch value := itemsByID[id].(type) {
		case ProjectProgress:
			item = value
		case SourcedText:
			item = ProjectProgress{Content: value.Content}
		default:
			return ResolvedProjectState{}, fmt.Errorf("current progress %q has invalid source type", id)
		}
		resolved.Progress = append(resolved.Progress, item)
		addSourceRefs(id)
	}
	for _, id := range selected[projectStateQuestion] {
		var item string
		switch value := itemsByID[id].(type) {
		case string:
			item = value
		case SourcedText:
			item = value.Content
		default:
			return ResolvedProjectState{}, fmt.Errorf("current question %q has invalid source type", id)
		}
		resolved.Questions = append(resolved.Questions, item)
		addSourceRefs(id)
	}
	if err := validateResolvedProjectState(resolved); err != nil {
		return ResolvedProjectState{}, err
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
	if current.Origin != other.Origin {
		return current.Origin == "existing" && other.Origin == "batch"
	}
	if current.Origin == "existing" {
		return false
	}
	if current.Position.Source == other.Position.Source && current.Position.ConversationID == other.Position.ConversationID {
		return current.Position.LatestTurnIndex < other.Position.LatestTurnIndex
	}
	currentTime, currentKnown := parsePositionTime(current.Position.LatestAt)
	otherTime, otherKnown := parsePositionTime(other.Position.LatestAt)
	return currentKnown && otherKnown && currentTime.Before(otherTime)
}

func existingProjectStateItemID(kind projectStateItemKind, index int) string {
	return fmt.Sprintf("existing-%s-%d", kind, index)
}

func batchProjectStateItemCount(fragments []UnitFragment) int {
	total := 0
	for _, fragment := range fragments {
		total += len(fragment.Decisions) + len(fragment.Tasks) + len(fragment.Progress) + len(fragment.Questions)
	}
	return total
}

func resolvedProjectStateFromExisting(existing ProjectState) ResolvedProjectState {
	return ResolvedProjectState{
		Decisions:  append([]Decision{}, existing.Decisions...),
		Tasks:      append([]Task{}, existing.Tasks...),
		Progress:   append([]ProjectProgress{}, existing.Progress...),
		Questions:  append([]string{}, existing.Questions...),
		SourceRefs: []SourceTurnRef{},
	}
}
