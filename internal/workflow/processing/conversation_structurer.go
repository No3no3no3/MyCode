package processing

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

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
			if !strings.Contains(validationErr.Error(), ".turn_ids") {
				return nil, fmt.Errorf("%s remained invalid after one repair: %w", structurerStageName, validationErr)
			}
			output, validationErr = salvageStructurerTurnIDs(repairedRaw, window)
			if validationErr != nil {
				return nil, fmt.Errorf("%s remained invalid after one repair: %w", structurerStageName, validationErr)
			}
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

func salvageStructurerTurnIDs(raw json.RawMessage, window ConversationWindow) (rawStructurerOutput, error) {
	var output rawStructurerOutput
	if err := decodeStrictJSON(raw, &output); err != nil {
		return rawStructurerOutput{}, fmt.Errorf("decode structurer JSON: %w", err)
	}
	allowed := make(map[string]struct{}, len(window.Turns))
	for _, turn := range window.Turns {
		allowed[turn.ID] = struct{}{}
	}

	units := make([]rawUnitFragment, 0, len(output.Units))
	for _, unit := range output.Units {
		unit.Knowledge = salvageRawStructurerText(unit.Knowledge, allowed)
		unit.Progress = salvageRawStructurerText(unit.Progress, allowed)
		unit.Questions = salvageRawStructurerText(unit.Questions, allowed)
		unit.Decisions = salvageRawStructurerDecisions(unit.Decisions, allowed)
		unit.Tasks = salvageRawStructurerTasks(unit.Tasks, allowed)
		if len(unit.Knowledge)+len(unit.Decisions)+len(unit.Tasks)+len(unit.Progress)+len(unit.Questions) > 0 {
			units = append(units, unit)
		}
	}
	output.Units = units
	if err := validateRawStructurerOutput(output, window); err != nil {
		return rawStructurerOutput{}, fmt.Errorf("validate salvaged structurer output: %w", err)
	}
	return output, nil
}

func salvageRawStructurerText(items []rawStructurerText, allowed map[string]struct{}) []rawStructurerText {
	result := make([]rawStructurerText, 0, len(items))
	for _, item := range items {
		item.TurnIDs = allowedTurnIDs(item.TurnIDs, allowed)
		if len(item.TurnIDs) > 0 {
			result = append(result, item)
		}
	}
	return result
}

func salvageRawStructurerDecisions(items []rawStructurerDecision, allowed map[string]struct{}) []rawStructurerDecision {
	result := make([]rawStructurerDecision, 0, len(items))
	for _, item := range items {
		item.TurnIDs = allowedTurnIDs(item.TurnIDs, allowed)
		if len(item.TurnIDs) > 0 {
			result = append(result, item)
		}
	}
	return result
}

func salvageRawStructurerTasks(items []rawStructurerTask, allowed map[string]struct{}) []rawStructurerTask {
	result := make([]rawStructurerTask, 0, len(items))
	for _, item := range items {
		item.TurnIDs = allowedTurnIDs(item.TurnIDs, allowed)
		if len(item.TurnIDs) > 0 {
			result = append(result, item)
		}
	}
	return result
}

func allowedTurnIDs(turnIDs []string, allowed map[string]struct{}) []string {
	result := make([]string, 0, len(turnIDs))
	seen := make(map[string]struct{}, len(turnIDs))
	for _, turnID := range turnIDs {
		if _, ok := allowed[turnID]; !ok {
			continue
		}
		if _, duplicate := seen[turnID]; duplicate {
			continue
		}
		seen[turnID] = struct{}{}
		result = append(result, turnID)
	}
	return result
}

func structurerInputFromWindow(window ConversationWindow) structurerStageInput {
	input := structurerStageInput{
		Source:            window.Source,
		ConversationID:    window.ConversationID,
		ConversationTitle: window.ConversationTitle,
		WindowIndex:       window.Index,
		Turns:             make([]indexedStructurerTurn, len(window.Turns)),
	}
	for turnIndex, turn := range window.Turns {
		input.Turns[turnIndex] = indexedStructurerTurn{
			TurnID:   turn.ID,
			Messages: make([]indexedStructurerMessage, len(turn.Messages)),
		}
		for itemIndex, item := range turn.Messages {
			input.Turns[turnIndex].Messages[itemIndex] = indexedStructurerMessage{
				MessageID: item.MessageID,
				Role:      item.Role,
				Content:   item.Content,
			}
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
