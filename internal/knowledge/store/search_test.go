package store

import (
	"context"
	"database/sql"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestSearchMatchesBodyWithoutTitleOrHeadingTerms(t *testing.T) {
	root, _ := writeSearchTopic(t, `# MySQL

## 事务

### 并发更新问题

两个事务以相反顺序执行 UPDATE 并获取行锁时，可能造成死锁。
`)
	index, err := OpenSearchIndex(root)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = index.Close() })

	hits, err := index.Search(context.Background(), "update 为什么会造成死锁问题呢")
	if err != nil {
		t.Fatal(err)
	}
	if len(hits) != 1 || hits[0].Title != "并发更新问题" || hits[0].Unit == nil || hits[0].Unit.H3 != "并发更新问题" || !strings.Contains(hits[0].Snippet, "死锁") {
		t.Fatalf("unexpected body search results: %#v", hits)
	}

	var stored sql.NullString
	if err := index.db.QueryRow(`SELECT content FROM knowledge_fts LIMIT 1`).Scan(&stored); err != nil {
		t.Fatal(err)
	}
	if stored.Valid && stored.String != "" {
		t.Fatalf("contentless FTS table returned stored body: %q", stored.String)
	}
}

func TestSearchRebuildsAllRowsForChangedMarkdownFile(t *testing.T) {
	root, notePath := writeSearchTopic(t, `# MySQL

## 事务

### 单元一

oldkeyword

### 单元二

stablekeyword
`)
	index, err := OpenSearchIndex(root)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = index.Close() })

	updated := `# MySQL

## 事务

### 单元一

newkeyword

### 单元二

stablekeyword
`
	if err := os.WriteFile(notePath, []byte(updated), 0o644); err != nil {
		t.Fatal(err)
	}
	future := time.Now().Add(time.Second)
	if err := os.Chtimes(notePath, future, future); err != nil {
		t.Fatal(err)
	}

	oldHits, err := index.Search(context.Background(), "oldkeyword")
	if err != nil {
		t.Fatal(err)
	}
	if len(oldHits) != 0 {
		t.Fatalf("stale body remained searchable: %#v", oldHits)
	}
	newHits, err := index.Search(context.Background(), "newkeyword")
	if err != nil {
		t.Fatal(err)
	}
	if len(newHits) != 1 || newHits[0].Unit == nil || newHits[0].Unit.H3 != "单元一" {
		t.Fatalf("updated body was not searchable: %#v", newHits)
	}
	var count int
	if err := index.db.QueryRow(`SELECT count(*) FROM knowledge_search_ref WHERE file_path = 'topics/mysql.md'`).Scan(&count); err != nil {
		t.Fatal(err)
	}
	if count != 2 {
		t.Fatalf("changed file was not replaced as a unit: row count = %d", count)
	}
}

func TestSearchIndexesProjectStateSections(t *testing.T) {
	root := t.TempDir()
	projectPath := filepath.Join(root, "projects", "mycode.md")
	if err := os.MkdirAll(filepath.Dir(projectPath), 0o755); err != nil {
		t.Fatal(err)
	}
	content := `# MyCode

## 项目概述

把 AI 对话沉淀为长期知识。

## 当前进度

- 已完成 Conversation Reader
`
	if err := os.WriteFile(projectPath, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	index, err := OpenSearchIndex(root)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = index.Close() })

	hits, err := index.Search(context.Background(), "conversation reader")
	if err != nil {
		t.Fatal(err)
	}
	if len(hits) != 1 || hits[0].Kind != "project" || hits[0].Project == nil || hits[0].Project.FilePath != "projects/mycode.md" || hits[0].Unit != nil {
		t.Fatalf("unexpected project search results: %#v", hits)
	}
}

func TestSearchRemovesDeletedMarkdownFile(t *testing.T) {
	root, notePath := writeSearchTopic(t, "# MySQL\n\n## 事务\n\n### 隔离级别\n\ndeletedkeyword\n")
	index, err := OpenSearchIndex(root)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = index.Close() })
	if err := os.Remove(notePath); err != nil {
		t.Fatal(err)
	}
	hits, err := index.Search(context.Background(), "deletedkeyword")
	if err != nil {
		t.Fatal(err)
	}
	if len(hits) != 0 {
		t.Fatalf("deleted file remained searchable: %#v", hits)
	}
}

func writeSearchTopic(t *testing.T, content string) (string, string) {
	t.Helper()
	root := t.TempDir()
	path := filepath.Join(root, "topics", "mysql.md")
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	return root, path
}
