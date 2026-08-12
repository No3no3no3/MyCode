package processing

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"mycode/internal/core/message"
)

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
	repairRequest := request
	repairRequest.Messages = append([]message.Message(nil), request.Messages...)
	repairRequest.Messages = append(
		repairRequest.Messages,
		message.AssistantMessage(string(invalidJSON)),
		message.UserMessage(fmt.Sprintf(
			"上一个 JSON 未通过确定性校验：%s\n请只修正该问题。turn_ids 必须从当前 Window 原样复制；无法可靠修正时删除对应条目，Unit 无条目时删除整个 Unit。重新返回完整 JSON。",
			validationErr,
		)),
	)
	return generateStructurerStage(ctx, generator, repairRequest)
}

func normalizeStructurerContent(content string) string {
	return strings.ToLower(strings.Join(strings.Fields(content), " "))
}
