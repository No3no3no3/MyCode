package processing

import (
	"context"
	"testing"

	"mycode/internal/core/message"
)

func TestUnitResolverBindsUniqueExactH3WithoutModel(t *testing.T) {
	fragment := testUnitFragment("fragment-1", "mysql", "联合索引", "最左前缀", "message-1")
	existing, catalog := resolverExistingUnitFixture()
	generator := &fakeStructuredGenerator{}
	resolver, err := NewUnitResolver(generator)
	if err != nil {
		t.Fatal(err)
	}

	groups, err := resolver.Resolve(context.Background(), []UnitFragment{fragment}, catalog)
	if err != nil {
		t.Fatal(err)
	}
	if len(groups) != 1 || groups[0].ExistingUnit == nil || groups[0].ExistingUnit.ID != existing.ID {
		t.Fatalf("exact H3 was not bound: %#v", groups)
	}
	if len(generator.requests) != 0 {
		t.Fatalf("exact binding called model %d times", len(generator.requests))
	}
}

func TestUnitResolverSendsOnlyPendingFragmentAndMergesByExistingTarget(t *testing.T) {
	exact := testUnitFragment("fragment-exact", "MySQL", "联合索引", "最左前缀", "message-1")
	pending := testUnitFragment("fragment-pending", "mysql", "复合索引", "覆盖索引", "message-2")
	existing, catalog := resolverExistingUnitFixture()
	output := rawUnitResolverOutput{Resolutions: []rawUnitResolution{{
		FragmentIDs: []string{pending.FragmentID}, Destination: Destination{Type: DestinationTopic, Name: existing.TopicTitle},
		UnitTitle: existing.UnitTitle, Category: existing.Category, ExistingUnitID: existing.ID,
	}}}
	generator := &fakeStructuredGenerator{responses: []message.StructuredResponse{completedStructuredResponse(t, output)}}
	resolver, _ := NewUnitResolver(generator)

	groups, err := resolver.Resolve(context.Background(), []UnitFragment{exact, pending}, catalog)
	if err != nil {
		t.Fatal(err)
	}
	if len(groups) != 1 || len(groups[0].Fragments) != 2 || groups[0].ExistingUnit == nil {
		t.Fatalf("fragments were not merged by existing target: %#v", groups)
	}
	if len(generator.requests) != 1 || generator.requests[0].Schema.Name != "unit_resolutions_v2" {
		t.Fatalf("unexpected resolver requests: %#v", generator.requests)
	}
	input := resolverInputFrom([]UnitFragment{pending}, catalog)
	if len(input.Candidates) != 1 || input.Candidates[0].ID != pending.FragmentID {
		t.Fatalf("unexpected pending input: %#v", input.Candidates)
	}
}

func TestUnitResolverCanSplitEqualGeneratedTitles(t *testing.T) {
	first := testUnitFragment("fragment-btree", "MySQL", "索引", "B+ Tree 索引", "message-1")
	second := testUnitFragment("fragment-fulltext", "MySQL", "索引", "全文索引", "message-2")
	output := rawUnitResolverOutput{Resolutions: []rawUnitResolution{
		{FragmentIDs: []string{first.FragmentID}, Destination: first.Destination, UnitTitle: "B+ Tree 索引", Category: "索引", ExistingUnitID: ""},
		{FragmentIDs: []string{second.FragmentID}, Destination: second.Destination, UnitTitle: "全文索引", Category: "索引", ExistingUnitID: ""},
	}}
	generator := &fakeStructuredGenerator{responses: []message.StructuredResponse{completedStructuredResponse(t, output)}}
	resolver, _ := NewUnitResolver(generator)

	groups, err := resolver.Resolve(context.Background(), []UnitFragment{first, second}, KnowledgeCatalog{})
	if err != nil {
		t.Fatal(err)
	}
	if len(groups) != 2 || len(groups[0].Fragments) != 1 || len(groups[1].Fragments) != 1 {
		t.Fatalf("equal generated titles were irreversibly merged: %#v", groups)
	}
	input := resolverInputFrom([]UnitFragment{first, second}, KnowledgeCatalog{})
	if len(input.Candidates) != 2 {
		t.Fatalf("resolver got %d candidates, want 2", len(input.Candidates))
	}
}

