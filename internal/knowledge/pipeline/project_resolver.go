package pipeline

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"mycode/internal/core/message"
)

const ProjectResolverVersion = "project-resolver-v1"

type ExistingProjectRef struct {
	ID               string `json:"id"`
	FilePath         string `json:"file_path"`
	ProjectTitle     string `json:"project_title"`
	ContentRevision  string `json:"content_revision"`
	ResolverRevision string `json:"resolver_revision"`
}

// ProjectGroup is one real project resolved from one or more locally named
// Project fragments. Fragment destinations may be aliases of the canonical
// project title.
type ProjectGroup struct {
	Destination     Destination         `json:"destination"`
	ExistingProject *ExistingProjectRef `json:"existing_project,omitempty"`
	Fragments       []UnitFragment      `json:"fragments"`
}

func (g ProjectGroup) Validate() error {
	if err := g.Destination.Validate(); err != nil {
		return err
	}
	if g.Destination.Type != DestinationProject {
		return fmt.Errorf("project destination is required")
	}
	if len(g.Fragments) == 0 {
		return fmt.Errorf("project fragments are required")
	}
	seen := make(map[string]struct{}, len(g.Fragments))
	for index, fragment := range g.Fragments {
		if err := fragment.Validate(); err != nil {
			return fmt.Errorf("fragments[%d]: %w", index, err)
		}
		if fragment.Destination.Type != DestinationProject {
			return fmt.Errorf("fragments[%d] is not a project fragment", index)
		}
		if _, duplicate := seen[fragment.FragmentID]; duplicate {
			return fmt.Errorf("fragments[%d] duplicates fragment %q", index, fragment.FragmentID)
		}
		seen[fragment.FragmentID] = struct{}{}
	}
	if g.ExistingProject != nil {
		if strings.TrimSpace(g.ExistingProject.ID) == "" || strings.TrimSpace(g.ExistingProject.FilePath) == "" {
			return fmt.Errorf("existing project identity is incomplete")
		}
		if g.Destination.Name != g.ExistingProject.ProjectTitle {
			return fmt.Errorf("project identity does not match existing project")
		}
	}
	return nil
}

type ProjectResolver struct{ generator message.StructuredGenerator }

func NewProjectResolver(generator message.StructuredGenerator) (*ProjectResolver, error) {
	if generator == nil {
		return nil, errors.New("project resolver generator is required")
	}
	return &ProjectResolver{generator: generator}, nil
}

func (r *ProjectResolver) Version() string { return ProjectResolverVersion }

type projectResolverCandidate struct {
	ID           string           `json:"id"`
	ProposedName string           `json:"proposed_name"`
	UnitTitle    string           `json:"unit_title"`
	Fragment     resolverFragment `json:"fragment"`
}

type projectResolverCatalogEntry struct {
	ID           string   `json:"id"`
	ProjectTitle string   `json:"project_title"`
	UnitTitles   []string `json:"unit_titles"`
}

type projectResolverInput struct {
	Candidates       []projectResolverCandidate    `json:"candidates"`
	ExistingProjects []projectResolverCatalogEntry `json:"existing_projects"`
}

type rawProjectResolution struct {
	FragmentIDs       []string `json:"fragment_ids"`
	ExistingProjectID string   `json:"existing_project_id"`
	CanonicalTitle    string   `json:"canonical_title"`
}

type rawProjectResolverOutput struct {
	Resolutions []rawProjectResolution `json:"resolutions"`
}

