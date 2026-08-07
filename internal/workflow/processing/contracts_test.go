package processing

import (
	"encoding/json"
	knowledge "mycode/internal/knowledge/markdown"
	"strings"
	"testing"
	"time"
)

func TestUnifiedConversationValidate(t *testing.T) {
	valid := UnifiedConversation{
		ID:     "conversation-1",
		Source: SourceCodex,
		Title:  "Architecture discussion",
		Messages: []ConversationMessage{
			{Role: RoleUser, Content: "Design the workflow."},
		},
	}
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
			t.Fatalf("valid destination %q failed validation: %v", destinationType, err)
		}
	}
	if err := (Destination{Type: "archive", Name: "Example"}).Validate(); err == nil {
		t.Fatal("expected unsupported destination type to fail")
	}
	if err := (Destination{Type: DestinationTopic, Name: " "}).Validate(); err == nil {
		t.Fatal("expected blank destination name to fail")
	}
}

func TestDecisionValidate(t *testing.T) {
	for _, status := range []DecisionStatus{DecisionActive, DecisionSuperseded, DecisionRejected, DecisionRevoked} {
		decision := Decision{Content: "Use two workflows.", Status: status}
		if err := decision.Validate(); err != nil {
			t.Fatalf("valid decision status %q failed validation: %v", status, err)
		}
	}
	if err := (Decision{Content: "Use two workflows.", Reason: "Keeps routing simple.", Status: DecisionActive}).Validate(); err != nil {
		t.Fatalf("decision with reason failed validation: %v", err)
	}

	cases := []Decision{
		{Content: " ", Status: DecisionActive},
		{Content: "Use two workflows.", Reason: " ", Status: DecisionActive},
		{Content: "Use two workflows.", Status: "unknown"},
	}
	for index, decision := range cases {
		if err := decision.Validate(); err == nil {
			t.Fatalf("case %d: expected validation error", index)
		}
	}
}

func TestTaskValidate(t *testing.T) {
	for _, status := range []TaskStatus{TaskTodo, TaskInProgress, TaskCompleted, TaskCancelled} {
		task := Task{Content: "Design the analyzer schema.", Status: status}
		if err := task.Validate(); err != nil {
			t.Fatalf("valid task status %q failed validation: %v", status, err)
		}
	}
	if err := (Task{Content: " ", Status: TaskTodo}).Validate(); err == nil {
		t.Fatal("expected blank task content to fail")
	}
	if err := (Task{Content: "Design the analyzer schema.", Status: "unknown"}).Validate(); err == nil {
		t.Fatal("expected unsupported task status to fail")
	}
}

func TestStructuredKnowledgeRecordValidate(t *testing.T) {
	base := StructuredKnowledgeRecord{
		Title:       "Architecture discussion",
		Summary:     "The workflow structure was decided.",
		Destination: Destination{Type: DestinationProject, Name: "Personal AI Assistant"},
		UnitTitle:   "Workflow architecture",
	}

	withDecision := base
	withDecision.Decisions = []Decision{{Content: "Use two workflows.", Status: DecisionActive}}
	if err := withDecision.Validate(); err != nil {
		t.Fatalf("record containing only a decision failed validation: %v", err)
	}

	withTask := base
	withTask.Tasks = []Task{{Content: "Design the analyzer schema.", Status: TaskTodo}}
	if err := withTask.Validate(); err != nil {
		t.Fatalf("record containing only a task failed validation: %v", err)
	}

	if err := base.Validate(); err == nil {
		t.Fatal("expected record without extracted items to fail")
	}

	invalidDecision := withDecision
	invalidDecision.Decisions = append([]Decision(nil), withDecision.Decisions...)
	invalidDecision.Decisions[0].Status = "unknown"
	if err := invalidDecision.Validate(); err == nil || !strings.Contains(err.Error(), "decisions[0]") {
		t.Fatalf("expected indexed decision error, got %v", err)
	}

	invalidTask := withTask
	invalidTask.Tasks = append([]Task(nil), withTask.Tasks...)
	invalidTask.Tasks[0].Content = " "
	if err := invalidTask.Validate(); err == nil || !strings.Contains(err.Error(), "tasks[0]") {
		t.Fatalf("expected indexed task error, got %v", err)
	}

	invalidKnowledge := base
	invalidKnowledge.Knowledge = []string{" "}
	if err := invalidKnowledge.Validate(); err == nil || !strings.Contains(err.Error(), "knowledge[0]") {
		t.Fatalf("expected indexed knowledge error, got %v", err)
	}

	invalidRecords := []StructuredKnowledgeRecord{
		{Summary: base.Summary, Destination: base.Destination, UnitTitle: base.UnitTitle, Knowledge: []string{"knowledge"}},
		{Title: base.Title, Destination: base.Destination, UnitTitle: base.UnitTitle, Knowledge: []string{"knowledge"}},
		{Title: base.Title, Summary: base.Summary, Destination: Destination{Type: "archive", Name: "Example"}, UnitTitle: base.UnitTitle, Knowledge: []string{"knowledge"}},
		{Title: base.Title, Summary: base.Summary, Destination: base.Destination, UnitTitle: base.UnitTitle, Progress: []string{" "}},
		{Title: base.Title, Summary: base.Summary, Destination: base.Destination, UnitTitle: base.UnitTitle, Questions: []string{" "}},
		{Title: base.Title, Summary: base.Summary, Destination: base.Destination, Knowledge: []string{"knowledge"}},
	}
	for index, record := range invalidRecords {
		if err := record.Validate(); err == nil {
			t.Fatalf("record case %d: expected validation error", index)
		}
	}
	topicWithTask := base
	topicWithTask.Destination = Destination{Type: DestinationTopic, Name: "Agent"}
	topicWithTask.Tasks = []Task{{Content: "Implement it.", Status: TaskTodo}}
	if err := topicWithTask.Validate(); err == nil || !strings.Contains(err.Error(), "topic record") {
		t.Fatalf("expected topic execution state to fail, got %v", err)
	}
}

