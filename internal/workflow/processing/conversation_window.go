package processing

import (
	"errors"
	"fmt"
)

/**
构建完整 User→Assistant Turn
默认按 6 Turn 分窗、重叠 1 Turn
Turn ID 使用用户消息的 source:messageID
排除孤立 Assistant、未完成 User、System 消息
*/

const (
	DefaultTurnWindowSize    = 6
	DefaultTurnWindowOverlap = 1
)

var ErrNoCompleteTurns = errors.New("conversation contains no complete user-assistant turn")

// ConversationTurn 由一次完整的用户请求以及随后的一条或多条助手最终消息组成
// 其 ID 即为用户消息的源消息键
type ConversationTurn struct {
	ID       string                `json:"id"`
	Messages []ConversationMessage `json:"messages"`
}

// ConversationWindow is the provider-neutral input boundary for one Chunk
// Structurer call. Index is only its position in this processing run; evidence
// identity always comes from the messages inside Turns.
type ConversationWindow struct {
	Source            ConversationSource `json:"source"`
	ConversationID    string             `json:"conversation_id"`
	ConversationTitle string             `json:"conversation_title"`
	Index             int                `json:"index"`
	Turns             []ConversationTurn `json:"turns"`
}

// BuildConversationTurns keeps only complete user-assistant exchanges.
// Orphan assistant messages and an unfinished final user message can occur at
// a time-window boundary and are deliberately excluded rather than sent as an
// incomplete Turn to the model.
func BuildConversationTurns(conversation UnifiedConversation) ([]ConversationTurn, error) {
	if err := conversation.ValidateMessageIdentity(); err != nil {
		return nil, fmt.Errorf("conversation: %w", err)
	}

	turns := make([]ConversationTurn, 0)
	var pending []ConversationMessage
	assistantCount := 0
	flush := func() {
		if len(pending) == 0 || assistantCount == 0 {
			return
		}
		user := pending[0]
		turns = append(turns, ConversationTurn{
			ID: SourceMessageRef{
				Source:         conversation.Source,
				ConversationID: conversation.ID,
				MessageID:      user.MessageID,
			}.Key(),
			Messages: append([]ConversationMessage(nil), pending...),
		})
	}

	for _, message := range conversation.Messages {
		switch message.Role {
		case RoleUser:
			flush()
			pending = []ConversationMessage{message}
			assistantCount = 0
		case RoleAssistant:
			if len(pending) == 0 {
				continue
			}
			pending = append(pending, message)
			assistantCount++
		case RoleSystem:
			// Conversation title may guide routing, but system messages do not
			// become evidence inside a complete user-assistant Turn.
			continue
		}
	}
	flush()

	if len(turns) == 0 {
		return nil, ErrNoCompleteTurns
	}
	return turns, nil
}

func BuildDefaultConversationWindows(conversation UnifiedConversation) ([]ConversationWindow, error) {
	return BuildConversationWindows(conversation, DefaultTurnWindowSize, DefaultTurnWindowOverlap)
}

// BuildConversationWindows creates sliding windows and retains a final partial
// window. For size=6 and overlap=1, the ranges are 1-6, 6-11, 11-16.
func BuildConversationWindows(conversation UnifiedConversation, size, overlap int) ([]ConversationWindow, error) {
	if size <= 0 {
		return nil, fmt.Errorf("turn window size must be positive")
	}
	if overlap < 0 || overlap >= size {
		return nil, fmt.Errorf("turn window overlap must be between zero and size-1")
	}
	turns, err := BuildConversationTurns(conversation)
	if err != nil {
		return nil, err
	}

	step := size - overlap
	windows := make([]ConversationWindow, 0, (len(turns)+step-1)/step)
	for start := 0; start < len(turns); start += step {
		end := start + size
		if end > len(turns) {
			end = len(turns)
		}
		windows = append(windows, ConversationWindow{
			Source:            conversation.Source,
			ConversationID:    conversation.ID,
			ConversationTitle: conversation.Title,
			Index:             len(windows),
			Turns:             append([]ConversationTurn(nil), turns[start:end]...),
		})
		if end == len(turns) {
			break
		}
	}
	return windows, nil
}
