package model

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"strings"
	"time"

	"mycode/internal/config"
	"mycode/internal/core/message"
	"mycode/internal/tools"
)

type OpenAI struct {
	runtime RuntimeProvider
	tools   *tools.Registry
	client  *http.Client
}

const openAIStructuredMaxAttempts = 2

func NewOpenAI(runtime RuntimeProvider, registry *tools.Registry) *OpenAI {
	return &OpenAI{runtime: runtime, tools: registry, client: http.DefaultClient}
}

func (o *OpenAI) Next(ctx context.Context, messages []message.Message) (message.Step, error) {
	runtime, err := o.runtime(ctx)
	if err != nil {
		return message.Step{}, err
	}
	body, err := json.Marshal(toOpenAIPayload(runtime, o.tools, messages))
	if err != nil {
		return message.Step{}, err
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, strings.TrimRight(runtime.BaseURL, "/")+"/v1/chat/completions", bytes.NewReader(body))
	if err != nil {
		return message.Step{}, err
	}
	req.Header.Set("content-type", "application/json")
	if runtime.AuthToken != "" {
		req.Header.Set("Authorization", "Bearer "+runtime.AuthToken)
	} else if runtime.APIKey != "" {
		req.Header.Set("Authorization", "Bearer "+runtime.APIKey)
	}

	res, err := o.client.Do(req)
	if err != nil {
		return message.Step{}, err
	}
	defer res.Body.Close()

	var data openAIResponse
	if err := json.NewDecoder(res.Body).Decode(&data); err != nil {
		return message.Step{}, err
	}
	if res.StatusCode < 200 || res.StatusCode >= 300 {
		if data.Error.Message != "" {
			return message.Step{}, fmt.Errorf("%s", data.Error.Message)
		}
		return message.Step{}, fmt.Errorf("Model request failed: %d", res.StatusCode)
	}
	if len(data.Choices) == 0 {
		return message.AssistantStep("", message.ContentNone, message.Diagnostics{StopReason: "empty_choices"}), nil
	}

	choice := data.Choices[0]
	content, kind := ParseAssistantText(strings.TrimSpace(choice.Message.Content))
	calls := []message.ToolCall{}
	for _, call := range choice.Message.ToolCalls {
		input := any(map[string]any{})
		if strings.TrimSpace(call.Function.Arguments) != "" {
			if err := json.Unmarshal([]byte(call.Function.Arguments), &input); err != nil {
				input = map[string]any{"_invalidArguments": call.Function.Arguments}
			}
		}
		calls = append(calls, message.ToolCall{ID: call.ID, ToolName: call.Function.Name, Input: input})
	}
	diagnostics := message.Diagnostics{StopReason: choice.FinishReason, BlockTypes: []string{"message"}}
	if len(calls) > 0 {
		contentKind := message.ContentNone
		if kind == message.ContentProgress {
			contentKind = message.ContentProgress
		}
		return message.ToolCallsStep(calls, content, contentKind, diagnostics), nil
	}
	return message.AssistantStep(content, kind, diagnostics), nil
}

