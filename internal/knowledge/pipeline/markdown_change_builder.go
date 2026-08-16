package pipeline

import (
	"fmt"
	"strings"

	knowledge "mycode/internal/knowledge/markdown"
	knowledgeStore "mycode/internal/knowledge/store"
)

func BuildTopicChangeSet(group UnitGroup, draft TopicUnitDraft) (MarkdownChangeSet, error) {
	if err := group.Validate(); err != nil {
		return MarkdownChangeSet{}, err
	}
	if group.Destination.Type != DestinationTopic {
		return MarkdownChangeSet{}, fmt.Errorf("topic change requires a topic unit")
	}
	if err := validateTopicDraftForWrite(draft); err != nil {
		return MarkdownChangeSet{}, err
	}
	filePath := ""
	if group.ExistingUnit != nil {
		filePath = group.ExistingUnit.FilePath
	} else {
		var err error
		filePath, err = knowledge.BuildNoteRelativePath(knowledge.NoteTopic, group.Destination.Name)
		if err != nil {
			return MarkdownChangeSet{}, err
		}
	}
	return MarkdownChangeSet{FilePath: filePath, Changes: []MarkdownChange{{Kind: ChangeTopicUnit, DocumentTitle: group.Destination.Name, Category: group.Category, UnitTitle: group.UnitTitle, BodyMarkdown: strings.TrimSpace(draft.BodyMarkdown)}}}, nil
}

func BuildProjectChangeSet(destination Destination, existing *ExistingProjectRef, state ProjectState) (MarkdownChangeSet, error) {
	if err := destination.Validate(); err != nil {
		return MarkdownChangeSet{}, err
	}
	if destination.Type != DestinationProject {
		return MarkdownChangeSet{}, fmt.Errorf("project change requires a project destination")
	}
	if err := knowledgeStore.ValidateProjectStateForWrite(state); err != nil {
		return MarkdownChangeSet{}, err
	}
	filePath := ""
	title := destination.Name
	if existing != nil {
		if strings.TrimSpace(existing.ID) == "" || strings.TrimSpace(existing.FilePath) == "" || strings.TrimSpace(existing.ProjectTitle) == "" {
			return MarkdownChangeSet{}, fmt.Errorf("existing project identity is incomplete")
		}
		if destination.Name != existing.ProjectTitle {
			return MarkdownChangeSet{}, fmt.Errorf("project destination does not match existing project identity")
		}
		filePath, title = existing.FilePath, existing.ProjectTitle
	}
	if filePath == "" {
		var err error
		filePath, err = knowledge.BuildNoteRelativePath(knowledge.NoteProject, destination.Name)
		if err != nil {
			return MarkdownChangeSet{}, err
		}
	}
	copyState := state
	return MarkdownChangeSet{FilePath: filePath, Changes: []MarkdownChange{{Kind: ChangeProjectState, DocumentTitle: title, ProjectState: &copyState}}}, nil
}

func BuildInboxChangeSet(group UnitGroup) (MarkdownChangeSet, error) {
	if err := group.Validate(); err != nil {
		return MarkdownChangeSet{}, err
	}
	if group.Destination.Type != DestinationInbox {
		return MarkdownChangeSet{}, fmt.Errorf("inbox change requires an inbox unit")
	}
	filePath, err := knowledge.BuildNoteRelativePath(knowledge.NoteInbox, group.Destination.Name)
	if err != nil {
		return MarkdownChangeSet{}, err
	}
	body := renderInboxUnitBody(group.Fragments)
	return MarkdownChangeSet{FilePath: filePath, Changes: []MarkdownChange{{Kind: ChangeInboxUnit, DocumentTitle: group.Destination.Name, Category: "待整理", UnitTitle: group.UnitTitle, BodyMarkdown: body}}}, nil
}

func renderInboxUnitBody(fragments []UnitFragment) string {
	var output strings.Builder
	seen := make(map[string]struct{})
	write := func(heading string, values []string) {
		items := make([]string, 0, len(values))
		for _, value := range values {
			key := normalizeStructurerContent(value)
			if key == "" {
				continue
			}
			if _, duplicate := seen[heading+"\x00"+key]; duplicate {
				continue
			}
			seen[heading+"\x00"+key] = struct{}{}
			items = append(items, strings.TrimSpace(value))
		}
		if len(items) == 0 {
			return
		}
		output.WriteString("#### " + heading + "\n\n")
		for _, item := range items {
			output.WriteString("- " + item + "\n")
		}
		output.WriteByte('\n')
	}
	knowledgeItems, decisionItems := []string{}, []string{}
	taskItems, progressItems, questionItems := []string{}, []string{}, []string{}
	for _, fragment := range fragments {
		for _, item := range fragment.Knowledge {
			knowledgeItems = append(knowledgeItems, item.Content)
		}
		for _, item := range fragment.Decisions {
			decisionItems = append(decisionItems, "["+string(item.Status)+"] "+item.Content)
		}
		for _, item := range fragment.Tasks {
			taskItems = append(taskItems, "["+string(item.Status)+"] "+item.Content)
		}
		for _, item := range fragment.Progress {
			progressItems = append(progressItems, item.Content)
		}
		for _, item := range fragment.Questions {
			questionItems = append(questionItems, item.Content)
		}
	}
	write("知识", knowledgeItems)
	write("决定", decisionItems)
	write("任务", taskItems)
	write("进度", progressItems)
	write("问题", questionItems)
	return strings.TrimSpace(output.String())
}

func validateTopicDraftForWrite(draft TopicUnitDraft) error {
	if strings.TrimSpace(draft.BodyMarkdown) == "" {
		return fmt.Errorf("topic draft body is required")
	}
	if len(scanMarkdownHeadings(strings.Split(strings.ReplaceAll(draft.BodyMarkdown, "\r\n", "\n"), "\n"))) > 0 {
		return fmt.Errorf("topic draft body must not contain H1, H2, or H3")
	}
	return nil
}
