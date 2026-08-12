package model

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"mycode/internal/config"
	"mycode/internal/core/message"
	"mycode/internal/tools"
)

func TestOpenAIStructuredOutputMapsJSONSchemaRequest(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/chat/completions" {
			t.Fatalf("unexpected path: %s", r.URL.Path)
		}
		if r.Header.Get("Authorization") != "Bearer openai-key" {
			t.Fatalf("unexpected authorization header: %q", r.Header.Get("Authorization"))
		}
		var body map[string]any
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Fatal(err)
		}
		if body["model"] != "gpt-test" || body["max_tokens"] != float64(512) {
			t.Fatalf("unexpected base payload: %#v", body)
		}
		if body["stream"] != true || r.Header.Get("Accept") != "text/event-stream" {
			t.Fatalf("structured request must request an SSE response: body=%#v headers=%#v", body, r.Header)
		}
		if _, exists := body["tools"]; exists {
			t.Fatalf("structured request must not advertise agent tools: %#v", body["tools"])
		}
		responseFormat := objectField(t, body, "response_format")
		if responseFormat["type"] != "json_schema" {
			t.Fatalf("unexpected response format: %#v", responseFormat)
		}
		format := objectField(t, responseFormat, "json_schema")
		if format["name"] != "record_v1" || format["description"] != "A record" || format["strict"] != true {
			t.Fatalf("unexpected JSON schema format: %#v", format)
		}
		schema := objectField(t, format, "schema")
		if schema["type"] != "object" {
			t.Fatalf("unexpected schema: %#v", schema)
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"choices": []map[string]any{{
				"finish_reason": "stop",
				"message":       map[string]any{"role": "assistant", "content": `{"summary":"done"}`},
			}},
		})
	}))
	defer server.Close()

	registry := tools.NewRegistry([]tools.Definition{{Name: "must_not_be_sent"}}, tools.Metadata{})
	adapter := NewOpenAI(staticRuntime(config.Runtime{
		Model: "gpt-test", BaseURL: server.URL, APIKey: "openai-key", MaxOutputTokens: 512,
	}), registry)
	response, err := adapter.GenerateStructured(context.Background(), testStructuredRequest())
	if err != nil {
		t.Fatal(err)
	}
	if response.Status != message.StructuredOutputCompleted || string(response.JSON) != `{"summary":"done"}` || response.Diagnostics.StopReason != "stop" {
		t.Fatalf("unexpected structured response: %#v", response)
	}
}

func TestOpenAIStructuredOutputAssemblesEventStream(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("content-type", "text/event-stream")
		body := strings.Join([]string{
			`data: {"choices":[{"delta":{"role":"assistant"},"finish_reason":null}]}`,
			`data: {"choices":[{"delta":{"content":"{\"summary\":\""},"finish_reason":null}]}`,
			`data: {"choices":[{"delta":{"content":"done"},"finish_reason":null}]}`,
			`data: {"choices":[{"delta":{"content":"\"}"},"finish_reason":null}]}`,
			`data: {"choices":[{"delta":{"content":""},"finish_reason":"stop"}]}`,
			`data: {"choices":[],"usage":{"prompt_tokens":10,"completion_tokens":5}}`,
			`data: [DONE]`,
		}, "\n\n") + "\n\n"
		_, _ = w.Write([]byte(body))
	}))
	defer server.Close()

	adapter := NewOpenAI(staticRuntime(config.Runtime{Model: "gpt-test", BaseURL: server.URL}), tools.NewRegistry(nil, tools.Metadata{}))
	response, err := adapter.GenerateStructured(context.Background(), testStructuredRequest())
	if err != nil {
		t.Fatal(err)
	}
	if response.Status != message.StructuredOutputCompleted || string(response.JSON) != `{"summary":"done"}` || response.Diagnostics.StopReason != "stop" {
		t.Fatalf("unexpected structured response: %#v", response)
	}
}

func TestOpenAIStructuredOutputRetriesTransientStreamFailureOnce(t *testing.T) {
	calls := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		calls++
		w.Header().Set("content-type", "text/event-stream")
		if calls == 1 {
			_, _ = w.Write([]byte("data: {\"error\":{\"message\":\"Upstream HTTP/2 stream failed\"}}\n\ndata: [DONE]\n\n"))
			return
		}
		_, _ = w.Write([]byte("data: {\"choices\":[{\"delta\":{\"content\":\"{\\\"summary\\\":\\\"done\\\"}\"},\"finish_reason\":null}]}\n\ndata: {\"choices\":[{\"delta\":{\"content\":\"\"},\"finish_reason\":\"stop\"}]}\n\ndata: [DONE]\n\n"))
	}))
	defer server.Close()

	adapter := NewOpenAI(staticRuntime(config.Runtime{Model: "gpt-test", BaseURL: server.URL}), tools.NewRegistry(nil, tools.Metadata{}))
	response, err := adapter.GenerateStructured(context.Background(), testStructuredRequest())
	if err != nil {
		t.Fatal(err)
	}
	if calls != 2 || string(response.JSON) != `{"summary":"done"}` {
		t.Fatalf("unexpected retry result: calls=%d response=%#v", calls, response)
	}
}

