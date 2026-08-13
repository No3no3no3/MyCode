package pipeline

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"unicode/utf8"

	"mycode/internal/core/message"
)

const (
	TopicUnitComposerVersion      = "topic-unit-composer-v2"
	DefaultCompositionSourceRunes = 120000
	DefaultTopicBodyRunes         = 50000
)

type TopicUnitDraft struct {
	BodyMarkdown        string   `json:"body_markdown"`
	UnresolvedQuestions []string `json:"unresolved_questions"`
	UsedItemIDs         []string `json:"used_item_ids"`
}

// topicUnitComposerModelOutput is the content contract owned by the model.
// UsedItemIDs is deliberately absent: input coverage is deterministic pipeline
// metadata and is populated by code after decoding the model output.
type topicUnitComposerModelOutput struct {
	BodyMarkdown        string   `json:"body_markdown"`
	UnresolvedQuestions []string `json:"unresolved_questions"`
}

type TopicUnitComposer struct {
	generator      message.StructuredGenerator
	maxSourceRunes int
	maxBodyRunes   int
}

func NewTopicUnitComposer(generator message.StructuredGenerator) (*TopicUnitComposer, error) {
	if generator == nil {
		return nil, errors.New("topic unit composer generator is required")
	}
	return &TopicUnitComposer{generator: generator, maxSourceRunes: DefaultCompositionSourceRunes, maxBodyRunes: DefaultTopicBodyRunes}, nil
}

func (c *TopicUnitComposer) Version() string { return TopicUnitComposerVersion }

const topicUnitComposerPrompt = `你是个人 AI 对话知识库的 Topic Unit Composer。

你的输入是一个已完成目标解析的 Topic H3 Unit：旧 H3 正文（可能为空）、当前批次结构化条目，以及每条条目引用的完整 User/Assistant Turns。不同 Source + ConversationID 是彼此独立的对话，不得拼成一场虚构的连续交流。

请把材料综合成可长期阅读的知识正文：
- 输出的是目标 H3 标题下面的正文，不要输出 H1、H2 或 H3。
- 正文可以使用自然段、列表、代码块、表格；仅在确实需要时使用自由命名的 H4。
- 不按 background/scenarios/process 等固定模板机械分段。
- 更新已有正文时保留仍然正确且重要的旧知识；新材料明确纠正时才修改。
- 多个 AI 内容一致则去重，互补则合并；冲突且用户未确认时保留差异并列入 unresolved_questions。
- 保留用户真实目标、最终理解、边界、重要例子、采用的方案；不要叙述“用户问了、AI 回答了”的聊天过程。
- 不使用外部知识，不展示 Turn 引用，不写 item_id。

只返回符合 Schema 的 JSON。`

// 为一个已经确定归属的 Topic H3，综合旧正文、本批知识 fragments 和相关完整对话，生成这一个 H3 的新正文。
func (c *TopicUnitComposer) Compose(ctx context.Context, group UnitGroup, existingBody string, corpus *BatchCorpus) (TopicUnitDraft, error) {
	if group.Destination.Type != DestinationTopic {
		return TopicUnitDraft{}, fmt.Errorf("topic composer requires a topic unit")
	}
	input, err := BuildUnitCompositionInput(group, existingBody, corpus, c.maxSourceRunes)
	if err != nil {
		return TopicUnitDraft{}, err
	}
	payload, err := json.Marshal(input)
	if err != nil {
		return TopicUnitDraft{}, fmt.Errorf("topic composer input: %w", err)
	}
	request := message.StructuredRequest{Messages: []message.Message{message.SystemMessage(topicUnitComposerPrompt), message.UserMessage(string(payload))}, Schema: topicUnitComposerOutputSchema()}
	raw, err := generateComposerStage(ctx, c.generator, request)
	if err != nil {
		return TopicUnitDraft{}, err
	}
	draft, validationErr := decodeAndValidateTopicDraft(raw, input, c.maxBodyRunes)
	if validationErr == nil {
		return draft, nil
	}
	repair := request
	repair.Messages = append(append([]message.Message(nil), request.Messages...), message.AssistantMessage(string(raw)), message.UserMessage("上一个 JSON 未通过确定性校验："+validationErr.Error()+"。请修正正文边界，并返回完整 JSON。"))
	raw, err = generateComposerStage(ctx, c.generator, repair)
	if err != nil {
		return TopicUnitDraft{}, err
	}
	draft, validationErr = decodeAndValidateTopicDraft(raw, input, c.maxBodyRunes)
	if validationErr != nil {
		return TopicUnitDraft{}, fmt.Errorf("topic unit composer remained invalid after one repair: %w", validationErr)
	}
	return draft, nil
}

func topicUnitComposerOutputSchema() message.JSONSchema {
	return message.JSONSchema{Name: "topic_unit_draft_v2", Description: "Complete Markdown body for one Topic H3 unit.", Schema: objectSchema(map[string]any{
		"body_markdown": stringSchema(), "unresolved_questions": arraySchema(stringSchema()),
	}, "body_markdown", "unresolved_questions")}
}

func generateComposerStage(ctx context.Context, generator message.StructuredGenerator, request message.StructuredRequest) (json.RawMessage, error) {
	response, err := generator.GenerateStructured(ctx, request)
	if err != nil {
		return nil, fmt.Errorf("topic unit composer structured generation: %w", err)
	}
	switch response.Status {
	case message.StructuredOutputCompleted:
		return response.JSON, nil
	case message.StructuredOutputRefused:
		return nil, fmt.Errorf("topic unit composer output refused: %s", strings.TrimSpace(response.Refusal))
	case message.StructuredOutputTruncated:
		return nil, fmt.Errorf("topic unit composer output truncated: %s", strings.TrimSpace(response.Diagnostics.StopReason))
	default:
		return nil, fmt.Errorf("topic unit composer returned unsupported output status %q", response.Status)
	}
}

func decodeAndValidateTopicDraft(raw json.RawMessage, input UnitCompositionInput, maxBodyRunes int) (TopicUnitDraft, error) {
	var output topicUnitComposerModelOutput
	if err := decodeStrictJSON(raw, &output); err != nil {
		return TopicUnitDraft{}, fmt.Errorf("decode JSON: %w", err)
	}
	draft := TopicUnitDraft{
		BodyMarkdown:        output.BodyMarkdown,
		UnresolvedQuestions: output.UnresolvedQuestions,
		UsedItemIDs:         compositionItemIDs(input.Fragments),
	}
	draft.BodyMarkdown = strings.TrimSpace(draft.BodyMarkdown)
	if draft.BodyMarkdown == "" {
		return TopicUnitDraft{}, fmt.Errorf("body_markdown is required")
	}
	if maxBodyRunes > 0 && utf8.RuneCountInString(draft.BodyMarkdown) > maxBodyRunes {
		return TopicUnitDraft{}, fmt.Errorf("body_markdown exceeds %d runes", maxBodyRunes)
	}
	if headings := scanMarkdownHeadings(strings.Split(strings.ReplaceAll(draft.BodyMarkdown, "\r\n", "\n"), "\n")); len(headings) > 0 {
		return TopicUnitDraft{}, fmt.Errorf("body_markdown must not contain H1, H2, or H3 headings")
	}
	if draft.UnresolvedQuestions == nil {
		return TopicUnitDraft{}, fmt.Errorf("unresolved_questions must be an array")
	}
	for index, question := range draft.UnresolvedQuestions {
		if strings.TrimSpace(question) == "" {
			return TopicUnitDraft{}, fmt.Errorf("unresolved_questions[%d] is blank", index)
		}
	}
	return draft, nil
}