func TestPlanningInputValidate(t *testing.T) {
	record := StructuredKnowledgeRecord{
		Title:       "Architecture discussion",
		Summary:     "The workflow structure was decided.",
		Destination: Destination{Type: DestinationProject, Name: "Personal AI Assistant"},
		UnitTitle:   "Workflow architecture",
		Knowledge:   []string{"The retriever belongs to the assistant."},
	}
	if err := (PlanningInput{Record: record, FallbackKey: "unit-1"}).Validate(); err != nil {
		t.Fatalf("valid planning input failed validation: %v", err)
	}
	if err := (PlanningInput{Record: record}).Validate(); err == nil || !strings.Contains(err.Error(), "fallback key") {
		t.Fatalf("expected fallback key error, got %v", err)
	}
	if err := (PlanningInput{FallbackKey: "unit-1"}).Validate(); err == nil || !strings.Contains(err.Error(), "record:") {
		t.Fatalf("expected wrapped record error, got %v", err)
	}
}

func TestMarkdownOperationValidate(t *testing.T) {
	valid := []MarkdownOperation{
		{Section: knowledge.SectionDecisions, Subheading: "Architecture", Action: MarkdownAppend, ItemID: "decision-1", Content: "Use two workflows.", Reason: "Keep the boundary small.", DecisionStatus: DecisionActive},
		{Section: knowledge.SectionDecisions, Subheading: "Architecture", Action: MarkdownReplace, TargetItemID: "decision-1", Content: "Use two top-level workflows.", DecisionStatus: DecisionSuperseded},
		{Section: knowledge.SectionTasks, Action: MarkdownRemove, TargetItemID: "task-1"},
		{Section: knowledge.SectionTasks, Subheading: "Architecture", Action: MarkdownAppend, ItemID: "task-2", Content: "Implement the planner.", TaskStatus: TaskTodo},
		{Section: knowledge.SectionOverview, Action: MarkdownReplace, TargetItemID: knowledge.SummaryItemID, Content: "Current project summary."},
	}
	for _, operation := range valid {
		if err := operation.Validate(); err != nil {
			t.Fatalf("valid %q operation failed validation: %v", operation.Action, err)
		}
	}

	invalid := []MarkdownOperation{
		{Action: MarkdownAppend, ItemID: "decision-1", Content: "content"},
		{Section: "references", Action: MarkdownAppend, ItemID: "reference-1", Content: "content"},
		{Section: "decisions", Action: "upsert", ItemID: "decision-1", Content: "content"},
		{Section: "decisions", Action: MarkdownAppend, Content: "content"},
		{Section: "decisions", Action: MarkdownAppend, ItemID: "decision-1", TargetItemID: "old", Content: "content"},
		{Section: "decisions", Action: MarkdownAppend, ItemID: "decision-1"},
		{Section: "decisions", Action: MarkdownReplace, ItemID: "decision-2", TargetItemID: "decision-1", Content: "content"},
		{Section: "decisions", Action: MarkdownReplace, Content: "content"},
		{Section: "decisions", Action: MarkdownReplace, TargetItemID: "decision-1"},
		{Section: "tasks", Action: MarkdownRemove, ItemID: "task-1", TargetItemID: "task-1"},
		{Section: "tasks", Action: MarkdownRemove},
		{Section: "tasks", Action: MarkdownRemove, TargetItemID: "task-1", Content: "content"},
		{Section: knowledge.SectionDecisions, Action: MarkdownAppend, ItemID: "decision-2", Content: "Use structured output."},
		{Section: knowledge.SectionTasks, Action: MarkdownAppend, ItemID: "task-2", Content: "Implement the planner."},
		{Section: knowledge.SectionKnowledge, Action: MarkdownAppend, ItemID: "knowledge-2", Content: "Knowledge.", TaskStatus: TaskTodo},
		{Section: knowledge.SectionOverview, Action: MarkdownAppend, ItemID: "summary-2", Content: "Summary."},
		{Section: knowledge.SectionKnowledge, Action: MarkdownAppend, ItemID: "bad id", Content: "Knowledge."},
		{Section: knowledge.SectionKnowledge, Action: MarkdownReplace, TargetItemID: knowledge.SummaryItemID, Content: "Knowledge."},
		{Section: knowledge.SectionOverview, Action: MarkdownRemove, TargetItemID: knowledge.SummaryItemID},
	}
	for index, operation := range invalid {
		if err := operation.Validate(); err == nil {
			t.Fatalf("case %d: expected validation error for %#v", index, operation)
		}
	}
}

