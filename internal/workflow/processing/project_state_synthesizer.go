package processing

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"unicode/utf8"

	"mycode/internal/core/message"
)

const ProjectStateSynthesizerVersion = "project-state-synthesizer-v3"

type ProjectKnowledge struct {
	UnitTitle    string `json:"unit_title"`
	BodyMarkdown string `json:"body_markdown"`
}

type ProjectProgress struct {
	Content string `json:"content"`
}

type ProjectState struct {
	Overview    string             `json:"overview"`
	Knowledge   []ProjectKnowledge `json:"knowledge"`
	Decisions   []Decision         `json:"decisions"`
	Tasks       []Task             `json:"tasks"`
	Progress    []ProjectProgress  `json:"progress"`
	Questions   []string           `json:"questions"`
	UsedItemIDs []string           `json:"used_item_ids"`
}

// projectStateModelOutput contains only fields that require model judgment.
// UsedItemIDs is deterministic pipeline metadata and is attached by code.
type projectStateModelOutput struct {
	Overview  string             `json:"overview"`
	Knowledge []ProjectKnowledge `json:"knowledge"`
}

type projectKnowledgeFragmentInput struct {
	FragmentID string        `json:"fragment_id"`
	UnitTitle  string        `json:"unit_title"`
	Knowledge  []SourcedText `json:"knowledge"`
}

type ProjectCompositionInput struct {
	Destination       Destination                     `json:"destination"`
	ExistingKnowledge []ProjectKnowledge              `json:"existing_knowledge"`
	Knowledge         []projectKnowledgeFragmentInput `json:"knowledge_fragments"`
	CurrentState      ResolvedProjectState            `json:"current_state"`
	Sources           []ConversationExcerpt           `json:"sources"`
	InputItemIDs      []string                        `json:"-"`
}

type ProjectStateSynthesizer struct {
	generator      message.StructuredGenerator
	maxSourceRunes int
	maxBodyRunes   int
}

func NewProjectStateSynthesizer(generator message.StructuredGenerator) (*ProjectStateSynthesizer, error) {
	if generator == nil {
		return nil, errors.New("project state synthesizer generator is required")
	}
	return &ProjectStateSynthesizer{generator: generator, maxSourceRunes: DefaultCompositionSourceRunes, maxBodyRunes: DefaultTopicBodyRunes}, nil
}

func (s *ProjectStateSynthesizer) Version() string { return ProjectStateSynthesizerVersion }

const projectStateSynthesizerPrompt = `你是个人 AI 对话知识库的 Project State Synthesizer。

输入是一个已经完成 Project 身份解析和状态归并的真实项目。existing_knowledge 是已有 Project 中仍可复用的知识正文；knowledge_fragments 是本批知识条目；current_state 是 State Resolver 已确定的当前有效状态；sources 是这些内容引用的完整 Turns。

规则：
- Overview 简洁说明项目目标、当前采用方案和完成程度。
- Knowledge 按真正有长期价值的 Unit 组织；body_markdown 是 H3 下正文，不得包含 H1/H2/H3，可按需使用 H4。
- current_state 是权威状态，不重新判断、不补充、不恢复已被 State Resolver 排除的旧 Decision、Task、Progress 或 Question。
- Overview 必须以 current_state 为准，不能把旧方案、已完成任务或已解决问题写成当前状态。
- existing_knowledge 中仍然正确的重要知识应保留；当前材料明确纠正时才更新。
- 不使用外部知识，不展示 Turn 引用或 item_id。

只返回符合 Schema 的 JSON。`

func (s *ProjectStateSynthesizer) Synthesize(ctx context.Context, destination Destination, existingKnowledge []ProjectKnowledge, fragments []UnitFragment, currentState ResolvedProjectState, corpus *BatchCorpus) (ProjectState, error) {
	input, err := buildProjectCompositionInput(destination, existingKnowledge, fragments, currentState, corpus, s.maxSourceRunes)
	if err != nil {
		return ProjectState{}, err
	}
	payload, err := json.Marshal(input)
	if err != nil {
		return ProjectState{}, fmt.Errorf("project state input: %w", err)
	}
	request := message.StructuredRequest{Messages: []message.Message{message.SystemMessage(projectStateSynthesizerPrompt), message.UserMessage(string(payload))}, Schema: projectStateOutputSchema()}
	raw, err := generateProjectStateStage(ctx, s.generator, request)
	if err != nil {
		return ProjectState{}, err
	}
	state, validationErr := decodeAndValidateProjectState(raw, input, s.maxBodyRunes)
	if validationErr == nil {
		return state, nil
	}
	repair := request
	repair.Messages = append(append([]message.Message(nil), request.Messages...), message.AssistantMessage(string(raw)), message.UserMessage("上一个 JSON 未通过确定性校验："+validationErr.Error()+"。请修正状态和正文边界，并返回完整 JSON。"))
	raw, err = generateProjectStateStage(ctx, s.generator, repair)
	if err != nil {
		return ProjectState{}, err
	}
	state, validationErr = decodeAndValidateProjectState(raw, input, s.maxBodyRunes)
	if validationErr != nil {
		return ProjectState{}, fmt.Errorf("project state synthesizer remained invalid after one repair: %w", validationErr)
	}
	return state, nil
}