func (o *OpenAI) GenerateStructured(ctx context.Context, request message.StructuredRequest) (message.StructuredResponse, error) {
	if err := request.Validate(); err != nil {
		return message.StructuredResponse{}, err
	}
	runtime, err := o.runtime(ctx)
	if err != nil {
		return message.StructuredResponse{}, err
	}
	format := map[string]any{
		"name":   request.Schema.Name,
		"schema": request.Schema.Schema,
		"strict": true,
	}
	if strings.TrimSpace(request.Schema.Description) != "" {
		format["description"] = request.Schema.Description
	}
	payload := map[string]any{
		"model":    runtime.Model,
		"messages": toOpenAIMessages(request.Messages),
		"stream":   true,
		"response_format": map[string]any{
			"type":        "json_schema",
			"json_schema": format,
		},
	}
	if runtime.MaxOutputTokens > 0 {
		payload["max_tokens"] = runtime.MaxOutputTokens
	}
	body, err := json.Marshal(payload)
	if err != nil {
		return message.StructuredResponse{}, err
	}

	var result openAIStructuredResult
	for attempt := 1; attempt <= openAIStructuredMaxAttempts; attempt++ {
		result, err = o.requestStructuredOnce(ctx, runtime, body)
		if err == nil {
			break
		}
		if attempt == openAIStructuredMaxAttempts || !isTransientOpenAIError(err) {
			return message.StructuredResponse{}, err
		}
		timer := time.NewTimer(time.Second)
		select {
		case <-ctx.Done():
			timer.Stop()
			return message.StructuredResponse{}, ctx.Err()
		case <-timer.C:
		}
	}
	diagnostics := message.StructuredDiagnostics{StopReason: result.FinishReason}
	if refusal := strings.TrimSpace(result.Refusal); refusal != "" {
		return message.StructuredResponse{
			Status:      message.StructuredOutputRefused,
			Refusal:     refusal,
			Diagnostics: diagnostics,
		}, nil
	}
	switch result.FinishReason {
	case "length":
		return message.StructuredResponse{
			Status:      message.StructuredOutputTruncated,
			Diagnostics: diagnostics,
		}, nil
	case "content_filter":
		return message.StructuredResponse{Diagnostics: diagnostics}, fmt.Errorf("OpenAI structured output was blocked by the content filter")
	case "stop":
	default:
		return message.StructuredResponse{Diagnostics: diagnostics}, fmt.Errorf("OpenAI structured output stopped with unexpected reason %q", result.FinishReason)
	}

	content := strings.TrimSpace(result.Content)
	if content == "" {
		return message.StructuredResponse{Diagnostics: diagnostics}, fmt.Errorf("OpenAI structured output returned empty content")
	}
	if !json.Valid([]byte(content)) {
		return message.StructuredResponse{Diagnostics: diagnostics}, fmt.Errorf("OpenAI structured output returned invalid JSON")
	}
	return message.StructuredResponse{
		Status:      message.StructuredOutputCompleted,
		JSON:        json.RawMessage(content),
		Diagnostics: diagnostics,
	}, nil
}

func (o *OpenAI) requestStructuredOnce(ctx context.Context, runtime config.Runtime, body []byte) (openAIStructuredResult, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, strings.TrimRight(runtime.BaseURL, "/")+"/v1/chat/completions", bytes.NewReader(body))
	if err != nil {
		return openAIStructuredResult{}, err
	}
	req.Header.Set("content-type", "application/json")
	req.Header.Set("accept", "text/event-stream")
	if runtime.AuthToken != "" {
		req.Header.Set("Authorization", "Bearer "+runtime.AuthToken)
	} else if runtime.APIKey != "" {
		req.Header.Set("Authorization", "Bearer "+runtime.APIKey)
	}
	res, err := o.client.Do(req)
	if err != nil {
		return openAIStructuredResult{}, err
	}
	defer res.Body.Close()
	return decodeOpenAIStructuredResponse(res)
}

type openAIStructuredResult struct {
	Content      string
	Refusal      string
	FinishReason string
}

func decodeOpenAIStructuredResponse(res *http.Response) (openAIStructuredResult, error) {
	if res.StatusCode < 200 || res.StatusCode >= 300 {
		return openAIStructuredResult{}, decodeOpenAIHTTPError(res)
	}
	if strings.Contains(strings.ToLower(res.Header.Get("content-type")), "text/event-stream") {
		return decodeOpenAIStructuredStream(res.Body)
	}

	var data openAIResponse
	if err := decodeOpenAIResponse(res, &data); err != nil {
		return openAIStructuredResult{}, err
	}
	if len(data.Choices) == 0 {
		return openAIStructuredResult{}, fmt.Errorf("OpenAI structured output returned no choices")
	}
	choice := data.Choices[0]
	return openAIStructuredResult{Content: choice.Message.Content, Refusal: choice.Message.Refusal, FinishReason: choice.FinishReason}, nil
}

