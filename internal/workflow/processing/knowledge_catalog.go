package processing

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	knowledge "mycode/internal/knowledge/markdown"
)

type KnowledgeCatalog struct {
	Topics   []TopicCatalogEntry   `json:"topics"`
	Projects []ProjectCatalogEntry `json:"projects"`
	Inbox    []InboxCatalogEntry   `json:"inbox"`
}

type TopicCatalogEntry struct {
	FilePath   string          `json:"file_path"`
	TopicTitle string          `json:"topic_title"`
	Categories []CategoryEntry `json:"categories"`
}

type CategoryEntry struct {
	Title string      `json:"title"`
	Units []UnitEntry `json:"units"`
}

type UnitEntry struct {
	ID           string `json:"id"`
	Title        string `json:"title"`
	BodyMarkdown string `json:"body_markdown"`
}

type ProjectCatalogEntry struct {
	ID           string      `json:"id"`
	FilePath     string      `json:"file_path"`
	ProjectTitle string      `json:"project_title"`
	BodyMarkdown string      `json:"body_markdown"`
	Units        []UnitEntry `json:"units"`
}

type InboxCatalogEntry struct {
	FilePath string `json:"file_path"`
	Title    string `json:"title"`
}

type ExistingUnitRef struct {
	ID           string `json:"id"`
	FilePath     string `json:"file_path"`
	TopicTitle   string `json:"topic_title"`
	Category     string `json:"category"`
	UnitTitle    string `json:"unit_title"`
	BodyMarkdown string `json:"body_markdown"`
}

// ScanKnowledgeCatalog rebuilds the current in-memory view directly from
// Markdown. It deliberately creates no sidecar database.
func ScanKnowledgeCatalog(root string) (KnowledgeCatalog, error) {
	if strings.TrimSpace(root) == "" {
		return KnowledgeCatalog{}, fmt.Errorf("knowledge root is required")
	}
	catalog := KnowledgeCatalog{Topics: []TopicCatalogEntry{}, Projects: []ProjectCatalogEntry{}, Inbox: []InboxCatalogEntry{}}
	err := filepath.WalkDir(filepath.Clean(root), func(filePath string, entry fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if entry.IsDir() || entry.Type()&os.ModeSymlink != 0 || filepath.Ext(entry.Name()) != ".md" || entry.Name() == "index.md" {
			return nil
		}
		relativePath, err := filepath.Rel(filepath.Clean(root), filePath)
		if err != nil {
			return err
		}
		relativePath = filepath.ToSlash(relativePath)
		noteType, err := knowledge.ParseNoteRelativePath(relativePath)
		if err != nil {
			return fmt.Errorf("catalog file %q: %w", relativePath, err)
		}
		contents, err := os.ReadFile(filePath)
		if err != nil {
			return fmt.Errorf("read catalog file %q: %w", relativePath, err)
		}
		parsed, err := parseCatalogMarkdown(relativePath, string(contents))
		if err != nil {
			return fmt.Errorf("parse catalog file %q: %w", relativePath, err)
		}
		switch noteType {
		case knowledge.NoteTopic:
			catalog.Topics = append(catalog.Topics, TopicCatalogEntry{FilePath: relativePath, TopicTitle: parsed.title, Categories: parsed.categories})
		case knowledge.NoteProject:
			catalog.Projects = append(catalog.Projects, ProjectCatalogEntry{ID: stableCatalogProjectID(relativePath, parsed.title), FilePath: relativePath, ProjectTitle: parsed.title, BodyMarkdown: string(contents), Units: parsed.units})
		case knowledge.NoteInbox:
			catalog.Inbox = append(catalog.Inbox, InboxCatalogEntry{FilePath: relativePath, Title: parsed.title})
		}
		return nil
	})
	if err != nil {
		if os.IsNotExist(err) {
			return catalog, nil
		}
		return KnowledgeCatalog{}, err
	}
	return catalog, nil
}

func (c KnowledgeCatalog) ExistingUnits() []ExistingUnitRef {
	result := make([]ExistingUnitRef, 0)
	for _, topic := range c.Topics {
		for _, category := range topic.Categories {
			for _, unit := range category.Units {
				result = append(result, ExistingUnitRef{ID: unit.ID, FilePath: topic.FilePath, TopicTitle: topic.TopicTitle, Category: category.Title, UnitTitle: unit.Title, BodyMarkdown: unit.BodyMarkdown})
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

	parsed := parsedCatalogNote{title: headings[0].title, categories: []CategoryEntry{}, units: []UnitEntry{}}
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
			unit := UnitEntry{ID: unitID, Title: heading.title, BodyMarkdown: body}
			parsed.categories[categoryIndex].Units = append(parsed.categories[categoryIndex].Units, unit)
			parsed.units = append(parsed.units, unit)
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
