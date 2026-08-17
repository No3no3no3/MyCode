package conversation

import (
	"context"
	"reflect"
	"testing"
	"time"
)

type serviceProvider struct {
	source ConversationSource
	refs   []ConversationRef
	items  map[string]UnifiedConversation
	lists  int
	reads  []string
	pages  []ProviderPageRequest
}

func (p *serviceProvider) Source() ConversationSource { return p.source }

func (p *serviceProvider) List(context.Context, ConversationScope) ([]ConversationRef, error) {
	p.lists++
	return append([]ConversationRef(nil), p.refs...), nil
}

func (p *serviceProvider) Read(_ context.Context, ref ConversationRef, _ ConversationScope) (UnifiedConversation, error) {
	p.reads = append(p.reads, ref.ID)
	return p.items[ref.ID], nil
}

func (p *serviceProvider) ReadPage(_ context.Context, ref ConversationRef, _ ConversationScope, request ProviderPageRequest) (ProviderConversationPage, error) {
	p.pages = append(p.pages, request)
	item := p.items[ref.ID]
	return ProviderConversationPage{
		Messages:      append([]ConversationMessage(nil), item.Messages[:request.Limit]...),
		NextPageToken: "provider-next",
	}, nil
}

func TestConversationServiceListsSourcesAndPreservesWorkspace(t *testing.T) {
	window := serviceWindow()
	codex := &serviceProvider{source: SourceCodex, refs: []ConversationRef{{
		Source: SourceCodex, ID: "codex-1", Title: "Codex", UpdatedAt: window.Start.Add(time.Hour), WorkspaceDir: "/workspace/codex",
	}}}
	claude := &serviceProvider{source: SourceClaudeCode, refs: []ConversationRef{{
		Source: SourceClaudeCode, ID: "claude-1", Title: "Claude", UpdatedAt: window.Start.Add(2 * time.Hour),
	}}}
	service, err := NewConversationService(map[ConversationSource]ProviderLoader{
		SourceCodex: StaticProviderLoader(codex), SourceClaudeCode: StaticProviderLoader(claude),
	})
	if err != nil {
		t.Fatal(err)
	}
	refs, err := service.List(context.Background(), ConversationQuery{
		Sources: []ConversationSource{SourceCodex, SourceClaudeCode}, Window: window,
	})
	if err != nil {
		t.Fatal(err)
	}
	if got := []string{refs[0].ID, refs[1].ID}; !reflect.DeepEqual(got, []string{"claude-1", "codex-1"}) {
		t.Fatalf("unexpected sorted refs: %#v", refs)
	}
	if refs[1].WorkspaceDir != "/workspace/codex" {
		t.Fatalf("workspace was lost: %#v", refs[1])
	}
}

func TestConversationServiceReadsSelectionAndPagesAtOneHundredMessages(t *testing.T) {
	window := serviceWindow()
	messages := make([]ConversationMessage, ReadPageSize)
	for index := range messages {
		messages[index] = ConversationMessage{MessageID: "message-" + time.Unix(int64(index), 0).Format("150405"), Role: RoleUser, Content: "content"}
	}
	ref := ConversationRef{Source: SourceCodex, ID: "codex-1", Title: "Codex", UpdatedAt: window.Start, WorkspaceDir: "/workspace/codex"}
	provider := &serviceProvider{
		source: SourceCodex, refs: []ConversationRef{ref}, items: map[string]UnifiedConversation{
			ref.ID: {ID: ref.ID, Source: ref.Source, Title: ref.Title, Messages: messages},
		},
	}
	service, err := NewConversationService(map[ConversationSource]ProviderLoader{SourceCodex: StaticProviderLoader(provider)})
	if err != nil {
		t.Fatal(err)
	}
	page, err := service.ReadPage(context.Background(), ReadConversationPageRequest{
		Conversation: ref.Key(), Window: window, PageToken: "provider-page",
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(page.Messages) != ReadPageSize || page.NextPageToken != "provider-next" {
		t.Fatalf("unexpected page: messages=%d next=%q", len(page.Messages), page.NextPageToken)
	}
	if page.WorkspaceDir != ref.WorkspaceDir {
		t.Fatalf("workspace was not copied from reference: %#v", page)
	}
	if len(provider.reads) != 0 {
		t.Fatalf("ReadPage called full Read: %#v", provider.reads)
	}
	if len(provider.pages) != 1 || provider.pages[0].Limit != ReadPageSize || provider.pages[0].PageToken != "provider-page" {
		t.Fatalf("unexpected provider page request: %#v", provider.pages)
	}
}

func TestLoadSelectionUsesPrimitiveReadsAndCachedListReferences(t *testing.T) {
	window := serviceWindow()
	refs := []ConversationRef{
		{Source: SourceCodex, ID: "codex-1", Title: "First", UpdatedAt: window.Start.Add(time.Hour)},
		{Source: SourceCodex, ID: "codex-2", Title: "Second", UpdatedAt: window.Start.Add(2 * time.Hour)},
	}
	provider := &serviceProvider{
		source: SourceCodex,
		refs:   refs,
		items: map[string]UnifiedConversation{
			"codex-1": {ID: "codex-1", Source: SourceCodex, Title: "First", Messages: []ConversationMessage{{MessageID: "message-1", Role: RoleUser, Content: "first"}}},
			"codex-2": {ID: "codex-2", Source: SourceCodex, Title: "Second", Messages: []ConversationMessage{{MessageID: "message-2", Role: RoleUser, Content: "second"}}},
		},
	}
	service, err := NewConversationService(map[ConversationSource]ProviderLoader{SourceCodex: StaticProviderLoader(provider)})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := service.List(context.Background(), ConversationQuery{Sources: []ConversationSource{SourceCodex}, Window: window}); err != nil {
		t.Fatal(err)
	}
	items, err := LoadSelection(context.Background(), service, ConversationSelection{
		Conversations: []ConversationKey{refs[1].Key(), refs[0].Key()}, Window: window,
	})
	if err != nil {
		t.Fatal(err)
	}
	if got := []string{items[0].ID, items[1].ID}; !reflect.DeepEqual(got, []string{"codex-2", "codex-1"}) {
		t.Fatalf("selection order was not preserved: %#v", got)
	}
	if provider.lists != 1 {
		t.Fatalf("provider List calls = %d, want 1", provider.lists)
	}
	if !reflect.DeepEqual(provider.reads, []string{"codex-2", "codex-1"}) {
		t.Fatalf("provider reads = %#v", provider.reads)
	}
}

func serviceWindow() TimeWindow {
	start := time.Date(2026, time.August, 16, 0, 0, 0, 0, time.FixedZone("CST", 8*60*60))
	return TimeWindow{Start: start, End: start.Add(24 * time.Hour)}
}