type openAIHTTPError struct {
	StatusCode int
	Message    string
}

func (e *openAIHTTPError) Error() string {
	return fmt.Sprintf("OpenAI request failed with status %d: %s", e.StatusCode, e.Message)
}

func decodeOpenAIHTTPError(res *http.Response) error {
	body, err := io.ReadAll(res.Body)
	if err != nil {
		return fmt.Errorf("read OpenAI error response body: %w", err)
	}
	var data openAIResponse
	if json.Unmarshal(body, &data) == nil && strings.TrimSpace(data.Error.Message) != "" {
		return &openAIHTTPError{StatusCode: res.StatusCode, Message: strings.TrimSpace(data.Error.Message)}
	}
	preview := strings.TrimSpace(string(body))
	const maxPreviewBytes = 240
	if len(preview) > maxPreviewBytes {
		preview = preview[:maxPreviewBytes] + "…"
	}
	if preview == "" {
		preview = http.StatusText(res.StatusCode)
	}
	return &openAIHTTPError{StatusCode: res.StatusCode, Message: preview}
}

func isTransientOpenAIError(err error) bool {
	if err == nil || errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return false
	}
	var statusErr *openAIHTTPError
	if errors.As(err, &statusErr) {
		return statusErr.StatusCode == http.StatusRequestTimeout || statusErr.StatusCode == http.StatusTooManyRequests || statusErr.StatusCode >= 500
	}
	var networkErr net.Error
	if errors.As(err, &networkErr) {
		return true
	}
	message := strings.ToLower(err.Error())
	for _, marker := range []string{"upstream", "stream failed", "connection reset", "temporarily unavailable", "internal server error", "timeout", "timed out", "overloaded"} {
		if strings.Contains(message, marker) {
			return true
		}
	}
	return false
}

func decodeOpenAIStructuredStream(source io.Reader) (openAIStructuredResult, error) {
	scanner := bufio.NewScanner(source)
	scanner.Buffer(make([]byte, 64*1024), 1024*1024)
	var content strings.Builder
	var refusal strings.Builder
	finishReason := ""
	sawData := false
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" || strings.HasPrefix(line, ":") || strings.HasPrefix(line, "event:") || strings.HasPrefix(line, "id:") || strings.HasPrefix(line, "retry:") {
			continue
		}
		if !strings.HasPrefix(line, "data:") {
			return openAIStructuredResult{}, fmt.Errorf("OpenAI structured stream returned unsupported SSE line %q", line)
		}
		payload := strings.TrimSpace(strings.TrimPrefix(line, "data:"))
		if payload == "[DONE]" {
			break
		}
		sawData = true
		var chunk struct {
			Error struct {
				Message string `json:"message"`
			} `json:"error"`
			Choices []struct {
				FinishReason string `json:"finish_reason"`
				Delta        struct {
					Content string `json:"content"`
					Refusal string `json:"refusal"`
				} `json:"delta"`
			} `json:"choices"`
		}
		if err := json.Unmarshal([]byte(payload), &chunk); err != nil {
			return openAIStructuredResult{}, fmt.Errorf("decode OpenAI structured stream event: %w", err)
		}
		if chunk.Error.Message != "" {
			return openAIStructuredResult{}, fmt.Errorf("%s", chunk.Error.Message)
		}
		for _, choice := range chunk.Choices {
			content.WriteString(choice.Delta.Content)
			refusal.WriteString(choice.Delta.Refusal)
			if choice.FinishReason != "" {
				finishReason = choice.FinishReason
			}
		}
	}
	if err := scanner.Err(); err != nil {
		return openAIStructuredResult{}, fmt.Errorf("read OpenAI structured stream: %w", err)
	}
	if !sawData {
		return openAIStructuredResult{}, fmt.Errorf("OpenAI structured stream returned no data events")
	}
	if finishReason == "" {
		return openAIStructuredResult{}, fmt.Errorf("OpenAI structured stream ended without a finish reason")
	}
	return openAIStructuredResult{Content: content.String(), Refusal: refusal.String(), FinishReason: finishReason}, nil
}

