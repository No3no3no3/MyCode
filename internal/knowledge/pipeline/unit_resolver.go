package pipeline

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"mycode/internal/core/message"
)

const UnitResolverVersion = "unit-resolver-v2"

// UnitGroup is the final knowledge Unit for the current batch. Its fragments
// have either bound one unique existing H3 or been grouped semantically by the
// resolver model.
type UnitGroup struct {
	Destination  Destination      `json:"destination"`
	UnitTitle    string           `json:"unit_title"`
	Category     string           `json:"category,omitempty"`
	ExistingUnit *ExistingUnitRef `json:"existing_unit,omitempty"`
	Fragments    []UnitFragment   `json:"fragments"`
}

func (g UnitGroup) Validate() error {
	if err := g.Destination.Validate(); err != nil {
		return err
	}
	if err := validateUnitTitle(g.UnitTitle); err != nil {
		return err
	}
	if g.Destination.Type == DestinationTopic && strings.TrimSpace(g.Category) == "" {
		return fmt.Errorf("topic category is required")
	}
	if g.Destination.Type != DestinationTopic && strings.TrimSpace(g.Category) != "" {
		return fmt.Errorf("category is only allowed for topic units")
	}
	if len(g.Fragments) == 0 {
		return fmt.Errorf("unit fragments are required")
	}
	seen := make(map[string]struct{}, len(g.Fragments))
	targetDestination := destinationKey(g.Destination)
	for index, fragment := range g.Fragments {
		if err := fragment.Validate(); err != nil {
			return fmt.Errorf("fragments[%d]: %w", index, err)
		}
		if destinationKey(fragment.Destination) != targetDestination {
			return fmt.Errorf("fragments[%d] belongs to destination %q, not %q", index, fragment.Destination.Name, g.Destination.Name)
		}
		if _, duplicate := seen[fragment.FragmentID]; duplicate {
			return fmt.Errorf("fragments[%d] duplicates fragment %q", index, fragment.FragmentID)
		}
		seen[fragment.FragmentID] = struct{}{}
	}
	if g.ExistingUnit != nil {
		if g.Destination.Type != DestinationTopic {
			return fmt.Errorf("existing H3 binding is only allowed for topic units")
		}
		if g.ExistingUnit.ID == "" || g.ExistingUnit.FilePath == "" {
			return fmt.Errorf("existing unit identity is incomplete")
		}
		if g.UnitTitle != g.ExistingUnit.UnitTitle || g.Category != g.ExistingUnit.Category || g.Destination.Name != g.ExistingUnit.TopicTitle {
			return fmt.Errorf("unit identity does not match existing unit")
		}
	}
	return nil
}

type UnitResolver struct{ generator message.StructuredGenerator }

func NewUnitResolver(generator message.StructuredGenerator) (*UnitResolver, error) {
	if generator == nil {
		return nil, errors.New("unit resolver generator is required")
	}
	return &UnitResolver{generator: generator}, nil
}

func (r *UnitResolver) Version() string { return UnitResolverVersion }

type resolverCandidate struct {
	ID          string           `json:"id"`
	Destination Destination      `json:"destination"`
	UnitTitle   string           `json:"unit_title"`
	Fragment    resolverFragment `json:"fragment"`
}

type resolverFragment struct {
	Summary   string   `json:"summary"`
	Knowledge []string `json:"knowledge"`
	Decisions []string `json:"decisions"`
	Tasks     []string `json:"tasks"`
	Progress  []string `json:"progress"`
	Questions []string `json:"questions"`
}

type resolverCatalogUnit struct {
	ID         string `json:"id"`
	TopicTitle string `json:"topic_title"`
	Category   string `json:"category"`
	UnitTitle  string `json:"unit_title"`
}

type resolverInput struct {
	Candidates    []resolverCandidate   `json:"candidates"`
	ExistingUnits []resolverCatalogUnit `json:"existing_units"`
}