func TestMarkdownPlanAndWrittenItemRefValidate(t *testing.T) {
	for _, filePath := range []string{"topics/agent.md", "projects/personal-ai-assistant.md", "projects/个人-ai-助手.md", "inbox/codex-123.md"} {
		plan := MarkdownUpdatePlan{
			FilePath: filePath,
			Operations: []MarkdownOperation{{
				Section:    "knowledge",
				Subheading: "Architecture",
				Action:     MarkdownAppend,
				ItemID:     "knowledge-1",
				Content:    "The retriever belongs to the assistant.",
			}},
		}
		if err := plan.Validate(); err != nil {
			t.Fatalf("valid plan path %q failed validation: %v", filePath, err)
		}
	}

	invalidPaths := []string{"../topics/agent.md", "topics/agent/notes.md", "/topics/agent.md", "topics/agent.txt"}
	for _, filePath := range invalidPaths {
		if err := (WrittenItemRef{FilePath: filePath, ItemID: "knowledge-1", Section: "knowledge"}).Validate(); err == nil {
			t.Fatalf("expected path %q to fail validation", filePath)
		}
		if err := (MarkdownUpdatePlan{
			FilePath: filePath,
			Operations: []MarkdownOperation{{
				Section: "knowledge",
				Action:  MarkdownAppend,
				ItemID:  "knowledge-1",
				Content: "content",
			}},
		}).Validate(); err == nil {
			t.Fatalf("expected plan path %q to fail validation", filePath)
		}
	}

	if err := (MarkdownUpdatePlan{FilePath: "topics/agent.md"}).Validate(); err == nil {
		t.Fatal("expected plan without operations to fail")
	}
	if err := (MarkdownUpdatePlan{
		FilePath:    "topics/agent.md",
		CreateTitle: "bad\ntitle",
		Operations: []MarkdownOperation{{
			Section:    knowledge.SectionKnowledge,
			Subheading: "Architecture",
			Action:     MarkdownAppend,
			ItemID:     "knowledge-1",
			Content:    "content",
		}},
	}).Validate(); err == nil {
		t.Fatal("expected multiline create title to fail")
	}
	if err := (MarkdownUpdatePlan{
		FilePath: "topics/agent.md",
		Operations: []MarkdownOperation{{
			Section:    knowledge.SectionProgress,
			Subheading: "Architecture",
			Action:     MarkdownAppend,
			ItemID:     "progress-1",
			Content:    "Implemented the analyzer.",
		}},
	}).Validate(); err == nil || !strings.Contains(err.Error(), "operations[0]") {
		t.Fatalf("expected topic progress operation to fail, got %v", err)
	}
	if err := (MarkdownUpdatePlan{
		FilePath: "projects/assistant.md",
		Operations: []MarkdownOperation{{
			Section:    knowledge.SectionProgress,
			Subheading: "Architecture",
			Action:     MarkdownAppend,
			ItemID:     "progress-1",
			Content:    "Implemented the analyzer.",
		}},
	}).Validate(); err != nil {
		t.Fatalf("project progress operation failed validation: %v", err)
	}
	if err := (MarkdownUpdatePlan{
		FilePath:   "topics/agent.md",
		Operations: []MarkdownOperation{{Section: "knowledge", Action: MarkdownAppend}},
	}).Validate(); err == nil || !strings.Contains(err.Error(), "operations[0]") {
		t.Fatalf("expected indexed operation error, got %v", err)
	}
	if err := (MarkdownUpdatePlan{
		FilePath: "topics/agent.md",
		Operations: []MarkdownOperation{
			{Section: "knowledge", Subheading: "Architecture", Action: MarkdownAppend, ItemID: "knowledge-1", Content: "content"},
			{Section: "knowledge", Subheading: "Architecture", Action: MarkdownReplace, TargetItemID: "knowledge-1", Content: "updated content"},
		},
	}).Validate(); err == nil || !strings.Contains(err.Error(), "operations[1]") {
		t.Fatalf("expected duplicate item operation error, got %v", err)
	}
	if err := (WrittenItemRef{FilePath: "topics/agent.md", Section: "knowledge"}).Validate(); err == nil {
		t.Fatal("expected written item without item ID to fail")
	}
	if err := (WrittenItemRef{FilePath: "topics/agent.md", ItemID: "knowledge-1"}).Validate(); err == nil {
		t.Fatal("expected written item without section to fail")
	}
	if err := (WrittenItemRef{
		FilePath: "topics/agent.md",
		ItemID:   "progress-1",
		Section:  knowledge.SectionProgress,
	}).Validate(); err == nil {
		t.Fatal("expected topic progress write to fail")
	}
}

