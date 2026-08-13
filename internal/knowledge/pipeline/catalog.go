package pipeline

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"strings"
)

type KnowledgeCatalog struct {
	Topics   []TopicCatalogEntry   `json:"topics"`
	Projects []ProjectCatalogEntry `json:"projects"`
	Inbox    []InboxCatalogEntry   `json:"inbox"`
}

type TopicCatalogEntry struct {
	FilePath         string          `json:"file_path"`
	TopicTitle       string          `json:"topic_title"`
	Categories       []CategoryEntry `json:"categories"`
	ContentRevision  string          `json:"-"`
	ResolverRevision string          `json:"-"`
}

type CategoryEntry struct {
	Title string      `json:"title"`
	Units []UnitEntry `json:"units"`
}

type UnitEntry struct {
	ID    string `json:"id"`
	Title string `json:"title"`
}

type ProjectCatalogEntry struct {
	ID               string      `json:"id"`
	FilePath         string      `json:"file_path"`
	ProjectTitle     string      `json:"project_title"`
	Units            []UnitEntry `json:"units"`
	ContentRevision  string      `json:"-"`
	ResolverRevision string      `json:"-"`
}

type InboxCatalogEntry struct {
	FilePath        string `json:"file_path"`
	Title           string `json:"title"`
	ContentRevision string `json:"-"`
}

type ExistingUnitRef struct {
	ID               string `json:"id"`
	FilePath         string `json:"file_path"`
	TopicTitle       string `json:"topic_title"`
	Category         string `json:"category"`
	UnitTitle        string `json:"unit_title"`
	ContentRevision  string `json:"content_revision"`
	ResolverRevision string `json:"resolver_revision"`
}

// ScanKnowledgeCatalog is the explicit full-rebuild path. Normal pipeline runs
// use OpenKnowledgeIndex, which reads unchanged identities from catalog-v1.json
// and reparses only added or modified Markdown files.
func ScanKnowledgeCatalog(root string) (KnowledgeCatalog, error) {
	index, err := rebuildKnowledgeIndexCache(root)
	if err != nil {
		return KnowledgeCatalog{}, err
	}
	return index.Catalog(), nil
}

func parseProjectStateMarkdown(content string, parsed parsedCatalogNote) (ProjectState, error) {
	state := emptyProjectState()
	lines := strings.Split(strings.ReplaceAll(content, "\r\n", "\n"), "\n")
	headings := scanMarkdownHeadings(lines)
	sections := make(map[string]string)
	for index, heading := range headings {
		if heading.level != 2 {
			continue
		}
		end := len(lines)
		for next := index + 1; next < len(headings); next++ {
			if headings[next].level <= 2 {
				end = headings[next].line
				break
			}
		}
		sections[heading.title] = strings.TrimSpace(strings.Join(lines[heading.line+1:end], "\n"))
	}
	state.Overview = sections["项目概述"]
	for _, category := range parsed.categories {
		if category.Title != "核心知识" {
			continue
		}
		for _, unit := range category.Units {
			state.Knowledge = append(state.Knowledge, ProjectKnowledge{UnitTitle: unit.Title, BodyMarkdown: parsed.unitBodies[unit.ID]})
		}
	}

	var err error
	state.Decisions, err = parseProjectDecisions(sections["已确定方案"])
	if err != nil {
		return ProjectState{}, err
	}
	state.Progress, err = parseProjectProgress(sections["当前进度"])
	if err != nil {
		return ProjectState{}, err
	}
	state.Tasks, err = parseProjectTasks(sections["下一步"])
	if err != nil {
		return ProjectState{}, err
	}
	state.Questions, err = parseProjectQuestions(sections["待解决问题"])
	if err != nil {
		return ProjectState{}, err
	}
	return state, nil
}

