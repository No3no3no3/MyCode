package processing

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestScanKnowledgeCatalogReadsTopicHierarchyAndBodies(t *testing.T) {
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

	catalog, err := ScanKnowledgeCatalog(root)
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
	if !strings.Contains(category.Units[0].BodyMarkdown, "#### 边界") || !strings.Contains(category.Units[0].BodyMarkdown, "# 不是标题") {
		t.Fatalf("H4 or fenced content was lost: %q", category.Units[0].BodyMarkdown)
	}
	if category.Units[0].ID == "" || category.Units[0].ID == category.Units[1].ID {
		t.Fatalf("unstable unit ids: %#v", category.Units)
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
			if _, err := ScanKnowledgeCatalog(root); err == nil {
				t.Fatal("expected catalog validation error")
			}
		})
	}
}

func TestScanKnowledgeCatalogAllowsMissingRoot(t *testing.T) {
	catalog, err := ScanKnowledgeCatalog(filepath.Join(t.TempDir(), "missing"))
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
	first, err := ScanKnowledgeCatalog(root)
	if err != nil {
		t.Fatal(err)
	}
	second, err := ScanKnowledgeCatalog(root)
	if err != nil {
		t.Fatal(err)
	}
	if len(first.Projects) != 1 || first.Projects[0].ID == "" || first.Projects[0].ID != second.Projects[0].ID {
		t.Fatalf("project IDs are not stable: first=%#v second=%#v", first.Projects, second.Projects)
	}
}