func TestUnitResolverCanMergeDifferentTitlesBySemanticUnit(t *testing.T) {
	first := testUnitFragment("fragment-why", "MySQL", "为什么需要两阶段提交", "保证 redo log 与 binlog 一致", "message-1")
	second := testUnitFragment("fragment-prepare", "mysql", "两阶段提交的 prepare 阶段", "prepare 阶段写入 redo log", "message-2")
	output := rawUnitResolverOutput{Resolutions: []rawUnitResolution{{
		FragmentIDs: []string{first.FragmentID, second.FragmentID}, Destination: first.Destination,
		UnitTitle: "redo log 与 binlog 的两阶段提交", Category: "事务", ExistingUnitID: "",
	}}}
	generator := &fakeStructuredGenerator{responses: []message.StructuredResponse{completedStructuredResponse(t, output)}}
	resolver, _ := NewUnitResolver(generator)

	groups, err := resolver.Resolve(context.Background(), []UnitFragment{first, second}, KnowledgeCatalog{})
	if err != nil {
		t.Fatal(err)
	}
	if len(groups) != 1 || len(groups[0].Fragments) != 2 {
		t.Fatalf("semantic aliases were not grouped: %#v", groups)
	}
}

func TestUnitResolverRejectsCrossDestinationMerge(t *testing.T) {
	mysql := testUnitFragment("fragment-mysql", "MySQL", "事务", "MySQL 事务", "message-1")
	postgres := testUnitFragment("fragment-postgres", "PostgreSQL", "事务", "PostgreSQL 事务", "message-2")
	output := rawUnitResolverOutput{Resolutions: []rawUnitResolution{{
		FragmentIDs: []string{mysql.FragmentID, postgres.FragmentID}, Destination: mysql.Destination,
		UnitTitle: "事务", Category: "数据库", ExistingUnitID: "",
	}}}
	_, err := decodeAndValidateResolverOutput(completedStructuredResponse(t, output).JSON, []UnitFragment{mysql, postgres}, KnowledgeCatalog{})
	if err == nil {
		t.Fatal("expected cross-destination merge error")
	}
}

func TestUnitResolverRejectsHallucinatedIDsAndRepairsOnce(t *testing.T) {
	fragment := testUnitFragment("fragment-1", "MySQL", "索引", "知识", "message-1")
	invalid := rawUnitResolverOutput{Resolutions: []rawUnitResolution{{FragmentIDs: []string{"invented"}, Destination: fragment.Destination, UnitTitle: "索引", Category: "数据库", ExistingUnitID: ""}}}
	valid := rawUnitResolverOutput{Resolutions: []rawUnitResolution{{FragmentIDs: []string{fragment.FragmentID}, Destination: fragment.Destination, UnitTitle: "索引", Category: "数据库", ExistingUnitID: ""}}}
	generator := &fakeStructuredGenerator{responses: []message.StructuredResponse{completedStructuredResponse(t, invalid), completedStructuredResponse(t, valid)}}
	resolver, _ := NewUnitResolver(generator)
	groups, err := resolver.Resolve(context.Background(), []UnitFragment{fragment}, KnowledgeCatalog{})
	if err != nil {
		t.Fatal(err)
	}
	if len(groups) != 1 || len(generator.requests) != 2 {
		t.Fatalf("unexpected repair result: %#v calls=%d", groups, len(generator.requests))
	}
}

func TestUnitResolverBypassesModelForProjectFragments(t *testing.T) {
	first := testUnitFragment("fragment-project-1", "个人知识库", "语料契约", "知识一", "message-1")
	first.Destination.Type = DestinationProject
	second := testUnitFragment("fragment-project-2", "个人知识库", "实现进度", "知识二", "message-2")
	second.Destination.Type = DestinationProject
	generator := &fakeStructuredGenerator{}
	resolver, _ := NewUnitResolver(generator)

	groups, err := resolver.Resolve(context.Background(), []UnitFragment{first, second}, KnowledgeCatalog{})
	if err != nil {
		t.Fatal(err)
	}
	if len(groups) != 2 || len(generator.requests) != 0 {
		t.Fatalf("unexpected deterministic project groups: %#v calls=%d", groups, len(generator.requests))
	}
}

func resolverExistingUnitFixture() (ExistingUnitRef, KnowledgeCatalog) {
	existing := ExistingUnitRef{ID: stableCatalogUnitID("topics/mysql.md", "索引", "联合索引"), FilePath: "topics/mysql.md", TopicTitle: "MySQL", Category: "索引", UnitTitle: "联合索引", BodyMarkdown: "旧正文"}
	catalog := KnowledgeCatalog{Topics: []TopicCatalogEntry{{FilePath: existing.FilePath, TopicTitle: existing.TopicTitle, Categories: []CategoryEntry{{Title: existing.Category, Units: []UnitEntry{{ID: existing.ID, Title: existing.UnitTitle, BodyMarkdown: existing.BodyMarkdown}}}}}}, Projects: []ProjectCatalogEntry{}, Inbox: []InboxCatalogEntry{}}
	return existing, catalog
}