const projectResolverPrompt = `你是个人 AI 对话知识库的 Project Resolver。

输入包含当前批次中无法由代码精确绑定已有 Project H1 的 Project Fragment，以及知识库中已有 Project 的标题和 Unit 标题。你的任务是识别哪些 Fragment 实际属于同一个真实项目。

规则：
- 每个 candidate id 必须且只能出现在一个 resolution 的 fragment_ids 中。
- ProposedName 相同不必然表示同一项目；ProposedName 不同也可能是同一项目。结合 unit_title、summary 和结构化条目判断真实项目目标。
- 优先绑定高置信的 existing_project_id；existing_project_id 只能从输入 existing_projects 原样复制。
- 绑定已有 Project 时 canonical_title 必须使用 Catalog 中的 project_title。
- 新 Project 使用空 existing_project_id，并给出简洁、稳定、可长期使用的 canonical_title。
- 错误合并比暂时重复更危险；不确定时保持分开。
- 不生成文件路径，不修改 Fragment 内容，不处理 Topic/Inbox，不使用外部知识。

只返回符合 Schema 的 JSON。`

func (r *ProjectResolver) Resolve(ctx context.Context, fragments []UnitFragment, catalog KnowledgeCatalog) ([]ProjectGroup, error) {
	fragments, err := DeduplicateUnitFragments(fragments)
	if err != nil {
		return nil, err
	}
	for index, fragment := range fragments {
		if fragment.Destination.Type != DestinationProject {
			return nil, fmt.Errorf("fragments[%d] is not a project fragment", index)
		}
	}
	if len(fragments) == 0 {
		return []ProjectGroup{}, nil
	}

	direct, pending, err := resolveDeterministicProjects(fragments, catalog)
	if err != nil {
		return nil, err
	}
	if len(pending) == 0 {
		return validateAndMergeProjectGroups(direct)
	}

	input, err := projectResolverInputFrom(pending, catalog)
	if err != nil {
		return nil, err
	}
	payload, err := json.Marshal(input)
	if err != nil {
		return nil, fmt.Errorf("project resolver input: %w", err)
	}
	request := message.StructuredRequest{Messages: []message.Message{message.SystemMessage(projectResolverPrompt), message.UserMessage(string(payload))}, Schema: projectResolverOutputSchema()}
	raw, err := generateProjectResolverStage(ctx, r.generator, request)
	if err != nil {
		return nil, err
	}
	resolved, validationErr := decodeAndValidateProjectResolverOutput(raw, pending, catalog)
	if validationErr != nil {
		repair := request
		repair.Messages = append(append([]message.Message(nil), request.Messages...), message.AssistantMessage(string(raw)), message.UserMessage("上一个 JSON 未通过确定性校验："+validationErr.Error()+"。请只使用输入中的 candidate id 和 existing project id 修正，并返回完整 JSON。"))
		raw, err = generateProjectResolverStage(ctx, r.generator, repair)
		if err != nil {
			return nil, err
		}
		resolved, validationErr = decodeAndValidateProjectResolverOutput(raw, pending, catalog)
		if validationErr != nil {
			return nil, fmt.Errorf("project resolver remained invalid after one repair: %w", validationErr)
		}
	}
	return validateAndMergeProjectGroups(append(direct, resolved...))
}

// resolveDeterministicProjects 先不用模型，按项目 H1 标题把能确定属于已有项目的 Project fragment 直接绑定；
// 其余无法确定的放到 pending，交给 ProjectResolver 模型处理。
func resolveDeterministicProjects(fragments []UnitFragment, catalog KnowledgeCatalog) ([]ProjectGroup, []UnitFragment, error) {
	existingByTitle := make(map[string][]ExistingProjectRef)
	for _, project := range catalog.Projects {
		ref, err := existingProjectRef(project)
		if err != nil {
			return nil, nil, err
		}
		key := normalizeStructurerContent(ref.ProjectTitle)
		existingByTitle[key] = append(existingByTitle[key], ref)
	}

	direct := make([]ProjectGroup, 0)
	indexes := make(map[string]int)
	pending := make([]UnitFragment, 0)
	for _, fragment := range fragments {
		matches := existingByTitle[normalizeStructurerContent(fragment.Destination.Name)]
		if len(matches) != 1 {
			pending = append(pending, fragment)
			continue
		}
		existing := matches[0]
		index, exists := indexes[existing.ID]
		if !exists {
			index = len(direct)
			indexes[existing.ID] = index
			direct = append(direct, ProjectGroup{Destination: Destination{Type: DestinationProject, Name: existing.ProjectTitle}, ExistingProject: &existing})
		}
		direct[index].Fragments = append(direct[index].Fragments, fragment)
	}
	return direct, pending, nil
}

