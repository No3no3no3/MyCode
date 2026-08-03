package markdown

import (
	"reflect"
	"strings"
	"testing"
)

// TestGetNoteSpecReturnsFixedSectionOrder 验证三种笔记的目录和章节顺序符合 V1 规范。
func TestGetNoteSpecReturnsFixedSectionOrder(t *testing.T) {
	tests := []struct {
		name      string
		noteType  NoteType
		directory string
		sections  []MarkdownSection
	}{
		{
			name:      "project",
			noteType:  NoteProject,
			directory: "projects",
			sections: []MarkdownSection{
				SectionOverview,
				SectionKnowledge,
				SectionDecisions,
				SectionProgress,
				SectionTasks,
				SectionQuestions,
			},
		},
		{
			name:      "topic",
			noteType:  NoteTopic,
			directory: "topics",
			sections: []MarkdownSection{
				SectionOverview,
				SectionKnowledge,
				SectionQuestions,
			},
		},
		{
			name:      "inbox",
			noteType:  NoteInbox,
			directory: "inbox",
			sections: []MarkdownSection{
				SectionOverview,
				SectionKnowledge,
				SectionDecisions,
				SectionTasks,
				SectionProgress,
				SectionQuestions,
			},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			spec, err := GetNoteSpec(tc.noteType)
			if err != nil {
				t.Fatal(err)
			}
			if spec.Type != tc.noteType || spec.Directory != tc.directory {
				t.Fatalf("unexpected spec: %#v", spec)
			}
			if !reflect.DeepEqual(spec.Sections, tc.sections) {
				t.Fatalf("unexpected section order: %v", spec.Sections)
			}
		})
	}

	if _, err := GetNoteSpec("archive"); err == nil {
		t.Fatal("expected unsupported note type to fail")
	}
}

// TestSectionValidationAndHeadings 验证章节准入规则和不同笔记类型的中文标题映射。
func TestSectionValidationAndHeadings(t *testing.T) {
	projectHeadings := map[MarkdownSection]string{
		SectionOverview:  "项目概述",
		SectionKnowledge: "核心知识",
		SectionDecisions: "已确定方案",
		SectionProgress:  "当前进度",
		SectionTasks:     "下一步",
		SectionQuestions: "待解决问题",
	}
	for section, want := range projectHeadings {
		if err := ValidateSection(NoteProject, section); err != nil {
			t.Fatalf("project section %q failed validation: %v", section, err)
		}
		got, err := SectionHeading(NoteProject, section)
		if err != nil {
			t.Fatal(err)
		}
		if got != want {
			t.Fatalf("section %q: got heading %q, want %q", section, got, want)
		}
	}

	for _, section := range []MarkdownSection{SectionDecisions, SectionProgress, SectionTasks} {
		if err := ValidateSection(NoteTopic, section); err == nil {
			t.Fatalf("expected topic section %q to fail", section)
		}
	}
	if err := ValidateSection(NoteTopic, "references"); err == nil {
		t.Fatal("expected unknown section to fail")
	}
	if err := ValidateSection("archive", SectionKnowledge); err == nil {
		t.Fatal("expected unknown note type to fail")
	}

	wantOverview := map[NoteType]string{
		NoteTopic:   "概述",
		NoteProject: "项目概述",
		NoteInbox:   "摘要",
	}
	for noteType, want := range wantOverview {
		got, err := SectionHeading(noteType, SectionOverview)
		if err != nil {
			t.Fatal(err)
		}
		if got != want {
			t.Fatalf("note type %q: got overview heading %q, want %q", noteType, got, want)
		}
	}
}

// TestRenderEmptyNoteUsesSpecOrder 验证空白笔记模板按规范渲染并只包含一个摘要标记。
func TestRenderEmptyNoteUsesSpecOrder(t *testing.T) {
	tests := []struct {
		noteType NoteType
		title    string
		want     string
	}{
		{
			noteType: NoteProject,
			title:    "个人 AI 对话知识助手",
			want: "# 个人 AI 对话知识助手\n\n" +
				"## 项目概述\n\n" + SummaryMarker + "\n\n" +
				"## 核心知识\n\n" +
				"## 已确定方案\n\n" +
				"## 当前进度\n\n" +
				"## 下一步\n\n" +
				"## 待解决问题\n",
		},
		{
			noteType: NoteTopic,
			title:    "AI Agent",
			want: "# AI Agent\n\n" +
				"## 概述\n\n" + SummaryMarker + "\n\n" +
				"## 核心知识\n\n" +
				"## 待解决问题\n",
		},
		{
			noteType: NoteInbox,
			title:    "对话整理结果",
			want: "# 对话整理结果\n\n" +
				"## 摘要\n\n" + SummaryMarker + "\n\n" +
				"## 核心知识\n\n" +
				"## 决策\n\n" +
				"## 任务\n\n" +
				"## 进度\n\n" +
				"## 待解决问题\n",
		},
	}

	for _, tc := range tests {
		t.Run(string(tc.noteType), func(t *testing.T) {
			got, err := RenderEmptyNote(tc.noteType, tc.title)
			if err != nil {
				t.Fatal(err)
			}
			if got != tc.want {
				t.Fatalf("unexpected template:\n%s", got)
			}
			if strings.Count(got, SummaryMarker) != 1 {
				t.Fatalf("summary marker should appear once: %q", got)
			}
		})
	}

	if _, err := RenderEmptyNote(NoteTopic, " "); err == nil {
		t.Fatal("expected blank title to fail")
	}
	if _, err := RenderEmptyNote(NoteTopic, "bad\ntitle"); err == nil {
		t.Fatal("expected multi-line title to fail")
	}
	if _, err := RenderEmptyNote("archive", "Example"); err == nil {
		t.Fatal("expected unsupported note type to fail")
	}
}

// TestGetNoteSpecDoesNotExposeMutableDefinition 验证调用方不能通过返回值修改全局笔记规范。
func TestGetNoteSpecDoesNotExposeMutableDefinition(t *testing.T) {
	spec, err := GetNoteSpec(NoteTopic)
	if err != nil {
		t.Fatal(err)
	}
	spec.Sections[0] = SectionTasks

	again, err := GetNoteSpec(NoteTopic)
	if err != nil {
		t.Fatal(err)
	}
	if again.Sections[0] != SectionOverview {
		t.Fatal("caller mutation changed the package definition")
	}
}