func buildProjectCompositionInput(destination Destination, existingKnowledge []ProjectKnowledge, fragments []UnitFragment, currentState ResolvedProjectState, corpus *BatchCorpus, maxSourceRunes int) (ProjectCompositionInput, error) {
	if err := destination.Validate(); err != nil {
		return ProjectCompositionInput{}, err
	}
	if destination.Type != DestinationProject {
		return ProjectCompositionInput{}, fmt.Errorf("project destination is required")
	}
	if len(fragments) == 0 {
		return ProjectCompositionInput{}, fmt.Errorf("project fragments are required")
	}
	if err := validateResolvedProjectState(currentState); err != nil {
		return ProjectCompositionInput{}, fmt.Errorf("current project state: %w", err)
	}
	refs := make([]SourceTurnRef, 0)
	seen := make(map[string]struct{})
	addRefs := func(values []SourceTurnRef) {
		for _, ref := range values {
			if _, duplicate := seen[ref.Key()]; duplicate {
				continue
			}
			seen[ref.Key()] = struct{}{}
			refs = append(refs, ref)
		}
	}
	knowledge := make([]projectKnowledgeFragmentInput, 0, len(fragments))
	for index, fragment := range fragments {
		if err := fragment.Validate(); err != nil {
			return ProjectCompositionInput{}, fmt.Errorf("fragments[%d]: %w", index, err)
		}
		if fragment.Destination.Type != DestinationProject {
			return ProjectCompositionInput{}, fmt.Errorf("fragments[%d] belongs to a different project", index)
		}
		item := projectKnowledgeFragmentInput{FragmentID: fragment.FragmentID, UnitTitle: fragment.UnitTitle, Knowledge: append([]SourcedText(nil), fragment.Knowledge...)}
		knowledge = append(knowledge, item)
		for _, value := range fragment.Knowledge {
			addRefs(value.TurnRefs)
		}
	}
	for _, item := range currentState.Decisions {
		addRefs(item.TurnRefs)
	}
	for _, item := range currentState.Tasks {
		addRefs(item.TurnRefs)
	}
	for _, item := range currentState.Progress {
		addRefs(item.TurnRefs)
	}
	for _, item := range currentState.Questions {
		addRefs(item.TurnRefs)
	}
	excerpts, err := corpus.Excerpts(refs)
	if err != nil {
		return ProjectCompositionInput{}, fmt.Errorf("restore project turns: %w", err)
	}
	if maxSourceRunes > 0 {
		total := 0
		for _, excerpt := range excerpts {
			for _, turn := range excerpt.Turns {
				for _, item := range turn.Messages {
					total += utf8.RuneCountInString(item.Content)
				}
			}
		}
		if total > maxSourceRunes {
			return ProjectCompositionInput{}, fmt.Errorf("%w: got %d runes, limit %d", ErrCompositionInputOverflow, total, maxSourceRunes)
		}
	}
	return ProjectCompositionInput{
		Destination: destination, ExistingKnowledge: append([]ProjectKnowledge(nil), existingKnowledge...), Knowledge: knowledge,
		CurrentState: currentState, Sources: excerpts, InputItemIDs: compositionItemIDs(fragments),
	}, nil
}

func projectStateOutputSchema() message.JSONSchema {
	knowledge := objectSchema(map[string]any{"unit_title": stringSchema(), "body_markdown": stringSchema()}, "unit_title", "body_markdown")
	return message.JSONSchema{Name: "project_state_v3", Description: "Overview and knowledge prose for one project whose state is already resolved.", Schema: objectSchema(map[string]any{
		"overview": stringSchema(), "knowledge": arraySchema(knowledge),
	}, "overview", "knowledge")}
}

