package claudecode

import (
	"context"
	"fmt"
	"sort"
	"strings"

	"mycode/internal/workflow/processing"
)

type Provider struct {
	sessions    SessionClient
	transcripts TranscriptIndex
}

func NewProvider(sessions SessionClient, transcripts TranscriptIndex) *Provider {
	return &Provider{sessions: sessions, transcripts: transcripts}
}

func (p *Provider) Source() processing.ConversationSource {
	return processing.SourceClaudeCode
}

func (p *Provider) List(ctx context.Context, scope processing.ConversationScope) ([]processing.ConversationRef, error) {
	if err := scope.Validate(); err != nil {
		return nil, fmt.Errorf("Claude conversation scope: %w", err)
	}
	if p == nil || p.sessions == nil {
		return nil, fmt.Errorf("Claude session client is required")
	}
	sessions, err := p.sessions.ListSessions(ctx, scope.ProjectDir)
	if err != nil {
		return nil, fmt.Errorf("list Claude sessions: %w", err)
	}
	refs := make([]processing.ConversationRef, 0, len(sessions))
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
		refs = append(refs, processing.ConversationRef{
			Source:    processing.SourceClaudeCode,
			ID:        session.ID,
			Title:     sessionTitle(session),
			CreatedAt: session.CreatedAt,
			UpdatedAt: session.LastModified,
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

func (p *Provider) Read(ctx context.Context, ref processing.ConversationRef, scope processing.ConversationScope) (processing.UnifiedConversation, error) {
	if err := scope.Validate(); err != nil {
		return processing.UnifiedConversation{}, fmt.Errorf("Claude conversation scope: %w", err)
	}
	if err := ref.Validate(); err != nil {
		return processing.UnifiedConversation{}, fmt.Errorf("Claude conversation reference: %w", err)
	}
	if ref.Source != processing.SourceClaudeCode {
		return processing.UnifiedConversation{}, fmt.Errorf("Claude provider cannot read source %q", ref.Source)
	}
	if p == nil || p.sessions == nil || p.transcripts == nil {
		return processing.UnifiedConversation{}, fmt.Errorf("Claude session client and transcript index are required")
	}

	messages, err := p.sessions.GetSessionMessages(ctx, ref.ID, scope.ProjectDir)
	if err != nil {
		return processing.UnifiedConversation{}, fmt.Errorf("read Claude SDK messages for session %q: %w", ref.ID, err)
	}
	if len(messages) == 0 {
		return processing.UnifiedConversation{}, fmt.Errorf("Claude session %q: %w", ref.ID, processing.ErrNoMessagesInWindow)
	}
	index, err := p.transcripts.Load(ctx, ref.ID)
	if err != nil {
		return processing.UnifiedConversation{}, fmt.Errorf("read Claude transcript index for session %q: %w", ref.ID, err)
	}

	unified := make([]processing.ConversationMessage, 0, len(messages))
	for position, message := range messages {
		role, supported := messageRole(message.Type)
		if !supported {
			continue
		}
		if strings.TrimSpace(message.UUID) == "" {
			return processing.UnifiedConversation{}, fmt.Errorf("Claude SDK message %d is missing uuid", position)
		}
		entry, exists := index[message.UUID]
		if !exists {
			return processing.UnifiedConversation{}, fmt.Errorf("Claude SDK message uuid %q has no transcript timestamp", message.UUID)
		}
		if entry.IsSidechain || entry.HasToolResult || entry.ParentToolUseID != "" || message.ParentToolUseID != "" {
			continue
		}
		if !scope.Window.Contains(entry.Timestamp) {
			continue
		}
		content := textContent(message.Message.Content)
		if content == "" {
			continue
		}
		unified = append(unified, processing.ConversationMessage{MessageID: message.UUID, Role: role, Content: content, OccurredAt: entry.Timestamp})
	}
	if len(unified) == 0 {
		return processing.UnifiedConversation{}, fmt.Errorf("Claude session %q: %w", ref.ID, processing.ErrNoMessagesInWindow)
	}
	conversation := processing.UnifiedConversation{
		ID:       ref.ID,
		Source:   processing.SourceClaudeCode,
		Title:    ref.Title,
		Messages: unified,
	}
	if err := conversation.ValidateMessageIdentity(); err != nil {
		return processing.UnifiedConversation{}, fmt.Errorf("unified Claude conversation: %w", err)
	}
	return conversation, nil
}

func sessionTitle(session Session) string {
	for _, candidate := range []string{session.CustomTitle, session.Summary, session.FirstPrompt, session.ID} {
		if title := strings.TrimSpace(candidate); title != "" {
			return title
		}
	}
	return session.ID
}

func messageRole(messageType string) (processing.MessageRole, bool) {
	switch messageType {
	case "user":
		return processing.RoleUser, true
	case "assistant":
		return processing.RoleAssistant, true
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

var _ processing.ConversationProvider = (*Provider)(nil)