type rawUnitResolution struct {
	FragmentIDs    []string    `json:"fragment_ids"`
	Destination    Destination `json:"destination"`
	UnitTitle      string      `json:"unit_title"`
	Category       string      `json:"category"`
	ExistingUnitID string      `json:"existing_unit_id"`
}

type rawUnitResolverOutput struct {
	Resolutions []rawUnitResolution `json:"resolutions"`
}

const unitResolverPrompt = `你是个人 AI 对话知识库的 Topic Unit Resolver。

输入只包含当前批次中无法由代码唯一绑定已有 H3 的 UnitFragment，以及这些 Destination 下的现有 Topic/H3 标题，不包含原始对话。你的任务是判断哪些 Fragment 属于同一个知识 Unit，并绑定已有 H3 或确定新 H2/H3。

规则：
- 每个 candidate id 必须且只能出现在一个 resolution 的 fragment_ids 中。
- 只有 Destination 类型和规范化名称都相同的候选才能合并。
- UnitTitle 相同只是提示，不足以证明两个 Fragment 属于同一个知识点；应结合 summary 和结构化条目判断。
- 语义明确相同的候选可以合并；知识目标不同的候选必须分开，并给出可区分的 UnitTitle。
- 优先绑定高置信的 existing_unit_id；只有标题相似但知识目标不同则不得绑定。
- 错误合并比暂时重复更危险，不确定时保持分开并创建新 Unit。
- existing_unit_id 只能从输入 existing_units 原样复制；新 Unit 使用空字符串。
- 绑定既有 Unit 时，destination、unit_title、category 使用 Catalog 中的规范名称。
- 新 Unit 必须给出简洁稳定的 H2 category 和 H3 unit_title。
- 不生成 Markdown，不改写条目，不使用外部知识。只返回符合 Schema 的 JSON。`

// Resolve performs deterministic exact H3 binding first. Only unresolved
// Topic fragments are sent to one model call. Project fragments bypass Unit
// semantics because the pipeline synthesizes one whole project state; Inbox
// fragments use their exact destination/title as a temporary target.
func (r *UnitResolver) Resolve(ctx context.Context, fragments []UnitFragment, catalog KnowledgeCatalog) ([]UnitGroup, error) {
	fragments, err := DeduplicateUnitFragments(fragments)
	if err != nil {
		return nil, err
	}
	if len(fragments) == 0 {
		return []UnitGroup{}, nil
	}

	direct, pending := resolveDeterministicFragments(fragments, catalog)
	if len(pending) == 0 {
		return validateAndMergeUnitGroups(direct)
	}

	input := resolverInputFrom(pending, catalog)
	payload, err := json.Marshal(input)
	if err != nil {
		return nil, fmt.Errorf("unit resolver input: %w", err)
	}
	request := message.StructuredRequest{Messages: []message.Message{message.SystemMessage(unitResolverPrompt), message.UserMessage(string(payload))}, Schema: unitResolverOutputSchema()}
	raw, err := generateResolverStage(ctx, r.generator, request)
	if err != nil {
		return nil, err
	}
	resolved, validationErr := decodeAndValidateResolverOutput(raw, pending, catalog)
	if validationErr != nil {
		repair := request
		repair.Messages = append(append([]message.Message(nil), request.Messages...), message.AssistantMessage(string(raw)), message.UserMessage("上一个 JSON 未通过确定性校验："+validationErr.Error()+"。请只使用输入中的 candidate id 和 existing unit id 修正，并返回完整 JSON。"))
		raw, err = generateResolverStage(ctx, r.generator, repair)
		if err != nil {
			return nil, err
		}
		resolved, validationErr = decodeAndValidateResolverOutput(raw, pending, catalog)
		if validationErr != nil {
			return nil, fmt.Errorf("unit resolver remained invalid after one repair: %w", validationErr)
		}
	}
	return validateAndMergeUnitGroups(append(direct, resolved...))
}

