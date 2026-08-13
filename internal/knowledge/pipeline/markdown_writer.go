package pipeline

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	knowledge "mycode/internal/knowledge/markdown"
)

const MarkdownWriterVersion = "markdown-writer-v2"

var ErrMarkdownRevisionConflict = errors.New("knowledge Markdown changed after it was loaded")

type MarkdownChangeKind string

const (
	ChangeTopicUnit    MarkdownChangeKind = "replace_topic_unit"
	ChangeInboxUnit    MarkdownChangeKind = "replace_inbox_unit"
	ChangeProjectState MarkdownChangeKind = "replace_project_state"
)

type MarkdownChangeSet struct {
	FilePath          string           `json:"file_path"`
	BaseRevision      string           `json:"base_revision,omitempty"`
	CheckBaseRevision bool             `json:"check_base_revision,omitempty"`
	Changes           []MarkdownChange `json:"changes"`
}

type MarkdownChange struct {
	Kind          MarkdownChangeKind `json:"kind"`
	DocumentTitle string             `json:"document_title"`
	Category      string             `json:"category,omitempty"`
	UnitTitle     string             `json:"unit_title,omitempty"`
	BodyMarkdown  string             `json:"body_markdown,omitempty"`
	ProjectState  *ProjectState      `json:"project_state,omitempty"`
}

type MarkdownWriter struct{ root string }

func NewMarkdownWriter(root string) (*MarkdownWriter, error) {
	if strings.TrimSpace(root) == "" {
		return nil, fmt.Errorf("knowledge root is required")
	}
	return &MarkdownWriter{root: filepath.Clean(root)}, nil
}

func (w *MarkdownWriter) Version() string { return MarkdownWriterVersion }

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
	if err := validateProjectStateForWrite(state); err != nil {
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

// Apply stages and validates every file before replacing any target. Model
// failures therefore happen before this boundary, and malformed Markdown never
// replaces a valid note.
func (w *MarkdownWriter) Apply(changeSets []MarkdownChangeSet) error {
	if w == nil {
		return fmt.Errorf("markdown writer is required")
	}
	merged, order, err := mergeMarkdownChangeSets(changeSets)
	if err != nil {
		return err
	}
	type stagedFile struct {
		target, temporary string
		baseRevision      string
		checkBaseRevision bool
	}
	staged := make([]stagedFile, 0, len(order))
	cleanup := func() {
		for _, item := range staged {
			_ = os.Remove(item.temporary)
		}
	}
	defer cleanup()

	for _, filePath := range order {
		set := merged[filePath]
		noteType, err := knowledge.ParseNoteRelativePath(set.FilePath)
		if err != nil {
			return fmt.Errorf("change set %q: %w", set.FilePath, err)
		}
		target := filepath.Join(w.root, filepath.FromSlash(set.FilePath))
		if err := knowledge.ValidateNotePath(w.root, noteType, target); err != nil {
			return err
		}
		existing, readErr := os.ReadFile(target)
		if readErr != nil && !os.IsNotExist(readErr) {
			return fmt.Errorf("read %q: %w", set.FilePath, readErr)
		}
		if set.CheckBaseRevision {
			actualRevision := ""
			if readErr == nil {
				actualRevision = contentRevision(existing)
			}
			if actualRevision != set.BaseRevision {
				return fmt.Errorf("%w: %s", ErrMarkdownRevisionConflict, set.FilePath)
			}
		}
		content, err := applyChangesInMemory(noteType, string(existing), set.Changes)
		if err != nil {
			return fmt.Errorf("apply %q: %w", set.FilePath, err)
		}
		if err := validateChangedMarkdown(set, content); err != nil {
			return fmt.Errorf("validate %q: %w", set.FilePath, err)
		}

		if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
			return fmt.Errorf("create note directory: %w", err)
		}
		temporary, err := os.CreateTemp(filepath.Dir(target), ".mycode-*.md")
		if err != nil {
			return fmt.Errorf("create temporary note: %w", err)
		}
		temporaryPath := temporary.Name()
		staged = append(staged, stagedFile{target: target, temporary: temporaryPath, baseRevision: set.BaseRevision, checkBaseRevision: set.CheckBaseRevision})
		if err := temporary.Chmod(0o644); err != nil {
			_ = temporary.Close()
			return fmt.Errorf("set temporary note mode: %w", err)
		}
		if _, err := temporary.WriteString(content); err != nil {
			_ = temporary.Close()
			return fmt.Errorf("write temporary note: %w", err)
		}
		if err := temporary.Sync(); err != nil {
			_ = temporary.Close()
			return fmt.Errorf("sync temporary note: %w", err)
		}
		if err := temporary.Close(); err != nil {
			return fmt.Errorf("close temporary note: %w", err)
		}
	}
	for index := range staged {
		if staged[index].checkBaseRevision {
			actualRevision, err := fileContentRevision(staged[index].target)
			if err != nil {
				return fmt.Errorf("verify note revision %q: %w", order[index], err)
			}
			if actualRevision != staged[index].baseRevision {
				return fmt.Errorf("%w: %s", ErrMarkdownRevisionConflict, order[index])
			}
		}
		if err := os.Rename(staged[index].temporary, staged[index].target); err != nil {
			return fmt.Errorf("replace note %q: %w", order[index], err)
		}
		staged[index].temporary = ""
	}
	return nil
}