func TestOpenAIStructuredOutputDoesNotRetryPermanentHTTPError(t *testing.T) {
	calls := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		calls++
		w.WriteHeader(http.StatusBadRequest)
		_ = json.NewEncoder(w).Encode(map[string]any{"error": map[string]any{"message": "schema is unsupported"}})
	}))
	defer server.Close()

	adapter := NewOpenAI(staticRuntime(config.Runtime{Model: "gpt-test", BaseURL: server.URL}), tools.NewRegistry(nil, tools.Metadata{}))
	_, err := adapter.GenerateStructured(context.Background(), testStructuredRequest())
	if err == nil || calls != 1 || !strings.Contains(err.Error(), "schema is unsupported") {
		t.Fatalf("unexpected permanent error result: calls=%d err=%v", calls, err)
	}
}

func TestOpenAIStructuredOutputReportsNonJSONGatewayResponse(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("content-type", "text/plain")
		w.WriteHeader(http.StatusGatewayTimeout)
		_, _ = w.Write([]byte("error code: 524"))
	}))
	defer server.Close()

	adapter := NewOpenAI(staticRuntime(config.Runtime{Model: "gpt-test", BaseURL: server.URL}), tools.NewRegistry(nil, tools.Metadata{}))
	_, err := adapter.GenerateStructured(context.Background(), testStructuredRequest())
	if err == nil || !strings.Contains(err.Error(), "status 504") || !strings.Contains(err.Error(), "error code: 524") {
		t.Fatalf("unexpected error: %v", err)
	}
}

func TestOpenAIStructuredOutputDistinguishesRefusalTruncationAndError(t *testing.T) {
	tests := []struct {
		name       string
		statusCode int
		body       map[string]any
		wantStatus message.StructuredOutputStatus
		wantReason string
		wantError  string
	}{
		{
			name: "refusal",
			body: map[string]any{"choices": []map[string]any{{
				"finish_reason": "stop",
				"message":       map[string]any{"refusal": "request declined"},
			}}},
			wantStatus: message.StructuredOutputRefused,
			wantReason: "request declined",
		},
		{
			name: "truncation",
			body: map[string]any{"choices": []map[string]any{{
				"finish_reason": "length",
				"message":       map[string]any{"content": `{"summary":`},
			}}},
			wantStatus: message.StructuredOutputTruncated,
		},
		{
			name: "content filter is not token truncation",
			body: map[string]any{"choices": []map[string]any{{
				"finish_reason": "content_filter",
				"message":       map[string]any{"content": ""},
			}}},
			wantError: "blocked by the content filter",
		},
		{
			name:       "api error",
			statusCode: http.StatusBadRequest,
			body:       map[string]any{"error": map[string]any{"message": "schema is unsupported"}},
			wantError:  "schema is unsupported",
		},
		{
			name: "invalid completed JSON",
			body: map[string]any{"choices": []map[string]any{{
				"finish_reason": "stop",
				"message":       map[string]any{"content": `{"summary":`},
			}}},
			wantError: "invalid JSON",
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				statusCode := test.statusCode
				if statusCode == 0 {
					statusCode = http.StatusOK
				}
				w.WriteHeader(statusCode)
				_ = json.NewEncoder(w).Encode(test.body)
			}))
			defer server.Close()

			adapter := NewOpenAI(staticRuntime(config.Runtime{Model: "gpt-test", BaseURL: server.URL}), tools.NewRegistry(nil, tools.Metadata{}))
			response, err := adapter.GenerateStructured(context.Background(), testStructuredRequest())
			if test.wantError != "" {
				if err == nil || !strings.Contains(err.Error(), test.wantError) {
					t.Fatalf("expected error containing %q, got response=%#v err=%v", test.wantError, response, err)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if response.Status != test.wantStatus || response.Refusal != test.wantReason {
				t.Fatalf("unexpected response: %#v", response)
			}
		})
	}
}

