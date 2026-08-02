package session

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"mycode/internal/config"
	"mycode/internal/core/message"
	"mycode/internal/core/permissions"
	"mycode/internal/tools"
)

func TestRunOnceExecutesShortcut(t *testing.T) {
	dir := t.TempDir()
	registry := tools.Builtins(dir, nil)
	model := &countingAssistantModel{}
	var out bytes.Buffer
	s := New(Args{
		CWD:      dir,
		Tools:    registry,
		Model:    model,
		Messages: []message.Message{message.SystemMessage("system")},
		Out:      &out,
	})
	if err := s.RunOnce(context.Background(), "/ls"); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), "(empty)") {
		t.Fatalf("unexpected output: %q", out.String())
	}
	if model.calls != 0 {
		t.Fatalf("shortcut should bypass workflow coordinator, got %d model calls", model.calls)
	}
}

func TestRunOnceHandlesRuntimeSlashCommands(t *testing.T) {
	dir := t.TempDir()
	var out bytes.Buffer
	registry := tools.NewRegistry(nil, tools.Metadata{
		MCPServers: []tools.MCPServerSummary{{Name: "fs", Status: "connected", ToolCount: 2, Protocol: "content-length"}},
	})
	s := New(Args{
		CWD:      dir,
		Tools:    registry,
		Model:    staticTestModel{},
		Runtime:  &config.Runtime{Provider: "anthropic", Model: "claude-test", BaseURL: "https://example.test", AuthToken: "token", SourceSummary: "test config"},
		Messages: []message.Message{message.SystemMessage("system")},
		Out:      &out,
	})

	for _, input := range []string{"/status", "/model", "/mcp", "/permissions"} {
		if err := s.RunOnce(context.Background(), input); err != nil {
			t.Fatal(err)
		}
	}
	got := out.String()
	for _, want := range []string{"provider: anthropic", "model: claude-test", "current model: claude-test", "fs  status=connected", "permission store:"} {
		if !strings.Contains(got, want) {
			t.Fatalf("output missing %q:\n%s", want, got)
		}
	}
}

func TestRunOncePersistsAgentMessages(t *testing.T) {
	dir := t.TempDir()
	store := Store{Dir: t.TempDir()}
	var out bytes.Buffer
	s := New(Args{
		CWD:       dir,
		Tools:     tools.NewRegistry(nil, tools.Metadata{}),
		Model:     staticTestModel{},
		Messages:  []message.Message{message.SystemMessage("system")},
		Store:     store,
		SessionID: "session-1",
		Out:       &out,
	})

	if err := s.RunOnce(context.Background(), "hello"); err != nil {
		t.Fatal(err)
	}
	loaded, err := store.Load("session-1")
	if err != nil {
		t.Fatal(err)
	}
	if len(loaded.Messages) < 3 || loaded.Messages[1].Role != message.RoleUser || loaded.Messages[len(loaded.Messages)-1].Role != message.RoleAssistant {
		t.Fatalf("unexpected persisted messages: %#v", loaded.Messages)
	}
}

func TestRunOnceRoutesConversationProcessingWithoutCallingAssistant(t *testing.T) {
	var out bytes.Buffer
	model := &countingAssistantModel{}
	s := New(Args{
		CWD:      t.TempDir(),
		Tools:    tools.NewRegistry(nil, tools.Metadata{}),
		Model:    model,
		Messages: []message.Message{message.SystemMessage("system")},
		Out:      &out,
	})

	if err := s.RunOnce(context.Background(), "把今天 Codex 的对话整理一下。"); err != nil {
		t.Fatal(err)
	}
	if model.calls != 0 {
		t.Fatalf("processing route should not call assistant model, got %d calls", model.calls)
	}
	if !strings.Contains(out.String(), "Conversation Processing 尚未实现") {
		t.Fatalf("unexpected processing output: %q", out.String())
	}
}

func TestRunOnceTurnsModelErrorIntoAssistantFailureMessage(t *testing.T) {
	dir := t.TempDir()
	store := Store{Dir: t.TempDir()}
	var out bytes.Buffer
	s := New(Args{
		CWD:       dir,
		Tools:     tools.NewRegistry(nil, tools.Metadata{}),
		Model:     failingModel{err: errors.New("No model configured")},
		Messages:  []message.Message{message.SystemMessage("system")},
		Store:     store,
		SessionID: "session-1",
		Out:       &out,
	})

	if err := s.RunOnce(context.Background(), "hello"); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), "请求失败: No model configured") {
		t.Fatalf("expected request failure output, got %q", out.String())
	}
	loaded, err := store.Load("session-1")
	if err != nil {
		t.Fatal(err)
	}
	last := loaded.Messages[len(loaded.Messages)-1]
	if last.Role != message.RoleAssistant || !strings.Contains(last.Content, "请求失败: No model configured") {
		t.Fatalf("expected persisted failure assistant message, got %#v", loaded.Messages)
	}
}

