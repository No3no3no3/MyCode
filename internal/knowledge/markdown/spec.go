// Package markdown 定义 V1 Markdown 知识库的目录、章节和文件路径规范。
package markdown

import "fmt"

// KnowledgeDirectory 是所有 Topic、Project 和 Inbox 笔记共同的根目录名。
const KnowledgeDirectory = "knowledge"

// NoteType 表示一份笔记在知识库中的归属类型。
type NoteType string

const (
	NoteTopic   NoteType = "topic"
	NoteProject NoteType = "project"
	NoteInbox   NoteType = "inbox"
)

// Validate 检查 NoteType 是否存在对应的笔记规范。
func (t NoteType) Validate() error {
	// 能在统一定义表中找到，才表示该类型拥有明确目录和章节规范。
	if _, ok := noteDefinitions[t]; !ok {
		return fmt.Errorf("unsupported note type %q", t)
	}
	return nil
}

// MarkdownSection 是稳定的内部章节标识；展示标题由不同 NoteType 的规范决定。
type MarkdownSection string

const (
	SectionOverview  MarkdownSection = "overview"
	SectionKnowledge MarkdownSection = "knowledge"
	SectionDecisions MarkdownSection = "decisions"
	SectionProgress  MarkdownSection = "progress"
	SectionTasks     MarkdownSection = "tasks"
	SectionQuestions MarkdownSection = "questions"
)

// Validate 检查章节标识是否属于 V1 支持的集合。
func (s MarkdownSection) Validate() error {
	// 这里只验证全局已知章节；是否允许出现在某种笔记中由 ValidateSection 判断。
	switch s {
	case SectionOverview,
		SectionKnowledge,
		SectionDecisions,
		SectionProgress,
		SectionTasks,
		SectionQuestions:
		return nil
	default:
		return fmt.Errorf("unsupported Markdown section %q", s)
	}
}

// NoteSpec 描述一种笔记使用的目录和有序章节列表。
type NoteSpec struct {
	Type      NoteType          // 笔记归属类型。
	Directory string            // knowledge 下的一级目录。
	Sections  []MarkdownSection // 渲染时必须遵循的章节顺序。
}

// sectionDefinition 同时保存稳定的内部 ID 和展示给用户的中文标题。
type sectionDefinition struct {
	id      MarkdownSection
	heading string
}

// noteDefinition 是包内完整规范；对外通过 NoteSpec 暴露必要字段。
type noteDefinition struct {
	directory string
	sections  []sectionDefinition
}

// noteDefinitions 是笔记结构的唯一来源，渲染、路径解析和章节校验都依赖这里。
var noteDefinitions = map[NoteType]noteDefinition{
	NoteTopic: {
		directory: "topics",
		sections: []sectionDefinition{
			{id: SectionOverview, heading: "概述"},
			{id: SectionKnowledge, heading: "核心知识"},
			{id: SectionQuestions, heading: "待解决问题"},
		},
	},
	NoteProject: {
		directory: "projects",
		sections: []sectionDefinition{
			{id: SectionOverview, heading: "项目概述"},
			{id: SectionKnowledge, heading: "核心知识"},
			{id: SectionDecisions, heading: "已确定方案"},
			{id: SectionProgress, heading: "当前进度"},
			{id: SectionTasks, heading: "下一步"},
			{id: SectionQuestions, heading: "待解决问题"},
		},
	},
	NoteInbox: {
		directory: "inbox",
		sections: []sectionDefinition{
			{id: SectionOverview, heading: "摘要"},
			{id: SectionKnowledge, heading: "核心知识"},
			{id: SectionDecisions, heading: "决策"},
			{id: SectionTasks, heading: "任务"},
			{id: SectionProgress, heading: "进度"},
			{id: SectionQuestions, heading: "待解决问题"},
		},
	},
}

// GetNoteSpec 返回指定笔记类型的公开规范，并复制章节切片以防调用方修改全局定义。
func GetNoteSpec(noteType NoteType) (NoteSpec, error) {
	// 先查统一定义表，未知类型不会得到不完整的默认规范。
	definition, ok := noteDefinitions[noteType]
	if !ok {
		return NoteSpec{}, fmt.Errorf("unsupported note type %q", noteType)
	}

	// 返回新切片而不是内部切片，避免调用方修改 noteDefinitions 的全局状态。
	sections := make([]MarkdownSection, len(definition.sections))
	for index, section := range definition.sections {
		sections[index] = section.id
	}
	return NoteSpec{
		Type:      noteType,
		Directory: definition.directory,
		Sections:  sections,
	}, nil
}

// SectionHeading 返回某类笔记中指定章节的中文 Markdown 标题。
func SectionHeading(noteType NoteType, section MarkdownSection) (string, error) {
	// 同一个章节 ID 在不同笔记类型中可以有不同标题，例如 overview 对应“概述”或“项目概述”。
	definition, ok := noteDefinitions[noteType]
	if !ok {
		return "", fmt.Errorf("unsupported note type %q", noteType)
	}
	if err := section.Validate(); err != nil {
		return "", err
	}
	// 只在该类型自己的章节列表中查找，因此这里也完成了章节准入检查。
	for _, candidate := range definition.sections {
		if candidate.id == section {
			return candidate.heading, nil
		}
	}
	return "", fmt.Errorf("section %q is not allowed for note type %q", section, noteType)
}

// ValidateSection 检查一个章节是否允许出现在指定类型的笔记中。
func ValidateSection(noteType NoteType, section MarkdownSection) error {
	_, err := SectionHeading(noteType, section)
	return err
}

// noteTypeForDirectory 把 knowledge 下的一级目录名反向解析为笔记类型。
func noteTypeForDirectory(directory string) (NoteType, error) {
	// 反向遍历统一定义表，避免再维护一份目录到类型的映射。
	for noteType, definition := range noteDefinitions {
		if definition.directory == directory {
			return noteType, nil
		}
	}
	return "", fmt.Errorf("unsupported note directory %q", directory)
}
