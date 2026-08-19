package conversation

import (
	"context"
	"errors"
	"fmt"
	"io"
	"sort"
	"sync"
)

const ReadPageSize = 100

type ProviderLoader func(context.Context) (ConversationProvider, io.Closer, error)

// ConversationService is the application boundary shared by Agent tools and
// knowledge assimilation. Providers are loaded on first use so unavailable
// external readers do not prevent ordinary MyCode chat from starting.
type ConversationService struct {
	mu        sync.Mutex
	loaders   map[ConversationSource]ProviderLoader       // 注册 ProviderLoader
	providers map[ConversationSource]ConversationProvider // 缓存 懒加载
	refs      map[string]ConversationRef
	closers   []io.Closer
	closed    bool
}

func NewConversationService(loaders map[ConversationSource]ProviderLoader) (*ConversationService, error) {
	if len(loaders) == 0 {
		return nil, fmt.Errorf("conversation provider loaders are required")
	}
	copy := make(map[ConversationSource]ProviderLoader, len(loaders))
	for source, loader := range loaders {
		if err := validateConversationSource(source); err != nil {
			return nil, err
		}
		if loader == nil {
			return nil, fmt.Errorf("conversation provider loader for %q is required", source)
		}
		// 复制， map直接赋值是引用，避免外部修改
		copy[source] = loader
	}
	return &ConversationService{
		loaders: copy, providers: make(map[ConversationSource]ConversationProvider),
		refs: make(map[string]ConversationRef), closers: []io.Closer{},
	}, nil
}

func StaticProviderLoader(provider ConversationProvider) ProviderLoader {
	return func(context.Context) (ConversationProvider, io.Closer, error) {
		if provider == nil {
			return nil, nil, fmt.Errorf("conversation provider is required")
		}
		return provider, nil, nil
	}
}

func (s *ConversationService) Close() error {
	if s == nil {
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return nil
	}
	s.closed = true
	var closeErr error
	for index := len(s.closers) - 1; index >= 0; index-- {
		closeErr = errors.Join(closeErr, s.closers[index].Close())
	}
	return closeErr
}

// 列举所有在查询范围的会话
func (s *ConversationService) List(ctx context.Context, query ConversationQuery) ([]ConversationRef, error) {
	if s == nil {
		return nil, fmt.Errorf("conversation service is required")
	}
	if err := query.Validate(); err != nil {
		return nil, fmt.Errorf("conversation query: %w", err)
	}
	scope := ConversationScope{Window: query.Window}
	refs := make([]ConversationRef, 0)
	for _, source := range query.Sources {
		provider, err := s.provider(ctx, source)
		if err != nil {
			return nil, err
		}
		providerRefs, err := provider.List(ctx, scope)
		if err != nil {
			return nil, fmt.Errorf("list %s conversations: %w", source, err)
		}
		s.rememberRefs(providerRefs)
		refs = append(refs, providerRefs...)
	}
	sort.Slice(refs, func(left, right int) bool {
		if refs[left].UpdatedAt.Equal(refs[right].UpdatedAt) {
			if refs[left].Source == refs[right].Source {
				return refs[left].ID < refs[right].ID
			}
			return refs[left].Source < refs[right].Source
		}
		return refs[left].UpdatedAt.After(refs[right].UpdatedAt)
	})
	return refs, nil
}

func (s *ConversationService) Read(ctx context.Context, key ConversationKey, window TimeWindow) (UnifiedConversation, error) {
	if s == nil {
		return UnifiedConversation{}, fmt.Errorf("conversation service is required")
	}
	if err := key.Validate(); err != nil {
		return UnifiedConversation{}, fmt.Errorf("conversation key: %w", err)
	}
	if err := window.Validate(); err != nil {
		return UnifiedConversation{}, fmt.Errorf("conversation window: %w", err)
	}
	scope := ConversationScope{Window: window}
	provider, err := s.provider(ctx, key.Source)
	if err != nil {
		return UnifiedConversation{}, err
	}
	ref, err := s.resolveRef(ctx, provider, key, scope)
	if err != nil {
		return UnifiedConversation{}, err
	}
	item, err := provider.Read(ctx, ref, scope)
	if err != nil {
		return UnifiedConversation{}, fmt.Errorf("read conversation %s: %w", conversationKeyString(key), err)
	}
	if item.WorkspaceDir == "" {
		item.WorkspaceDir = ref.WorkspaceDir
	}
	return item, nil
}

