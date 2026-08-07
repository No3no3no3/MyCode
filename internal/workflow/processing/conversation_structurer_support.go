package processing

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"unicode/utf8"

	"mycode/internal/core/message"
)

const maxStructurerQuoteRunes = 500

func generateStructurerStage(
	ctx context.Context,
	generator message.StructuredGenerator,
	request message.StructuredRequest,
) (json.RawMessage, error) {
	response, err := generator.GenerateStructured(ctx, request)
	if err != nil {
		return nil, fmt.Errorf("%s structured generation: %w", structurerStageName, err)
	}
	switch response.Status {
	case message.StructuredOutputCompleted:
		return response.JSON, nil
	case message.StructuredOutputRefused:
		detail := strings.TrimSpace(response.Refusal)
		if detail == "" {
			detail = "model returned no refusal detail"
		}
		return nil, fmt.Errorf("%w: %s", ErrStructurerRefused, detail)
	case message.StructuredOutputTruncated:
		detail := strings.TrimSpace(response.Diagnostics.StopReason)
		if detail == "" {
			detail = "unknown stop reason"
		}
		return nil, fmt.Errorf("%w: %s", ErrStructurerTruncated, detail)
	default:
		return nil, fmt.Errorf("%s returned unsupported structured output status %q", structurerStageName, response.Status)
	}
}

func repairStructurerOutput(
	ctx context.Context,
	generator message.StructuredGenerator,
	request message.StructuredRequest,
	invalidJSON json.RawMessage,
	validationErr error,
) (json.RawMessage, error) {
	repairGuidance := ""
	if strings.Contains(validationErr.Error(), "decisions[") {
		repairGuidance += `
若错误涉及 Decision：
- 用户直接声明确定要求或选择时，允许把同一个 User 引用同时放入 content_refs 和 status_refs。
- Assistant 提议后由用户确认时，content_refs 引用可唯一识别的方案，status_refs 引用用户确认。
- 找不到有效用户状态证据时，删除该 Decision；不得机械补引用或把 Assistant 单方面提议写成 Decision。`
	}
	if strings.Contains(validationErr.Error(), ".quote is not an exact substring") {
		repairGuidance += `
若错误涉及非精确 Evidence quote：
- 按错误路径找到引用，并重新读取原输入中对应 message_index 的 content。
- quote 必须逐字复制其中一段连续原文；不得概括、改写、补字、删字、拼接片段或改变标点、Markdown 标记和空格。
- 如果证据来自另一条消息，应同时改成正确的局部 message_index 和该消息中的精确 quote。
- 如果没有精确原文能够支撑条目，删除该条目；若 Unit 因此没有任何条目，则删除整个 Unit。`
	}
	repairRequest := request
	repairRequest.Messages = append([]message.Message(nil), request.Messages...)
	repairRequest.Messages = append(
		repairRequest.Messages,
		message.AssistantMessage(string(invalidJSON)),
		message.UserMessage(fmt.Sprintf(
			"上一个 JSON 未通过确定性校验：%s%s\n请只修正该问题，严格依据原输入证据，并重新返回完整 JSON。",
			validationErr,
			repairGuidance,
		)),
	)
	return generateStructurerStage(ctx, generator, repairRequest)
}

func validateStructurerEvidenceRefs(name string, refs []evidenceRef, conversation UnifiedConversation, requireNonEmpty bool) error {
	if refs == nil {
		return fmt.Errorf("%s must be an array", name)
	}
	if requireNonEmpty && len(refs) == 0 {
		return fmt.Errorf("%s must contain at least one reference", name)
	}
	seen := make(map[string]struct{}, len(refs))
	for index, ref := range refs {
		if ref.MessageIndex < 0 || ref.MessageIndex >= len(conversation.Messages) {
			return fmt.Errorf("%s[%d].message_index %d is out of range", name, index, ref.MessageIndex)
		}
		if strings.TrimSpace(ref.Quote) == "" {
			return fmt.Errorf("%s[%d].quote is required", name, index)
		}
		if utf8.RuneCountInString(ref.Quote) > maxStructurerQuoteRunes {
			return fmt.Errorf("%s[%d].quote exceeds %d characters", name, index, maxStructurerQuoteRunes)
		}
		item := conversation.Messages[ref.MessageIndex]
		if item.Role == RoleSystem {
			return fmt.Errorf("%s[%d] must not cite a system message", name, index)
		}
		if !strings.Contains(item.Content, ref.Quote) {
			return fmt.Errorf(
				"%s[%d].quote is not an exact substring of messages[%d]; quote=%q message_id=%q content_preview=%q",
				name,
				index,
				ref.MessageIndex,
				ref.Quote,
				item.MessageID,
				structurerMessagePreview(item.Content),
			)
		}
		key := fmt.Sprintf("%d\x00%s", ref.MessageIndex, ref.Quote)
		if _, exists := seen[key]; exists {
			return fmt.Errorf("%s[%d] duplicates an earlier reference", name, index)
		}
		seen[key] = struct{}{}
	}
	return nil
}

func hasUserStructurerEvidence(refs []evidenceRef, conversation UnifiedConversation) bool {
	for _, ref := range refs {
		if ref.MessageIndex >= 0 && ref.MessageIndex < len(conversation.Messages) && conversation.Messages[ref.MessageIndex].Role == RoleUser {
			return true
		}
	}
	return false
}

func normalizeStructurerContent(content string) string {
	return strings.ToLower(strings.Join(strings.Fields(content), " "))
}

func structurerMessagePreview(content string) string {
	const maxRunes = 160
	trimmed := strings.TrimSpace(content)
	runes := []rune(trimmed)
	if len(runes) <= maxRunes {
		return trimmed
	}
	return string(runes[:maxRunes]) + "…"
}
