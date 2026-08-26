package pipeline

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	knowledgeStore "mycode/internal/knowledge/store"
)

func TestOpenKnowledgeIndexDoesNotReadUnchangedMarkdown(t *testing.T) {
	root, notePath := writeCatalogTopicFixture(t, "索引", "联合索引", "旧正文。")
	if _, err := knowledgeStore.OpenKnowledgeIndex(root); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(notePath, 0); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(notePath, 0o644) })

	index, err := knowledgeStore.OpenKnowledgeIndex(root)
	if err != nil {
		t.Fatalf("unchanged Markdown should be served from the lightweight cache: %v", err)
	}
	if len(index.Catalog().ExistingUnits()) != 1 {
		t.Fatalf("unexpected cached catalog: %#v", index.Catalog())
	}
}

func TestOpenKnowledgeIndexRepairsStaleCacheFromMarkdown(t *testing.T) {
	root, notePath := writeCatalogTopicFixture(t, "索引", "联合索引", "旧正文。")
	first, err := knowledgeStore.OpenKnowledgeIndex(root)
	if err != nil {
		t.Fatal(err)
	}
	oldRevision := first.Catalog().Topics[0].ContentRevision
	updated := "# MySQL\n\n## 查询优化\n\n### 多列索引\n\n新正文。\n"
	if err := os.WriteFile(notePath, []byte(updated), 0o644); err != nil {
		t.Fatal(err)
	}
	future := time.Now().Add(time.Second)
	if err := os.Chtimes(notePath, future, future); err != nil {
		t.Fatal(err)
	}

	repaired, err := knowledgeStore.OpenKnowledgeIndex(root)
	if err != nil {
		t.Fatal(err)
	}
	catalog := repaired.Catalog()
	if catalog.Topics[0].Categories[0].Title != "查询优化" || catalog.Topics[0].Categories[0].Units[0].Title != "多列索引" {
		t.Fatalf("stale catalog was not repaired: %#v", catalog.Topics[0])
	}
	if catalog.Topics[0].ContentRevision == oldRevision {
		t.Fatal("content revision did not change after Markdown changed")
	}
}

func TestOpenKnowledgeIndexRebuildsCorruptDerivedCache(t *testing.T) {
	root, _ := writeCatalogTopicFixture(t, "索引", "联合索引", "正文。")
	if _, err := knowledgeStore.OpenKnowledgeIndex(root); err != nil {
		t.Fatal(err)
	}
	cachePath := filepath.Join(root, ".mycode", "catalog-v1.json")
	if err := os.WriteFile(cachePath, []byte("{not-json"), 0o644); err != nil {
		t.Fatal(err)
	}
	index, err := knowledgeStore.OpenKnowledgeIndex(root)
	if err != nil {
		t.Fatal(err)
	}
	if len(index.Catalog().ExistingUnits()) != 1 {
		t.Fatalf("corrupt derived cache was not rebuilt: %#v", index.Catalog())
	}
}

func TestKnowledgeLoaderDistinguishesBodyAndResolverChanges(t *testing.T) {
	root, notePath := writeCatalogTopicFixture(t, "索引", "联合索引", "旧正文。")
	index, err := knowledgeStore.OpenKnowledgeIndex(root)
	if err != nil {
		t.Fatal(err)
	}
	ref := index.Catalog().ExistingUnits()[0]
	originalResolverRevision := ref.ResolverRevision
	originalContentRevision := ref.ContentRevision

	bodyOnly := "# MySQL\n\n## 索引\n\n### 联合索引\n\n用户手改后的正文。\n"
	if err := os.WriteFile(notePath, []byte(bodyOnly), 0o644); err != nil {
		t.Fatal(err)
	}
	loader, _ := knowledgeStore.NewKnowledgeLoader(index)
	loaded, resolverChanged, err := loader.LoadUnit(ref)
	if err != nil || resolverChanged {
		t.Fatalf("body-only edit invalidated resolver binding: changed=%v err=%v", resolverChanged, err)
	}
	if !strings.Contains(loaded.BodyMarkdown, "用户手改") {
		t.Fatalf("latest body was not loaded: %q", loaded.BodyMarkdown)
	}
	if loaded.Ref.ResolverRevision != originalResolverRevision || loaded.Ref.ContentRevision == originalContentRevision {
		t.Fatalf("unexpected revisions after body edit: %#v", loaded.Ref)
	}

	identityEdit := "# MySQL\n\n## 查询优化\n\n### 联合索引\n\n用户手改后的正文。\n"
	if err := os.WriteFile(notePath, []byte(identityEdit), 0o644); err != nil {
		t.Fatal(err)
	}
	loader, _ = knowledgeStore.NewKnowledgeLoader(index)
	_, resolverChanged, err = loader.LoadUnit(loaded.Ref)
	if err != nil || !resolverChanged {
		t.Fatalf("heading edit did not invalidate resolver projection: changed=%v err=%v", resolverChanged, err)
	}
	if index.Catalog().Topics[0].Categories[0].Title != "查询优化" {
		t.Fatalf("in-memory catalog was not refreshed: %#v", index.Catalog().Topics[0])
	}
}

