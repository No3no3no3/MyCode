package processing

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"sort"
	"strings"

	"mycode/internal/core/message"
	knowledge "mycode/internal/knowledge/markdown"
)

const maxTargetCandidates = 20

type Planner struct {
	catalog   NoteCatalog
	generator message.StructuredGenerator
	itemIDs   ItemIDGenerator
}

func NewPlanner(catalog NoteCatalog, generator message.StructuredGenerator, itemIDs ItemIDGenerator) (*Planner, error) {
	if catalog == nil {
		return nil, fmt.Errorf("note catalog is required")
	}
	if generator == nil {
		return nil, fmt.Errorf("planner structured generator is required")
	}
	if itemIDs == nil {
		itemIDs = ContentHashItemIDGenerator{}
	}
	return &Planner{catalog: catalog, generator: generator, itemIDs: itemIDs}, nil
}

func (p *Planner) Version() string { return PlannerVersion }

func (p *Planner) Plan(ctx context.Context, input PlanningInput) (PlanningResult, error) {
	if err := ctx.Err(); err != nil {
		return PlanningResult{}, err
	}
	if err := input.Validate(); err != nil {
		return PlanningResult{}, fmt.Errorf("planning input: %w", err)
	}

	noteType, err := noteTypeForDestination(input.Record.Destination.Type)
	if err != nil {
		return PlanningResult{}, err
	}
	target, createTitle, notice, err := p.resolveTarget(ctx, noteType, input)
	if err != nil {
		return PlanningResult{}, err
	}

	sources, err := p.buildSourceItems(target.filePath, input.Record)
	if err != nil {
		return PlanningResult{}, err
	}
	var plan MarkdownUpdatePlan
	if target.note == nil {
		plan, err = p.planNewNote(target.filePath, createTitle, input.Record.Summary, sources)
	} else {
		plan, err = p.planExistingNote(ctx, *target.note, input.Record.Summary, sources)
	}
	if err != nil {
		return PlanningResult{}, err
	}
	return PlanningResult{Plan: plan, Notice: notice}, nil
}

type resolvedNoteTarget struct {
	filePath string
	note     *NoteSnapshot
}

func (p *Planner) resolveTarget(ctx context.Context, noteType knowledge.NoteType, input PlanningInput) (resolvedNoteTarget, string, *PlanningNotice, error) {
	if noteType == knowledge.NoteInbox {
		return p.resolveInbox(ctx, input, nil)
	}
	notes, err := p.listNotes(ctx, noteType)
	if err != nil {
		return resolvedNoteTarget{}, "", nil, err
	}
	desiredPath, err := knowledge.BuildNoteRelativePath(noteType, input.Record.Destination.Name)
	if err != nil {
		return resolvedNoteTarget{}, "", nil, fmt.Errorf("destination path: %w", err)
	}
	if note := findNoteByPath(notes, desiredPath); note != nil {
		return resolvedNoteTarget{filePath: desiredPath, note: note}, "", nil, nil
	}
	if len(notes) == 0 {
		return resolvedNoteTarget{filePath: desiredPath}, input.Record.Destination.Name, nil, nil
	}

	candidates := selectTargetCandidates(input.Record.Destination.Name, notes)
	if len(candidates) == 0 {
		return resolvedNoteTarget{filePath: desiredPath}, input.Record.Destination.Name, nil, nil
	}
	selection, err := p.selectNoteTarget(ctx, input.Record.Destination.Name, input.Record.Title, candidates)
	if err != nil {
		return resolvedNoteTarget{}, "", nil, err
	}
	switch selection.Decision {
	case targetExisting:
		for index := range candidates {
			if candidateID(index) == selection.CandidateID {
				return resolvedNoteTarget{filePath: candidates[index].FilePath, note: &candidates[index]}, "", nil, nil
			}
		}
		return resolvedNoteTarget{}, "", nil, fmt.Errorf("selected note candidate %q disappeared", selection.CandidateID)
	case targetNew:
		return resolvedNoteTarget{filePath: desiredPath}, input.Record.Destination.Name, nil, nil
	case targetAmbiguous:
		notice := &PlanningNotice{Code: NoticeAmbiguousNoteTarget, Candidates: make([]NoteCandidate, len(candidates))}
		for index, candidate := range candidates {
			notice.Candidates[index] = NoteCandidate{FilePath: candidate.FilePath, Title: candidate.Title}
		}
		return p.resolveInbox(ctx, input, notice)
	default:
		return resolvedNoteTarget{}, "", nil, fmt.Errorf("unsupported target decision %q", selection.Decision)
	}
}

