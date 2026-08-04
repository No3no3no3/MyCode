package message

import (
	"strings"
	"testing"
)

func TestStructuredRequestValidate(t *testing.T) {
	valid := StructuredRequest{
		Messages: []Message{UserMessage("extract")},
		Schema: JSONSchema{
			Name:   "conversation_record-v1",
			Schema: map[string]any{"type": "object"},
		},
	}
	if err := valid.Validate(); err != nil {
		t.Fatalf("valid request failed validation: %v", err)
	}

	tests := []struct {
		name    string
		request StructuredRequest
		want    string
	}{
		{name: "messages", request: StructuredRequest{Schema: valid.Schema}, want: "messages"},
		{name: "schema name", request: StructuredRequest{Messages: valid.Messages, Schema: JSONSchema{Schema: valid.Schema.Schema}}, want: "schema name"},
		{name: "schema name characters", request: StructuredRequest{Messages: valid.Messages, Schema: JSONSchema{Name: "record.v1", Schema: valid.Schema.Schema}}, want: "unsupported character"},
		{name: "schema", request: StructuredRequest{Messages: valid.Messages, Schema: JSONSchema{Name: "record"}}, want: "JSON schema"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			if err := test.request.Validate(); err == nil || !strings.Contains(err.Error(), test.want) {
				t.Fatalf("expected error containing %q, got %v", test.want, err)
			}
		})
	}
}