func TestKnowledgeLoaderLoadsLatestProjectStateWithoutReresolving(t *testing.T) {
	root := t.TempDir()
	projectPath := filepath.Join(root, "projects", "knowledge.md")
	if err := os.MkdirAll(filepath.Dir(projectPath), 0o755); err != nil {
		t.Fatal(err)
	}
	project := func(overview string) string {
		return "# Knowledge\n\n## 项目概述\n\n" + overview + "\n\n## 核心知识\n\n## 已确定方案\n\n## 当前进度\n\n## 下一步\n\n## 待解决问题\n"
	}
	if err := os.WriteFile(projectPath, []byte(project("旧概述。")), 0o644); err != nil {
		t.Fatal(err)
	}
	index, err := knowledgeStore.OpenKnowledgeIndex(root)
	if err != nil {
		t.Fatal(err)
	}
	ref, err := existingProjectRef(index.Catalog().Projects[0])
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(projectPath, []byte(project("用户修改后的概述。")), 0o644); err != nil {
		t.Fatal(err)
	}
	loader, _ := knowledgeStore.NewKnowledgeLoader(index)
	loaded, resolverChanged, err := loader.LoadProject(ref)
	if err != nil || resolverChanged {
		t.Fatalf("project state edit invalidated project identity: changed=%v err=%v", resolverChanged, err)
	}
	if loaded.State.Overview != "用户修改后的概述。" || loaded.Ref.ContentRevision == ref.ContentRevision || loaded.Ref.ResolverRevision != ref.ResolverRevision {
		t.Fatalf("latest project state or revisions are wrong: %#v %#v", loaded.State, loaded.Ref)
	}
}

func TestPipelineReresolvesOnlyWhenResolverProjectionChanges(t *testing.T) {
	root, notePath := writeCatalogTopicFixture(t, "索引", "联合索引", "旧正文。")
	index, err := knowledgeStore.OpenKnowledgeIndex(root)
	if err != nil {
		t.Fatal(err)
	}
	fragment := testUnitFragment("fragment-1", "MySQL", "联合索引", "新知识", "message-1")
	resolver, _ := NewUnitResolver(&fakeStructuredGenerator{})
	groups, err := resolver.Resolve(context.Background(), []UnitFragment{fragment}, index.Catalog())
	if err != nil {
		t.Fatal(err)
	}
	if groups[0].Category != "索引" {
		t.Fatalf("unexpected initial group: %#v", groups[0])
	}
	changed := "# MySQL\n\n## 查询优化\n\n### 联合索引\n\n最新正文。\n"
	if err := os.WriteFile(notePath, []byte(changed), 0o644); err != nil {
		t.Fatal(err)
	}

	pipeline := &KnowledgePipeline{resolver: resolver}
	groups, bodies, err := pipeline.loadResolvedUnits(context.Background(), []UnitFragment{fragment}, groups, index)
	if err != nil {
		t.Fatal(err)
	}
	if groups[0].Category != "查询优化" || !strings.Contains(bodies[groups[0].ExistingUnit.ID], "最新正文") {
		t.Fatalf("group was not re-resolved against refreshed identity: group=%#v bodies=%#v", groups[0], bodies)
	}
}

func TestMarkdownWriterRejectsChangedBaseRevision(t *testing.T) {
	root, notePath := writeCatalogTopicFixture(t, "索引", "联合索引", "旧正文。")
	writer, err := knowledgeStore.NewMarkdownWriter(root)
	if err != nil {
		t.Fatal(err)
	}
	index, err := knowledgeStore.OpenKnowledgeIndex(root)
	if err != nil {
		t.Fatal(err)
	}
	set := MarkdownChangeSet{
		FilePath: "topics/mysql.md", BaseRevision: index.ContentRevision("topics/mysql.md"), CheckBaseRevision: true,
		Changes: []MarkdownChange{{Kind: ChangeTopicUnit, DocumentTitle: "MySQL", Category: "索引", UnitTitle: "联合索引", BodyMarkdown: "Composer 正文。"}},
	}
	if err := os.WriteFile(notePath, []byte("# MySQL\n\n## 索引\n\n### 联合索引\n\n用户并发修改。\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := writer.Apply([]MarkdownChangeSet{set}); !errors.Is(err, ErrMarkdownRevisionConflict) {
		t.Fatalf("error = %v, want revision conflict", err)
	}
}

func writeCatalogTopicFixture(t *testing.T, category, unit, body string) (string, string) {
	t.Helper()
	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, "topics"), 0o755); err != nil {
		t.Fatal(err)
	}
	notePath := filepath.Join(root, "topics", "mysql.md")
	content := "# MySQL\n\n## " + category + "\n\n### " + unit + "\n\n" + body + "\n"
	if err := os.WriteFile(notePath, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	return root, notePath
}