func (p *Planner) resolveInbox(ctx context.Context, input PlanningInput, notice *PlanningNotice) (resolvedNoteTarget, string, *PlanningNotice, error) {
	name := stableInboxName(input.FallbackKey)
	filePath, err := knowledge.BuildNoteRelativePath(knowledge.NoteInbox, name)
	if err != nil {
		return resolvedNoteTarget{}, "", nil, err
	}
	notes, err := p.listNotes(ctx, knowledge.NoteInbox)
	if err != nil {
		return resolvedNoteTarget{}, "", nil, err
	}
	if note := findNoteByPath(notes, filePath); note != nil {
		return resolvedNoteTarget{filePath: filePath, note: note}, "", notice, nil
	}
	return resolvedNoteTarget{filePath: filePath}, input.Record.Title, notice, nil
}

func (p *Planner) listNotes(ctx context.Context, noteType knowledge.NoteType) ([]NoteSnapshot, error) {
	notes, err := p.catalog.List(ctx, noteType)
	if err != nil {
		return nil, fmt.Errorf("list %s notes: %w", noteType, err)
	}
	for index := range notes {
		if err := notes[index].Validate(noteType); err != nil {
			return nil, fmt.Errorf("catalog note[%d]: %w", index, err)
		}
	}
	sort.Slice(notes, func(i, j int) bool { return notes[i].FilePath < notes[j].FilePath })
	return notes, nil
}

func findNoteByPath(notes []NoteSnapshot, filePath string) *NoteSnapshot {
	for index := range notes {
		if notes[index].FilePath == filePath {
			return &notes[index]
		}
	}
	return nil
}

func (p *Planner) buildSourceItems(filePath string, record StructuredKnowledgeRecord) ([]plannerSourceItem, error) {
	items := make([]plannerSourceItem, 0, len(record.Knowledge)+len(record.Decisions)+len(record.Tasks)+len(record.Progress)+len(record.Questions))
	add := func(section knowledge.MarkdownSection, content, reason, status string) error {
		itemID, err := p.itemIDs.Generate(filePath, section, record.UnitTitle, content)
		if err != nil {
			return err
		}
		items = append(items, plannerSourceItem{
			sourceID: fmt.Sprintf("source-%d", len(items)+1), itemID: itemID,
			section: section, subheading: record.UnitTitle, content: content, reason: reason, status: status,
		})
		return nil
	}
	noteType, err := knowledge.ParseNoteRelativePath(filePath)
	if err != nil {
		return nil, err
	}
	spec, err := knowledge.GetNoteSpec(noteType)
	if err != nil {
		return nil, err
	}
	for _, section := range spec.Sections {
		switch section {
		case knowledge.SectionOverview:
		case knowledge.SectionKnowledge:
			for _, content := range record.Knowledge {
				if err := add(section, content, "", ""); err != nil {
					return nil, err
				}
			}
		case knowledge.SectionDecisions:
			for _, decision := range record.Decisions {
				if err := add(section, decision.Content, decision.Reason, string(decision.Status)); err != nil {
					return nil, err
				}
			}
		case knowledge.SectionProgress:
			for _, progress := range record.Progress {
				if err := add(section, progress, "", ""); err != nil {
					return nil, err
				}
			}
		case knowledge.SectionTasks:
			for _, task := range record.Tasks {
				if err := add(section, task.Content, "", string(task.Status)); err != nil {
					return nil, err
				}
			}
		case knowledge.SectionQuestions:
			for _, question := range record.Questions {
				if err := add(section, question, "", ""); err != nil {
					return nil, err
				}
			}
		}
	}
	return items, nil
}

type plannerSourceItem struct {
	sourceID   string
	itemID     string
	section    knowledge.MarkdownSection
	subheading string
	content    string
	reason     string
	status     string
}

func (p *Planner) planNewNote(filePath, title, summary string, sources []plannerSourceItem) (MarkdownUpdatePlan, error) {
	plan := MarkdownUpdatePlan{
		FilePath:    filePath,
		CreateTitle: title,
		Operations: []MarkdownOperation{{
			Section: knowledge.SectionOverview, Action: MarkdownReplace,
			TargetItemID: knowledge.SummaryItemID, Content: summary,
		}},
	}
	for _, source := range sources {
		plan.Operations = append(plan.Operations, operationFromSource(source, MarkdownAppend, ""))
	}
	if err := plan.Validate(); err != nil {
		return MarkdownUpdatePlan{}, fmt.Errorf("new note plan: %w", err)
	}
	return plan, nil
}

