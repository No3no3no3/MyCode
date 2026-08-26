package pipeline

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	knowledgeStore "mycode/internal/knowledge/store"
)

func TestKnowledgeCatalogKeepsTopicIdentityLightAndLoadsBodyOnDemand(t *testing.T) {
	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, "topics"), 0o755); err != nil {
		t.Fatal(err)
	}
	content := `# MySQL

## 索引

### 联合索引

联合索引正文。

#### 边界

` + "```sql\n# 不是标题\n```" + `

### 覆盖索引

覆盖索引正文。
`
	if err := os.WriteFile(filepath.Join(root, "topics", "mysql.md"), []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}

	catalog, err := knowledgeStore.ScanKnowledgeCatalog(root)
	if err != nil {
		t.Fatal(err)
	}
	if len(catalog.Topics) != 1 || catalog.Topics[0].TopicTitle != "MySQL" {
		t.Fatalf("unexpected topics: %#v", catalog.Topics)
	}
	category := catalog.Topics[0].Categories[0]
	if category.Title != "索引" || len(category.Units) != 2 {
		t.Fatalf("unexpected category: %#v", category)
	}
	if category.Units[0].ID == "" || category.Units[0].ID == category.Units[1].ID {
		t.Fatalf("unstable unit ids: %#v", category.Units)
	}
	index, err := knowledgeStore.OpenKnowledgeIndex(root)
	if err != nil {
		t.Fatal(err)
	}
	loader, _ := knowledgeStore.NewKnowledgeLoader(index)
	loaded, changed, err := loader.LoadUnit(catalog.ExistingUnits()[0])
	if err != nil || changed {
		t.Fatalf("load selected unit: changed=%v err=%v", changed, err)
	}
	if !strings.Contains(loaded.BodyMarkdown, "#### 边界") || !strings.Contains(loaded.BodyMarkdown, "# 不是标题") {
		t.Fatalf("H4 or fenced content was lost: %q", loaded.BodyMarkdown)
	}
	cache, err := os.ReadFile(filepath.Join(root, ".mycode", "catalog-v1.json"))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(cache), "联合索引正文") {
		t.Fatalf("catalog cache contains topic body: %s", cache)
	}
}

func TestScanKnowledgeCatalogRejectsDuplicateUnitAndInvalidHierarchy(t *testing.T) {
	for name, content := range map[string]string{
		"duplicate": "# MySQL\n\n## 索引\n\n### 联合索引\n\nA\n\n### 联合索引\n\nB\n",
		"orphan":    "# MySQL\n\n### 联合索引\n\nA\n",
	} {
		t.Run(name, func(t *testing.T) {
			root := t.TempDir()
			if err := os.MkdirAll(filepath.Join(root, "topics"), 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(root, "topics", "mysql.md"), []byte(content), 0o644); err != nil {
				t.Fatal(err)
			}
			if _, err := knowledgeStore.ScanKnowledgeCatalog(root); err == nil {
				t.Fatal("expected catalog validation error")
			}
		})
	}
}

func TestScanKnowledgeCatalogAllowsMissingRoot(t *testing.T) {
	catalog, err := knowledgeStore.ScanKnowledgeCatalog(filepath.Join(t.TempDir(), "missing"))
	if err != nil {
		t.Fatal(err)
	}
	if len(catalog.Topics)+len(catalog.Projects)+len(catalog.Inbox) != 0 {
		t.Fatalf("unexpected catalog: %#v", catalog)
	}
}

func TestScanKnowledgeCatalogAssignsStableProjectID(t *testing.T) {
	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, "projects"), 0o755); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(root, "projects", "knowledge-pipeline.md")
	if err := os.WriteFile(path, []byte("# Knowledge Pipeline\n\n## 项目概述\n\n状态。\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	first, err := knowledgeStore.ScanKnowledgeCatalog(root)
	if err != nil {
		t.Fatal(err)
	}
	second, err := knowledgeStore.ScanKnowledgeCatalog(root)
	if err != nil {
		t.Fatal(err)
	}
	if len(first.Projects) != 1 || first.Projects[0].ID == "" || first.Projects[0].ID != second.Projects[0].ID {
		t.Fatalf("project IDs are not stable: first=%#v second=%#v", first.Projects, second.Projects)
	}
}

func TestScanKnowledgeCatalogParsesCompleteProjectState(t *testing.T) {
	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, "projects"), 0o755); err != nil {
		t.Fatal(err)
	}
	content := `# Knowledge Pipeline

## 项目概述

把对话增量整理为 Markdown 知识。

## 核心知识

### 增量状态

已有 Project 是上次成功批次的当前快照。

## 已确定方案

- [active] Markdown 是唯一权威状态（原因：避免双写）

## 当前进度

- 已完成 Conversation Reader

## 下一步

- [in_progress] 合并 Project 增量状态

## 待解决问题

- 历史回放如何与日常增量区分
`
	if err := os.WriteFile(filepath.Join(root, "projects", "knowledge-pipeline.md"), []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}

	catalog, err := knowledgeStore.ScanKnowledgeCatalog(root)
	if err != nil {
		t.Fatal(err)
	}
	if len(catalog.Projects) != 1 {
		t.Fatalf("unexpected projects: %#v", catalog.Projects)
	}
	index, err := knowledgeStore.OpenKnowledgeIndex(root)
	if err != nil {
		t.Fatal(err)
	}
	ref, err := existingProjectRef(catalog.Projects[0])
	if err != nil {
		t.Fatal(err)
	}
	loader, _ := knowledgeStore.NewKnowledgeLoader(index)
	loaded, changed, err := loader.LoadProject(ref)
	if err != nil || changed {
		t.Fatalf("load selected project: changed=%v err=%v", changed, err)
	}
	state := loaded.State
	if state.Overview != "把对话增量整理为 Markdown 知识。" || len(state.Knowledge) != 1 {
		t.Fatalf("overview or knowledge was not parsed: %#v", state)
	}
	if len(state.Decisions) != 1 || state.Decisions[0].Reason != "避免双写" || state.Decisions[0].Status != DecisionActive {
		t.Fatalf("decision was not parsed: %#v", state.Decisions)
	}
	if len(state.Progress) != 1 || len(state.Tasks) != 1 || state.Tasks[0].Status != TaskInProgress || len(state.Questions) != 1 {
		t.Fatalf("project state collections were not parsed: %#v", state)
	}
}
