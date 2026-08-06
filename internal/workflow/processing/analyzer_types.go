package processing

import (
	"context"
	"errors"

	"mycode/internal/core/message"
)

// AnalyzerVersion identifies the prompts, schemas, and deterministic semantic
// rules that together define the V1 analyzer behavior.
const AnalyzerVersion = "conversation-analyzer-v1"

var (
	// ErrNoExtractableContent means that the conversation contains no durable
	// knowledge-base item. Callers should skip Markdown planning for this input.
	ErrNoExtractableContent = errors.New("conversation contains no extractable content")
	// ErrAnalyzerRefused means that a model explicitly refused a structured
	// analyzer stage. A refusal is not malformed JSON and must not be repaired as
	// if it were one.
	ErrAnalyzerRefused = errors.New("conversation analyzer structured output refused")
	// ErrAnalyzerTruncated means that a structured response ended before it was
	// complete. Partial JSON is never accepted.
	ErrAnalyzerTruncated = errors.New("conversation analyzer structured output truncated")
)

// ConversationAnalyzer converts a provider-neutral conversation into the
// semantic record defined by T04.
type ConversationAnalyzer interface {
	Version() string
	Analyze(ctx context.Context, conversation UnifiedConversation) (StructuredConversationRecord, error)
}

// Analyzer implements the two-stage Evidence Extraction -> Final Synthesis
// pipeline. Separate generators allow the stages to use the same model in V1
// or different models later without changing the processing contract.
type Analyzer struct {
	evidenceGenerator  message.StructuredGenerator
	synthesisGenerator message.StructuredGenerator
}

// NewAnalyzer constructs a two-stage analyzer. Passing the same generator for
// both arguments is the normal V1 configuration.
func NewAnalyzer(evidenceGenerator, synthesisGenerator message.StructuredGenerator) (*Analyzer, error) {
	if evidenceGenerator == nil {
		return nil, errors.New("evidence structured generator is required")
	}
	if synthesisGenerator == nil {
		return nil, errors.New("synthesis structured generator is required")
	}
	return &Analyzer{
		evidenceGenerator:  evidenceGenerator,
		synthesisGenerator: synthesisGenerator,
	}, nil
}

// Version returns the semantic analyzer version that callers must attach to
// ProcessingContext. The model never supplies this trusted runtime value.
func (a *Analyzer) Version() string {
	return AnalyzerVersion
}

type evidenceRef struct {
	MessageIndex int    `json:"message_index"`
	Quote        string `json:"quote"`
}

type rawEvidenceItem struct {
	Content string        `json:"content"`
	Refs    []evidenceRef `json:"refs"`
}

type destinationSignalKind string

const (
	destinationProjectName destinationSignalKind = "project_name"
	destinationProjectGoal destinationSignalKind = "project_goal"
	destinationTopic       destinationSignalKind = "topic_subject"
)

type rawDestinationSignal struct {
	Kind destinationSignalKind `json:"kind"`
	Name string                `json:"name"`
	Refs []evidenceRef         `json:"refs"`
}

type decisionSignal string

const (
	decisionProposed   decisionSignal = "proposed"
	decisionAccepted   decisionSignal = "accepted"
	decisionRejected   decisionSignal = "rejected"
	decisionSuperseded decisionSignal = "superseded"
	decisionRevoked    decisionSignal = "revoked"
	decisionUnclear    decisionSignal = "unclear"
)

type rawDecisionCandidate struct {
	Content            string         `json:"content"`
	Signal             decisionSignal `json:"signal"`
	ContentRefs        []evidenceRef  `json:"content_refs"`
	ResolutionRefs     []evidenceRef  `json:"resolution_refs"`
	Reason             string         `json:"reason"`
	ReasonRefs         []evidenceRef  `json:"reason_refs"`
	ReplacementContent string         `json:"replacement_content"`
	ReplacementRefs    []evidenceRef  `json:"replacement_refs"`
}

type taskSignal string

const (
	taskSuggested   taskSignal = "suggested"
	taskConditional taskSignal = "conditional"
	taskCommitted   taskSignal = "committed"
	taskStarted     taskSignal = "started"
	taskFinished    taskSignal = "completed"
	taskAbandoned   taskSignal = "cancelled"
	taskUnclear     taskSignal = "unclear"
)

type taskDurability string

const (
	taskDurable           taskDurability = "durable"
	taskConversationOnly  taskDurability = "conversation_only"
	taskDurabilityUnclear taskDurability = "uncertain"
)

