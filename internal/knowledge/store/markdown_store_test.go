package store

import (
	"strings"
	"testing"
)

func TestMarkdownWriterAndLoaderRoundTrip(t *testing.T) {
	root := t.TempDir()
	writer, err := NewMarkdownWriter(root)
	if err != nil {
		t.Fatal(err)
	}
	change := MarkdownChangeSet{
		FilePath: "topics/mysql.md",
		Changes: []MarkdownChange{{
			Kind:          ChangeTopicUnit,
			DocumentTitle: "MySQL",
			Category:      "事务",
			UnitTitle:     "并发更新",
			BodyMarkdown:  "两个事务以相反顺序获取行锁时可能产生死锁。",
		}},
	}
	if err := writer.Apply([]MarkdownChangeSet{change}); err != nil {
		t.Fatal(err)
	}

	index, err := OpenKnowledgeIndex(root)
	if err != nil {
		t.Fatal(err)
	}
	units := index.Catalog().ExistingUnits()
	if len(units) != 1 {
		t.Fatalf("unexpected catalog units: %#v", units)
	}
	loader, err := NewKnowledgeLoader(index)
	if err != nil {
		t.Fatal(err)
	}
	loaded, changed, err := loader.LoadUnit(units[0])
	if err != nil || changed {
		t.Fatalf("load written unit: changed=%v err=%v", changed, err)
	}
	if !strings.Contains(loaded.BodyMarkdown, "死锁") {
		t.Fatalf("unexpected loaded body: %q", loaded.BodyMarkdown)
	}
}
