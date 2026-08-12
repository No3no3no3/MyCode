package processing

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

func TestDestinationValidate(t *testing.T) {
	for _, destinationType := range []DestinationType{DestinationTopic, DestinationProject, DestinationInbox} {
		if err := (Destination{Type: destinationType, Name: "Example"}).Validate(); err != nil {
			t.Fatalf("valid destination %q failed: %v", destinationType, err)
		}
	}
	if err := (Destination{Type: "archive", Name: "Example"}).Validate(); err == nil {
		t.Fatal("expected unsupported type")
	}
	if err := (Destination{Type: DestinationTopic, Name: " "}).Validate(); err == nil {
		t.Fatal("expected blank name")
	}
}

func TestDecisionValidate(t *testing.T) {
	for _, status := range []DecisionStatus{DecisionActive, DecisionSuperseded, DecisionRejected, DecisionRevoked} {
		if err := (Decision{Content: "Use two workflows.", Status: status}).Validate(); err != nil {
			t.Fatalf("valid status %q failed: %v", status, err)
		}
	}
	for _, decision := range []Decision{{Content: " ", Status: DecisionActive}, {Content: "Use two workflows.", Reason: " ", Status: DecisionActive}, {Content: "Use two workflows.", Status: "unknown"}} {
		if err := decision.Validate(); err == nil {
			t.Fatal("expected invalid decision")
		}
	}
}

func TestTaskValidate(t *testing.T) {
	for _, status := range []TaskStatus{TaskTodo, TaskInProgress, TaskCompleted, TaskCancelled} {
		if err := (Task{Content: "Design the schema.", Status: status}).Validate(); err != nil {
			t.Fatalf("valid status %q failed: %v", status, err)
		}
	}
	if err := (Task{Content: " ", Status: TaskTodo}).Validate(); err == nil {
		t.Fatal("expected blank task")
	}
	if err := (Task{Content: "Design the schema.", Status: "unknown"}).Validate(); err == nil {
		t.Fatal("expected unsupported task status")
	}
}
