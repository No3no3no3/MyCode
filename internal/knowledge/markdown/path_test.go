package markdown

import (
	"path/filepath"
	"strings"
	"testing"
)

// TestNormalizeNoteName 验证中英文名称规范化，以及非法路径和保留文件名会被拒绝。
func TestNormalizeNoteName(t *testing.T) {
	tests := []struct {
		name string
		in   string
		want string
	}{
		{name: "Chinese", in: "个人 AI 对话知识助手", want: "个人-ai-对话知识助手"},
		{name: "trim and collapse spaces", in: "  AI   Agent  ", want: "ai-agent"},
		{name: "path and special characters", in: `个人/AI:*?\"<>|助手`, want: "个人-ai-助手"},
		{name: "stable safe symbols", in: "C++ and C#", want: "c++-and-c#"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got, err := NormalizeNoteName(tc.in)
			if err != nil {
				t.Fatal(err)
			}
			if got != tc.want {
				t.Fatalf("got %q, want %q", got, tc.want)
			}
		})
	}

	for _, name := range []string{"", "  ", "../", "...", `\\//:*?\"<>|`, "CON", "C:\\secret"} {
		if _, err := NormalizeNoteName(name); err == nil {
			t.Fatalf("expected %q to fail", name)
		}
	}
	if _, err := NormalizeNoteName(string([]byte{0xff})); err == nil {
		t.Fatal("expected invalid UTF-8 to fail")
	}
}

// TestBuildNoteRelativePath 验证三种笔记的相对路径生成结果稳定且类型受限。
func TestBuildNoteRelativePath(t *testing.T) {
	tests := []struct {
		noteType NoteType
		name     string
		want     string
	}{
		{noteType: NoteTopic, name: " Redis ", want: "topics/redis.md"},
		{noteType: NoteProject, name: "个人 AI 对话知识助手", want: "projects/个人-ai-对话知识助手.md"},
		{noteType: NoteInbox, name: "2026-08-02 codex abc123", want: "inbox/2026-08-02-codex-abc123.md"},
	}
	for _, tc := range tests {
		got, err := BuildNoteRelativePath(tc.noteType, tc.name)
		if err != nil {
			t.Fatal(err)
		}
		if got != tc.want {
			t.Fatalf("got %q, want %q", got, tc.want)
		}
	}

	first, err := BuildNoteRelativePath(NoteProject, "Personal AI Assistant")
	if err != nil {
		t.Fatal(err)
	}
	second, err := BuildNoteRelativePath(NoteProject, "Personal AI Assistant")
	if err != nil {
		t.Fatal(err)
	}
	if first != second {
		t.Fatalf("same input produced %q and %q", first, second)
	}
	equivalent, err := BuildNoteRelativePath(NoteProject, "  personal   ai ASSISTANT ")
	if err != nil {
		t.Fatal(err)
	}
	if equivalent != first {
		t.Fatalf("equivalent names produced %q and %q", first, equivalent)
	}

	if _, err := BuildNoteRelativePath("archive", "Example"); err == nil {
		t.Fatal("expected unsupported note type to fail")
	}
	if _, err := BuildNoteRelativePath(NoteTopic, "../outside"); err == nil {
		t.Fatal("expected traversal-like name to fail")
	}
}

// TestBuildAndValidateNotePath 验证完整路径生成和 knowledge 根目录边界检查。
func TestBuildAndValidateNotePath(t *testing.T) {
	root := filepath.Join("vault", KnowledgeDirectory)
	got, err := BuildNotePath(root, NoteProject, "个人 AI 对话知识助手")
	if err != nil {
		t.Fatal(err)
	}
	want := filepath.Join(root, "projects", "个人-ai-对话知识助手.md")
	if got != want {
		t.Fatalf("got %q, want %q", got, want)
	}
	if err := ValidateNotePath(root, NoteProject, got); err != nil {
		t.Fatalf("generated path failed validation: %v", err)
	}

	invalid := []struct {
		name     string
		noteType NoteType
		path     string
	}{
		{name: "outside root", noteType: NoteProject, path: filepath.Join("vault", "outside.md")},
		{name: "similar root prefix", noteType: NoteProject, path: filepath.Join("vault", KnowledgeDirectory+"-other", "projects", "example.md")},
		{name: "traversal", noteType: NoteProject, path: filepath.Join(root, "projects", "..", "outside.md")},
		{name: "wrong directory", noteType: NoteTopic, path: filepath.Join(root, "projects", "example.md")},
		{name: "nested file", noteType: NoteProject, path: filepath.Join(root, "projects", "nested", "example.md")},
		{name: "wrong extension", noteType: NoteProject, path: filepath.Join(root, "projects", "example.txt")},
		{name: "noncanonical name", noteType: NoteProject, path: filepath.Join(root, "projects", "AI Agent.md")},
	}
	for _, tc := range invalid {
		t.Run(tc.name, func(t *testing.T) {
			if err := ValidateNotePath(root, tc.noteType, tc.path); err == nil {
				t.Fatalf("expected %q to fail", tc.path)
			}
		})
	}

	if _, err := BuildNotePath(" ", NoteProject, "Example"); err == nil {
		t.Fatal("expected blank knowledge root to fail")
	}
}

// TestParseNoteRelativePath 验证合法路径的类型解析和非法目录结构拒绝逻辑。
func TestParseNoteRelativePath(t *testing.T) {
	valid := map[string]NoteType{
		"topics/agent.md":            NoteTopic,
		"projects/个人-ai-助手.md":       NoteProject,
		"inbox/2026-08-02-abc123.md": NoteInbox,
	}
	for filePath, want := range valid {
		got, err := ParseNoteRelativePath(filePath)
		if err != nil {
			t.Fatalf("valid path %q failed: %v", filePath, err)
		}
		if got != want {
			t.Fatalf("path %q: got %q, want %q", filePath, got, want)
		}
	}

	invalid := []string{
		"../topics/agent.md",
		"knowledge/topics/agent.md",
		"topics/../projects/agent.md",
		"topics/nested/agent.md",
		"/topics/agent.md",
		`topics\\agent.md`,
		"topics/AI Agent.md",
		"topics/agent.txt",
		"archive/agent.md",
	}
	for _, filePath := range invalid {
		if _, err := ParseNoteRelativePath(filePath); err == nil {
			t.Fatalf("expected path %q to fail", filePath)
		}
	}
}

// TestTraversalInputCannotEscapeRoot 验证不同平台风格的路径穿越输入都不能逃逸根目录。
func TestTraversalInputCannotEscapeRoot(t *testing.T) {
	root := filepath.Join("vault", KnowledgeDirectory)
	for _, name := range []string{"../outside", `..\\outside`, "nested/../../outside", "/outside", `C:\\outside`} {
		if got, err := BuildNotePath(root, NoteProject, name); err == nil {
			relative, relErr := filepath.Rel(root, got)
			if relErr != nil {
				t.Fatal(relErr)
			}
			if relative == ".." || strings.HasPrefix(relative, ".."+string(filepath.Separator)) {
				t.Fatalf("generated path escaped root: %q", got)
			}
			t.Fatalf("expected traversal-like name %q to be rejected, got %q", name, got)
		}
	}
}