func projectResolverInputFrom(fragments []UnitFragment, catalog KnowledgeCatalog) (projectResolverInput, error) {
	input := projectResolverInput{Candidates: make([]projectResolverCandidate, len(fragments)), ExistingProjects: make([]projectResolverCatalogEntry, 0, len(catalog.Projects))}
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
		input.Candidates[index] = projectResolverCandidate{ID: fragment.FragmentID, ProposedName: fragment.Destination.Name, UnitTitle: fragment.UnitTitle, Fragment: item}
	}
	for _, project := range catalog.Projects {
		ref, err := existingProjectRef(project)
		if err != nil {
			return projectResolverInput{}, err
		}
		entry := projectResolverCatalogEntry{ID: ref.ID, ProjectTitle: ref.ProjectTitle, UnitTitles: make([]string, 0, len(project.Units))}
		for _, unit := range project.Units {
			entry.UnitTitles = append(entry.UnitTitles, unit.Title)
		}
		input.ExistingProjects = append(input.ExistingProjects, entry)
	}
	return input, nil
}

func projectResolverOutputSchema() message.JSONSchema {
	resolution := objectSchema(map[string]any{
		"fragment_ids": arraySchema(stringSchema()), "existing_project_id": stringSchema(), "canonical_title": stringSchema(),
	}, "fragment_ids", "existing_project_id", "canonical_title")
	return message.JSONSchema{Name: "project_resolutions_v1", Description: "High precision real-project groups for pending Project fragments.", Schema: objectSchema(map[string]any{"resolutions": arraySchema(resolution)}, "resolutions")}
}

func generateProjectResolverStage(ctx context.Context, generator message.StructuredGenerator, request message.StructuredRequest) (json.RawMessage, error) {
	response, err := generator.GenerateStructured(ctx, request)
	if err != nil {
		return nil, fmt.Errorf("project resolver structured generation: %w", err)
	}
	switch response.Status {
	case message.StructuredOutputCompleted:
		return response.JSON, nil
	case message.StructuredOutputRefused:
		return nil, fmt.Errorf("project resolver output refused: %s", strings.TrimSpace(response.Refusal))
	case message.StructuredOutputTruncated:
		return nil, fmt.Errorf("project resolver output truncated: %s", strings.TrimSpace(response.Diagnostics.StopReason))
	default:
		return nil, fmt.Errorf("project resolver returned unsupported output status %q", response.Status)
	}
}

