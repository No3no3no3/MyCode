package message

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
)

// StructuredGenerator produces JSON constrained by a caller-provided schema.
// Implementations must support concurrent GenerateStructured calls.
// Model refusals and truncated generations are returned as explicit response
// statuses; request, transport, and protocol failures are returned as errors.
type StructuredGenerator interface {
	GenerateStructured(context.Context, StructuredRequest) (StructuredResponse, error)
}

type StructuredRequest struct {
	Messages []Message
	Schema   JSONSchema
}

type JSONSchema struct {
	Name        string
	Description string
	Schema      map[string]any
}

func (r StructuredRequest) Validate() error {
	if len(r.Messages) == 0 {
		return fmt.Errorf("structured output messages are required")
	}
	name := strings.TrimSpace(r.Schema.Name)
	if name == "" {
		return fmt.Errorf("structured output schema name is required")
	}
	if len(name) > 64 {
		return fmt.Errorf("structured output schema name must not exceed 64 characters")
	}
	for _, character := range name {
		if (character >= 'a' && character <= 'z') ||
			(character >= 'A' && character <= 'Z') ||
			(character >= '0' && character <= '9') ||
			character == '_' || character == '-' {
			continue
		}
		return fmt.Errorf("structured output schema name contains unsupported character %q", character)
	}
	if len(r.Schema.Schema) == 0 {
		return fmt.Errorf("structured output JSON schema is required")
	}
	return nil
}

type StructuredOutputStatus string

const (
	StructuredOutputCompleted StructuredOutputStatus = "completed"
	StructuredOutputRefused   StructuredOutputStatus = "refused"
	StructuredOutputTruncated StructuredOutputStatus = "truncated"
)

type StructuredResponse struct {
	Status      StructuredOutputStatus
	JSON        json.RawMessage
	Refusal     string
	Diagnostics StructuredDiagnostics
}

type StructuredDiagnostics struct {
	StopReason string
}