// resolveDeterministicFragments 先把能“确定归属”的碎片直接分组；
// 只有 Topic 中无法唯一匹配已有知识单元的碎片，才交给后续模型做语义判断。
func resolveDeterministicFragments(fragments []UnitFragment, catalog KnowledgeCatalog) ([]UnitGroup, []UnitFragment) {
	existingByKey := make(map[string][]ExistingUnitRef)
	for _, existing := range catalog.ExistingUnits() {
		key := unitGroupKey(Destination{Type: DestinationTopic, Name: existing.TopicTitle}, existing.UnitTitle)
		existingByKey[key] = append(existingByKey[key], existing)
	}

	direct := make([]UnitGroup, 0)
	directIndex := make(map[string]int)
	// pending 防止同一个语义写到不同的h3 标题写
	pending := make([]UnitFragment, 0)
	for _, fragment := range fragments {
		switch fragment.Destination.Type {
		case DestinationTopic:
			matches := existingByKey[unitGroupKey(fragment.Destination, fragment.UnitTitle)]
			if len(matches) != 1 {
				pending = append(pending, fragment)
				continue
			}
			existing := matches[0]
			appendDirectFragment(&direct, directIndex, "existing\x00"+existing.ID, UnitGroup{
				Destination: Destination{Type: DestinationTopic, Name: existing.TopicTitle}, UnitTitle: existing.UnitTitle,
				Category: existing.Category, ExistingUnit: &existing,
			}, fragment)
		case DestinationProject, DestinationInbox:
			key := "direct\x00" + unitGroupKey(fragment.Destination, fragment.UnitTitle)
			appendDirectFragment(&direct, directIndex, key, UnitGroup{Destination: fragment.Destination, UnitTitle: fragment.UnitTitle}, fragment)
		}
	}
	return direct, pending
}

func appendDirectFragment(groups *[]UnitGroup, indexes map[string]int, key string, group UnitGroup, fragment UnitFragment) {
	index, exists := indexes[key]
	if !exists {
		index = len(*groups)
		indexes[key] = index
		*groups = append(*groups, group)
	}
	(*groups)[index].Fragments = append((*groups)[index].Fragments, fragment)
}

// resolverInputFrom  把强类型的 pending fragments 压扁成模型做归组判断所需的最小输入。
// 待归档的对话知识”与“同 Topic 的现有知识目录”并排交给模型，让它能补全 Category、选择已有 H3，或在必要时创建一个新的 H3。
func resolverInputFrom(fragments []UnitFragment, catalog KnowledgeCatalog) resolverInput {
	input := resolverInput{Candidates: make([]resolverCandidate, len(fragments)), ExistingUnits: []resolverCatalogUnit{}}
	destinations := make(map[string]struct{})
	for index, fragment := range fragments {
		item := resolverFragment{Summary: fragment.Summary, Knowledge: []string{}, Decisions: []string{}, Tasks: []string{}, Progress: []string{}, Questions: []string{}}
		for _, value := range fragment.Knowledge {
			item.Knowledge = append(item.Knowledge, value.Content)
		}
		for _, value := range fragment.Decisions {
			item.Decisions = append(item.Decisions, value.Content)
		}
		for _, value := range fragment.Tasks {
			item.Tasks = append(item.Tasks, value.Content)
		}
		for _, value := range fragment.Progress {
			item.Progress = append(item.Progress, value.Content)
		}
		for _, value := range fragment.Questions {
			item.Questions = append(item.Questions, value.Content)
		}
		input.Candidates[index] = resolverCandidate{ID: fragment.FragmentID, Destination: fragment.Destination, UnitTitle: fragment.UnitTitle, Fragment: item}
		destinations[destinationKey(fragment.Destination)] = struct{}{}
	}
	for _, existing := range catalog.ExistingUnits() {
		if _, needed := destinations[destinationKey(Destination{Type: DestinationTopic, Name: existing.TopicTitle})]; !needed {
			continue
		}
		input.ExistingUnits = append(input.ExistingUnits, resolverCatalogUnit{ID: existing.ID, TopicTitle: existing.TopicTitle, Category: existing.Category, UnitTitle: existing.UnitTitle})
	}
	return input
}