func decodeAndValidateProjectResolverOutput(raw json.RawMessage, fragments []UnitFragment, catalog KnowledgeCatalog) ([]ProjectGroup, error) {
	var output rawProjectResolverOutput
	if err := decodeStrictJSON(raw, &output); err != nil {
		return nil, fmt.Errorf("decode JSON: %w", err)
	}
	if output.Resolutions == nil {
		return nil, fmt.Errorf("resolutions must be an array")
	}
	fragmentByID := make(map[string]UnitFragment, len(fragments))
	for _, fragment := range fragments {
		fragmentByID[fragment.FragmentID] = fragment
	}
	existingByID := make(map[string]ExistingProjectRef, len(catalog.Projects))
	existingByTitle := make(map[string]ExistingProjectRef, len(catalog.Projects))
	for _, project := range catalog.Projects {
		ref, err := existingProjectRef(project)
		if err != nil {
			return nil, err
		}
		existingByID[ref.ID] = ref
		existingByTitle[normalizeStructurerContent(ref.ProjectTitle)] = ref
	}

	seenFragments := make(map[string]struct{}, len(fragments))
	seenTargets := make(map[string]struct{})
	groups := make([]ProjectGroup, 0, len(output.Resolutions))
	for index, resolution := range output.Resolutions {
		prefix := fmt.Sprintf("resolutions[%d]", index)
		if len(resolution.FragmentIDs) == 0 {
			return nil, fmt.Errorf("%s.fragment_ids are required", prefix)
		}
		group := ProjectGroup{Destination: Destination{Type: DestinationProject, Name: strings.TrimSpace(resolution.CanonicalTitle)}}
		if err := group.Destination.Validate(); err != nil {
			return nil, fmt.Errorf("%s.canonical_title: %w", prefix, err)
		}
		if resolution.ExistingProjectID != "" {
			existing, ok := existingByID[resolution.ExistingProjectID]
			if !ok {
				return nil, fmt.Errorf("%s.existing_project_id %q is unknown", prefix, resolution.ExistingProjectID)
			}
			if group.Destination.Name != existing.ProjectTitle {
				return nil, fmt.Errorf("%s does not use the canonical existing project title", prefix)
			}
			group.ExistingProject = &existing
		} else if _, exists := existingByTitle[normalizeStructurerContent(group.Destination.Name)]; exists {
			return nil, fmt.Errorf("%s matches an existing project but omits existing_project_id", prefix)
		}

		for fragmentIndex, fragmentID := range resolution.FragmentIDs {
			fragment, ok := fragmentByID[fragmentID]
			if !ok {
				return nil, fmt.Errorf("%s.fragment_ids[%d] %q is unknown", prefix, fragmentIndex, fragmentID)
			}
			if _, duplicate := seenFragments[fragmentID]; duplicate {
				return nil, fmt.Errorf("%s.fragment_ids[%d] duplicates an assigned fragment", prefix, fragmentIndex)
			}
			seenFragments[fragmentID] = struct{}{}
			group.Fragments = append(group.Fragments, fragment)
		}
		target := normalizeStructurerContent(group.Destination.Name)
		if group.ExistingProject != nil {
			target = group.ExistingProject.ID
		}
		if _, duplicate := seenTargets[target]; duplicate {
			return nil, fmt.Errorf("%s duplicates a resolved project target; merge its fragment_ids", prefix)
		}
		seenTargets[target] = struct{}{}
		if err := group.Validate(); err != nil {
			return nil, fmt.Errorf("%s: %w", prefix, err)
		}
		groups = append(groups, group)
	}
	if len(seenFragments) != len(fragments) {
		return nil, fmt.Errorf("every pending project fragment must be assigned exactly once")
	}
	return groups, nil
}

func validateAndMergeProjectGroups(groups []ProjectGroup) ([]ProjectGroup, error) {
	result := make([]ProjectGroup, 0, len(groups))
	byTarget := make(map[string]int)
	for index, group := range groups {
		if err := group.Validate(); err != nil {
			return nil, fmt.Errorf("groups[%d]: %w", index, err)
		}
		key := normalizeStructurerContent(group.Destination.Name)
		if group.ExistingProject != nil {
			key = group.ExistingProject.ID
		}
		resultIndex, exists := byTarget[key]
		if !exists {
			byTarget[key] = len(result)
			result = append(result, group)
			continue
		}
		result[resultIndex].Fragments = append(result[resultIndex].Fragments, group.Fragments...)
		if result[resultIndex].ExistingProject == nil {
			result[resultIndex].ExistingProject = group.ExistingProject
		}
	}
	for index := range result {
		if err := result[index].Validate(); err != nil {
			return nil, fmt.Errorf("merged groups[%d]: %w", index, err)
		}
	}
	return result, nil
}

func existingProjectRef(project ProjectCatalogEntry) (ExistingProjectRef, error) {
	if strings.TrimSpace(project.ID) == "" || strings.TrimSpace(project.FilePath) == "" || strings.TrimSpace(project.ProjectTitle) == "" {
		return ExistingProjectRef{}, fmt.Errorf("catalog project identity is incomplete")
	}
	return ExistingProjectRef{
		ID: project.ID, FilePath: project.FilePath, ProjectTitle: project.ProjectTitle,
		ContentRevision: project.ContentRevision, ResolverRevision: project.ResolverRevision,
	}, nil
}
