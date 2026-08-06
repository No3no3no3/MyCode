package processing

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"

	"mycode/internal/core/message"
)

const (
	evidenceStageName  = "evidence extraction"
	synthesisStageName = "final synthesis"
)

// indexedConversationMessage 是发送给证据提取模型的单条对话消息。
// 它在原始角色和内容之外附带消息下标，供模型返回 evidenceRef 时精确引用原对话证据。
type indexedConversationMessage struct {
	MessageIndex int         `json:"message_index"` // 消息在 UnifiedConversation.Messages 中的位置。
	Role         MessageRole `json:"role"`          // 消息角色，例如 user 或 assistant。
	Content      string      `json:"content"`       // 消息的纯文本内容。
}

// evidenceStageInput 是第一阶段“证据提取”接收的完整输入数据。
// 它把会话标题和带下标的全部消息序列化为 JSON，作为模型的用户消息发送。
type evidenceStageInput struct {
	ConversationTitle string                       `json:"conversation_title"` // 待分析会话的标题。
	Messages          []indexedConversationMessage `json:"messages"`           // 待提取证据的完整对话消息。
}

// synthesisStageInput 是第二阶段“最终综合”接收的完整输入数据。
// 该阶段不再读取原始对话，而是根据第一阶段生成并由代码校验、编号后的证据包生成最终记录。
type synthesisStageInput struct {
	ConversationTitle string         `json:"conversation_title"` // 原始会话标题，只用于路由提示、最终标题和目标候选名。
	Evidence          evidenceBundle `json:"evidence"`           // 已校验并带稳定 ID 的证据集合。
}

// Analyze 执行“证据提取 → 最终综合”的两阶段对话分析。
// 实现流程：先校验统一对话，提取并构建带稳定 ID 的证据包；若没有可沉淀内容则停止；
// 再基于证据包生成最终记录并执行确定性校验。中间证据只在内存中流转，不写入最终公开记录。
// param : conversion 一个 Codex Thread 或 Claude Session，在本次时间窗口内的消息集合。
func (a *Analyzer) Analyze(ctx context.Context, conversation UnifiedConversation) (StructuredConversationRecord, error) {
	if err := conversation.Validate(); err != nil {
		return StructuredConversationRecord{}, fmt.Errorf("conversation: %w", err)
	}

	extraction, err := a.extractEvidence(ctx, conversation)
	if err != nil {
		return StructuredConversationRecord{}, err
	}
	bundle := buildEvidenceBundle(extraction)
	if !evidenceBundleHasExtractableContent(bundle) {
		return StructuredConversationRecord{}, ErrNoExtractableContent
	}

	grounded, err := a.synthesize(ctx, conversation.Title, bundle)
	if err != nil {
		return StructuredConversationRecord{}, err
	}
	record := recordFromGrounded(grounded)
	if err := record.Validate(); err != nil {
		return StructuredConversationRecord{}, fmt.Errorf("final record: %w", err)
	}
	return record, nil
}

// extractEvidence 调用第一阶段模型，从完整对话中提取知识、决策、任务、进度和问题等原始证据。
// 实现流程：为每条消息补充下标并编码为 JSON，携带证据输出 Schema 发起结构化生成；
// 随后严格解码并校验证据引用。若首次结果不合法，会把原结果和校验错误反馈给模型修复一次。
func (a *Analyzer) extractEvidence(ctx context.Context, conversation UnifiedConversation) (evidenceExtraction, error) {
	input := evidenceStageInput{
		ConversationTitle: conversation.Title,
		Messages:          make([]indexedConversationMessage, len(conversation.Messages)),
	}
	for index, item := range conversation.Messages {
		input.Messages[index] = indexedConversationMessage{
			MessageIndex: index,
			Role:         item.Role,
			Content:      item.Content,
		}
	}
	payload, err := json.Marshal(input)
	if err != nil {
		return evidenceExtraction{}, fmt.Errorf("%s input: %w", evidenceStageName, err)
	}
	request := message.StructuredRequest{
		Messages: []message.Message{
			message.SystemMessage(evidenceExtractionPrompt),
			message.UserMessage(string(payload)),
		},
		Schema: evidenceOutputSchema(),
	}

	raw, err := generateStage(ctx, evidenceStageName, a.evidenceGenerator, request)
	if err != nil {
		return evidenceExtraction{}, err
	}
	extraction, validationErr := decodeAndValidateEvidence(raw, conversation)
	if validationErr == nil {
		return extraction, nil
	}

	repairedRaw, err := repairStage(ctx, evidenceStageName, a.evidenceGenerator, request, raw, validationErr)
	if err != nil {
		return evidenceExtraction{}, err
	}
	extraction, validationErr = decodeAndValidateEvidence(repairedRaw, conversation)
	if validationErr != nil {
		return evidenceExtraction{}, fmt.Errorf("%s remained invalid after one repair: %w", evidenceStageName, validationErr)
	}
	return extraction, nil
}

