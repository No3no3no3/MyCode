package tools

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	knowledge "mycode/internal/knowledge/markdown"
	knowledgeStore "mycode/internal/knowledge/store"
)

func TestKnowledgeReadToolsExecuteStoreOperations(t *testing.T) {
	stub := &stubKnowledgeStore{
		searchHits: []knowledgeStore.KnowledgeHit{{
			Kind: knowledge.NoteTopic, Title: "Update 死锁", DocumentTitle: "MySQL",
			Unit: &knowledgeStore.UnitRef{FilePath: "topics/mysql.md", H2: "事务", H3: "Update 死锁"},
		}},
		project: knowledgeStore.ProjectState{Overview: "MyCode 项目状态"},
		unit: knowledgeStore.KnowledgeUnit{
			Ref:           knowledgeStore.UnitRef{FilePath: "topics/mysql.md", H2: "事务", H3: "Update 死锁"},
			Kind:          knowledge.NoteTopic,
			DocumentTitle: "MySQL",
			BodyMarkdown:  "并发更新的加锁顺序不一致。",
		},
	}
	registry := NewRegistry(KnowledgeReadTools(stub), Metadata{})

	searchResult := registry.Execute(context.Background(), "search_knowledge", map[string]any{
		"query": "update 为什么死锁", "keywords": []string{"update", "死锁"},
	}, Context{})
	if !searchResult.OK || stub.searchRequest.Query != "update 为什么死锁" || len(stub.searchRequest.Keywords) != 2 {
		t.Fatalf("unexpected search result: %#v, request=%#v", searchResult, stub.searchRequest)
	}
	var hits []knowledgeStore.KnowledgeHit
	if err := json.Unmarshal([]byte(searchResult.Output), &hits); err != nil {
		t.Fatalf("decode search result: %v", err)
	}
	if len(hits) != 1 || hits[0].Unit == nil || hits[0].Unit.H3 != "Update 死锁" {
		t.Fatalf("unexpected search hits: %#v", hits)
	}

	projectResult := registry.Execute(context.Background(), "read_project", map[string]any{"file_path": "projects/mycode.md"}, Context{})
	if !projectResult.OK || stub.projectRef.FilePath != "projects/mycode.md" || !strings.Contains(projectResult.Output, "MyCode 项目状态") {
		t.Fatalf("unexpected project result: %#v, ref=%#v", projectResult, stub.projectRef)
	}

	unitResult := registry.Execute(context.Background(), "read_unit", map[string]any{
		"file_path": "topics/mysql.md", "h2": "事务", "h3": "Update 死锁",
	}, Context{})
	if !unitResult.OK || stub.unitRef != stub.unit.Ref || !strings.Contains(unitResult.Output, "并发更新") {
		t.Fatalf("unexpected unit result: %#v, ref=%#v", unitResult, stub.unitRef)
	}
}

func TestKnowledgeReadToolsValidateInputBeforeCallingStore(t *testing.T) {
	stub := &stubKnowledgeStore{}
	registry := NewRegistry(KnowledgeReadTools(stub), Metadata{})

	result := registry.Execute(context.Background(), "read_unit", map[string]any{
		"file_path": "topics/mysql.md", "h2": "事务", "extra": true,
	}, Context{})
	if result.OK || !strings.Contains(result.Output, "missing required field: h3") {
		t.Fatalf("unexpected validation result: %#v", result)
	}
	if stub.readUnitCalls != 0 {
		t.Fatal("store should not be called for invalid input")
	}
}

func TestKnowledgeReadToolsReturnStoreErrors(t *testing.T) {
	stub := &stubKnowledgeStore{searchErr: errors.New("search unavailable")}
	registry := NewRegistry(KnowledgeReadTools(stub), Metadata{})

	result := registry.Execute(context.Background(), "search_knowledge", map[string]any{"query": "Router"}, Context{})
	if result.OK || result.Output != "search unavailable" {
		t.Fatalf("unexpected store error result: %#v", result)
	}
}

type stubKnowledgeStore struct {
	searchRequest knowledgeStore.SearchRequest
	searchHits    []knowledgeStore.KnowledgeHit
	searchErr     error
	projectRef    knowledgeStore.ProjectRef
	project       knowledgeStore.ProjectState
	projectErr    error
	unitRef       knowledgeStore.UnitRef
	unit          knowledgeStore.KnowledgeUnit
	unitErr       error
	readUnitCalls int
}

func (s *stubKnowledgeStore) Search(_ context.Context, request knowledgeStore.SearchRequest) ([]knowledgeStore.KnowledgeHit, error) {
	s.searchRequest = request
	return s.searchHits, s.searchErr
}

func (s *stubKnowledgeStore) ReadProject(_ context.Context, ref knowledgeStore.ProjectRef) (knowledgeStore.ProjectState, error) {
	s.projectRef = ref
	return s.project, s.projectErr
}

func (s *stubKnowledgeStore) ReadUnit(_ context.Context, ref knowledgeStore.UnitRef) (knowledgeStore.KnowledgeUnit, error) {
	s.readUnitCalls++
	s.unitRef = ref
	return s.unit, s.unitErr
}

func (s *stubKnowledgeStore) Apply(context.Context, []knowledgeStore.MarkdownChangeSet) error {
	return nil
}