type ReadConversationPageRequest struct {
	Conversation ConversationKey `json:"conversation"`
	Window       TimeWindow      `json:"window"`
	PageToken    string          `json:"page_token,omitempty"`
}

func (r ReadConversationPageRequest) Validate() error {
	if err := r.Conversation.Validate(); err != nil {
		return err
	}
	if err := r.Window.Validate(); err != nil {
		return err
	}
	return nil
}

type ConversationPage struct {
	Conversation  ConversationKey       `json:"conversation"`
	Title         string                `json:"title"`
	WorkspaceDir  string                `json:"workspace_dir,omitempty"`
	Messages      []ConversationMessage `json:"messages"`
	NextPageToken string                `json:"next_page_token,omitempty"`
}

func (s *ConversationService) ReadPage(ctx context.Context, request ReadConversationPageRequest) (ConversationPage, error) {
	if s == nil {
		return ConversationPage{}, fmt.Errorf("conversation service is required")
	}
	if err := request.Validate(); err != nil {
		return ConversationPage{}, fmt.Errorf("read conversation page: %w", err)
	}
	provider, err := s.provider(ctx, request.Conversation.Source)
	if err != nil {
		return ConversationPage{}, err
	}
	ref, err := s.resolveRef(ctx, provider, request.Conversation, ConversationScope{Window: request.Window})
	if err != nil {
		return ConversationPage{}, err
	}
	paged, ok := provider.(PaginatedConversationProvider)
	if !ok {
		return ConversationPage{}, fmt.Errorf("conversation source %q does not support paginated reads", request.Conversation.Source)
	}
	providerPage, err := paged.ReadPage(ctx, ref, ConversationScope{Window: request.Window}, ProviderPageRequest{
		PageToken: request.PageToken,
		Limit:     ReadPageSize,
	})
	if err != nil {
		return ConversationPage{}, fmt.Errorf("read conversation page %s: %w", conversationKeyString(request.Conversation), err)
	}
	if len(providerPage.Messages) > ReadPageSize {
		return ConversationPage{}, fmt.Errorf("conversation source %q returned %d messages for page limit %d", request.Conversation.Source, len(providerPage.Messages), ReadPageSize)
	}
	return ConversationPage{
		Conversation:  request.Conversation,
		Title:         ref.Title,
		WorkspaceDir:  ref.WorkspaceDir,
		Messages:      append([]ConversationMessage(nil), providerPage.Messages...),
		NextPageToken: providerPage.NextPageToken,
	}, nil
}

func (s *ConversationService) resolveRef(ctx context.Context, provider ConversationProvider, key ConversationKey, scope ConversationScope) (ConversationRef, error) {
	identity := conversationKeyString(key)
	s.mu.Lock()
	ref, exists := s.refs[identity]
	s.mu.Unlock()
	if exists {
		return ref, nil
	}
	refs, err := provider.List(ctx, scope)
	if err != nil {
		return ConversationRef{}, fmt.Errorf("resolve %s conversations: %w", key.Source, err)
	}
	s.rememberRefs(refs)
	for _, candidate := range refs {
		if conversationKeyString(candidate.Key()) == identity {
			return candidate, nil
		}
	}
	return ConversationRef{}, fmt.Errorf("conversation %s was not found in the requested time range", identity)
}

func (s *ConversationService) rememberRefs(refs []ConversationRef) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, ref := range refs {
		s.refs[conversationKeyString(ref.Key())] = ref
	}
}

func (s *ConversationService) provider(ctx context.Context, source ConversationSource) (ConversationProvider, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return nil, fmt.Errorf("conversation service is closed")
	}
	if provider := s.providers[source]; provider != nil {
		return provider, nil
	}
	loader := s.loaders[source]
	if loader == nil {
		return nil, fmt.Errorf("conversation source %q is not available", source)
	}
	provider, closer, err := loader(ctx)
	if err != nil {
		return nil, fmt.Errorf("open %s conversation reader: %w", source, err)
	}
	if provider == nil || provider.Source() != source {
		if closer != nil {
			_ = closer.Close()
		}
		return nil, fmt.Errorf("conversation reader for %q returned the wrong provider", source)
	}
	s.providers[source] = provider
	if closer != nil {
		s.closers = append(s.closers, closer)
	}
	return provider, nil
}

func conversationKeyString(key ConversationKey) string {
	return string(key.Source) + ":" + key.ID
}