func generateProjectStateStage(ctx context.Context, generator message.StructuredGenerator, request message.StructuredRequest) (json.RawMessage, error) {
	response, err := generator.GenerateStructured(ctx, request)
	if err != nil {
		return nil, fmt.Errorf("project state structured generation: %w", err)
	}
	switch response.Status {
	case message.StructuredOutputCompleted:
		return response.JSON, nil
	case message.StructuredOutputRefused:
		return nil, fmt.Errorf("project state output refused: %s", strings.TrimSpace(response.Refusal))
	case message.StructuredOutputTruncated:
		return nil, fmt.Errorf("project state output truncated: %s", strings.TrimSpace(response.Diagnostics.StopReason))
	default:
		return nil, fmt.Errorf("project state returned unsupported output status %q", response.Status)
	}
}

func decodeAndValidateProjectState(raw json.RawMessage, input ProjectCompositionInput, maxBodyRunes int) (ProjectState, error) {
	var output projectStateModelOutput
	if err := decodeStrictJSON(raw, &output); err != nil {
		return ProjectState{}, fmt.Errorf("decode JSON: %w", err)
	}
	state := ProjectState{
		Overview:    output.Overview,
		Knowledge:   output.Knowledge,
		Decisions:   make([]Decision, 0, len(input.CurrentState.Decisions)),
		Tasks:       make([]Task, 0, len(input.CurrentState.Tasks)),
		Progress:    make([]ProjectProgress, 0, len(input.CurrentState.Progress)),
		Questions:   make([]string, 0, len(input.CurrentState.Questions)),
		UsedItemIDs: append([]string(nil), input.InputItemIDs...),
	}
	for _, item := range input.CurrentState.Decisions {
		state.Decisions = append(state.Decisions, Decision{Content: item.Content, Reason: item.Reason, Status: item.Status})
	}
	for _, item := range input.CurrentState.Tasks {
		state.Tasks = append(state.Tasks, Task{Content: item.Content, Status: item.Status})
	}
	for _, item := range input.CurrentState.Progress {
		state.Progress = append(state.Progress, ProjectProgress{Content: item.Content})
	}
	for _, item := range input.CurrentState.Questions {
		state.Questions = append(state.Questions, item.Content)
	}
	state.Overview = strings.TrimSpace(state.Overview)
	if state.Overview == "" {
		return ProjectState{}, fmt.Errorf("overview is required")
	}
	if state.Knowledge == nil || state.Decisions == nil || state.Tasks == nil || state.Progress == nil || state.Questions == nil {
		return ProjectState{}, fmt.Errorf("all project state collections must be arrays")
	}
	seenUnits := make(map[string]struct{})
	for index := range state.Knowledge {
		item := &state.Knowledge[index]
		item.UnitTitle = strings.TrimSpace(item.UnitTitle)
		item.BodyMarkdown = strings.TrimSpace(item.BodyMarkdown)
		if err := validateUnitTitle(item.UnitTitle); err != nil {
			return ProjectState{}, fmt.Errorf("knowledge[%d]: %w", index, err)
		}
		if item.BodyMarkdown == "" {
			return ProjectState{}, fmt.Errorf("knowledge[%d].body_markdown is required", index)
		}
		if maxBodyRunes > 0 && utf8.RuneCountInString(item.BodyMarkdown) > maxBodyRunes {
			return ProjectState{}, fmt.Errorf("knowledge[%d].body_markdown is too long", index)
		}
		if len(scanMarkdownHeadings(strings.Split(strings.ReplaceAll(item.BodyMarkdown, "\r\n", "\n"), "\n"))) > 0 {
			return ProjectState{}, fmt.Errorf("knowledge[%d].body_markdown must not contain H1, H2, or H3", index)
		}
		key := normalizeStructurerContent(item.UnitTitle)
		if _, duplicate := seenUnits[key]; duplicate {
			return ProjectState{}, fmt.Errorf("knowledge[%d] duplicates a unit title", index)
		}
		seenUnits[key] = struct{}{}
	}
	for index, item := range state.Decisions {
		if err := item.Validate(); err != nil {
			return ProjectState{}, fmt.Errorf("decisions[%d]: %w", index, err)
		}
	}
	for index, item := range state.Tasks {
		if err := item.Validate(); err != nil {
			return ProjectState{}, fmt.Errorf("tasks[%d]: %w", index, err)
		}
	}
	for index, item := range state.Progress {
		if strings.TrimSpace(item.Content) == "" {
			return ProjectState{}, fmt.Errorf("progress[%d].content is required", index)
		}
	}
	for index, item := range state.Questions {
		if strings.TrimSpace(item) == "" {
			return ProjectState{}, fmt.Errorf("questions[%d] is blank", index)
		}
	}
	return state, nil
}
