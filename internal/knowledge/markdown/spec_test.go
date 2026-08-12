package markdown

import (
	"reflect"
	"testing"
)

func TestGetNoteSpecUsesDynamicTopicAndInboxHierarchy(t *testing.T) {
	tests := []struct {
		noteType  NoteType
		directory string
		sections  []MarkdownSection
	}{
		{NoteProject, "projects", []MarkdownSection{SectionOverview, SectionKnowledge, SectionDecisions, SectionProgress, SectionTasks, SectionQuestions}},
		{NoteTopic, "topics", []MarkdownSection{}},
		{NoteInbox, "inbox", []MarkdownSection{}},
	}
	for _, tc := range tests {
		spec, err := GetNoteSpec(tc.noteType)
		if err != nil {
			t.Fatal(err)
		}
		if spec.Directory != tc.directory || !reflect.DeepEqual(spec.Sections, tc.sections) {
			t.Fatalf("unexpected spec for %s: %#v", tc.noteType, spec)
		}
	}
	if _, err := GetNoteSpec("archive"); err == nil {
		t.Fatal("expected unsupported note type")
	}
}

func TestOnlyProjectHasFixedSectionHeadings(t *testing.T) {
	headings := map[MarkdownSection]string{SectionOverview: "项目概述", SectionKnowledge: "核心知识", SectionDecisions: "已确定方案", SectionProgress: "当前进度", SectionTasks: "下一步", SectionQuestions: "待解决问题"}
	for section, want := range headings {
		got, err := SectionHeading(NoteProject, section)
		if err != nil || got != want {
			t.Fatalf("section %q: heading=%q err=%v", section, got, err)
		}
	}
	if err := ValidateSection(NoteTopic, SectionKnowledge); err == nil {
		t.Fatal("topic categories are dynamic")
	}
	if err := ValidateSection(NoteInbox, SectionQuestions); err == nil {
		t.Fatal("inbox sections are dynamic")
	}
}

func TestRenderEmptyNoteUsesOnlyApplicableFixedStructure(t *testing.T) {
	project := "# 个人 AI 对话知识助手\n\n## 项目概述\n\n## 核心知识\n\n## 已确定方案\n\n## 当前进度\n\n## 下一步\n\n## 待解决问题\n"
	for _, tc := range []struct {
		noteType    NoteType
		title, want string
	}{{NoteProject, "个人 AI 对话知识助手", project}, {NoteTopic, "AI Agent", "# AI Agent\n\n"}, {NoteInbox, "对话整理结果", "# 对话整理结果\n\n"}} {
		got, err := RenderEmptyNote(tc.noteType, tc.title)
		if err != nil {
			t.Fatal(err)
		}
		if got != tc.want {
			t.Fatalf("unexpected template for %s:\n%s", tc.noteType, got)
		}
	}
	if _, err := RenderEmptyNote(NoteTopic, " "); err == nil {
		t.Fatal("expected blank title")
	}
	if _, err := RenderEmptyNote(NoteTopic, "bad\ntitle"); err == nil {
		t.Fatal("expected multiline title")
	}
}

func TestGetNoteSpecDoesNotExposeMutableDefinition(t *testing.T) {
	spec, err := GetNoteSpec(NoteProject)
	if err != nil {
		t.Fatal(err)
	}
	spec.Sections[0] = SectionTasks
	again, err := GetNoteSpec(NoteProject)
	if err != nil {
		t.Fatal(err)
	}
	if again.Sections[0] != SectionOverview {
		t.Fatal("caller mutation changed definition")
	}
}
