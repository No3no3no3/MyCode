package processing

import (
	"context"
	"encoding/json"
	"fmt"
	"sort"
	"strconv"
	"strings"

	"mycode/internal/core/message"
)

type semanticRecordContent struct {
	Summary   string     `json:"summary"`
	Knowledge []string   `json:"knowledge"`
	Decisions []Decision `json:"decisions"`
	Tasks     []Task     `json:"tasks"`
	Progress  []string   `json:"progress"`
	Questions []string   `json:"questions"`
}

func (c semanticRecordContent) Validate(destinationType DestinationType) error {
	if strings.TrimSpace(c.Summary) == "" {
		return fmt.Errorf("summary is required")
	}
	arrays := []struct {
		name string
		nil  bool
	}{
		{"knowledge", c.Knowledge == nil},
		{"decisions", c.Decisions == nil},
		{"tasks", c.Tasks == nil},
		{"progress", c.Progress == nil},
		{"questions", c.Questions == nil},
	}
	for _, array := range arrays {
		if array.nil {
			return fmt.Errorf("%s must be an array", array.name)
		}
	}
	if destinationType == DestinationTopic && (len(c.Decisions) > 0 || len(c.Tasks) > 0 || len(c.Progress) > 0) {
		return fmt.Errorf("topic content must not contain decisions, tasks, or progress")
	}
	for _, group := range []struct {
		name  string
		items []string
	}{
		{"knowledge", c.Knowledge},
		{"progress", c.Progress},
		{"questions", c.Questions},
	} {
		if err := validateItems(group.name, group.items); err != nil {
			return err
		}
	}
	for index, decision := range c.Decisions {
		if err := decision.Validate(); err != nil {
			return fmt.Errorf("decisions[%d]: %w", index, err)
		}
	}
	for index, task := range c.Tasks {
		if err := task.Validate(); err != nil {
			return fmt.Errorf("tasks[%d]: %w", index, err)
		}
	}
	if len(c.Knowledge)+len(c.Decisions)+len(c.Tasks)+len(c.Progress)+len(c.Questions) == 0 {
		return fmt.Errorf("at least one semantic item is required")
	}
	return nil
}

func semanticRecordContentSchema(name, description string) message.JSONSchema {
	decision := objectSchema(map[string]any{
		"content": stringSchema(),
		"reason":  stringSchema(),
		"status": enumStringSchema(
			string(DecisionActive),
			string(DecisionSuperseded),
			string(DecisionRejected),
			string(DecisionRevoked),
		),
	}, "content", "reason", "status")
	task := objectSchema(map[string]any{
		"content": stringSchema(),
		"status": enumStringSchema(
			string(TaskTodo),
			string(TaskInProgress),
			string(TaskCompleted),
			string(TaskCancelled),
		),
	}, "content", "status")
	return message.JSONSchema{
		Name:        name,
		Description: description,
		Schema: objectSchema(map[string]any{
			"summary":   stringSchema(),
			"knowledge": arraySchema(stringSchema()),
			"decisions": arraySchema(decision),
			"tasks":     arraySchema(task),
			"progress":  arraySchema(stringSchema()),
			"questions": arraySchema(stringSchema()),
		}, "summary", "knowledge", "decisions", "tasks", "progress", "questions"),
	}
}

func runSemanticRecordStage(
	ctx context.Context,
	stage string,
	generator message.StructuredGenerator,
	request message.StructuredRequest,
	destinationType DestinationType,
) (semanticRecordContent, error) {
	decode := func(raw json.RawMessage) (semanticRecordContent, error) {
		var content semanticRecordContent
		if err := decodeStrictJSON(raw, &content); err != nil {
			return semanticRecordContent{}, err
		}
		if err := content.Validate(destinationType); err != nil {
			return semanticRecordContent{}, err
		}
		return content, nil
	}
	raw, err := generateSemanticRecordStage(ctx, stage, generator, request)
	if err != nil {
		return semanticRecordContent{}, err
	}
	content, validationErr := decode(raw)
	if validationErr == nil {
		return content, nil
	}
	repair := request
	repair.Messages = append(append([]message.Message(nil), request.Messages...),
		message.AssistantMessage(string(raw)),
		message.UserMessage(fmt.Sprintf("上一个 JSON 未通过确定性校验：%s\n只修正该问题，并重新返回完整 JSON。", validationErr)),
	)
	raw, err = generateSemanticRecordStage(ctx, stage+" repair", generator, repair)
	if err != nil {
		return semanticRecordContent{}, err
	}
	content, validationErr = decode(raw)
	if validationErr != nil {
		return semanticRecordContent{}, fmt.Errorf("%s remained invalid after one repair: %w", stage, validationErr)
	}
	return content, nil
}

