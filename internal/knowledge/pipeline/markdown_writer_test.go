package pipeline

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	knowledgeStore "mycode/internal/knowledge/store"
)

func TestMarkdownWriterReplacesOnlyTargetH3AndMergesSameFileChanges(t *testing.T) {
	root := t.TempDir()
	topicPath := filepath.Join(root, "topics", "mysql.md")
	if err := os.MkdirAll(filepath.Dir(topicPath), 0o755); err != nil {
		t.Fatal(err)
	}
	original := "# MySQL\n\n前言保留。\n\n## 索引\n\n分类说明保留。\n\n### 联合索引\n\n旧正文。\n\n### 覆盖索引\n\n覆盖索引不变。\n\n## 事务\n\n### 隔离级别\n\n事务正文不变。\n"
	if err := os.WriteFile(topicPath, []byte(original), 0o644); err != nil {
		t.Fatal(err)
	}
	writer, err := knowledgeStore.NewMarkdownWriter(root)
	if err != nil {
		t.Fatal(err)
	}
	sets := []MarkdownChangeSet{
		{FilePath: "topics/mysql.md", Changes: []MarkdownChange{{Kind: ChangeTopicUnit, DocumentTitle: "MySQL", Category: "索引", UnitTitle: "联合索引", BodyMarkdown: "新正文。\n\n#### 边界\n\n边界说明。"}}},
		{FilePath: "topics/mysql.md", Changes: []MarkdownChange{{Kind: ChangeTopicUnit, DocumentTitle: "MySQL", Category: "索引", UnitTitle: "索引下推", BodyMarkdown: "索引下推正文。"}}},
	}
	if err := writer.Apply(sets); err != nil {
		t.Fatal(err)
	}
	contents, err := os.ReadFile(topicPath)
	if err != nil {
		t.Fatal(err)
	}
	got := string(contents)
	for _, retained := range []string{"前言保留。", "分类说明保留。", "覆盖索引不变。", "事务正文不变。"} {
		if !strings.Contains(got, retained) {
			t.Fatalf("unrelated content %q was lost:\n%s", retained, got)
		}
	}
	for _, changed := range []string{"新正文。", "#### 边界", "### 索引下推", "索引下推正文。"} {
		if !strings.Contains(got, changed) {
			t.Fatalf("target content %q missing:\n%s", changed, got)
		}
	}
	if strings.Contains(got, "旧正文。") {
		t.Fatalf("old target body remains:\n%s", got)
	}
	catalog, err := knowledgeStore.ScanKnowledgeCatalog(root)
	if err != nil {
		t.Fatal(err)
	}
	if len(catalog.Topics[0].Categories[0].Units) != 3 {
		t.Fatalf("catalog did not rebuild from written Markdown: %#v", catalog)
	}
}

func TestMarkdownWriterCreatesTopicAndRerunReplacesWithoutDuplicateH3(t *testing.T) {
	root := t.TempDir()
	writer, _ := knowledgeStore.NewMarkdownWriter(root)
	set := MarkdownChangeSet{FilePath: "topics/redis.md", Changes: []MarkdownChange{{Kind: ChangeTopicUnit, DocumentTitle: "Redis", Category: "一致性", UnitTitle: "缓存一致性", BodyMarkdown: "第一版。"}}}
	if err := writer.Apply([]MarkdownChangeSet{set}); err != nil {
		t.Fatal(err)
	}
	set.Changes[0].BodyMarkdown = "第二版。"
	if err := writer.Apply([]MarkdownChangeSet{set}); err != nil {
		t.Fatal(err)
	}
	contents, err := os.ReadFile(filepath.Join(root, "topics", "redis.md"))
	if err != nil {
		t.Fatal(err)
	}
	got := string(contents)
	if strings.Count(got, "### 缓存一致性") != 1 || strings.Contains(got, "第一版。") || !strings.Contains(got, "第二版。") {
		t.Fatalf("replace was not structurally idempotent:\n%s", got)
	}
}