func (p *Planner) planExistingNote(ctx context.Context, note NoteSnapshot, incomingSummary string, sources []plannerSourceItem) (MarkdownUpdatePlan, error) {
	input := operationsStageInput{ExistingSummary: note.Summary, IncomingSummary: incomingSummary}
	for _, source := range sources {
		input.SourceItems = append(input.SourceItems, sourcePlanItem{
			ID: source.sourceID, Section: string(source.section), Subheading: source.subheading, Content: source.content,
			Reason: source.reason, Status: source.status,
		})
	}
	for _, item := range note.Items {
		input.ExistingItems = append(input.ExistingItems, existingPlanItem{ID: item.ID, Section: string(item.Section), Subheading: item.Subheading, Body: item.Body, Status: item.Status})
	}
	output, err := p.planOperations(ctx, input, sources, note)
	if err != nil {
		return MarkdownUpdatePlan{}, err
	}
	plan := MarkdownUpdatePlan{FilePath: note.FilePath}
	if normalizePlannerText(output.Summary) != normalizePlannerText(note.Summary) {
		plan.Operations = append(plan.Operations, MarkdownOperation{
			Section: knowledge.SectionOverview, Action: MarkdownReplace,
			TargetItemID: knowledge.SummaryItemID, Content: strings.TrimSpace(output.Summary),
		})
	}
	plannedBySource := make(map[string]plannedItem, len(output.Items))
	for _, item := range output.Items {
		plannedBySource[item.SourceID] = item
	}
	for _, source := range sources {
		item := plannedBySource[source.sourceID]
		if item.Action == plannedSkip {
			continue
		}
		action := MarkdownAppend
		if item.Action == plannedReplace {
			action = MarkdownReplace
		}
		plan.Operations = append(plan.Operations, operationFromSource(source, action, item.TargetItemID))
	}
	if len(plan.Operations) == 0 {
		return MarkdownUpdatePlan{}, ErrNoMarkdownChanges
	}
	if err := plan.Validate(); err != nil {
		return MarkdownUpdatePlan{}, fmt.Errorf("existing note plan: %w", err)
	}
	return plan, nil
}

func operationFromSource(source plannerSourceItem, action MarkdownAction, targetID string) MarkdownOperation {
	operation := MarkdownOperation{Section: source.section, Subheading: source.subheading, Action: action, Content: source.content}
	if action == MarkdownAppend {
		operation.ItemID = source.itemID
	} else {
		operation.TargetItemID = targetID
	}
	if source.section == knowledge.SectionDecisions {
		operation.Reason = source.reason
		operation.DecisionStatus = DecisionStatus(source.status)
	}
	if source.section == knowledge.SectionTasks {
		operation.TaskStatus = TaskStatus(source.status)
	}
	return operation
}

func noteTypeForDestination(destination DestinationType) (knowledge.NoteType, error) {
	switch destination {
	case DestinationTopic:
		return knowledge.NoteTopic, nil
	case DestinationProject:
		return knowledge.NoteProject, nil
	case DestinationInbox:
		return knowledge.NoteInbox, nil
	default:
		return "", fmt.Errorf("unsupported destination type %q", destination)
	}
}

func stableInboxName(fallbackKey string) string {
	digest := sha256.Sum256([]byte(fallbackKey))
	return "record-" + hex.EncodeToString(digest[:6])
}

// ContentHashItemIDGenerator is deterministic and safe for V1. T12 can reuse
// or replace it without changing Planner semantics.
type ContentHashItemIDGenerator struct{}

func (ContentHashItemIDGenerator) Generate(filePath string, section knowledge.MarkdownSection, subheading, content string) (string, error) {
	noteType, err := knowledge.ParseNoteRelativePath(filePath)
	if err != nil {
		return "", err
	}
	if err := knowledge.ValidateSection(noteType, section); err != nil {
		return "", err
	}
	content = normalizePlannerText(content)
	if content == "" {
		return "", fmt.Errorf("item content is required")
	}
	prefixes := map[knowledge.MarkdownSection]string{
		knowledge.SectionKnowledge: "knowledge", knowledge.SectionDecisions: "decision",
		knowledge.SectionProgress: "progress", knowledge.SectionTasks: "task", knowledge.SectionQuestions: "question",
	}
	prefix, ok := prefixes[section]
	if !ok {
		return "", fmt.Errorf("section %q cannot have generated item IDs", section)
	}
	if err := validateUnitTitle(subheading); err != nil {
		return "", fmt.Errorf("subheading: %w", err)
	}
	digest := sha256.Sum256([]byte(filePath + "\x00" + string(section) + "\x00" + subheading + "\x00" + content))
	return prefix + "-" + hex.EncodeToString(digest[:6]), nil
}

