package processing

import (
	"context"
	"strings"
	"testing"

	"mycode/internal/core/message"
)

func TestProjectResolverBindsUniqueExistingH1WithoutModel(t *testing.T) {
	fragment := projectResolverFragment("fragment-1", "个人 AI 对话知识库助手")
	catalog := KnowledgeCatalog{Projects: []ProjectCatalogEntry{{ID: "catalog-project-1", FilePath: "projects/assistant.md", ProjectTitle: "个人 AI 对话知识库助手"}}}
	generator := &fakeStructuredGenerator{}
	resolver, err := NewProjectResolver(generator)
	if err != nil {
		t.Fatal(err)
	}

	groups, err := resolver.Resolve(context.Background(), []UnitFragment{fragment}, catalog)
	if err != nil {
		t.Fatal(err)
	}
	if resolver.Version() != ProjectResolverVersion || len(generator.requests) != 0 || len(groups) != 1 || groups[0].ExistingProject == nil {
		t.Fatalf("unexpected direct project resolution: groups=%#v calls=%d", groups, len(generator.requests))
	}
}

func TestProjectResolverMergesAliasesInOneModelCall(t *testing.T) {
	first := projectResolverFragment("fragment-1", "AI 对话知识库")
	second := projectResolverFragment("fragment-2", "KnowledgePipeline Markdown pipeline")
	output := rawProjectResolverOutput{Resolutions: []rawProjectResolution{{
		FragmentIDs: []string{first.FragmentID, second.FragmentID}, CanonicalTitle: "个人 AI 对话知识库助手", ExistingProjectID: "",
	}}}
	generator := &fakeStructuredGenerator{responses: []message.StructuredResponse{completedStructuredResponse(t, output)}}
	resolver, _ := NewProjectResolver(generator)

	groups, err := resolver.Resolve(context.Background(), []UnitFragment{first, second}, KnowledgeCatalog{})
	if err != nil {
		t.Fatal(err)
	}
	if len(groups) != 1 || groups[0].Destination.Name != "个人 AI 对话知识库助手" || len(groups[0].Fragments) != 2 || len(generator.requests) != 1 {
		t.Fatalf("unexpected alias resolution: groups=%#v calls=%d", groups, len(generator.requests))
	}
	payload := generator.requests[0].Messages[1].Content
	for _, expected := range []string{"AI 对话知识库", "KnowledgePipeline Markdown pipeline"} {
		if !strings.Contains(payload, expected) {
			t.Fatalf("project resolver input is missing %q: %s", expected, payload)
		}
	}
}

func TestProjectResolverLetsAliasBindDirectExistingTarget(t *testing.T) {
	direct := projectResolverFragment("fragment-direct", "个人 AI 对话知识库助手")
	alias := projectResolverFragment("fragment-alias", "AI 对话知识助手")
	catalog := KnowledgeCatalog{Projects: []ProjectCatalogEntry{{ID: "catalog-project-1", FilePath: "projects/assistant.md", ProjectTitle: "个人 AI 对话知识库助手"}}}
	output := rawProjectResolverOutput{Resolutions: []rawProjectResolution{{
		FragmentIDs: []string{alias.FragmentID}, ExistingProjectID: "catalog-project-1", CanonicalTitle: "个人 AI 对话知识库助手",
	}}}
	generator := &fakeStructuredGenerator{responses: []message.StructuredResponse{completedStructuredResponse(t, output)}}
	resolver, _ := NewProjectResolver(generator)

	groups, err := resolver.Resolve(context.Background(), []UnitFragment{direct, alias}, catalog)
	if err != nil {
		t.Fatal(err)
	}
	if len(groups) != 1 || len(groups[0].Fragments) != 2 || groups[0].ExistingProject == nil {
		t.Fatalf("alias was not merged into the direct existing target: %#v", groups)
	}
}

func projectResolverFragment(fragmentID, projectName string) UnitFragment {
	ref := SourceTurnRef{Source: SourceCodex, ConversationID: "conversation-" + fragmentID, TurnID: "codex:turn-" + fragmentID}
	return UnitFragment{
		FragmentID:  fragmentID,
		Destination: Destination{Type: DestinationProject, Name: projectName},
		UnitTitle:   "知识管线",
		Summary:     "设计 AI 对话到 Markdown 的知识管线。",
		Knowledge:   []SourcedText{{ItemID: "item-" + fragmentID, Content: "项目将 AI 对话整理为 Markdown。", TurnRefs: []SourceTurnRef{ref}}},
		Decisions:   []SourcedDecision{}, Tasks: []SourcedTask{}, Progress: []SourcedText{}, Questions: []SourcedText{},
	}
}