func generateSemanticRecordStage(ctx context.Context, stage string, generator message.StructuredGenerator, request message.StructuredRequest) (json.RawMessage, error) {
	response, err := generator.GenerateStructured(ctx, request)
	if err != nil {
		return nil, fmt.Errorf("%s structured generation: %w", stage, err)
	}
	switch response.Status {
	case message.StructuredOutputCompleted:
		return response.JSON, nil
	case message.StructuredOutputRefused:
		detail := strings.TrimSpace(response.Refusal)
		if detail == "" {
			detail = "model returned no refusal detail"
		}
		return nil, fmt.Errorf("%s refused: %s", stage, detail)
	case message.StructuredOutputTruncated:
		detail := strings.TrimSpace(response.Diagnostics.StopReason)
		if detail == "" {
			detail = "unknown stop reason"
		}
		return nil, fmt.Errorf("%s truncated: %s", stage, detail)
	default:
		return nil, fmt.Errorf("%s returned unsupported structured output status %q", stage, response.Status)
	}
}

func renderEvidenceUnitNote(entry EvidenceNoteIndexEntry, content semanticRecordContent, fragmentIDs []string) (string, error) {
	if err := content.Validate(entry.Destination.Type); err != nil {
		return "", err
	}
	fragmentIDs = uniqueSortedStrings(fragmentIDs)
	var output strings.Builder
	output.WriteString("---\n")
	output.WriteString("schema_version: 1\n")
	output.WriteString("id: ")
	output.WriteString(strconv.Quote(entry.NoteID))
	output.WriteByte('\n')
	output.WriteString("destination_type: ")
	output.WriteString(strconv.Quote(string(entry.Destination.Type)))
	output.WriteByte('\n')
	output.WriteString("destination_name: ")
	output.WriteString(strconv.Quote(entry.Destination.Name))
	output.WriteByte('\n')
	output.WriteString("unit_title: ")
	output.WriteString(strconv.Quote(entry.UnitTitle))
	output.WriteString("\n---\n\n")
	output.WriteString("# ")
	output.WriteString(entry.Destination.Name)
	output.WriteString(" / ")
	output.WriteString(entry.UnitTitle)
	output.WriteString("\n\n## 摘要\n\n")
	output.WriteString(strings.TrimSpace(content.Summary))
	output.WriteString("\n\n")
	renderEvidenceTextSection(&output, "核心知识", content.Knowledge)
	if entry.Destination.Type != DestinationTopic {
		renderEvidenceDecisionSection(&output, content.Decisions)
		renderEvidenceTaskSection(&output, content.Tasks)
		renderEvidenceTextSection(&output, "进度", content.Progress)
	}
	renderEvidenceTextSection(&output, "待解决问题", content.Questions)
	for _, fragmentID := range fragmentIDs {
		output.WriteString("<!-- mycode:fragment=")
		output.WriteString(fragmentID)
		output.WriteString(" -->\n")
	}
	return output.String(), nil
}

func renderEvidenceTextSection(output *strings.Builder, title string, items []string) {
	output.WriteString("## ")
	output.WriteString(title)
	output.WriteString("\n\n")
	for _, item := range items {
		output.WriteString("- ")
		output.WriteString(indentMarkdownContinuation(item))
		output.WriteByte('\n')
	}
	output.WriteByte('\n')
}

func renderEvidenceDecisionSection(output *strings.Builder, decisions []Decision) {
	output.WriteString("## 已确定方案\n\n")
	for _, decision := range decisions {
		output.WriteString("- **决定**：")
		output.WriteString(indentMarkdownContinuation(decision.Content))
		output.WriteString("\n  - **状态**：")
		output.WriteString(string(decision.Status))
		output.WriteByte('\n')
		if decision.Reason != "" {
			output.WriteString("  - **原因**：")
			output.WriteString(indentMarkdownContinuation(decision.Reason))
			output.WriteByte('\n')
		}
	}
	output.WriteByte('\n')
}

func renderEvidenceTaskSection(output *strings.Builder, tasks []Task) {
	output.WriteString("## 任务\n\n")
	for _, task := range tasks {
		checkbox := " "
		if task.Status == TaskCompleted {
			checkbox = "x"
		}
		output.WriteString("- [")
		output.WriteString(checkbox)
		output.WriteString("] ")
		output.WriteString(indentMarkdownContinuation(task.Content))
		output.WriteString(" （")
		output.WriteString(string(task.Status))
		output.WriteString("）\n")
	}
	output.WriteByte('\n')
}

func indentMarkdownContinuation(value string) string {
	return strings.ReplaceAll(strings.TrimSpace(value), "\n", "\n  ")
}

func uniqueSortedStrings(values []string) []string {
	seen := make(map[string]struct{}, len(values))
	result := make([]string, 0, len(values))
	for _, value := range values {
		value = strings.TrimSpace(value)
		if value == "" {
			continue
		}
		if _, exists := seen[value]; exists {
			continue
		}
		seen[value] = struct{}{}
		result = append(result, value)
	}
	sort.Strings(result)
	return result
}

func semanticStageRequest(prompt string, input any, schema message.JSONSchema) (message.StructuredRequest, error) {
	payload, err := json.Marshal(input)
	if err != nil {
		return message.StructuredRequest{}, err
	}
	return message.StructuredRequest{
		Messages: []message.Message{message.SystemMessage(prompt), message.UserMessage(string(payload))},
		Schema:   schema,
	}, nil
}
