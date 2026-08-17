package conversation

import (
	"context"
	"fmt"
)

// SelectionReader is the primitive read boundary used by application-level
// operations that consume a ConversationSelection.
type SelectionReader interface {
	Read(context.Context, ConversationKey, TimeWindow) (UnifiedConversation, error)
}

// LoadSelection expands an Agent/Application selection into individual
// ConversationService reads while preserving the selected order.
func LoadSelection(ctx context.Context, reader SelectionReader, selection ConversationSelection) ([]UnifiedConversation, error) {
	if reader == nil {
		return nil, fmt.Errorf("conversation reader is required")
	}
	if err := selection.Validate(); err != nil {
		return nil, fmt.Errorf("conversation selection: %w", err)
	}
	result := make([]UnifiedConversation, 0, len(selection.Conversations))
	for _, key := range selection.Conversations {
		item, err := reader.Read(ctx, key, selection.Window)
		if err != nil {
			return nil, fmt.Errorf("load selected conversation %s: %w", conversationKeyString(key), err)
		}
		result = append(result, item)
	}
	return result, nil
}