func decodeOpenAIResponse(res *http.Response, target *openAIResponse) error {
	body, err := io.ReadAll(res.Body)
	if err != nil {
		return fmt.Errorf("read OpenAI response body: %w", err)
	}
	if err := json.Unmarshal(body, target); err != nil {
		preview := strings.TrimSpace(string(body))
		const maxPreviewBytes = 240
		if len(preview) > maxPreviewBytes {
			preview = preview[:maxPreviewBytes] + "…"
		}
		return fmt.Errorf("decode OpenAI response (status %d, content-type %q, body %q): %w", res.StatusCode, res.Header.Get("content-type"), preview, err)
	}
	return nil
}

type openAIResponse struct {
	Error struct {
		Message string `json:"message"`
	} `json:"error"`
	Choices []struct {
		FinishReason string `json:"finish_reason"`
		Message      struct {
			Role      string `json:"role"`
			Content   string `json:"content"`
			Refusal   string `json:"refusal"`
			ToolCalls []struct {
				ID       string `json:"id"`
				Type     string `json:"type"`
				Function struct {
					Name      string `json:"name"`
					Arguments string `json:"arguments"`
				} `json:"function"`
			} `json:"tool_calls"`
		} `json:"message"`
	} `json:"choices"`
}

func toOpenAIPayload(runtime config.Runtime, registry *tools.Registry, messages []message.Message) map[string]any {
	apiMessages := toOpenAIMessages(messages)
	toolSchemas := []map[string]any{}
	for _, definition := range registry.List() {
		toolSchemas = append(toolSchemas, map[string]any{
			"type": "function",
			"function": map[string]any{
				"name":        definition.Name,
				"description": definition.Description,
				"parameters":  definition.InputSchema,
			},
		})
	}
	payload := map[string]any{
		"model":    runtime.Model,
		"messages": apiMessages,
	}
	if len(toolSchemas) > 0 {
		payload["tools"] = toolSchemas
	}
	if runtime.MaxOutputTokens > 0 {
		payload["max_tokens"] = runtime.MaxOutputTokens
	}
	return payload
}

func toOpenAIMessages(messages []message.Message) []map[string]any {
	apiMessages := []map[string]any{}
	for _, msg := range messages {
		switch msg.Role {
		case message.RoleSystem:
			apiMessages = append(apiMessages, map[string]any{"role": "system", "content": msg.Content})
		case message.RoleUser:
			apiMessages = append(apiMessages, map[string]any{"role": "user", "content": msg.Content})
		case message.RoleAssistant, message.RoleAssistantProgress:
			text := msg.Content
			if msg.Role == message.RoleAssistantProgress {
				text = "<progress>\n" + msg.Content + "\n</progress>"
			}
			apiMessages = append(apiMessages, map[string]any{"role": "assistant", "content": text})
		case message.RoleAssistantToolCall:
			apiMessages = append(apiMessages, map[string]any{
				"role":    "assistant",
				"content": "",
				"tool_calls": []map[string]any{{
					"id":   msg.ToolUseID,
					"type": "function",
					"function": map[string]any{
						"name":      msg.ToolName,
						"arguments": mustJSONString(msg.Input),
					},
				}},
			})
		case message.RoleToolResult:
			apiMessages = append(apiMessages, map[string]any{"role": "tool", "tool_call_id": msg.ToolUseID, "content": msg.Content})
		}
	}
	return apiMessages
}

func mustJSONString(value any) string {
	bytes, err := json.Marshal(value)
	if err != nil {
		return "{}"
	}
	return string(bytes)
}

var _ message.StructuredGenerator = (*OpenAI)(nil)