type rawTaskCandidate struct {
	Content     string         `json:"content"`
	Signal      taskSignal     `json:"signal"`
	Durability  taskDurability `json:"durability"`
	ContentRefs []evidenceRef  `json:"content_refs"`
	StatusRefs  []evidenceRef  `json:"status_refs"`
}

type questionState string

const (
	questionUnresolved questionState = "unresolved"
	questionResolved   questionState = "resolved"
	questionUnclear    questionState = "unclear"
)

type rawQuestionCandidate struct {
	Content    string        `json:"content"`
	State      questionState `json:"state"`
	AskRefs    []evidenceRef `json:"ask_refs"`
	AnswerRefs []evidenceRef `json:"answer_refs"`
}

// evidenceExtraction is exactly the first model stage's schema. It deliberately
// has no model-generated IDs; deterministic IDs are attached by ordinary code
// before the bundle is sent to Final Synthesis.
type evidenceExtraction struct {
	DestinationSignals []rawDestinationSignal `json:"destination_signals"`
	Knowledge          []rawEvidenceItem      `json:"knowledge"`
	Decisions          []rawDecisionCandidate `json:"decisions"`
	Tasks              []rawTaskCandidate     `json:"tasks"`
	Progress           []rawEvidenceItem      `json:"progress"`
	Questions          []rawQuestionCandidate `json:"questions"`
}

type evidenceItem struct {
	ID      string        `json:"id"`
	Content string        `json:"content"`
	Refs    []evidenceRef `json:"refs"`
}

type destinationSignal struct {
	ID   string                `json:"id"`
	Kind destinationSignalKind `json:"kind"`
	Name string                `json:"name"`
	Refs []evidenceRef         `json:"refs"`
}

type decisionCandidate struct {
	ID                 string         `json:"id"`
	Content            string         `json:"content"`
	Signal             decisionSignal `json:"signal"`
	ContentRefs        []evidenceRef  `json:"content_refs"`
	ResolutionRefs     []evidenceRef  `json:"resolution_refs"`
	Reason             string         `json:"reason"`
	ReasonRefs         []evidenceRef  `json:"reason_refs"`
	ReplacementContent string         `json:"replacement_content"`
	ReplacementRefs    []evidenceRef  `json:"replacement_refs"`
}

type taskCandidate struct {
	ID          string         `json:"id"`
	Content     string         `json:"content"`
	Signal      taskSignal     `json:"signal"`
	Durability  taskDurability `json:"durability"`
	ContentRefs []evidenceRef  `json:"content_refs"`
	StatusRefs  []evidenceRef  `json:"status_refs"`
}

type questionCandidate struct {
	ID         string        `json:"id"`
	Content    string        `json:"content"`
	State      questionState `json:"state"`
	AskRefs    []evidenceRef `json:"ask_refs"`
	AnswerRefs []evidenceRef `json:"answer_refs"`
}

type evidenceBundle struct {
	DestinationSignals []destinationSignal `json:"destination_signals"`
	Knowledge          []evidenceItem      `json:"knowledge"`
	Decisions          []decisionCandidate `json:"decisions"`
	Tasks              []taskCandidate     `json:"tasks"`
	Progress           []evidenceItem      `json:"progress"`
	Questions          []questionCandidate `json:"questions"`
}

type groundedText struct {
	Content     string   `json:"content"`
	EvidenceIDs []string `json:"evidence_ids"`
}

type groundedDestination struct {
	Type        DestinationType `json:"type"`
	Name        string          `json:"name"`
	EvidenceIDs []string        `json:"evidence_ids"`
}

type groundedDecision struct {
	Content           string         `json:"content"`
	Reason            string         `json:"reason"`
	Status            DecisionStatus `json:"status"`
	EvidenceIDs       []string       `json:"evidence_ids"`
	ReasonEvidenceIDs []string       `json:"reason_evidence_ids"`
}

type groundedTask struct {
	Content     string     `json:"content"`
	Status      TaskStatus `json:"status"`
	EvidenceIDs []string   `json:"evidence_ids"`
}

type groundedRecord struct {
	Title       string              `json:"title"`
	Summary     groundedText        `json:"summary"`
	Destination groundedDestination `json:"destination"`
	Knowledge   []groundedText      `json:"knowledge"`
	Decisions   []groundedDecision  `json:"decisions"`
	Tasks       []groundedTask      `json:"tasks"`
	Progress    []groundedText      `json:"progress"`
	Questions   []groundedText      `json:"questions"`
}