func TestRunOnceUsesResumedMessages(t *testing.T) {
	dir := t.TempDir()
	store := Store{Dir: t.TempDir()}
	if err := store.Save(Record{
		ID:  "session-1",
		CWD: dir,
		Messages: []message.Message{
			message.SystemMessage("system"),
			message.UserMessage("previous"),
			message.AssistantMessage("earlier"),
		},
	}); err != nil {
		t.Fatal(err)
	}
	record, err := store.Load("session-1")
	if err != nil {
		t.Fatal(err)
	}
	model := &recordingModel{}
	s := New(Args{
		CWD:       dir,
		Tools:     tools.NewRegistry(nil, tools.Metadata{}),
		Model:     model,
		Messages:  record.Messages,
		Store:     store,
		SessionID: record.ID,
		Out:       &bytes.Buffer{},
	})

	if err := s.RunOnce(context.Background(), "next"); err != nil {
		t.Fatal(err)
	}
	if len(model.seen) < 4 || model.seen[1].Content != "previous" || model.seen[len(model.seen)-1].Content != "next" {
		t.Fatalf("model did not receive resumed context: %#v", model.seen)
	}
}

func TestRunAllowsLineApprovalForFileEdits(t *testing.T) {
	dir := t.TempDir()
	permission, err := permissions.New(dir, filepath.Join(t.TempDir(), "permissions.json"), nil)
	if err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	s := New(Args{
		CWD:        dir,
		Tools:      tools.Builtins(dir, permission),
		Model:      &writeFileModel{},
		Messages:   []message.Message{message.SystemMessage("system")},
		Permission: permission,
		In:         strings.NewReader("写一个 hello.txt\n1\n"),
		Out:        &out,
	})

	if err := s.Run(context.Background()); err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile(filepath.Join(dir, "hello.txt"))
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != "这是一个 伟大的作品\n" {
		t.Fatalf("unexpected file content: %q", string(got))
	}
	if !strings.Contains(out.String(), "Approval Required") {
		t.Fatalf("expected approval prompt, got %q", out.String())
	}
}

func TestHistoryPersistsLastEntries(t *testing.T) {
	path := filepath.Join(t.TempDir(), "history.json")
	h := History{Path: path}
	if err := h.Save([]string{"one", "two"}); err != nil {
		t.Fatal(err)
	}
	entries, err := h.Load()
	if err != nil {
		t.Fatal(err)
	}
	if strings.Join(entries, ",") != "one,two" {
		t.Fatalf("unexpected entries: %#v", entries)
	}
	if _, err := os.Stat(path); err != nil {
		t.Fatal(err)
	}
}

type recordingModel struct {
	seen []message.Message
}

type staticTestModel struct{}

func (staticTestModel) Next(context.Context, []message.Message) (message.Step, error) {
	return message.AssistantStep("done", message.ContentFinal, message.Diagnostics{}), nil
}

func (m *recordingModel) Next(_ context.Context, messages []message.Message) (message.Step, error) {
	m.seen = append([]message.Message(nil), messages...)
	return message.AssistantStep("done", message.ContentFinal, message.Diagnostics{}), nil
}

type failingModel struct {
	err error
}

type countingAssistantModel struct {
	calls int
}

func (m *countingAssistantModel) Next(context.Context, []message.Message) (message.Step, error) {
	m.calls++
	return message.AssistantStep("assistant", message.ContentFinal, message.Diagnostics{}), nil
}

func (m failingModel) Next(context.Context, []message.Message) (message.Step, error) {
	return message.Step{}, m.err
}

type writeFileModel struct {
	calls int
}

func (m *writeFileModel) Next(context.Context, []message.Message) (message.Step, error) {
	m.calls++
	if m.calls == 1 {
		return message.ToolCallsStep([]message.ToolCall{{
			ID:       "write-hello",
			ToolName: "write_file",
			Input: map[string]any{
				"path":    "hello.txt",
				"content": "这是一个 伟大的作品\n",
			},
		}}, "I will create hello.txt.", message.ContentProgress, message.Diagnostics{}), nil
	}
	return message.AssistantStep("done", message.ContentFinal, message.Diagnostics{}), nil
}