func TestMarkdownWriterRendersCompleteProjectState(t *testing.T) {
	root := t.TempDir()
	writer, _ := knowledgeStore.NewMarkdownWriter(root)
	state := ProjectState{
		Overview:  "正在实现知识沉淀管线。",
		Knowledge: []ProjectKnowledge{{UnitTitle: "语料选择", BodyMarkdown: "条目绑定完整 Turn。"}},
		Decisions: []Decision{{Content: "采用 TurnRefs", Status: DecisionActive}},
		Tasks:     []Task{{Content: "接入主入口", Status: TaskTodo}},
		Progress:  []ProjectProgress{{Content: "Structurer V2 已完成"}}, Questions: []string{"真实会话效果待验证"}, UsedItemIDs: []string{},
	}
	set, err := BuildProjectChangeSet(Destination{Type: DestinationProject, Name: "个人知识库"}, nil, state)
	if err != nil {
		t.Fatal(err)
	}
	if err := writer.Apply([]MarkdownChangeSet{set}); err != nil {
		t.Fatal(err)
	}
	contents, err := os.ReadFile(filepath.Join(root, "projects", "个人知识库.md"))
	if err != nil {
		t.Fatal(err)
	}
	got := string(contents)
	for _, expected := range []string{"## 项目概述", "### 语料选择", "- [active] 采用 TurnRefs", "- [todo] 接入主入口", "Structurer V2 已完成"} {
		if !strings.Contains(got, expected) {
			t.Fatalf("project output missing %q:\n%s", expected, got)
		}
	}
	if _, err := knowledgeStore.ScanKnowledgeCatalog(root); err != nil {
		t.Fatalf("written project cannot be rescanned: %v", err)
	}
}

func TestBuildProjectChangeSetUsesResolvedExistingProjectPath(t *testing.T) {
	state := ProjectState{
		Overview: "当前状态。", Knowledge: []ProjectKnowledge{}, Decisions: []Decision{}, Tasks: []Task{},
		Progress: []ProjectProgress{}, Questions: []string{}, UsedItemIDs: []string{},
	}
	existing := &ExistingProjectRef{ID: "catalog-project-1", FilePath: "projects/stable-file.md", ProjectTitle: "个人知识库"}
	set, err := BuildProjectChangeSet(Destination{Type: DestinationProject, Name: "个人知识库"}, existing, state)
	if err != nil {
		t.Fatal(err)
	}
	if set.FilePath != existing.FilePath || set.Changes[0].DocumentTitle != existing.ProjectTitle {
		t.Fatalf("project change target = %#v, want resolved existing identity %#v", set, existing)
	}
}

func TestMarkdownWriterLeavesOriginalOnInvalidChangeSet(t *testing.T) {
	root := t.TempDir()
	topicPath := filepath.Join(root, "topics", "mysql.md")
	if err := os.MkdirAll(filepath.Dir(topicPath), 0o755); err != nil {
		t.Fatal(err)
	}
	original := "# MySQL\n\n## 索引\n\n### 联合索引\n\n原文。\n"
	if err := os.WriteFile(topicPath, []byte(original), 0o644); err != nil {
		t.Fatal(err)
	}
	writer, _ := knowledgeStore.NewMarkdownWriter(root)
	set := MarkdownChangeSet{FilePath: "topics/mysql.md", Changes: []MarkdownChange{{Kind: ChangeTopicUnit, DocumentTitle: "MySQL", Category: "索引", UnitTitle: "联合索引", BodyMarkdown: "## 越界"}}}
	if err := writer.Apply([]MarkdownChangeSet{set}); err == nil {
		t.Fatal("expected invalid body error")
	}
	contents, err := os.ReadFile(topicPath)
	if err != nil {
		t.Fatal(err)
	}
	if string(contents) != original {
		t.Fatalf("original changed after failed write:\n%s", contents)
	}
}

func TestMarkdownWriterRendersInboxWithoutComposer(t *testing.T) {
	root := t.TempDir()
	writer, _ := knowledgeStore.NewMarkdownWriter(root)
	fragment := testUnitFragment("fragment-inbox", "临时整理", "目标不明确", "一条待归类知识", "message-inbox")
	fragment.Destination.Type = DestinationInbox
	group := UnitGroup{Destination: fragment.Destination, UnitTitle: fragment.UnitTitle, Fragments: []UnitFragment{fragment}}
	set, err := BuildInboxChangeSet(group)
	if err != nil {
		t.Fatal(err)
	}
	if err := writer.Apply([]MarkdownChangeSet{set}); err != nil {
		t.Fatal(err)
	}
	contents, err := os.ReadFile(filepath.Join(root, "inbox", "临时整理.md"))
	if err != nil {
		t.Fatal(err)
	}
	got := string(contents)
	for _, expected := range []string{"## 待整理", "### 目标不明确", "#### 知识", "一条待归类知识"} {
		if !strings.Contains(got, expected) {
			t.Fatalf("inbox missing %q:\n%s", expected, got)
		}
	}
}
