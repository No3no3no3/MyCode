package conversation

import "testing"

func TestUnifiedConversationValidate(t *testing.T) {
	valid := UnifiedConversation{ID: "conversation-1", Source: SourceCodex, Title: "Architecture discussion", Messages: []ConversationMessage{{Role: RoleUser, Content: "Design the workflow."}}}
	if err := valid.Validate(); err != nil {
		t.Fatalf("valid conversation failed validation: %v", err)
	}
	cases := []struct {
		name   string
		mutate func(*UnifiedConversation)
	}{
		{name: "missing id", mutate: func(c *UnifiedConversation) { c.ID = "" }},
		{name: "unsupported source", mutate: func(c *UnifiedConversation) { c.Source = "gemini" }},
		{name: "missing title", mutate: func(c *UnifiedConversation) { c.Title = "" }},
		{name: "missing messages", mutate: func(c *UnifiedConversation) { c.Messages = nil }},
		{name: "unsupported role", mutate: func(c *UnifiedConversation) { c.Messages[0].Role = "tool" }},
		{name: "missing content", mutate: func(c *UnifiedConversation) { c.Messages[0].Content = " " }},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			conversation := valid
			conversation.Messages = append([]ConversationMessage(nil), valid.Messages...)
			tc.mutate(&conversation)
			if err := conversation.Validate(); err == nil {
				t.Fatal("expected validation error")
			}
		})
	}
}