func fileContentRevision(target string) (string, error) {
	contents, err := os.ReadFile(target)
	if os.IsNotExist(err) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	return contentRevision(contents), nil
}

func mergeMarkdownChangeSets(changeSets []MarkdownChangeSet) (map[string]MarkdownChangeSet, []string, error) {
	merged := make(map[string]MarkdownChangeSet)
	order := make([]string, 0)
	seenTargets := make(map[string]struct{})
	for setIndex, set := range changeSets {
		if len(set.Changes) == 0 {
			return nil, nil, fmt.Errorf("change_sets[%d].changes are required", setIndex)
		}
		if _, err := knowledge.ParseNoteRelativePath(set.FilePath); err != nil {
			return nil, nil, fmt.Errorf("change_sets[%d].file_path: %w", setIndex, err)
		}
		if _, exists := merged[set.FilePath]; !exists {
			order = append(order, set.FilePath)
			merged[set.FilePath] = MarkdownChangeSet{FilePath: set.FilePath, BaseRevision: set.BaseRevision, CheckBaseRevision: set.CheckBaseRevision, Changes: []MarkdownChange{}}
		}
		current := merged[set.FilePath]
		if current.CheckBaseRevision != set.CheckBaseRevision || (current.CheckBaseRevision && current.BaseRevision != set.BaseRevision) {
			return nil, nil, fmt.Errorf("change_sets[%d] has a conflicting base revision for %q", setIndex, set.FilePath)
		}
		for changeIndex, change := range set.Changes {
			key := set.FilePath + "\x00" + string(change.Kind) + "\x00" + normalizeStructurerContent(change.Category) + "\x00" + normalizeStructurerContent(change.UnitTitle)
			if change.Kind == ChangeProjectState {
				key = set.FilePath + "\x00project"
			}
			if _, duplicate := seenTargets[key]; duplicate {
				return nil, nil, fmt.Errorf("change_sets[%d].changes[%d] duplicates a target", setIndex, changeIndex)
			}
			seenTargets[key] = struct{}{}
			current.Changes = append(current.Changes, change)
		}
		merged[set.FilePath] = current
	}
	return merged, order, nil
}

func applyChangesInMemory(noteType knowledge.NoteType, existing string, changes []MarkdownChange) (string, error) {
	content := existing
	for index, change := range changes {
		switch change.Kind {
		case ChangeTopicUnit:
			if noteType != knowledge.NoteTopic {
				return "", fmt.Errorf("changes[%d] targets a non-topic file", index)
			}
			if strings.TrimSpace(change.DocumentTitle) == "" || strings.TrimSpace(change.Category) == "" || strings.TrimSpace(change.UnitTitle) == "" || strings.TrimSpace(change.BodyMarkdown) == "" {
				return "", fmt.Errorf("changes[%d] has incomplete topic content", index)
			}
			var err error
			content, err = replaceTopicUnitBody(content, change.DocumentTitle, change.Category, change.UnitTitle, change.BodyMarkdown)
			if err != nil {
				return "", err
			}
		case ChangeInboxUnit:
			if noteType != knowledge.NoteInbox {
				return "", fmt.Errorf("changes[%d] targets a non-inbox file", index)
			}
			if strings.TrimSpace(change.DocumentTitle) == "" || strings.TrimSpace(change.UnitTitle) == "" || strings.TrimSpace(change.BodyMarkdown) == "" {
				return "", fmt.Errorf("changes[%d] has incomplete inbox content", index)
			}
			var err error
			content, err = replaceTopicUnitBody(content, change.DocumentTitle, "待整理", change.UnitTitle, change.BodyMarkdown)
			if err != nil {
				return "", err
			}
		case ChangeProjectState:
			if noteType != knowledge.NoteProject {
				return "", fmt.Errorf("changes[%d] targets a non-project file", index)
			}
			if len(changes) != 1 || change.ProjectState == nil {
				return "", fmt.Errorf("project file requires exactly one complete state change")
			}
			var err error
			content, err = renderProjectMarkdown(change.DocumentTitle, *change.ProjectState)
			if err != nil {
				return "", err
			}
		default:
			return "", fmt.Errorf("changes[%d] has unsupported kind %q", index, change.Kind)
		}
	}
	return content, nil
}

