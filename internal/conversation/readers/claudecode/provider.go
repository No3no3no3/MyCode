package claudecode

import (
	"context"
	"fmt"
	"sort"
	"strconv"
	"strings"

	"mycode/internal/conversation"
)

type Provider struct {
	sessions    SessionClient
	transcripts TranscriptIndex
}

func NewProvider(sessions SessionClient, transcripts TranscriptIndex) *Provider {
	return &Provider{sessions: sessions, transcripts: transcripts}
}

func (p *Provider) Source() conversation.ConversationSource {
	return conversation.SourceClaudeCode
}

func (p *Provider) List(ctx context.Context, scope conversation.ConversationScope) ([]conversation.ConversationRef, error) {
	if err := scope.Validate(); err != nil {
		return nil, fmt.Errorf("Claude conversation scope: %w", err)
	}
	if p == nil || p.sessions == nil {
		return nil, fmt.Errorf("Claude session client is required")
	}
	sessions, err := p.sessions.ListSessions(ctx)
	if err != nil {
		return nil, fmt.Errorf("list Claude sessions: %w", err)
	}
	refs := make([]conversation.ConversationRef, 0, len(sessions))
	for _, session := range sessions {
		if strings.TrimSpace(session.ID) == "" {
			return nil, fmt.Errorf("Claude Agent SDK returned a session without an id")
		}
		if session.LastModified.IsZero() {
			return nil, fmt.Errorf("Claude Agent SDK session %q is missing lastModified", session.ID)
		}
		if session.LastModified.Before(scope.Window.Start) {
			continue
		}
		refs = append(refs, conversation.ConversationRef{
			Source:       conversation.SourceClaudeCode,
			ID:           session.ID,
			Title:        sessionTitle(session),
			CreatedAt:    session.CreatedAt,
			UpdatedAt:    session.LastModified,
			WorkspaceDir: session.CWD,
		})
	}
	sort.Slice(refs, func(left, right int) bool {
		if refs[left].UpdatedAt.Equal(refs[right].UpdatedAt) {
			return refs[left].ID < refs[right].ID
		}
		return refs[left].UpdatedAt.After(refs[right].UpdatedAt)
	})
	return refs, nil
}

func (p *Provider) Read(ctx context.Context, ref conversation.ConversationRef, scope conversation.ConversationScope) (conversation.UnifiedConversation, error) {
	if err := scope.Validate(); err != nil {
		return conversation.UnifiedConversation{}, fmt.Errorf("Claude conversation scope: %w", err)
	}
	if err := ref.Validate(); err != nil {
		return conversation.UnifiedConversation{}, fmt.Errorf("Claude conversation reference: %w", err)
	}
	if ref.Source != conversation.SourceClaudeCode {
		return conversation.UnifiedConversation{}, fmt.Errorf("Claude provider cannot read source %q", ref.Source)
	}
	if p == nil || p.sessions == nil || p.transcripts == nil {
		return conversation.UnifiedConversation{}, fmt.Errorf("Claude session client and transcript index are required")
	}

	messages, err := p.sessions.GetSessionMessages(ctx, ref.ID, SessionMessagesRequest{})
	if err != nil {
		return conversation.UnifiedConversation{}, fmt.Errorf("read Claude SDK messages for session %q: %w", ref.ID, err)
	}
	if len(messages) == 0 {
		return conversation.UnifiedConversation{}, fmt.Errorf("Claude session %q: %w", ref.ID, conversation.ErrNoMessagesInWindow)
	}
	index, err := p.transcripts.Load(ctx, ref.ID)
	if err != nil {
		return conversation.UnifiedConversation{}, fmt.Errorf("read Claude transcript index for session %q: %w", ref.ID, err)
	}

	unified, err := normalizeSessionMessages(messages, index, scope.Window)
	if err != nil {
		return conversation.UnifiedConversation{}, err
	}
	if len(unified) == 0 {
		return conversation.UnifiedConversation{}, fmt.Errorf("Claude session %q: %w", ref.ID, conversation.ErrNoMessagesInWindow)
	}
	normalized := conversation.UnifiedConversation{
		ID:           ref.ID,
		Source:       conversation.SourceClaudeCode,
		Title:        ref.Title,
		WorkspaceDir: ref.WorkspaceDir,
		Messages:     unified,
	}
	if err := normalized.ValidateMessageIdentity(); err != nil {
		return conversation.UnifiedConversation{}, fmt.Errorf("unified Claude conversation: %w", err)
	}
	return normalized, nil
}