func unitResolverOutputSchema() message.JSONSchema {
	destination := objectSchema(map[string]any{"type": enumStringSchema(string(DestinationTopic)), "name": stringSchema()}, "type", "name")
	resolution := objectSchema(map[string]any{"fragment_ids": arraySchema(stringSchema()), "destination": destination, "unit_title": stringSchema(), "category": stringSchema(), "existing_unit_id": stringSchema()}, "fragment_ids", "destination", "unit_title", "category", "existing_unit_id")
	return message.JSONSchema{Name: "unit_resolutions_v2", Description: "High precision semantic groups and H3 bindings for pending Topic fragments.", Schema: objectSchema(map[string]any{"resolutions": arraySchema(resolution)}, "resolutions")}
}

func generateResolverStage(ctx context.Context, generator message.StructuredGenerator, request message.StructuredRequest) (json.RawMessage, error) {
	response, err := generator.GenerateStructured(ctx, request)
	if err != nil {
		return nil, fmt.Errorf("unit resolver structured generation: %w", err)
	}
	switch response.Status {
	case message.StructuredOutputCompleted:
		return response.JSON, nil
	case message.StructuredOutputRefused:
		return nil, fmt.Errorf("unit resolver output refused: %s", strings.TrimSpace(response.Refusal))
	case message.StructuredOutputTruncated:
		return nil, fmt.Errorf("unit resolver output truncated: %s", strings.TrimSpace(response.Diagnostics.StopReason))
	default:
		return nil, fmt.Errorf("unit resolver returned unsupported output status %q", response.Status)
	}
}

func decodeAndValidateResolverOutput(raw json.RawMessage, fragments []UnitFragment, catalog KnowledgeCatalog) ([]UnitGroup, error) {
	var output rawUnitResolverOutput
	if err := decodeStrictJSON(raw, &output); err != nil {
		return nil, fmt.Errorf("decode JSON: %w", err)
	}
	if output.Resolutions == nil {
		return nil, fmt.Errorf("resolutions must be an array")
	}
	fragmentByID := make(map[string]UnitFragment, len(fragments))
	for _, fragment := range fragments {
		if fragment.Destination.Type != DestinationTopic {
			return nil, fmt.Errorf("pending fragment %q is not a topic", fragment.FragmentID)
		}
		fragmentByID[fragment.FragmentID] = fragment
	}
	existingByID := make(map[string]ExistingUnitRef)
	for _, existing := range catalog.ExistingUnits() {
		existingByID[existing.ID] = existing
	}

	seenFragments := make(map[string]struct{}, len(fragments))
	seenTargets := make(map[string]struct{})
	resolved := make([]UnitGroup, 0, len(output.Resolutions))
	for index, item := range output.Resolutions {
		prefix := fmt.Sprintf("resolutions[%d]", index)
		if len(item.FragmentIDs) == 0 {
			return nil, fmt.Errorf("%s.fragment_ids are required", prefix)
		}
		if err := item.Destination.Validate(); err != nil {
			return nil, fmt.Errorf("%s.destination: %w", prefix, err)
		}
		if item.Destination.Type != DestinationTopic {
			return nil, fmt.Errorf("%s.destination must be topic", prefix)
		}
		if err := validateUnitTitle(item.UnitTitle); err != nil {
			return nil, fmt.Errorf("%s: %w", prefix, err)
		}
		if strings.TrimSpace(item.Category) == "" {
			return nil, fmt.Errorf("%s.category is required", prefix)
		}

		groupFragments := make([]UnitFragment, 0, len(item.FragmentIDs))
		sourceDestination := ""
		for fragmentIndex, fragmentID := range item.FragmentIDs {
			fragment, ok := fragmentByID[fragmentID]
			if !ok {
				return nil, fmt.Errorf("%s.fragment_ids[%d] %q is unknown", prefix, fragmentIndex, fragmentID)
			}
			if _, duplicate := seenFragments[fragmentID]; duplicate {
				return nil, fmt.Errorf("%s.fragment_ids[%d] duplicates an assigned fragment", prefix, fragmentIndex)
			}
			seenFragments[fragmentID] = struct{}{}
			if fragmentIndex == 0 {
				sourceDestination = destinationKey(fragment.Destination)
			} else if destinationKey(fragment.Destination) != sourceDestination {
				return nil, fmt.Errorf("%s merges fragments from different destinations", prefix)
			}
			groupFragments = append(groupFragments, fragment)
		}
		if destinationKey(item.Destination) != sourceDestination {
			return nil, fmt.Errorf("%s changes the source destination", prefix)
		}

		group := UnitGroup{Destination: item.Destination, UnitTitle: item.UnitTitle, Category: item.Category, Fragments: groupFragments}
		if item.ExistingUnitID != "" {
			existing, ok := existingByID[item.ExistingUnitID]
			if !ok {
				return nil, fmt.Errorf("%s.existing_unit_id %q is unknown", prefix, item.ExistingUnitID)
			}
			if item.Destination.Name != existing.TopicTitle || item.UnitTitle != existing.UnitTitle || item.Category != existing.Category {
				return nil, fmt.Errorf("%s does not use the canonical existing unit identity", prefix)
			}
			group.ExistingUnit = &existing
		} else if existingIdentityExists(item.Destination, item.Category, item.UnitTitle, catalog) {
			return nil, fmt.Errorf("%s matches an existing unit but omits existing_unit_id", prefix)
		}

		targetKey := unitTargetKey(group)
		if _, duplicate := seenTargets[targetKey]; duplicate {
			return nil, fmt.Errorf("%s duplicates a resolved target; merge its fragment_ids", prefix)
		}
		seenTargets[targetKey] = struct{}{}
		if err := group.Validate(); err != nil {
			return nil, fmt.Errorf("%s: %w", prefix, err)
		}
		resolved = append(resolved, group)
	}
	if len(seenFragments) != len(fragments) {
		return nil, fmt.Errorf("every pending fragment must be assigned exactly once")
	}
	return resolved, nil
}