func replaceTopicUnitBody(existing, topicTitle, category, unitTitle, body string) (string, error) {
	body = strings.TrimSpace(body)
	if strings.TrimSpace(existing) == "" {
		return "# " + topicTitle + "\n\n## " + category + "\n\n### " + unitTitle + "\n\n" + body + "\n", nil
	}
	content := strings.ReplaceAll(existing, "\r\n", "\n")
	lines := strings.Split(strings.TrimSuffix(content, "\n"), "\n")
	headings := scanMarkdownHeadings(lines)
	if len(headings) == 0 || headings[0].level != 1 {
		return "", fmt.Errorf("existing topic has no leading H1")
	}
	if normalizeStructurerContent(headings[0].title) != normalizeStructurerContent(topicTitle) {
		return "", fmt.Errorf("existing H1 %q does not match topic %q", headings[0].title, topicTitle)
	}
	categoryHeading := -1
	categoryEnd := len(lines)
	for index, heading := range headings {
		if heading.level == 2 && normalizeStructurerContent(heading.title) == normalizeStructurerContent(category) {
			if categoryHeading >= 0 {
				return "", fmt.Errorf("duplicate H2 category %q", category)
			}
			categoryHeading = heading.line
			for next := index + 1; next < len(headings); next++ {
				if headings[next].level <= 2 {
					categoryEnd = headings[next].line
					break
				}
			}
		}
	}
	if categoryHeading < 0 {
		return strings.TrimRight(content, "\n") + "\n\n## " + category + "\n\n### " + unitTitle + "\n\n" + body + "\n", nil
	}

	unitHeading := -1
	unitEnd := categoryEnd
	for index, heading := range headings {
		if heading.line <= categoryHeading || heading.line >= categoryEnd || heading.level != 3 || normalizeStructurerContent(heading.title) != normalizeStructurerContent(unitTitle) {
			continue
		}
		if unitHeading >= 0 {
			return "", fmt.Errorf("duplicate H3 unit %q", unitTitle)
		}
		unitHeading = heading.line
		for next := index + 1; next < len(headings); next++ {
			if headings[next].line > heading.line && headings[next].level <= 3 {
				unitEnd = headings[next].line
				break
			}
		}
	}
	bodyLines := strings.Split(body, "\n")
	if unitHeading >= 0 {
		result := append([]string{}, lines[:unitHeading+1]...)
		result = append(result, "")
		result = append(result, bodyLines...)
		if unitEnd < len(lines) {
			result = append(result, "")
			result = append(result, lines[unitEnd:]...)
		}
		return strings.TrimRight(strings.Join(result, "\n"), "\n") + "\n", nil
	}
	insert := []string{"", "### " + unitTitle, ""}
	insert = append(insert, bodyLines...)
	insert = append(insert, "")
	result := append([]string{}, lines[:categoryEnd]...)
	result = append(result, insert...)
	result = append(result, lines[categoryEnd:]...)
	return strings.TrimRight(strings.Join(result, "\n"), "\n") + "\n", nil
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

func renderProjectMarkdown(title string, state ProjectState) (string, error) {
	if strings.TrimSpace(title) == "" || strings.ContainsAny(title, "\r\n") {
		return "", fmt.Errorf("project title must be a non-empty single line")
	}
	if err := validateProjectStateForWrite(state); err != nil {
		return "", err
	}
	var output strings.Builder
	output.WriteString("# " + title + "\n\n## 项目概述\n\n" + strings.TrimSpace(state.Overview) + "\n\n## 核心知识\n")
	for _, item := range state.Knowledge {
		output.WriteString("\n### " + item.UnitTitle + "\n\n" + strings.TrimSpace(item.BodyMarkdown) + "\n")
	}
	output.WriteString("\n## 已确定方案\n")
	for _, item := range state.Decisions {
		output.WriteString("\n- [" + string(item.Status) + "] " + strings.TrimSpace(item.Content))
		if item.Reason != "" {
			output.WriteString("（原因：" + strings.TrimSpace(item.Reason) + "）")
		}
		output.WriteByte('\n')
	}
	output.WriteString("\n## 当前进度\n")
	for _, item := range state.Progress {
		output.WriteString("\n- " + strings.TrimSpace(item.Content) + "\n")
	}
	output.WriteString("\n## 下一步\n")
	for _, item := range state.Tasks {
		output.WriteString("\n- [" + string(item.Status) + "] " + strings.TrimSpace(item.Content) + "\n")
	}
	output.WriteString("\n## 待解决问题\n")
	for _, item := range state.Questions {
		output.WriteString("\n- " + strings.TrimSpace(item) + "\n")
	}
	return strings.TrimRight(output.String(), "\n") + "\n", nil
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

func validateProjectStateForWrite(state ProjectState) error {
	if strings.TrimSpace(state.Overview) == "" {
		return fmt.Errorf("project overview is required")
	}
	if state.Knowledge == nil || state.Decisions == nil || state.Tasks == nil || state.Progress == nil || state.Questions == nil {
		return fmt.Errorf("project state collections must be arrays")
	}
	seen := make(map[string]struct{})
	for index, item := range state.Knowledge {
		if err := validateUnitTitle(item.UnitTitle); err != nil {
			return fmt.Errorf("knowledge[%d]: %w", index, err)
		}
		if strings.TrimSpace(item.BodyMarkdown) == "" {
			return fmt.Errorf("knowledge[%d] body is required", index)
		}
		if len(scanMarkdownHeadings(strings.Split(item.BodyMarkdown, "\n"))) > 0 {
			return fmt.Errorf("knowledge[%d] body escapes H3", index)
		}
		key := normalizeStructurerContent(item.UnitTitle)
		if _, duplicate := seen[key]; duplicate {
			return fmt.Errorf("knowledge[%d] duplicates unit", index)
		}
		seen[key] = struct{}{}
	}
	for index, item := range state.Decisions {
		if err := item.Validate(); err != nil {
			return fmt.Errorf("decisions[%d]: %w", index, err)
		}
		if item.Status != DecisionActive {
			return fmt.Errorf("decisions[%d] must be active in the current Project snapshot", index)
		}
	}
	for index, item := range state.Tasks {
		if err := item.Validate(); err != nil {
			return fmt.Errorf("tasks[%d]: %w", index, err)
		}
		if item.Status != TaskTodo && item.Status != TaskInProgress {
			return fmt.Errorf("tasks[%d] must be todo or in_progress in the current Project snapshot", index)
		}
	}
	for index, item := range state.Progress {
		if strings.TrimSpace(item.Content) == "" {
			return fmt.Errorf("progress[%d] is blank", index)
		}
	}
	for index, item := range state.Questions {
		if strings.TrimSpace(item) == "" {
			return fmt.Errorf("questions[%d] is blank", index)
		}
	}
	return nil
}

func validateChangedMarkdown(set MarkdownChangeSet, content string) error {
	parsed, err := parseCatalogMarkdown(set.FilePath, content)
	if err != nil {
		return err
	}
	for _, change := range set.Changes {
		switch change.Kind {
		case ChangeTopicUnit, ChangeInboxUnit:
			found := false
			for _, category := range parsed.categories {
				if normalizeStructurerContent(category.Title) != normalizeStructurerContent(change.Category) {
					continue
				}
				for _, unit := range category.Units {
					if normalizeStructurerContent(unit.Title) == normalizeStructurerContent(change.UnitTitle) && strings.TrimSpace(parsed.unitBodies[unit.ID]) == strings.TrimSpace(change.BodyMarkdown) {
						found = true
					}
				}
			}
			if !found {
				return fmt.Errorf("topic target %q/%q was not written exactly", change.Category, change.UnitTitle)
			}
		case ChangeProjectState:
			expected := []string{"项目概述", "核心知识", "已确定方案", "当前进度", "下一步", "待解决问题"}
			actual := make([]string, 0)
			for _, heading := range scanMarkdownHeadings(strings.Split(content, "\n")) {
				if heading.level == 2 {
					actual = append(actual, heading.title)
				}
			}
			if len(actual) != len(expected) {
				return fmt.Errorf("project H2 template is incomplete")
			}
			for index := range expected {
				if actual[index] != expected[index] {
					return fmt.Errorf("project H2 %d is %q, want %q", index, actual[index], expected[index])
				}
			}
		}
	}
	return nil
}
