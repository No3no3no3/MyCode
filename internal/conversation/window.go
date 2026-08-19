package conversation

import (
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"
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
	DefaultTurnWindowRunes   = 12000
)

var ErrNoCompleteTurns = errors.New("conversation contains no complete user-assistant turn")

// ConversationTurn 由一次完整的用户请求以及随后的一条或多条助手最终消息组成
// 其 ID 即为用户消息的源消息键
type ConversationTurn struct {
	ID       string                `json:"id"`
	Index    int                   `json:"index"`
	Messages []ConversationMessage `json:"messages"`
}

// OccurredAt returns the source time of the user message that started the
// turn. A zero value means the provider did not expose a reliable time.
func (t ConversationTurn) OccurredAt() time.Time {
	if len(t.Messages) == 0 || t.Messages[0].Role != RoleUser {
		return time.Time{}
	}
	return t.Messages[0].OccurredAt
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

// Validate owns the source-neutral structural guarantees required by every
// downstream consumer of a window. Semantic extraction rules stay outside the
// conversation package.
func (w ConversationWindow) Validate() error {
	if err := validateConversationSource(w.Source); err != nil {
		return err
	}
	if err := validateProviderID("conversation id", w.ConversationID); err != nil {
		return err
	}
	if strings.TrimSpace(w.ConversationTitle) == "" {
		return fmt.Errorf("conversation title is required")
	}
	if w.Index < 0 {
		return fmt.Errorf("window index must not be negative")
	}
	if len(w.Turns) == 0 {
		return fmt.Errorf("turns are required")
	}

	seenTurns := make(map[string]struct{}, len(w.Turns))
	seenMessages := make(map[string]struct{})
	for turnIndex, turn := range w.Turns {
		if strings.TrimSpace(turn.ID) == "" {
			return fmt.Errorf("turns[%d].id is required", turnIndex)
		}
		if _, duplicate := seenTurns[turn.ID]; duplicate {
			return fmt.Errorf("turns[%d] duplicates turn id %q", turnIndex, turn.ID)
		}
		seenTurns[turn.ID] = struct{}{}
		if len(turn.Messages) < 2 || turn.Messages[0].Role != RoleUser {
			return fmt.Errorf("turns[%d] must contain one user message followed by assistant messages", turnIndex)
		}
		for messageIndex, item := range turn.Messages {
			expectedRole := RoleAssistant
			if messageIndex == 0 {
				expectedRole = RoleUser
			}
			if item.Role != expectedRole {
				return fmt.Errorf("turns[%d].messages[%d] has role %q, want %q", turnIndex, messageIndex, item.Role, expectedRole)
			}
			if strings.TrimSpace(item.Content) == "" {
				return fmt.Errorf("turns[%d].messages[%d].content is required", turnIndex, messageIndex)
			}
			ref := SourceMessageRef{Source: w.Source, ConversationID: w.ConversationID, MessageID: item.MessageID}
			if err := ref.Validate(); err != nil {
				return fmt.Errorf("turns[%d].messages[%d]: %w", turnIndex, messageIndex, err)
			}
			if _, exists := seenMessages[ref.Key()]; exists {
				return fmt.Errorf("turns[%d].messages[%d] duplicates source message %q", turnIndex, messageIndex, ref.Key())
			}
			seenMessages[ref.Key()] = struct{}{}
		}
	}
	return nil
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
			Index:    len(turns),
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

// BuildDefaultConversationWindows 创建由完整的“用户-助手”轮次（Turns）组成的滑动窗口，并保留末尾可能存在的剩余片段
func BuildDefaultConversationWindows(conversation UnifiedConversation) ([]ConversationWindow, error) {
	return BuildConversationWindowsWithRuneLimit(conversation, DefaultTurnWindowSize, DefaultTurnWindowOverlap, DefaultTurnWindowRunes)
}

// BuildConversationWindows creates sliding windows and retains a final partial
// window. For size=6 and overlap=1, the ranges are 1-6, 6-11, 11-16.
func BuildConversationWindows(conversation UnifiedConversation, size, overlap int) ([]ConversationWindow, error) {
	return BuildConversationWindowsWithRuneLimit(conversation, size, overlap, 0)
}

// BuildConversationWindowsWithRuneLimit preserves complete Turns while also
// bounding model input size. A single Turn larger than maxRunes is kept whole
// in its own Window; overlap is dropped when retaining it would prevent the
// next Window from including any new Turn. maxRunes=0 disables the rune limit.
func BuildConversationWindowsWithRuneLimit(conversation UnifiedConversation, size, overlap, maxRunes int) ([]ConversationWindow, error) {
	if size <= 0 {
		return nil, fmt.Errorf("turn window size must be positive")
	}
	if overlap < 0 || overlap >= size {
		return nil, fmt.Errorf("turn window overlap must be between zero and size-1")
	}
	if maxRunes < 0 {
		return nil, fmt.Errorf("turn window rune limit must not be negative")
	}
	turns, err := BuildConversationTurns(conversation)
	if err != nil {
		return nil, err
	}

	windows := make([]ConversationWindow, 0, (len(turns)+size-1)/size)
	for start := 0; start < len(turns); {
		end := start
		windowRunes := 0
		for end < len(turns) && end-start < size {
			turnRunes := conversationTurnRunes(turns[end])
			if end > start && maxRunes > 0 && windowRunes+turnRunes > maxRunes {
				break
			}
			windowRunes += turnRunes
			end++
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
		nextStart := end - overlap
		if nextStart <= start {
			nextStart = end
		}
		if maxRunes > 0 && nextStart < end {
			nextRunes := conversationTurnRunes(turns[end])
			for index := nextStart; index < end; index++ {
				nextRunes += conversationTurnRunes(turns[index])
			}
			if nextRunes > maxRunes {
				nextStart = end
			}
		}
		start = nextStart
	}
	return windows, nil
}

func conversationTurnRunes(turn ConversationTurn) int {
	total := 0
	for _, item := range turn.Messages {
		total += utf8.RuneCountInString(item.Content)
	}
	return total
}
