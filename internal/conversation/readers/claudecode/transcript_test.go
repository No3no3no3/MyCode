package claudecode

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestFileTranscriptIndexFindsNestedSessionAndReadsEnvelope(t *testing.T) {
	configDir := t.TempDir()
	path := filepath.Join(configDir, "projects", "encoded-project", "nested", "session-1.jsonl")
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	data := `{"type":"system","subtype":"init"}
{"type":"user","uuid":"user-1","timestamp":"2026-08-03T01:02:03.123Z","sessionId":"session-1","isSidechain":false}
{"type":"assistant","uuid":"assistant-1","timestamp":"2026-08-03T01:02:04Z","sessionId":"session-1","isSidechain":true,"parent_tool_use_id":"tool-1"}
{"type":"user","uuid":"tool-1","timestamp":"2026-08-03T01:02:05Z","sessionId":"session-1","isSidechain":false,"toolUseResult":{"ok":true}}
{"type":"user","uuid":"null-tool-result","timestamp":"2026-08-03T01:02:06Z","sessionId":"session-1","isSidechain":false,"toolUseResult":null}
`
	if err := os.WriteFile(path, []byte(data), 0o600); err != nil {
		t.Fatal(err)
	}
	index := &FileTranscriptIndex{ConfigDir: configDir}

	entries, err := index.Load(context.Background(), "session-1")
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 4 {
		t.Fatalf("unexpected entries: %#v", entries)
	}
	if entries["user-1"].Timestamp.Nanosecond() != 123000000 {
		t.Fatalf("timestamp precision lost: %v", entries["user-1"].Timestamp)
	}
	if !entries["assistant-1"].IsSidechain || entries["assistant-1"].ParentToolUseID != "tool-1" {
		t.Fatalf("sidechain metadata missing: %#v", entries["assistant-1"])
	}
	if !entries["tool-1"].HasToolResult {
		t.Fatal("expected tool result marker")
	}
	if entries["null-tool-result"].HasToolResult {
		t.Fatal("null toolUseResult must not be treated as a tool result")
	}
}

func TestFileTranscriptIndexUsesClaudeConfigDir(t *testing.T) {
	configDir := t.TempDir()
	t.Setenv("CLAUDE_CONFIG_DIR", configDir)
	index, err := NewFileTranscriptIndex("")
	if err != nil {
		t.Fatal(err)
	}
	if index.ConfigDir != configDir {
		t.Fatalf("ConfigDir = %q, want %q", index.ConfigDir, configDir)
	}
}

func TestTranscriptMissingRequiredEnvelopeFieldFails(t *testing.T) {
	configDir := t.TempDir()
	path := filepath.Join(configDir, "projects", "project", "session-1.jsonl")
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	data := `{"type":"user","uuid":"user-1","sessionId":"session-1","isSidechain":false}` + "\n"
	if err := os.WriteFile(path, []byte(data), 0o600); err != nil {
		t.Fatal(err)
	}
	index := &FileTranscriptIndex{ConfigDir: configDir}
	_, err := index.Load(context.Background(), "session-1")
	if err == nil || !strings.Contains(err.Error(), "missing timestamp") {
		t.Fatalf("expected format error, got %v", err)
	}
}

func TestTranscriptTimestampParsesUTCForLocalWindow(t *testing.T) {
	parsed, err := time.Parse(time.RFC3339Nano, "2026-08-02T16:00:00Z")
	if err != nil {
		t.Fatal(err)
	}
	if !testWindow().Contains(parsed) {
		t.Fatalf("expected %v to be the local window start", parsed)
	}
}

func TestTranscriptAcceptsEnvelopeLargerThanScannerDefault(t *testing.T) {
	data := `{"type":"user","uuid":"user-1","timestamp":"2026-08-03T01:02:03Z","sessionId":"session-1","isSidechain":false,"unused":"` +
		strings.Repeat("x", 1024*1024) + `"}`

	entries, err := parseTranscript(context.Background(), strings.NewReader(data), "large.jsonl", "session-1")
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 1 {
		t.Fatalf("unexpected entries: %#v", entries)
	}
}