// synthesize 调用第二阶段模型，把已编号的证据包综合为面向知识库的最终语义记录。
// 实现流程：将标题和证据包编码为 JSON，携带最终记录 Schema 发起结构化生成；
// 随后校验每项结果是否由允许的 Evidence ID 支撑。首次结果不合法时同样只修复一次。
func (a *Analyzer) synthesize(ctx context.Context, title string, bundle evidenceBundle) (groundedRecord, error) {
	payload, err := json.Marshal(synthesisStageInput{ConversationTitle: title, Evidence: bundle})
	if err != nil {
		return groundedRecord{}, fmt.Errorf("%s input: %w", synthesisStageName, err)
	}
	request := message.StructuredRequest{
		Messages: []message.Message{
			message.SystemMessage(finalSynthesisPrompt),
			message.UserMessage(string(payload)),
		},
		Schema: synthesisOutputSchema(),
	}

	raw, err := generateStage(ctx, synthesisStageName, a.synthesisGenerator, request)
	if err != nil {
		return groundedRecord{}, err
	}
	record, validationErr := decodeAndValidateSynthesis(raw, bundle, title)
	if validationErr == nil {
		return record, nil
	}

	repairedRaw, err := repairStage(ctx, synthesisStageName, a.synthesisGenerator, request, raw, validationErr)
	if err != nil {
		return groundedRecord{}, err
	}
	record, validationErr = decodeAndValidateSynthesis(repairedRaw, bundle, title)
	if validationErr != nil {
		return groundedRecord{}, fmt.Errorf("%s remained invalid after one repair: %w", synthesisStageName, validationErr)
	}
	return record, nil
}

// generateStage 统一执行一个结构化模型阶段，并把模型响应状态转换为 JSON 或明确错误。
// completed 返回完整 JSON；refused 和 truncated 分别转换为可用 errors.Is 识别的分析器错误；
// 生成器自身报错和未知状态会附加当前阶段名称后返回。
func generateStage(
	ctx context.Context,
	stage string,
	generator message.StructuredGenerator,
	request message.StructuredRequest,
) (json.RawMessage, error) {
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
		return nil, fmt.Errorf("%w during %s: %s", ErrAnalyzerRefused, stage, detail)
	case message.StructuredOutputTruncated:
		detail := strings.TrimSpace(response.Diagnostics.StopReason)
		if detail == "" {
			detail = "unknown stop reason"
		}
		return nil, fmt.Errorf("%w during %s: %s", ErrAnalyzerTruncated, stage, detail)
	default:
		return nil, fmt.Errorf("%s returned unsupported structured output status %q", stage, response.Status)
	}
}

