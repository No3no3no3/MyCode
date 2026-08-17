package conversation

import (
	"fmt"
	"strings"
	"time"
)

type ConversationSource string

const (
	SourceCodex      ConversationSource = "codex"
	SourceChatGPT    ConversationSource = "chatgpt"
	SourceClaudeCode ConversationSource = "claude_code"
)

type MessageRole string

const (
	RoleUser      MessageRole = "user"
	RoleAssistant MessageRole = "assistant"
	RoleSystem    MessageRole = "system"
)

// UnifiedConversation 是 Provider 在指定 Scope 内读取并归一化后的消息集合；
// 它不承诺包含该会话在来源中的整段完整历史。
type UnifiedConversation struct {
	ID           string                `json:"id"`
	Source       ConversationSource    `json:"source"`
	Title        string                `json:"title"`
	WorkspaceDir string                `json:"workspace_dir,omitempty"`
	Messages     []ConversationMessage `json:"messages"`
}

// 单条对话消息
type ConversationMessage struct {
	MessageID  string      `json:"message_id,omitempty"`
	Role       MessageRole `json:"role"`
	Content    string      `json:"content"`
	OccurredAt time.Time   `json:"occurred_at,omitempty"`
}

func (c UnifiedConversation) Validate() error {
	if strings.TrimSpace(c.ID) == "" {
		return fmt.Errorf("conversation id is required")
	}
	if err := validateConversationSource(c.Source); err != nil {
		return err
	}
	if strings.TrimSpace(c.Title) == "" {
		return fmt.Errorf("conversation title is required")
	}
	if len(c.Messages) == 0 {
		return fmt.Errorf("conversation messages are required")
	}
	for index, message := range c.Messages {
		if message.MessageID != "" {
			if err := validateProviderID("message id", message.MessageID); err != nil {
				return fmt.Errorf("messages[%d]: %w", index, err)
			}
		}
		switch message.Role {
		case RoleUser, RoleAssistant, RoleSystem:
		default:
			return fmt.Errorf("messages[%d] has unsupported role %q", index, message.Role)
		}
		if strings.TrimSpace(message.Content) == "" {
			return fmt.Errorf("messages[%d] content is required", index)
		}
	}
	return nil
}

// ValidateMessageIdentity verifies the stronger identity contract required by
// the chunk structuring pipeline. Validate intentionally remains usable for
// hand-written contract values; ConversationProviders and the window builder
// must call this method before messages enter the Structurer.
func (c UnifiedConversation) ValidateMessageIdentity() error {
	if err := c.Validate(); err != nil {
		return err
	}
	seen := make(map[string]int, len(c.Messages))
	for index, message := range c.Messages {
		if err := validateProviderID("message id", message.MessageID); err != nil {
			return fmt.Errorf("messages[%d]: %w", index, err)
		}
		key := SourceMessageRef{
			Source:         c.Source,
			ConversationID: c.ID,
			MessageID:      message.MessageID,
		}.Key()
		if previous, exists := seen[key]; exists {
			return fmt.Errorf("messages[%d] duplicates source message key %q from messages[%d]", index, key, previous)
		}
		seen[key] = index
	}
	return nil
}

// SourceMessageRef retains the provider-owned identity of one source message.
// ConversationID is context for retrieval and audit; the stable message key is
// source + messageID, provided MessageID is unique within that provider.
type SourceMessageRef struct {
	Source         ConversationSource `json:"source"`
	ConversationID string             `json:"conversation_id"`
	MessageID      string             `json:"message_id"`
}

func (r SourceMessageRef) Validate() error {
	if err := validateConversationSource(r.Source); err != nil {
		return err
	}
	if err := validateProviderID("conversation id", r.ConversationID); err != nil {
		return err
	}
	return validateProviderID("message id", r.MessageID)
}

func (r SourceMessageRef) Key() string {
	return string(r.Source) + ":" + r.MessageID
}

func validateConversationSource(source ConversationSource) error {
	switch source {
	case SourceCodex, SourceChatGPT, SourceClaudeCode:
		return nil
	default:
		return fmt.Errorf("unsupported conversation source %q", source)
	}
}

func validateProviderID(name, value string) error {
	if value == "" || strings.TrimSpace(value) != value {
		return fmt.Errorf("%s is required and must not contain surrounding whitespace", name)
	}
	if strings.ContainsAny(value, "\r\n") {
		return fmt.Errorf("%s must be a single line", name)
	}
	return nil
}
