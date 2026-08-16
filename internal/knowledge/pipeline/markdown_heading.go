package pipeline

import "strings"

type markdownHeading struct {
	level int
	title string
	line  int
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