// repairStage 根据确定性校验错误构造一次修复请求，并重新调用同一个结构化生成器。
// 修复请求保留原 Prompt、原输入和原 Schema，再追加模型上次的无效 JSON 及具体错误，
// 要求模型只修正失败项并返回完整 JSON；是否接受修复结果仍由调用方再次校验决定。
func repairStage(
	ctx context.Context,
	stage string,
	generator message.StructuredGenerator,
	request message.StructuredRequest,
	invalidJSON json.RawMessage,
	validationErr error,
) (json.RawMessage, error) {
	repairRequest := request
	repairRequest.Messages = append([]message.Message(nil), request.Messages...)
	repairGuidance := ""
	if stage == evidenceStageName && strings.Contains(validationErr.Error(), "decisions[") {
		repairGuidance = `
若错误涉及 Decision，请按证据选择一种修复，不得机械补引用：
- 用户直接声明确定要求或选择时，允许把同一个 User evidenceRef 同时放入 content_refs 和 resolution_refs。
- Assistant 提议后由用户确认时，content_refs 引用可唯一识别的方案，resolution_refs 引用用户确认。
- 找不到有效用户状态证据时，将 signal 改为 proposed/unclear 并清空 resolution_refs，或者删除不构成 Decision 的候选。
- 不得虚构 quote，不得引用无关 User 消息，也不得把 Assistant 单方面提议提升为 accepted。`
	}
	if stage == evidenceStageName && strings.Contains(validationErr.Error(), ".quote is not an exact substring") {
		repairGuidance += `
若错误涉及非精确 Evidence quote：
- 按错误路径找到引用，并重新读取原输入中 messages[message_index].content。
- quote 必须逐字复制其中一段连续原文；不得概括、改写、补字、删字、拼接片段或改变标点、Markdown 标记和空格。
- 如果证据实际来自另一条消息，应同时改成正确的局部 message_index 和该消息中的精确 quote。
- 如果没有任何精确原文能够支撑候选，删除该引用；若必要引用因此为空，则删除整个候选。`
	}
	repairRequest.Messages = append(
		repairRequest.Messages,
		message.AssistantMessage(string(invalidJSON)),
		message.UserMessage(fmt.Sprintf(
			"上一个 JSON 未通过确定性校验：%s%s\n请只修正该问题，仍然严格依据原输入证据，并重新返回完整 JSON。",
			validationErr,
			repairGuidance,
		)),
	)
	raw, err := generateStage(ctx, stage+" repair", generator, repairRequest)
	if err != nil {
		return nil, err
	}
	return raw, nil
}

// decodeAndValidateEvidence 把第一阶段原始 JSON 严格解码为 evidenceExtraction，
// 并校验字段语义、消息下标和引用内容是否能在原始会话中找到对应证据。
func decodeAndValidateEvidence(raw json.RawMessage, conversation UnifiedConversation) (evidenceExtraction, error) {
	var extraction evidenceExtraction
	if err := decodeStrictJSON(raw, &extraction); err != nil {
		return evidenceExtraction{}, fmt.Errorf("decode evidence JSON: %w", err)
	}
	if err := validateEvidenceExtraction(extraction, conversation); err != nil {
		return evidenceExtraction{}, fmt.Errorf("validate evidence: %w", err)
	}
	return extraction, nil
}

// decodeAndValidateSynthesis 把第二阶段原始 JSON 严格解码为 groundedRecord，
// 并检查最终内容引用的 Evidence ID、类型和文本是否与已校验的证据包一致。
func decodeAndValidateSynthesis(raw json.RawMessage, bundle evidenceBundle, conversationTitle string) (groundedRecord, error) {
	var record groundedRecord
	if err := decodeStrictJSON(raw, &record); err != nil {
		return groundedRecord{}, fmt.Errorf("decode synthesis JSON: %w", err)
	}
	if err := validateGroundedRecord(record, bundle, conversationTitle); err != nil {
		return groundedRecord{}, fmt.Errorf("validate synthesis: %w", err)
	}
	return record, nil
}

// decodeStrictJSON 将一份结构化响应解码到目标结构体。
// 它拒绝空响应、结构体中不存在的字段，以及首个 JSON 值之后的任何额外内容，
// 从而保证后续业务校验接收到的是单一且字段集合明确的 JSON 对象。
func decodeStrictJSON(raw json.RawMessage, target any) error {
	if len(bytes.TrimSpace(raw)) == 0 {
		return fmt.Errorf("response JSON is empty")
	}
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(target); err != nil {
		return err
	}
	var extra any
	if err := decoder.Decode(&extra); !errors.Is(err, io.EOF) {
		if err == nil {
			return fmt.Errorf("response contains more than one JSON value")
		}
		return err
	}
	return nil
}
