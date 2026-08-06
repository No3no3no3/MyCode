package processing

import (
	"fmt"
	"strings"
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

// 一段经过 Reader 统一后的完整 AI 对话
type UnifiedConversation struct {
	ID       string                `json:"id"`
	Source   ConversationSource    `json:"source"`
	Title    string                `json:"title"`
	Messages []ConversationMessage `json:"messages"`
}

// 单条对话消息
type ConversationMessage struct {
	MessageID string      `json:"message_id,omitempty"`
	Role      MessageRole `json:"role"`
	Content   string      `json:"content"`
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
// the chunk structuring pipeline. Validate intentionally continues to accept
// ID-less hand-written conversations used by the legacy Analyzer tests; real
// ConversationProviders and the window builder must call this method.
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

type DestinationType string

const (
	DestinationTopic   DestinationType = "topic"
	DestinationProject DestinationType = "project"
	DestinationInbox   DestinationType = "inbox"
)

// 知识容器
type Destination struct {
	Type DestinationType `json:"type"`
	Name string          `json:"name"`
}

func (d Destination) Validate() error {
	switch d.Type {
	case DestinationTopic, DestinationProject, DestinationInbox:
	default:
		return fmt.Errorf("unsupported destination type %q", d.Type)
	}
	if strings.TrimSpace(d.Name) == "" {
		return fmt.Errorf("destination name is required")
	}
	return nil
}

type DecisionStatus string

const (
	DecisionActive     DecisionStatus = "active"
	DecisionSuperseded DecisionStatus = "superseded"
	DecisionRejected   DecisionStatus = "rejected"
	DecisionRevoked    DecisionStatus = "revoked"
)

type Decision struct {
	Content string         `json:"content"`
	Reason  string         `json:"reason,omitempty"`
	Status  DecisionStatus `json:"status"`
}

func (d Decision) Validate() error {
	if strings.TrimSpace(d.Content) == "" {
		return fmt.Errorf("decision content is required")
	}
	if d.Reason != "" && strings.TrimSpace(d.Reason) == "" {
		return fmt.Errorf("decision reason must not be blank")
	}
	switch d.Status {
	case DecisionActive, DecisionSuperseded, DecisionRejected, DecisionRevoked:
	default:
		return fmt.Errorf("unsupported decision status %q", d.Status)
	}
	return nil
}

type TaskStatus string

const (
	TaskTodo       TaskStatus = "todo"
	TaskInProgress TaskStatus = "in_progress"
	TaskCompleted  TaskStatus = "completed"
	TaskCancelled  TaskStatus = "cancelled"
)

type Task struct {
	Content string     `json:"content"`
	Status  TaskStatus `json:"status"`
}

func (t Task) Validate() error {
	if strings.TrimSpace(t.Content) == "" {
		return fmt.Errorf("task content is required")
	}
	switch t.Status {
	case TaskTodo, TaskInProgress, TaskCompleted, TaskCancelled:
	default:
		return fmt.Errorf("unsupported task status %q", t.Status)
	}
	return nil
}

type StructuredConversationRecord struct {
	Title       string      `json:"title"`
	Summary     string      `json:"summary"`
	Destination Destination `json:"destination"`

	Knowledge []string   `json:"knowledge"`
	Decisions []Decision `json:"decisions"`
	Tasks     []Task     `json:"tasks"`
	Progress  []string   `json:"progress"`
	Questions []string   `json:"questions"`
}

func (r StructuredConversationRecord) Validate() error {
	if strings.TrimSpace(r.Title) == "" {
		return fmt.Errorf("record title is required")
	}
	if strings.TrimSpace(r.Summary) == "" {
		return fmt.Errorf("record summary is required")
	}
	if err := r.Destination.Validate(); err != nil {
		return err
	}
	groups := []struct {
		name  string
		items []string
	}{
		{"knowledge", r.Knowledge},
		{"progress", r.Progress},
		{"questions", r.Questions},
	}
	total := len(r.Decisions) + len(r.Tasks)
	for _, group := range groups {
		if err := validateItems(group.name, group.items); err != nil {
			return err
		}
		total += len(group.items)
	}
	for index, decision := range r.Decisions {
		if err := decision.Validate(); err != nil {
			return fmt.Errorf("decisions[%d]: %w", index, err)
		}
	}
	for index, task := range r.Tasks {
		if err := task.Validate(); err != nil {
			return fmt.Errorf("tasks[%d]: %w", index, err)
		}
	}
	if total == 0 {
		return fmt.Errorf("record must contain at least one extracted item")
	}
	return nil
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

func validateItems(name string, items []string) error {
	for index, item := range items {
		if strings.TrimSpace(item) == "" {
			return fmt.Errorf("%s[%d] must not be empty", name, index)
		}
	}
	return nil
}
