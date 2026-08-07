package processing

import (
	"fmt"
	"strings"
	"time"

	knowledge "mycode/internal/knowledge/markdown"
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
	if strings.TrimSpace(d.Name) != d.Name || strings.ContainsAny(d.Name, "\r\n") {
		return fmt.Errorf("destination name must be a trimmed single line")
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

// StructuredKnowledgeRecord is the semantic output of Record Synthesizer for
// one independently maintained Unit. Source identity remains in Fragment Store
// and ProcessingReceipt instead of being copied into this user-facing record.
type StructuredKnowledgeRecord struct {
	Title       string      `json:"title"`
	Summary     string      `json:"summary"`
	Destination Destination `json:"destination"`
	UnitTitle   string      `json:"unit_title"`

	Knowledge []string   `json:"knowledge"`
	Decisions []Decision `json:"decisions"`
	Tasks     []Task     `json:"tasks"`
	Progress  []string   `json:"progress"`
	Questions []string   `json:"questions"`
}

func (r StructuredKnowledgeRecord) Validate() error {
	if strings.TrimSpace(r.Title) == "" {
		return fmt.Errorf("record title is required")
	}
	if strings.ContainsAny(r.Title, "\r\n") {
		return fmt.Errorf("record title must be a single line")
	}
	if strings.TrimSpace(r.Summary) == "" {
		return fmt.Errorf("record summary is required")
	}
	if err := r.Destination.Validate(); err != nil {
		return err
	}
	if err := validateUnitTitle(r.UnitTitle); err != nil {
		return err
	}
	if r.Destination.Type == DestinationTopic && (len(r.Decisions) > 0 || len(r.Tasks) > 0 || len(r.Progress) > 0) {
		return fmt.Errorf("topic record must not contain decisions, tasks, or progress")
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

func validateUnitTitle(value string) error {
	if strings.TrimSpace(value) == "" {
		return fmt.Errorf("unit title is required")
	}
	if strings.TrimSpace(value) != value {
		return fmt.Errorf("unit title must not contain surrounding whitespace")
	}
	if strings.ContainsAny(value, "\r\n") {
		return fmt.Errorf("unit title must be a single line")
	}
	return nil
}

type MarkdownAction string

const (
	MarkdownAppend  MarkdownAction = "append"
	MarkdownReplace MarkdownAction = "replace"
	MarkdownRemove  MarkdownAction = "remove"
)

type MarkdownUpdatePlan struct {
	FilePath    string              `json:"file_path"`
	CreateTitle string              `json:"create_title,omitempty"`
	Operations  []MarkdownOperation `json:"operations"`
}

type MarkdownOperation struct {
	Section        knowledge.MarkdownSection `json:"section"`
	Subheading     string                    `json:"subheading,omitempty"`
	Action         MarkdownAction            `json:"action"`
	ItemID         string                    `json:"item_id,omitempty"`
	TargetItemID   string                    `json:"target_item_id,omitempty"`
	Content        string                    `json:"content,omitempty"`
	Reason         string                    `json:"reason,omitempty"`
	DecisionStatus DecisionStatus            `json:"decision_status,omitempty"`
	TaskStatus     TaskStatus                `json:"task_status,omitempty"`
}

func (p MarkdownUpdatePlan) Validate() error {
	noteType, err := knowledge.ParseNoteRelativePath(p.FilePath)
	if err != nil {
		return fmt.Errorf("markdown file_path: %w", err)
	}
	if len(p.Operations) == 0 {
		return fmt.Errorf("markdown operations are required")
	}
	if p.CreateTitle != "" {
		if strings.TrimSpace(p.CreateTitle) == "" {
			return fmt.Errorf("markdown create_title must not be blank")
		}
		if strings.ContainsAny(p.CreateTitle, "\r\n") {
			return fmt.Errorf("markdown create_title must be a single line")
		}
	}
	touchedItems := map[string]int{}
	for index, operation := range p.Operations {
		if err := operation.Validate(); err != nil {
			return fmt.Errorf("operations[%d]: %w", index, err)
		}
		if err := knowledge.ValidateSection(noteType, operation.Section); err != nil {
			return fmt.Errorf("operations[%d]: %w", index, err)
		}
		itemID := strings.TrimSpace(operation.ItemID)
		if itemID == "" {
			itemID = strings.TrimSpace(operation.TargetItemID)
		}
		if previous, exists := touchedItems[itemID]; exists {
			return fmt.Errorf("operations[%d]: item %q is already modified by operations[%d]", index, itemID, previous)
		}
		touchedItems[itemID] = index
	}
	return nil
}

func (o MarkdownOperation) Validate() error {
	if err := o.Section.Validate(); err != nil {
		return err
	}
	if o.Section == knowledge.SectionOverview {
		if o.Subheading != "" {
			return fmt.Errorf("subheading is not allowed for overview")
		}
	} else if o.Action != MarkdownRemove {
		if err := validateUnitTitle(o.Subheading); err != nil {
			return fmt.Errorf("subheading: %w", err)
		}
	} else if o.Subheading != "" {
		if err := validateUnitTitle(o.Subheading); err != nil {
			return fmt.Errorf("subheading: %w", err)
		}
	}
	switch o.Action {
	case MarkdownAppend:
		if strings.TrimSpace(o.ItemID) == "" {
			return fmt.Errorf("item_id is required for append")
		}
		if err := validateManagedItemID(o.ItemID); err != nil {
			return fmt.Errorf("item_id: %w", err)
		}
		if o.ItemID == knowledge.SummaryItemID {
			return fmt.Errorf("summary item cannot be appended")
		}
		if strings.TrimSpace(o.TargetItemID) != "" {
			return fmt.Errorf("target_item_id is not allowed for append")
		}
		if strings.TrimSpace(o.Content) == "" {
			return fmt.Errorf("content is required for append")
		}
	case MarkdownReplace:
		if strings.TrimSpace(o.ItemID) != "" {
			return fmt.Errorf("item_id is not allowed for replace")
		}
		if strings.TrimSpace(o.TargetItemID) == "" {
			return fmt.Errorf("target_item_id is required for replace")
		}
		if err := validateManagedItemID(o.TargetItemID); err != nil {
			return fmt.Errorf("target_item_id: %w", err)
		}
		if strings.TrimSpace(o.Content) == "" {
			return fmt.Errorf("content is required for replace")
		}
	case MarkdownRemove:
		if strings.TrimSpace(o.ItemID) != "" {
			return fmt.Errorf("item_id is not allowed for remove")
		}
		if strings.TrimSpace(o.TargetItemID) == "" {
			return fmt.Errorf("target_item_id is required for remove")
		}
		if err := validateManagedItemID(o.TargetItemID); err != nil {
			return fmt.Errorf("target_item_id: %w", err)
		}
		if strings.TrimSpace(o.Content) != "" {
			return fmt.Errorf("content is not allowed for remove")
		}
	default:
		return fmt.Errorf("unsupported markdown action %q", o.Action)
	}
	return o.validateSemanticFields()
}

func (o MarkdownOperation) validateSemanticFields() error {
	if o.Action == MarkdownRemove {
		if o.Section == knowledge.SectionOverview || o.TargetItemID == knowledge.SummaryItemID {
			return fmt.Errorf("overview summary cannot be removed")
		}
		if o.Reason != "" || o.DecisionStatus != "" || o.TaskStatus != "" {
			return fmt.Errorf("semantic fields are not allowed for remove")
		}
		return nil
	}

	switch o.Section {
	case knowledge.SectionOverview:
		if o.Action != MarkdownReplace || o.TargetItemID != knowledge.SummaryItemID {
			return fmt.Errorf("overview must replace the stable summary item")
		}
		if o.Reason != "" || o.DecisionStatus != "" || o.TaskStatus != "" {
			return fmt.Errorf("semantic fields are not allowed for overview")
		}
	case knowledge.SectionDecisions:
		if o.TargetItemID == knowledge.SummaryItemID {
			return fmt.Errorf("summary item belongs to overview")
		}
		if err := (Decision{Content: o.Content, Reason: o.Reason, Status: o.DecisionStatus}).Validate(); err != nil {
			return err
		}
		if o.TaskStatus != "" {
			return fmt.Errorf("task_status is not allowed for decisions")
		}
	case knowledge.SectionTasks:
		if o.TargetItemID == knowledge.SummaryItemID {
			return fmt.Errorf("summary item belongs to overview")
		}
		if err := (Task{Content: o.Content, Status: o.TaskStatus}).Validate(); err != nil {
			return err
		}
		if o.Reason != "" || o.DecisionStatus != "" {
			return fmt.Errorf("decision fields are not allowed for tasks")
		}
	default:
		if o.TargetItemID == knowledge.SummaryItemID {
			return fmt.Errorf("summary item belongs to overview")
		}
		if o.Reason != "" || o.DecisionStatus != "" || o.TaskStatus != "" {
			return fmt.Errorf("semantic fields are not allowed for section %q", o.Section)
		}
	}
	return nil
}

func validateManagedItemID(itemID string) error {
	if itemID == "" || strings.TrimSpace(itemID) != itemID {
		return fmt.Errorf("managed item ID is required and must not contain surrounding whitespace")
	}
	for _, character := range itemID {
		if (character >= 'a' && character <= 'z') ||
			(character >= 'A' && character <= 'Z') ||
			(character >= '0' && character <= '9') ||
			character == '-' || character == '_' {
			continue
		}
		return fmt.Errorf("managed item ID contains unsupported character %q", character)
	}
	return nil
}

type ProcessingStatus string

const (
	ProcessingCompleted ProcessingStatus = "completed"
	ProcessingFailed    ProcessingStatus = "failed"
)

type WrittenItemRef struct {
	FilePath string                    `json:"file_path"`
	ItemID   string                    `json:"item_id"`
	Section  knowledge.MarkdownSection `json:"section"`
}

func (r WrittenItemRef) Validate() error {
	noteType, err := knowledge.ParseNoteRelativePath(r.FilePath)
	if err != nil {
		return fmt.Errorf("written file_path: %w", err)
	}
	if strings.TrimSpace(r.ItemID) == "" {
		return fmt.Errorf("written item_id is required")
	}
	if err := knowledge.ValidateSection(noteType, r.Section); err != nil {
		return fmt.Errorf("written section: %w", err)
	}
	return nil
}

type ProcessingReceipt struct {
	ProcessingKey string             `json:"processing_key"`
	Status        ProcessingStatus   `json:"status"`
	Versions      ProcessingVersions `json:"versions,omitempty"`
	Writes        []WrittenItemRef   `json:"writes"`
	ProcessedAt   time.Time          `json:"processed_at"`
}

func (r ProcessingReceipt) Validate() error {
	if strings.TrimSpace(r.ProcessingKey) == "" {
		return fmt.Errorf("processing key is required")
	}
	switch r.Status {
	case ProcessingCompleted, ProcessingFailed:
	default:
		return fmt.Errorf("unsupported processing status %q", r.Status)
	}
	if r.ProcessedAt.IsZero() {
		return fmt.Errorf("processed_at is required")
	}
	if !r.Versions.IsZero() {
		if err := r.Versions.Validate(); err != nil {
			return fmt.Errorf("versions: %w", err)
		}
	}
	for index, write := range r.Writes {
		if err := write.Validate(); err != nil {
			return fmt.Errorf("writes[%d]: %w", index, err)
		}
	}
	return nil
}

// ProcessingVersions records the semantic versions of the stages that can
// change persisted evidence or knowledge. It belongs to the receipt, not to a
// user-facing Markdown frontmatter block.
type ProcessingVersions struct {
	Structurer  string `json:"structurer"`
	Grouper     string `json:"grouper"`
	Updater     string `json:"updater"`
	Synthesizer string `json:"synthesizer"`
}

func (v ProcessingVersions) IsZero() bool {
	return v == (ProcessingVersions{})
}

func (v ProcessingVersions) Validate() error {
	values := []struct {
		name  string
		value string
	}{
		{"structurer", v.Structurer},
		{"grouper", v.Grouper},
		{"updater", v.Updater},
		{"synthesizer", v.Synthesizer},
	}
	for _, item := range values {
		if strings.TrimSpace(item.value) == "" {
			return fmt.Errorf("%s version is required", item.name)
		}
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