func TestProcessingReceiptValidate(t *testing.T) {
	now := time.Date(2026, time.August, 2, 2, 0, 0, 0, time.UTC)
	write := WrittenItemRef{FilePath: "projects/personal-ai-assistant.md", ItemID: "decision-1", Section: "decisions"}

	completed := ProcessingReceipt{
		ProcessingKey: "codex:conversation-1:v1",
		Status:        ProcessingCompleted,
		Writes:        []WrittenItemRef{write},
		ProcessedAt:   now,
	}
	if err := completed.Validate(); err != nil {
		t.Fatalf("valid completed receipt failed validation: %v", err)
	}
	if err := (ProcessingReceipt{
		ProcessingKey: "codex:conversation-1:v1",
		Status:        ProcessingFailed,
		ProcessedAt:   now,
	}).Validate(); err != nil {
		t.Fatalf("valid failed receipt failed validation: %v", err)
	}
	if err := (ProcessingReceipt{
		ProcessingKey: "codex:conversation-1:v1",
		Status:        ProcessingFailed,
		Writes:        []WrittenItemRef{write},
		ProcessedAt:   now,
	}).Validate(); err != nil {
		t.Fatalf("valid failed receipt with partial writes failed validation: %v", err)
	}
	if err := (ProcessingReceipt{
		ProcessingKey: "codex:conversation-2:v1",
		Status:        ProcessingCompleted,
		ProcessedAt:   now,
	}).Validate(); err != nil {
		t.Fatalf("valid no-change receipt failed validation: %v", err)
	}

	cases := []ProcessingReceipt{
		{Status: ProcessingFailed, ProcessedAt: now},
		{ProcessingKey: "key", Status: "unknown", ProcessedAt: now},
		{ProcessingKey: "key", Status: ProcessingFailed},
		{ProcessingKey: "key", Status: ProcessingFailed, Writes: []WrittenItemRef{{FilePath: "bad.md", ItemID: "item-1", Section: "knowledge"}}, ProcessedAt: now},
	}
	for index, receipt := range cases {
		if err := receipt.Validate(); err == nil {
			t.Fatalf("case %d: expected validation error", index)
		}
	}

	invalidWrite := completed
	invalidWrite.Writes = append([]WrittenItemRef(nil), completed.Writes...)
	invalidWrite.Writes[0].ItemID = ""
	if err := invalidWrite.Validate(); err == nil || !strings.Contains(err.Error(), "writes[0]") {
		t.Fatalf("expected indexed write error, got %v", err)
	}
}

func TestStructuredKnowledgeRecordJSONUsesTypedDecisionAndTaskObjects(t *testing.T) {
	record := StructuredKnowledgeRecord{
		Title:       "Architecture discussion",
		Summary:     "The workflow structure was decided.",
		Destination: Destination{Type: DestinationProject, Name: "Personal AI Assistant"},
		UnitTitle:   "Workflow architecture",
		Decisions: []Decision{{
			Content: "Use two workflows.",
			Reason:  "Keeps routing simple.",
			Status:  DecisionActive,
		}},
		Tasks: []Task{{Content: "Design the analyzer schema.", Status: TaskTodo}},
	}
	payload, err := json.Marshal(record)
	if err != nil {
		t.Fatal(err)
	}

	var raw struct {
		Decisions []map[string]any `json:"decisions"`
		Tasks     []map[string]any `json:"tasks"`
	}
	if err := json.Unmarshal(payload, &raw); err != nil {
		t.Fatal(err)
	}
	if len(raw.Decisions) != 1 || raw.Decisions[0]["reason"] != "Keeps routing simple." {
		t.Fatalf("unexpected decisions JSON: %s", payload)
	}
	if len(raw.Tasks) != 1 || raw.Tasks[0]["status"] != string(TaskTodo) {
		t.Fatalf("unexpected tasks JSON: %s", payload)
	}
}
