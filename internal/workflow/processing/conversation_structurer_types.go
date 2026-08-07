package processing

import (
	"context"
	"errors"

	"mycode/internal/core/message"
)

const (
	ConversationStructurerVersion = "conversation-structurer-v1"
	structurerStageName           = "conversation structuring"
)

var ErrNoUnitFragments = errors.New("conversation window contains no durable unit fragments")

var (
	ErrStructurerRefused   = errors.New("conversation structurer output refused")
	ErrStructurerTruncated = errors.New("conversation structurer output truncated")
)

// ConversationStructurer converts one bounded conversation window into one or
// more independent semantic units. It does not group across windows, update an
// Evidence Note, or synthesize a final knowledge record.
type ConversationStructurer interface {
	Version() string
	Structure(context.Context, ConversationWindow) ([]UnitFragment, error)
}

type Structurer struct {
	generator message.StructuredGenerator
}

func NewConversationStructurer(generator message.StructuredGenerator) (*Structurer, error) {
	if generator == nil {
		return nil, errors.New("conversation structurer generator is required")
	}
	return &Structurer{generator: generator}, nil
}

func (s *Structurer) Version() string {
	return ConversationStructurerVersion
}

type structurerStageInput struct {
	Source            ConversationSource      `json:"source"`
	ConversationID    string                  `json:"conversation_id"`
	ConversationTitle string                  `json:"conversation_title"`
	WindowIndex       int                     `json:"window_index"`
	Turns             []indexedStructurerTurn `json:"turns"`
}

type indexedStructurerTurn struct {
	TurnID   string                     `json:"turn_id"`
	Messages []indexedStructurerMessage `json:"messages"`
}

type indexedStructurerMessage struct {
	MessageIndex int         `json:"message_index"`
	MessageID    string      `json:"message_id"`
	Role         MessageRole `json:"role"`
	Content      string      `json:"content"`
}

type evidenceRef struct {
	MessageIndex int    `json:"message_index"`
	Quote        string `json:"quote"`
}

type rawStructurerText struct {
	Content string        `json:"content"`
	Refs    []evidenceRef `json:"refs"`
}

type rawStructurerDecision struct {
	Content     string         `json:"content"`
	Reason      string         `json:"reason"`
	Status      DecisionStatus `json:"status"`
	ContentRefs []evidenceRef  `json:"content_refs"`
	StatusRefs  []evidenceRef  `json:"status_refs"`
	ReasonRefs  []evidenceRef  `json:"reason_refs"`
}

type rawStructurerTask struct {
	Content     string        `json:"content"`
	Status      TaskStatus    `json:"status"`
	ContentRefs []evidenceRef `json:"content_refs"`
	StatusRefs  []evidenceRef `json:"status_refs"`
}

type rawUnitFragment struct {
	Destination Destination             `json:"destination"`
	UnitTitle   string                  `json:"unit_title"`
	Summary     string                  `json:"summary"`
	Knowledge   []rawStructurerText     `json:"knowledge"`
	Decisions   []rawStructurerDecision `json:"decisions"`
	Tasks       []rawStructurerTask     `json:"tasks"`
	Progress    []rawStructurerText     `json:"progress"`
	Questions   []rawStructurerText     `json:"questions"`
}

type rawStructurerOutput struct {
	Units []rawUnitFragment `json:"units"`
}