func existingIdentityExists(destination Destination, category, unitTitle string, catalog KnowledgeCatalog) bool {
	for _, existing := range catalog.ExistingUnits() {
		if destinationKey(destination) == destinationKey(Destination{Type: DestinationTopic, Name: existing.TopicTitle}) &&
			normalizeStructurerContent(category) == normalizeStructurerContent(existing.Category) &&
			normalizeStructurerContent(unitTitle) == normalizeStructurerContent(existing.UnitTitle) {
			return true
		}
	}
	return false
}

// validateAndMergeUnitGroups 校验每一个 UnitGroup 是否结构正确
// 把最终写入同一个 Topic H3 的多个 group 合并为一个
func validateAndMergeUnitGroups(groups []UnitGroup) ([]UnitGroup, error) {
	result := make([]UnitGroup, 0, len(groups))
	indexByTarget := make(map[string]int)
	for index, group := range groups {
		if err := group.Validate(); err != nil {
			return nil, fmt.Errorf("groups[%d]: %w", index, err)
		}
		key := unitTargetKey(group)
		resultIndex, exists := indexByTarget[key]
		if !exists {
			indexByTarget[key] = len(result)
			result = append(result, group)
			continue
		}
		result[resultIndex].Fragments = append(result[resultIndex].Fragments, group.Fragments...)
		if result[resultIndex].ExistingUnit == nil {
			result[resultIndex].ExistingUnit = group.ExistingUnit
		}
	}
	for index := range result {
		if err := result[index].Validate(); err != nil {
			return nil, fmt.Errorf("merged groups[%d]: %w", index, err)
		}
	}
	return result, nil
}

func destinationKey(destination Destination) string {
	return string(destination.Type) + "\x00" + normalizeStructurerContent(destination.Name)
}

func unitTargetKey(group UnitGroup) string {
	return destinationKey(group.Destination) + "\x00" + normalizeStructurerContent(group.Category) + "\x00" + normalizeStructurerContent(group.UnitTitle)
}