func parseProjectDecisions(section string) ([]Decision, error) {
	lines, err := parseProjectList(section, "decisions")
	if err != nil {
		return nil, err
	}
	result := make([]Decision, 0, len(lines))
	for index, line := range lines {
		status, content, err := parseProjectStatusItem(line)
		if err != nil {
			return nil, fmt.Errorf("decisions[%d]: %w", index, err)
		}
		decision := Decision{Content: content, Status: DecisionStatus(status)}
		const reasonPrefix = "（原因："
		if reasonAt := strings.LastIndex(decision.Content, reasonPrefix); reasonAt >= 0 && strings.HasSuffix(decision.Content, "）") {
			decision.Reason = strings.TrimSpace(strings.TrimSuffix(decision.Content[reasonAt+len(reasonPrefix):], "）"))
			decision.Content = strings.TrimSpace(decision.Content[:reasonAt])
		}
		if err := decision.Validate(); err != nil {
			return nil, fmt.Errorf("decisions[%d]: %w", index, err)
		}
		if decision.Status != DecisionActive {
			return nil, fmt.Errorf("decisions[%d] must be active in the current Project snapshot", index)
		}
		result = append(result, decision)
	}
	return result, nil
}

func parseProjectTasks(section string) ([]Task, error) {
	lines, err := parseProjectList(section, "tasks")
	if err != nil {
		return nil, err
	}
	result := make([]Task, 0, len(lines))
	for index, line := range lines {
		status, content, err := parseProjectStatusItem(line)
		if err != nil {
			return nil, fmt.Errorf("tasks[%d]: %w", index, err)
		}
		task := Task{Content: content, Status: TaskStatus(status)}
		if err := task.Validate(); err != nil {
			return nil, fmt.Errorf("tasks[%d]: %w", index, err)
		}
		if task.Status != TaskTodo && task.Status != TaskInProgress {
			return nil, fmt.Errorf("tasks[%d] must be todo or in_progress in the current Project snapshot", index)
		}
		result = append(result, task)
	}
	return result, nil
}

func parseProjectProgress(section string) ([]ProjectProgress, error) {
	lines, err := parseProjectList(section, "progress")
	if err != nil {
		return nil, err
	}
	result := make([]ProjectProgress, 0, len(lines))
	for _, line := range lines {
		result = append(result, ProjectProgress{Content: line})
	}
	return result, nil
}

func parseProjectQuestions(section string) ([]string, error) {
	return parseProjectList(section, "questions")
}

func parseProjectList(section, name string) ([]string, error) {
	if strings.TrimSpace(section) == "" {
		return []string{}, nil
	}
	result := make([]string, 0)
	for lineIndex, line := range strings.Split(section, "\n") {
		trimmed := strings.TrimSpace(line)
		if trimmed == "" {
			continue
		}
		if !strings.HasPrefix(trimmed, "- ") || strings.TrimSpace(strings.TrimPrefix(trimmed, "- ")) == "" {
			return nil, fmt.Errorf("%s line %d must be a non-empty bullet", name, lineIndex+1)
		}
		result = append(result, strings.TrimSpace(strings.TrimPrefix(trimmed, "- ")))
	}
	return result, nil
}

func parseProjectStatusItem(line string) (string, string, error) {
	if !strings.HasPrefix(line, "[") {
		return "", "", fmt.Errorf("status prefix is required")
	}
	end := strings.Index(line, "] ")
	if end <= 1 {
		return "", "", fmt.Errorf("status prefix is invalid")
	}
	status := line[1:end]
	content := strings.TrimSpace(line[end+2:])
	if content == "" {
		return "", "", fmt.Errorf("content is required")
	}
	return status, content, nil
}

func (c KnowledgeCatalog) ExistingUnits() []ExistingUnitRef {
	result := make([]ExistingUnitRef, 0)
	for _, topic := range c.Topics {
		for _, category := range topic.Categories {
			for _, unit := range category.Units {
				result = append(result, ExistingUnitRef{
					ID: unit.ID, FilePath: topic.FilePath, TopicTitle: topic.TopicTitle, Category: category.Title, UnitTitle: unit.Title,
					ContentRevision: topic.ContentRevision, ResolverRevision: topic.ResolverRevision,
				})
			}
		}
	}
	return result
}

func (c KnowledgeCatalog) FindExistingUnit(id string) (ExistingUnitRef, bool) {
	for _, unit := range c.ExistingUnits() {
		if unit.ID == id {
			return unit, true
		}
	}
	return ExistingUnitRef{}, false
}

type parsedCatalogNote struct {
	title      string
	categories []CategoryEntry
	units      []UnitEntry
	unitBodies map[string]string
}

type markdownHeading struct {
	level int
	title string
	line  int
}

