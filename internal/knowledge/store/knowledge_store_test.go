package store

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	knowledge "mycode/internal/knowledge/markdown"
)

func TestMarkdownKnowledgeStoreApplySearchAndRead(t *testing.T) {
	root := t.TempDir()
	store, err := NewMarkdownKnowledgeStore(root)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })

	projectState := ProjectState{
		Overview: "把 AI 对话沉淀为长期知识。",
		Knowledge: []ProjectKnowledge{{
			UnitTitle:    "共享 Store",
			BodyMarkdown: "Agent 和 Pipeline 共享同一份长期状态。",
		}},
		Decisions: []Decision{},
		Tasks:     []Task{},
		Progress:  []ProjectProgress{{Content: "已完成 Conversation Reader"}},
		Questions: []string{},
	}
	changes := []MarkdownChangeSet{
		{
			FilePath: "topics/mysql.md",
			Changes: []MarkdownChange{{
				Kind: ChangeTopicUnit, DocumentTitle: "MySQL", Category: "事务", UnitTitle: "并发更新",
				BodyMarkdown: "两个事务以相反顺序执行 UPDATE 时可能造成死锁。",
			}},
		},
		{
			FilePath: "projects/mycode.md",
			Changes: []MarkdownChange{{
				Kind: ChangeProjectState, DocumentTitle: "MyCode", ProjectState: &projectState,
			}},
		},
	}
	if err := store.Apply(context.Background(), changes); err != nil {
		t.Fatal(err)
	}

	topicHits, err := store.Search(context.Background(), SearchRequest{Query: "update 死锁"})
	if err != nil {
		t.Fatal(err)
	}
	if len(topicHits) != 1 || topicHits[0].Unit == nil || topicHits[0].Project != nil {
		t.Fatalf("unexpected topic hits: %#v", topicHits)
	}
	unit, err := store.ReadUnit(context.Background(), *topicHits[0].Unit)
	if err != nil {
		t.Fatal(err)
	}
	if unit.Kind != knowledge.NoteTopic || unit.DocumentTitle != "MySQL" || !strings.Contains(unit.BodyMarkdown, "死锁") || unit.ContentRevision == "" {
		t.Fatalf("unexpected topic unit: %#v", unit)
	}

	projectHits, err := store.Search(context.Background(), SearchRequest{Query: "conversation reader"})
	if err != nil {
		t.Fatal(err)
	}
	if len(projectHits) != 1 || projectHits[0].Project == nil || projectHits[0].Unit != nil {
		t.Fatalf("unexpected project hits: %#v", projectHits)
	}
	project, err := store.ReadProject(context.Background(), *projectHits[0].Project)
	if err != nil {
		t.Fatal(err)
	}
	if project.Overview != projectState.Overview || len(project.Progress) != 1 || len(project.Knowledge) != 1 {
		t.Fatalf("unexpected project state: %#v", project)
	}

	projectUnitHits, err := store.Search(context.Background(), SearchRequest{Query: "pipeline 共享长期状态"})
	if err != nil {
		t.Fatal(err)
	}
	var projectUnitRef *UnitRef
	for _, hit := range projectUnitHits {
		if hit.Unit != nil && hit.Unit.FilePath == "projects/mycode.md" {
			projectUnitRef = hit.Unit
			break
		}
	}
	if projectUnitRef == nil {
		t.Fatalf("project unit was not found: %#v", projectUnitHits)
	}
	projectUnit, err := store.ReadUnit(context.Background(), *projectUnitRef)
	if err != nil {
		t.Fatal(err)
	}
	if projectUnit.Kind != knowledge.NoteProject || projectUnit.Ref.H3 != "共享 Store" {
		t.Fatalf("unexpected project unit: %#v", projectUnit)
	}

	readableIndex, err := os.ReadFile(filepath.Join(root, "index.md"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(readableIndex), "MySQL") || !strings.Contains(string(readableIndex), "MyCode") {
		t.Fatalf("readable index was not refreshed: %s", readableIndex)
	}
}

func TestMarkdownKnowledgeStoreReadUnitReturnsNotFound(t *testing.T) {
	root, _ := writeSearchTopic(t, "# MySQL\n\n## 事务\n\n### 并发更新\n\n正文。\n")
	store, err := NewMarkdownKnowledgeStore(root)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })

	_, err = store.ReadUnit(context.Background(), UnitRef{FilePath: "topics/mysql.md", H2: "事务", H3: "不存在"})
	if !errors.Is(err, ErrKnowledgeNotFound) {
		t.Fatalf("error = %v, want ErrKnowledgeNotFound", err)
	}
}

func TestMarkdownKnowledgeStoreRejectsApplyAfterClose(t *testing.T) {
	root := t.TempDir()
	store, err := NewMarkdownKnowledgeStore(root)
	if err != nil {
		t.Fatal(err)
	}
	if err := store.Close(); err != nil {
		t.Fatal(err)
	}
	change := MarkdownChangeSet{FilePath: "topics/mysql.md", Changes: []MarkdownChange{{
		Kind: ChangeTopicUnit, DocumentTitle: "MySQL", Category: "事务", UnitTitle: "并发更新", BodyMarkdown: "正文。",
	}}}
	if err := store.Apply(context.Background(), []MarkdownChangeSet{change}); !errors.Is(err, ErrKnowledgeStoreClosed) {
		t.Fatalf("error = %v, want ErrKnowledgeStoreClosed", err)
	}
	if _, err := os.Stat(filepath.Join(root, "topics", "mysql.md")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("closed store wrote Markdown: %v", err)
	}
}