func TestAnthropicStructuredOutputMapsJSONSchemaRequest(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/messages" {
			t.Fatalf("unexpected path: %s", r.URL.Path)
		}
		if r.Header.Get("x-api-key") != "anthropic-key" || r.Header.Get("anthropic-version") != "2023-06-01" {
			t.Fatalf("unexpected Anthropic headers: %#v", r.Header)
		}
		var body map[string]any
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Fatal(err)
		}
		if body["model"] != "claude-test" || body["max_tokens"] != float64(defaultAnthropicMaxOutputTokens) || body["system"] != "extract records" {
			t.Fatalf("unexpected base payload: %#v", body)
		}
		if _, exists := body["tools"]; exists {
			t.Fatalf("structured request must not advertise agent tools: %#v", body["tools"])
		}
		outputConfig := objectField(t, body, "output_config")
		format := objectField(t, outputConfig, "format")
		if format["type"] != "json_schema" {
			t.Fatalf("unexpected output format: %#v", format)
		}
		schema := objectField(t, format, "schema")
		if schema["type"] != "object" {
			t.Fatalf("unexpected schema: %#v", schema)
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"stop_reason": "end_turn",
			"content":     []map[string]any{{"type": "text", "text": `{"summary":"done"}`}},
		})
	}))
	defer server.Close()

	registry := tools.NewRegistry([]tools.Definition{{Name: "must_not_be_sent"}}, tools.Metadata{})
	adapter := NewAnthropic(staticRuntime(config.Runtime{
		Model: "claude-test", BaseURL: server.URL, APIKey: "anthropic-key",
	}), registry)
	response, err := adapter.GenerateStructured(context.Background(), testStructuredRequest())
	if err != nil {
		t.Fatal(err)
	}
	if response.Status != message.StructuredOutputCompleted || string(response.JSON) != `{"summary":"done"}` || response.Diagnostics.StopReason != "end_turn" {
		t.Fatalf("unexpected structured response: %#v", response)
	}
}

func TestAnthropicStructuredOutputDistinguishesRefusalTruncationAndError(t *testing.T) {
	tests := []struct {
		name       string
		statusCode int
		body       map[string]any
		wantStatus message.StructuredOutputStatus
		wantReason string
		wantError  string
	}{
		{
			name: "refusal",
			body: map[string]any{
				"stop_reason":  "refusal",
				"stop_details": map[string]any{"type": "refusal", "category": "safety", "explanation": "request declined"},
				"content":      []any{},
			},
			wantStatus: message.StructuredOutputRefused,
			wantReason: "request declined",
		},
		{
			name: "truncation",
			body: map[string]any{
				"stop_reason": "max_tokens",
				"content":     []map[string]any{{"type": "text", "text": `{"summary":`}},
			},
			wantStatus: message.StructuredOutputTruncated,
		},
		{
			name: "context window truncation",
			body: map[string]any{
				"stop_reason": "model_context_window_exceeded",
				"content":     []any{},
			},
			wantStatus: message.StructuredOutputTruncated,
		},
		{
			name:       "api error",
			statusCode: http.StatusBadRequest,
			body:       map[string]any{"error": map[string]any{"message": "schema is too complex"}},
			wantError:  "schema is too complex",
		},
		{
			name: "invalid completed JSON",
			body: map[string]any{
				"stop_reason": "end_turn",
				"content":     []map[string]any{{"type": "text", "text": `{"summary":`}},
			},
			wantError: "invalid JSON",
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				statusCode := test.statusCode
				if statusCode == 0 {
					statusCode = http.StatusOK
				}
				w.WriteHeader(statusCode)
				_ = json.NewEncoder(w).Encode(test.body)
			}))
			defer server.Close()

			adapter := NewAnthropic(staticRuntime(config.Runtime{Model: "claude-test", BaseURL: server.URL}), tools.NewRegistry(nil, tools.Metadata{}))
			response, err := adapter.GenerateStructured(context.Background(), testStructuredRequest())
			if test.wantError != "" {
				if err == nil || !strings.Contains(err.Error(), test.wantError) {
					t.Fatalf("expected error containing %q, got response=%#v err=%v", test.wantError, response, err)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if response.Status != test.wantStatus || response.Refusal != test.wantReason {
				t.Fatalf("unexpected response: %#v", response)
			}
		})
	}
}

func testStructuredRequest() message.StructuredRequest {
	return message.StructuredRequest{
		Messages: []message.Message{
			message.SystemMessage("extract records"),
			message.UserMessage("conversation"),
		},
		Schema: message.JSONSchema{
			Name:        "record_v1",
			Description: "A record",
			Schema: map[string]any{
				"type":                 "object",
				"properties":           map[string]any{"summary": map[string]any{"type": "string"}},
				"required":             []string{"summary"},
				"additionalProperties": false,
			},
		},
	}
}

func staticRuntime(runtime config.Runtime) RuntimeProvider {
	return func(context.Context) (config.Runtime, error) {
		return runtime, nil
	}
}

func objectField(t *testing.T, object map[string]any, name string) map[string]any {
	t.Helper()
	value, ok := object[name].(map[string]any)
	if !ok {
		t.Fatalf("field %q is not an object: %#v", name, object[name])
	}
	return value
}