func parseCatalogMarkdown(filePath, content string) (parsedCatalogNote, error) {
	lines := strings.Split(strings.ReplaceAll(content, "\r\n", "\n"), "\n")
	headings := scanMarkdownHeadings(lines)
	if len(headings) == 0 || headings[0].level != 1 || strings.TrimSpace(headings[0].title) == "" {
		return parsedCatalogNote{}, fmt.Errorf("exactly one leading H1 title is required")
	}
	for _, heading := range headings[1:] {
		if heading.level == 1 {
			return parsedCatalogNote{}, fmt.Errorf("multiple H1 headings are not allowed")
		}
	}

	parsed := parsedCatalogNote{title: headings[0].title, categories: []CategoryEntry{}, units: []UnitEntry{}, unitBodies: make(map[string]string)}
	categoryIndex := -1
	seenUnits := make(map[string]struct{})
	for headingIndex, heading := range headings {
		switch heading.level {
		case 2:
			parsed.categories = append(parsed.categories, CategoryEntry{Title: heading.title, Units: []UnitEntry{}})
			categoryIndex = len(parsed.categories) - 1
		case 3:
			if categoryIndex < 0 {
				return parsedCatalogNote{}, fmt.Errorf("H3 %q must be nested below an H2", heading.title)
			}
			endLine := len(lines)
			for next := headingIndex + 1; next < len(headings); next++ {
				if headings[next].level <= 3 {
					endLine = headings[next].line
					break
				}
			}
			body := strings.TrimSpace(strings.Join(lines[heading.line+1:endLine], "\n"))
			unitID := stableCatalogUnitID(filePath, parsed.categories[categoryIndex].Title, heading.title)
			if _, duplicate := seenUnits[unitID]; duplicate {
				return parsedCatalogNote{}, fmt.Errorf("duplicate H3 unit %q", heading.title)
			}
			seenUnits[unitID] = struct{}{}
			unit := UnitEntry{ID: unitID, Title: heading.title}
			parsed.categories[categoryIndex].Units = append(parsed.categories[categoryIndex].Units, unit)
			parsed.units = append(parsed.units, unit)
			parsed.unitBodies[unitID] = body
		}
	}
	return parsed, nil
}

func scanMarkdownHeadings(lines []string) []markdownHeading {
	result := make([]markdownHeading, 0)
	inFence := false
	fenceChar := byte(0)
	fenceLength := 0
	for index, line := range lines {
		leadingSpaces := 0
		for leadingSpaces < len(line) && line[leadingSpaces] == ' ' {
			leadingSpaces++
		}
		if leadingSpaces > 3 || (leadingSpaces < len(line) && line[leadingSpaces] == '\t') {
			continue
		}
		trimmed := line[leadingSpaces:]
		if marker, length, ok := markdownFence(trimmed); ok {
			if !inFence {
				inFence, fenceChar, fenceLength = true, marker, length
			} else if marker == fenceChar && length >= fenceLength {
				inFence = false
			}
			continue
		}
		if inFence || len(trimmed) < 3 || trimmed[0] != '#' {
			continue
		}
		level := 0
		for level < len(trimmed) && level < 6 && trimmed[level] == '#' {
			level++
		}
		if level > 3 || level >= len(trimmed) || trimmed[level] != ' ' {
			continue
		}
		title := strings.TrimSpace(trimmed[level+1:])
		if title != "" {
			result = append(result, markdownHeading{level: level, title: title, line: index})
		}
	}
	return result
}

func markdownFence(line string) (byte, int, bool) {
	if len(line) < 3 || (line[0] != '`' && line[0] != '~') {
		return 0, 0, false
	}
	length := 0
	for length < len(line) && line[length] == line[0] {
		length++
	}
	return line[0], length, length >= 3
}

func stableCatalogUnitID(filePath, category, title string) string {
	digest := sha256.Sum256([]byte(strings.ToLower(filePath) + "\x00" + normalizeStructurerContent(category) + "\x00" + normalizeStructurerContent(title)))
	return "catalog-unit-" + hex.EncodeToString(digest[:8])
}

func stableCatalogProjectID(filePath, title string) string {
	digest := sha256.Sum256([]byte(strings.ToLower(filePath) + "\x00" + normalizeStructurerContent(title)))
	return "catalog-project-" + hex.EncodeToString(digest[:8])
}
