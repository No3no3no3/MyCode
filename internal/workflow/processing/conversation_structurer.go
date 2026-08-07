package processing

import (
	"context"
	"encoding/json"
	"fmt"

	"mycode/internal/core/message"
)

func (s *Structurer) Structure(ctx context.Context, window ConversationWindow) ([]UnitFragment, error) {
	if err := validateStructurerWindow(window); err != nil {
		return nil, fmt.Errorf("conversation window: %w", err)
	}

	input := structurerInputFromWindow(window)
	payload, err := json.Marshal(input)
	if err != nil {
		return nil, fmt.Errorf("%s input: %w", structurerStageName, err)
	}
	request := message.StructuredRequest{
		Messages: []message.Message{
			message.SystemMessage(conversationStructurerPrompt),
			message.UserMessage(string(payload)),
		},
		Schema: conversationStructurerOutputSchema(),
	}

	raw, err := generateStructurerStage(ctx, s.generator, request)
	if err != nil {
		return nil, err
	}
	output, validationErr := decodeAndValidateStructurerOutput(raw, window)
	if validationErr != nil {
		repairedRaw, repairErr := repairStructurerOutput(ctx, s.generator, request, raw, validationErr)
		if repairErr != nil {
			return nil, repairErr
		}
		output, validationErr = decodeAndValidateStructurerOutput(repairedRaw, window)
		if validationErr != nil {
			return nil, fmt.Errorf("%s remained invalid after one repair: %w", structurerStageName, validationErr)
		}
	}

	if len(output.Units) == 0 {
		return nil, ErrNoUnitFragments
	}
	fragments := unitFragmentsFromRaw(window, output.Units)
	for index, fragment := range fragments {
		if err := fragment.Validate(); err != nil {
			return nil, fmt.Errorf("unit fragments[%d]: %w", index, err)
		}
	}
	return fragments, nil
}

func structurerInputFromWindow(window ConversationWindow) structurerStageInput {
	input := structurerStageInput{
		Source:            window.Source,
		ConversationID:    window.ConversationID,
		ConversationTitle: window.ConversationTitle,
		WindowIndex:       window.Index,
		Turns:             make([]indexedStructurerTurn, len(window.Turns)),
	}
	messageIndex := 0
	for turnIndex, turn := range window.Turns {
		input.Turns[turnIndex] = indexedStructurerTurn{
			TurnID:   turn.ID,
			Messages: make([]indexedStructurerMessage, len(turn.Messages)),
		}
		for itemIndex, item := range turn.Messages {
			input.Turns[turnIndex].Messages[itemIndex] = indexedStructurerMessage{
				MessageIndex: messageIndex,
				MessageID:    item.MessageID,
				Role:         item.Role,
				Content:      item.Content,
			}
			messageIndex++
		}
	}
	return input
}

func decodeAndValidateStructurerOutput(raw json.RawMessage, window ConversationWindow) (rawStructurerOutput, error) {
	var output rawStructurerOutput
	if err := decodeStrictJSON(raw, &output); err != nil {
		return rawStructurerOutput{}, fmt.Errorf("decode structurer JSON: %w", err)
	}
	if err := validateRawStructurerOutput(output, window); err != nil {
		return rawStructurerOutput{}, fmt.Errorf("validate structurer output: %w", err)
	}
	return output, nil
}
