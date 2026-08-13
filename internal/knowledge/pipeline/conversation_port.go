package pipeline

import "mycode/internal/conversation"

// These aliases are the pipeline's input ports. The conversation package owns
// message identity, windowing, and source context; the pipeline only consumes
// those values and does not define a second copy of the contracts.
type (
	ConversationSource  = conversation.ConversationSource
	MessageRole         = conversation.MessageRole
	UnifiedConversation = conversation.UnifiedConversation
	ConversationMessage = conversation.ConversationMessage
	SourceMessageRef    = conversation.SourceMessageRef
	ConversationTurn    = conversation.ConversationTurn
	ConversationWindow  = conversation.ConversationWindow
	SourceTurnRef       = conversation.SourceTurnRef
	ConversationExcerpt = conversation.ConversationExcerpt
	BatchCorpus         = conversation.BatchCorpus
)

const (
	SourceCodex      = conversation.SourceCodex
	SourceChatGPT    = conversation.SourceChatGPT
	SourceClaudeCode = conversation.SourceClaudeCode
	RoleUser         = conversation.RoleUser
	RoleAssistant    = conversation.RoleAssistant
	RoleSystem       = conversation.RoleSystem
)

func NewBatchCorpus() *BatchCorpus {
	return conversation.NewBatchCorpus()
}

func BuildDefaultConversationWindows(value UnifiedConversation) ([]ConversationWindow, error) {
	return conversation.BuildDefaultConversationWindows(value)
}