func normalizePlannerText(value string) string { return strings.Join(strings.Fields(value), " ") }

func candidateID(index int) string { return fmt.Sprintf("candidate-%d", index+1) }

func selectTargetCandidates(name string, notes []NoteSnapshot) []NoteSnapshot {
	if len(notes) <= maxTargetCandidates {
		return append([]NoteSnapshot(nil), notes...)
	}
	type scored struct {
		note  NoteSnapshot
		score float64
	}
	scores := make([]scored, 0, len(notes))
	for _, note := range notes {
		scores = append(scores, scored{note: note, score: noteNameSimilarity(name, note.Title)})
	}
	sort.Slice(scores, func(i, j int) bool {
		if scores[i].score == scores[j].score {
			return scores[i].note.FilePath < scores[j].note.FilePath
		}
		return scores[i].score > scores[j].score
	})
	result := make([]NoteSnapshot, maxTargetCandidates)
	for index := range result {
		result[index] = scores[index].note
	}
	sort.Slice(result, func(i, j int) bool { return result[i].FilePath < result[j].FilePath })
	return result
}

func noteNameSimilarity(left, right string) float64 {
	l := runeBigrams(normalizePlannerText(strings.ToLower(left)))
	r := runeBigrams(normalizePlannerText(strings.ToLower(right)))
	if len(l) == 0 || len(r) == 0 {
		return 0
	}
	intersection := 0
	for value := range l {
		if _, ok := r[value]; ok {
			intersection++
		}
	}
	union := len(l) + len(r) - intersection
	return float64(intersection) / float64(union)
}

func runeBigrams(value string) map[string]struct{} {
	runes := []rune(value)
	result := map[string]struct{}{}
	if len(runes) == 1 {
		result[string(runes)] = struct{}{}
		return result
	}
	for index := 0; index+1 < len(runes); index++ {
		result[string(runes[index:index+2])] = struct{}{}
	}
	return result
}

func (p *Planner) selectNoteTarget(ctx context.Context, destinationName, recordTitle string, notes []NoteSnapshot) (targetSelectionOutput, error) {
	input := targetSelectionInput{DestinationName: destinationName, RecordTitle: recordTitle}
	for index, note := range notes {
		input.Candidates = append(input.Candidates, targetCandidateInput{ID: candidateID(index), Title: note.Title, Summary: note.Summary})
	}
	request, err := plannerRequest(noteTargetPrompt, input, targetSelectionSchema())
	if err != nil {
		return targetSelectionOutput{}, err
	}
	validate := func(raw json.RawMessage) (targetSelectionOutput, error) {
		var output targetSelectionOutput
		if err := decodeStrictJSON(raw, &output); err != nil {
			return output, err
		}
		validIDs := map[string]struct{}{}
		for index := range notes {
			validIDs[candidateID(index)] = struct{}{}
		}
		switch output.Decision {
		case targetExisting:
			if _, ok := validIDs[output.CandidateID]; !ok {
				return output, fmt.Errorf("existing decision requires a valid candidate_id")
			}
		case targetNew, targetAmbiguous:
			if output.CandidateID != "" {
				return output, fmt.Errorf("%s decision requires an empty candidate_id", output.Decision)
			}
		default:
			return output, fmt.Errorf("unsupported decision %q", output.Decision)
		}
		return output, nil
	}
	return runPlannerStage(ctx, "note target selection", p.generator, request, validate)
}

