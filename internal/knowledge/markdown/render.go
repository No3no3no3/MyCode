package markdown

import (
	"fmt"
	"strings"
)

const (
	// SummaryItemID 是概述内容的稳定标识，后续更新时不需要依赖自然语言标题定位。
	SummaryItemID = "summary"
	// SummaryMarker 会写入概述章节，供 Markdown Writer 精确查找摘要位置。
	SummaryMarker = "<!-- mycode:id=" + SummaryItemID + " -->"
)

// RenderEmptyNote 按 NoteSpec 的固定章节顺序创建一份尚未填充内容的 Markdown 笔记。
func RenderEmptyNote(noteType NoteType, title string) (string, error) {
	// 标题会直接写入一级标题，所以先去除首尾空白并禁止换行注入额外 Markdown。
	title = strings.TrimSpace(title)
	if title == "" {
		return "", fmt.Errorf("note title is required")
	}
	if strings.ContainsAny(title, "\r\n") {
		return "", fmt.Errorf("note title must be a single line")
	}
	// 目录和章节顺序都来自统一规范，渲染函数不自行判断不同笔记类型。
	spec, err := GetNoteSpec(noteType)
	if err != nil {
		return "", err
	}

	// 所有模板都从 NoteSpec 渲染，避免章节定义和实际文件结构各自维护一份。
	var note strings.Builder
	// 每份笔记先写唯一的一级标题。
	note.WriteString("# ")
	note.WriteString(title)
	note.WriteString("\n\n")
	// 按规范顺序写二级标题，保持 Writer 后续定位章节时结构稳定。
	for index, section := range spec.Sections {
		heading, err := SectionHeading(noteType, section)
		if err != nil {
			return "", err
		}
		note.WriteString("## ")
		note.WriteString(heading)
		note.WriteByte('\n')
		// 概述内容有固定标记，后续可以精确替换摘要而不用解析自然语言标题。
		if section == SectionOverview {
			note.WriteByte('\n')
			note.WriteString(SummaryMarker)
			note.WriteByte('\n')
		}
		// 章节之间保留一个空行，最后一节只保留标准结尾换行。
		if index < len(spec.Sections)-1 {
			note.WriteByte('\n')
		}
	}
	return note.String(), nil
}
