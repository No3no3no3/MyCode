package pipeline

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"sync"
	"testing"

	"mycode/internal/core/message"
)

type fakeStructuredGenerator struct {
	mu        sync.Mutex
	responses []message.StructuredResponse
	errors    []error
	requests  []message.StructuredRequest
}

func (f *fakeStructuredGenerator) GenerateStructured(_ context.Context, request message.StructuredRequest) (message.StructuredResponse, error) {
	f.mu.Lock()
	defer f.mu.Unlock()

	f.requests = append(f.requests, request)
	if err := request.Validate(); err != nil {
		return message.StructuredResponse{}, fmt.Errorf("invalid structured request: %w", err)
	}
	index := len(f.requests) - 1
	if index < len(f.errors) && f.errors[index] != nil {
		return message.StructuredResponse{}, f.errors[index]
	}
	if index >= len(f.responses) {
		return message.StructuredResponse{}, fmt.Errorf("unexpected structured generation call %d", index+1)
	}
	return f.responses[index], nil
}

func completedStructuredResponse(t *testing.T, value any) message.StructuredResponse {
	t.Helper()
	encoded, err := json.Marshal(value)
	if err != nil {
		t.Fatalf("marshal structured response: %v", err)
	}
	return message.StructuredResponse{Status: message.StructuredOutputCompleted, JSON: encoded}
}

func TestDecodeStrictJSONRejectsUnknownAndTrailingValues(t *testing.T) {
	type result struct {
		Value string `json:"value"`
	}
	for _, raw := range []string{`{"value":"ok","extra":true}`, `{"value":"ok"} {"value":"second"}`} {
		var decoded result
		if err := decodeStrictJSON(json.RawMessage(raw), &decoded); err == nil {
			t.Fatalf("decodeStrictJSON(%s) unexpectedly succeeded", raw)
		}
	}
	var decoded result
	if err := decodeStrictJSON(json.RawMessage(`{"value":"ok"}`), &decoded); err != nil || strings.TrimSpace(decoded.Value) != "ok" {
		t.Fatalf("valid strict JSON failed: value=%q err=%v", decoded.Value, err)
	}
}
