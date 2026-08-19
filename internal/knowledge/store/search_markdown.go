package store

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"unicode/utf8"

	knowledge "mycode/internal/knowledge/markdown"
)

type searchRecord struct {
	kind          knowledge.NoteType
	documentTitle string
	h2            string
	h3            string
	body          string
}

func (r searchRecord) heading() string {
	if r.h3 == "" {
		return r.h2
	}
	return r.h2 + " " + r.h3
}

type searchHeading struct {
	level int
	title string
	line  int
}

func parseSearchRecords(noteType knowledge.NoteType, content string) ([]searchRecord, error) {
	lines := strings.Split(strings.ReplaceAll(content, "\r\n", "\n"), "\n")
	headings := scanSearchHeadings(lines)
	if len(headings) == 0 || headings[0].level != 1 {
		return nil, fmt.Errorf("exactly one leading H1 title is required")
	}
	for _, heading := range headings[1:] {
		if heading.level == 1 {
			return nil, fmt.Errorf("multiple H1 headings are not allowed")
		}
	}

	documentTitle := headings[0].title
	records := make([]searchRecord, 0)
	currentH2 := ""
	seen := make(map[string]struct{})
	for index, heading := range headings {
		switch heading.level {
		case 2:
			currentH2 = heading.title
			if noteType != knowledge.NoteProject {
				continue
			}
			end := sectionEnd(lines, headings, index, 2)
			for next := index + 1; next < len(headings) && headings[next].line < end; next++ {
				if headings[next].level == 3 {
					end = headings[next].line
					break
				}
			}
			body := strings.TrimSpace(strings.Join(lines[heading.line+1:end], "\n"))
			if body != "" {
				records = append(records, searchRecord{kind: noteType, documentTitle: documentTitle, h2: currentH2, body: body})
			}
		case 3:
			if currentH2 == "" {
				return nil, fmt.Errorf("H3 %q must be nested below an H2", heading.title)
			}
			identity := currentH2 + "\x00" + heading.title
			if _, duplicate := seen[identity]; duplicate {
				return nil, fmt.Errorf("duplicate H3 unit %q below H2 %q", heading.title, currentH2)
			}
			seen[identity] = struct{}{}
			end := sectionEnd(lines, headings, index, 3)
			body := strings.TrimSpace(strings.Join(lines[heading.line+1:end], "\n"))
			records = append(records, searchRecord{kind: noteType, documentTitle: documentTitle, h2: currentH2, h3: heading.title, body: body})
		}
	}
	return records, nil
}

func sectionEnd(lines []string, headings []searchHeading, index, maximumLevel int) int {
	for next := index + 1; next < len(headings); next++ {
		if headings[next].level <= maximumLevel {
			return headings[next].line
		}
	}
	return len(lines)
}

func scanSearchHeadings(lines []string) []searchHeading {
	result := make([]searchHeading, 0)
	inFence := false
	fenceCharacter := byte(0)
	fenceLength := 0
	for lineIndex, line := range lines {
		leadingSpaces := 0
		for leadingSpaces < len(line) && line[leadingSpaces] == ' ' {
			leadingSpaces++
		}
		if leadingSpaces > 3 || (leadingSpaces < len(line) && line[leadingSpaces] == '\t') {
			continue
		}
		trimmed := line[leadingSpaces:]
		if marker, length, ok := searchMarkdownFence(trimmed); ok {
			if !inFence {
				inFence, fenceCharacter, fenceLength = true, marker, length
			} else if marker == fenceCharacter && length >= fenceLength {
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
			result = append(result, searchHeading{level: level, title: title, line: lineIndex})
		}
	}
	return result
}

func searchMarkdownFence(line string) (byte, int, bool) {
	if len(line) < 3 || (line[0] != '`' && line[0] != '~') {
		return 0, 0, false
	}
	length := 0
	for length < len(line) && line[length] == line[0] {
		length++
	}
	return line[0], length, length >= 3
}

func buildMatchQuery(terms []string, requireAll bool) string {
	if len(terms) == 0 {
		return ""
	}
	quoted := make([]string, 0, len(terms))
	for _, term := range terms {
		quoted = append(quoted, `"`+term+`"`)
	}
	separator := " OR "
	if requireAll {
		separator = " AND "
	}
	return strings.Join(quoted, separator)
}

func readMarkdownSection(root, filePath, h2, h3 string) (string, error) {
	contents, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(filePath)))
	if err != nil {
		return "", err
	}
	noteType, err := knowledge.ParseNoteRelativePath(filePath)
	if err != nil {
		return "", err
	}
	records, err := parseSearchRecords(noteType, string(contents))
	if err != nil {
		return "", err
	}
	for _, record := range records {
		if record.h2 == h2 && record.h3 == h3 {
			return record.body, nil
		}
	}
	return "", fmt.Errorf("Markdown section H2=%q H3=%q no longer exists", h2, h3)
}

func makeSnippet(body string) string {
	compact := strings.Join(strings.Fields(body), " ")
	if utf8.RuneCountInString(compact) <= 220 {
		return compact
	}
	runes := []rune(compact)
	return string(runes[:220]) + "…"
}