func (p *Provider) ReadPage(ctx context.Context, ref conversation.ConversationRef, scope conversation.ConversationScope, request conversation.ProviderPageRequest) (conversation.ProviderConversationPage, error) {
	if err := scope.Validate(); err != nil {
		return conversation.ProviderConversationPage{}, fmt.Errorf("Claude conversation scope: %w", err)
	}
	if err := ref.Validate(); err != nil {
		return conversation.ProviderConversationPage{}, fmt.Errorf("Claude conversation reference: %w", err)
	}
	if ref.Source != conversation.SourceClaudeCode {
		return conversation.ProviderConversationPage{}, fmt.Errorf("Claude provider cannot read source %q", ref.Source)
	}
	if err := request.Validate(); err != nil {
		return conversation.ProviderConversationPage{}, err
	}
	if p == nil || p.sessions == nil || p.transcripts == nil {
		return conversation.ProviderConversationPage{}, fmt.Errorf("Claude session client and transcript index are required")
	}
	offset, err := decodeOffsetPageToken(request.PageToken)
	if err != nil {
		return conversation.ProviderConversationPage{}, err
	}
	messages, err := p.sessions.GetSessionMessages(ctx, ref.ID, SessionMessagesRequest{Limit: request.Limit, Offset: offset})
	if err != nil {
		return conversation.ProviderConversationPage{}, fmt.Errorf("read Claude SDK message page for session %q: %w", ref.ID, err)
	}
	page := conversation.ProviderConversationPage{Messages: []conversation.ConversationMessage{}}
	if len(messages) == 0 {
		return page, nil
	}
	index, err := p.transcripts.Load(ctx, ref.ID)
	if err != nil {
		return conversation.ProviderConversationPage{}, fmt.Errorf("read Claude transcript index for session %q: %w", ref.ID, err)
	}
	page.Messages, err = normalizeSessionMessages(messages, index, scope.Window)
	if err != nil {
		return conversation.ProviderConversationPage{}, err
	}
	if len(messages) == request.Limit {
		page.NextPageToken = strconv.Itoa(offset + len(messages))
	}
	return page, nil
}

func normalizeSessionMessages(messages []SessionMessage, index map[string]TranscriptEntry, window conversation.TimeWindow) ([]conversation.ConversationMessage, error) {
	unified := make([]conversation.ConversationMessage, 0, len(messages))
	for position, message := range messages {
		role, supported := messageRole(message.Type)
		if !supported {
			continue
		}
		if strings.TrimSpace(message.UUID) == "" {
			return nil, fmt.Errorf("Claude SDK message %d is missing uuid", position)
		}
		entry, exists := index[message.UUID]
		if !exists {
			return nil, fmt.Errorf("Claude SDK message uuid %q has no transcript timestamp", message.UUID)
		}
		if entry.IsSidechain || entry.HasToolResult || entry.ParentToolUseID != "" || message.ParentToolUseID != "" {
			continue
		}
		if !window.Contains(entry.Timestamp) {
			continue
		}
		content := textContent(message.Message.Content)
		if content == "" {
			continue
		}
		unified = append(unified, conversation.ConversationMessage{MessageID: message.UUID, Role: role, Content: content, OccurredAt: entry.Timestamp})
	}
	return unified, nil
}

func decodeOffsetPageToken(token string) (int, error) {
	if token == "" {
		return 0, nil
	}
	offset, err := strconv.Atoi(token)
	if err != nil || offset < 0 {
		return 0, fmt.Errorf("invalid Claude page token")
	}
	return offset, nil
}

func sessionTitle(session Session) string {
	for _, candidate := range []string{session.CustomTitle, session.Summary, session.FirstPrompt, session.ID} {
		if title := strings.TrimSpace(candidate); title != "" {
			return title
		}
	}
	return session.ID
}

func messageRole(messageType string) (conversation.MessageRole, bool) {
	switch messageType {
	case "user":
		return conversation.RoleUser, true
	case "assistant":
		return conversation.RoleAssistant, true
	default:
		return "", false
	}
}

func textContent(blocks []ContentBlock) string {
	parts := make([]string, 0, len(blocks))
	for _, block := range blocks {
		if block.Type != "text" {
			continue
		}
		if text := strings.TrimSpace(block.Text); text != "" {
			parts = append(parts, text)
		}
	}
	return strings.Join(parts, "\n")
}

var _ conversation.ConversationProvider = (*Provider)(nil)
var _ conversation.PaginatedConversationProvider = (*Provider)(nil)