func (p *Planner) planOperations(ctx context.Context, input operationsStageInput, sources []plannerSourceItem, note NoteSnapshot) (operationsStageOutput, error) {
	request, err := plannerRequest(noteOperationsPrompt, input, operationsStageSchema())
	if err != nil {
		return operationsStageOutput{}, err
	}
	validate := func(raw json.RawMessage) (operationsStageOutput, error) {
		var output operationsStageOutput
		if err := decodeStrictJSON(raw, &output); err != nil {
			return output, err
		}
		if strings.TrimSpace(output.Summary) == "" {
			return output, fmt.Errorf("summary is required")
		}
		if len(output.Items) != len(sources) {
			return output, fmt.Errorf("items must contain every source item exactly once")
		}
		sourceByID := map[string]plannerSourceItem{}
		for _, source := range sources {
			sourceByID[source.sourceID] = source
		}
		existingByID := map[string]ManagedNoteItem{}
		for _, item := range note.Items {
			existingByID[item.ID] = item
		}
		seenSource := map[string]struct{}{}
		seenTarget := map[string]struct{}{}
		for index, item := range output.Items {
			source, ok := sourceByID[item.SourceID]
			if !ok {
				return output, fmt.Errorf("items[%d] has unknown source_id %q", index, item.SourceID)
			}
			if _, exists := seenSource[item.SourceID]; exists {
				return output, fmt.Errorf("items[%d] repeats source_id %q", index, item.SourceID)
			}
			seenSource[item.SourceID] = struct{}{}
			switch item.Action {
			case plannedAppend:
				if item.TargetItemID != "" {
					return output, fmt.Errorf("items[%d] append requires empty target_item_id", index)
				}
				if _, collision := existingByID[source.itemID]; collision {
					return output, fmt.Errorf("items[%d] append ID %q already exists", index, source.itemID)
				}
			case plannedReplace, plannedSkip:
				target, exists := existingByID[item.TargetItemID]
				if !exists {
					return output, fmt.Errorf("items[%d] references unknown target_item_id %q", index, item.TargetItemID)
				}
				if target.Section != source.section {
					return output, fmt.Errorf("items[%d] target belongs to a different section", index)
				}
				if normalizePlannerText(target.Subheading) != normalizePlannerText(source.subheading) {
					return output, fmt.Errorf("items[%d] target belongs to a different subheading", index)
				}
				if _, used := seenTarget[item.TargetItemID]; used {
					return output, fmt.Errorf("items[%d] repeats target_item_id %q", index, item.TargetItemID)
				}
				seenTarget[item.TargetItemID] = struct{}{}
			default:
				return output, fmt.Errorf("items[%d] has unsupported action %q", index, item.Action)
			}
		}
		return output, nil
	}
	return runPlannerStage(ctx, "note operation planning", p.generator, request, validate)
}

func plannerRequest(prompt string, input any, schema message.JSONSchema) (message.StructuredRequest, error) {
	payload, err := json.Marshal(input)
	if err != nil {
		return message.StructuredRequest{}, err
	}
	return message.StructuredRequest{Messages: []message.Message{message.SystemMessage(prompt), message.UserMessage(string(payload))}, Schema: schema}, nil
}

func runPlannerStage[T any](ctx context.Context, stage string, generator message.StructuredGenerator, request message.StructuredRequest, validate func(json.RawMessage) (T, error)) (T, error) {
	var zero T
	raw, err := generatePlannerStage(ctx, stage, generator, request)
	if err != nil {
		return zero, err
	}
	output, validationErr := validate(raw)
	if validationErr == nil {
		return output, nil
	}
	repair := request
	repair.Messages = append(append([]message.Message(nil), request.Messages...),
		message.AssistantMessage(string(raw)),
		message.UserMessage(fmt.Sprintf("上一个 JSON 未通过确定性校验：%s\n请只修正该问题，并重新返回完整 JSON。", validationErr)),
	)
	repairedRaw, err := generatePlannerStage(ctx, stage+" repair", generator, repair)
	if err != nil {
		return zero, err
	}
	output, validationErr = validate(repairedRaw)
	if validationErr != nil {
		return zero, fmt.Errorf("%s remained invalid after one repair: %w", stage, validationErr)
	}
	return output, nil
}

func generatePlannerStage(ctx context.Context, stage string, generator message.StructuredGenerator, request message.StructuredRequest) (json.RawMessage, error) {
	response, err := generator.GenerateStructured(ctx, request)
	if err != nil {
		return nil, fmt.Errorf("%s structured generation: %w", stage, err)
	}
	switch response.Status {
	case message.StructuredOutputCompleted:
		return response.JSON, nil
	case message.StructuredOutputRefused:
		detail := strings.TrimSpace(response.Refusal)
		if detail == "" {
			detail = "model returned no refusal detail"
		}
		return nil, fmt.Errorf("%w during %s: %s", ErrPlannerRefused, stage, detail)
	case message.StructuredOutputTruncated:
		detail := strings.TrimSpace(response.Diagnostics.StopReason)
		if detail == "" {
			detail = "unknown stop reason"
		}
		return nil, fmt.Errorf("%w during %s: %s", ErrPlannerTruncated, stage, detail)
	default:
		return nil, fmt.Errorf("%s returned unsupported structured output status %q", stage, response.Status)
	}
}
