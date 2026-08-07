package processing

import (
	"bufio"
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"

	knowledge "mycode/internal/knowledge/markdown"
)

const maxPlannerNoteBytes = 2 << 20

// DirectoryNoteCatalog reads the knowledge root created by T05. Only content
// following a mycode marker is exposed as a managed item.
type DirectoryNoteCatalog struct {
	root string
}

func NewDirectoryNoteCatalog(root string) (*DirectoryNoteCatalog, error) {
	root = strings.TrimSpace(root)
	if root == "" {
		return nil, fmt.Errorf("knowledge root is required")
	}
	return &DirectoryNoteCatalog{root: filepath.Clean(root)}, nil
}

func (c *DirectoryNoteCatalog) List(ctx context.Context, noteType knowledge.NoteType) ([]NoteSnapshot, error) {
	spec, err := knowledge.GetNoteSpec(noteType)
	if err != nil {
		return nil, err
	}
	directory := filepath.Join(c.root, spec.Directory)
	entries, err := os.ReadDir(directory)
	if os.IsNotExist(err) {
		return []NoteSnapshot{}, nil
	}
	if err != nil {
		return nil, fmt.Errorf("read note directory: %w", err)
	}

	notes := make([]NoteSnapshot, 0, len(entries))
	for _, entry := range entries {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if entry.IsDir() || filepath.Ext(entry.Name()) != ".md" {
			continue
		}
		if entry.Type()&os.ModeSymlink != 0 {
			return nil, fmt.Errorf("note %q must not be a symbolic link", entry.Name())
		}
		relativePath := filepath.ToSlash(filepath.Join(spec.Directory, entry.Name()))
		if err := knowledge.ValidateNoteRelativePath(noteType, relativePath); err != nil {
			return nil, fmt.Errorf("catalog note %q: %w", relativePath, err)
		}
		content, err := readPlannerNote(filepath.Join(directory, entry.Name()))
		if err != nil {
			return nil, fmt.Errorf("read note %q: %w", relativePath, err)
		}
		note, err := parseManagedNote(noteType, relativePath, content)
		if err != nil {
			return nil, fmt.Errorf("parse note %q: %w", relativePath, err)
		}
		notes = append(notes, note)
	}
	sort.Slice(notes, func(i, j int) bool { return notes[i].FilePath < notes[j].FilePath })
	return notes, nil
}

func readPlannerNote(filePath string) (string, error) {
	file, err := os.Open(filePath)
	if err != nil {
		return "", err
	}
	defer file.Close()
	reader := io.LimitReader(file, maxPlannerNoteBytes+1)
	content, err := io.ReadAll(reader)
	if err != nil {
		return "", err
	}
	if len(content) > maxPlannerNoteBytes {
		return "", fmt.Errorf("note exceeds %d bytes", maxPlannerNoteBytes)
	}
	return string(content), nil
}

func parseManagedNote(noteType knowledge.NoteType, relativePath, content string) (NoteSnapshot, error) {
	scanner := bufio.NewScanner(strings.NewReader(content))
	lines := make([]string, 0)
	for scanner.Scan() {
		lines = append(lines, strings.TrimSuffix(scanner.Text(), "\r"))
	}
	if err := scanner.Err(); err != nil {
		return NoteSnapshot{}, err
	}
	if len(lines) == 0 || !strings.HasPrefix(lines[0], "# ") || strings.TrimSpace(strings.TrimPrefix(lines[0], "# ")) == "" {
		return NoteSnapshot{}, fmt.Errorf("level-one title is required")
	}
	note := NoteSnapshot{FilePath: relativePath, Title: strings.TrimSpace(strings.TrimPrefix(lines[0], "# "))}

	headingSections, err := plannerHeadingSections(noteType)
	if err != nil {
		return NoteSnapshot{}, err
	}
	var section knowledge.MarkdownSection
	var subheading string
	for index := 1; index < len(lines); index++ {
		line := lines[index]
		if strings.HasPrefix(line, "## ") {
			section = headingSections[strings.TrimSpace(strings.TrimPrefix(line, "## "))]
			subheading = ""
			continue
		}
		if strings.HasPrefix(line, "### ") {
			subheading = strings.TrimSpace(strings.TrimPrefix(line, "### "))
			continue
		}
		itemID, status, marked := parseManagedMarker(line)
		if !marked || section == "" {
			continue
		}
		body := managedBody(lines, index+1, section == knowledge.SectionOverview)
		if itemID == knowledge.SummaryItemID && section == knowledge.SectionOverview {
			note.Summary = body
			continue
		}
		if body != "" {
			note.Items = append(note.Items, ManagedNoteItem{ID: itemID, Section: section, Subheading: subheading, Body: body, Status: status})
		}
	}
	if err := note.Validate(noteType); err != nil {
		return NoteSnapshot{}, err
	}
	return note, nil
}

func plannerHeadingSections(noteType knowledge.NoteType) (map[string]knowledge.MarkdownSection, error) {
	spec, err := knowledge.GetNoteSpec(noteType)
	if err != nil {
		return nil, err
	}
	result := make(map[string]knowledge.MarkdownSection, len(spec.Sections))
	for _, section := range spec.Sections {
		heading, err := knowledge.SectionHeading(noteType, section)
		if err != nil {
			return nil, err
		}
		result[heading] = section
	}
	return result, nil
}

func parseManagedMarker(line string) (string, string, bool) {
	line = strings.TrimSpace(line)
	if !strings.HasPrefix(line, "<!-- mycode:id=") || !strings.HasSuffix(line, " -->") {
		return "", "", false
	}
	attributes := strings.Fields(strings.TrimSuffix(strings.TrimPrefix(line, "<!-- mycode:"), " -->"))
	if len(attributes) == 0 || !strings.HasPrefix(attributes[0], "id=") {
		return "", "", false
	}
	itemID := strings.TrimPrefix(attributes[0], "id=")
	if err := validateManagedItemID(itemID); err != nil {
		return "", "", false
	}
	status := ""
	for _, attribute := range attributes[1:] {
		if strings.HasPrefix(attribute, "status=") {
			status = strings.TrimPrefix(attribute, "status=")
		}
	}
	return itemID, status, true
}

func managedBody(lines []string, start int, paragraph bool) string {
	if start >= len(lines) || strings.TrimSpace(lines[start]) == "" {
		return ""
	}
	result := []string{strings.TrimSpace(lines[start])}
	for index := start + 1; index < len(lines); index++ {
		line := lines[index]
		if strings.TrimSpace(line) == "" || strings.HasPrefix(line, "## ") || strings.HasPrefix(line, "### ") || strings.HasPrefix(strings.TrimSpace(line), "<!-- mycode:id=") {
			break
		}
		if !paragraph && !strings.HasPrefix(line, " ") && !strings.HasPrefix(line, "\t") {
			break
		}
		result = append(result, strings.TrimSpace(line))
	}
	return strings.Join(result, "\n")
}
