package claudecode

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"testing"
)

func TestAgentSDKClientAndSidecarProtocol(t *testing.T) {
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node is not installed")
	}
	dir := t.TempDir()
	sidecarSource, err := os.ReadFile("sidecar.mjs")
	if err != nil {
		t.Fatal(err)
	}
	sidecarPath := filepath.Join(dir, "sidecar.mjs")
	if err := os.WriteFile(sidecarPath, sidecarSource, 0o600); err != nil {
		t.Fatal(err)
	}
	moduleDir := filepath.Join(dir, "node_modules", "@anthropic-ai", "claude-agent-sdk")
	if err := os.MkdirAll(moduleDir, 0o755); err != nil {
		t.Fatal(err)
	}
	modulePackage := `{"name":"@anthropic-ai/claude-agent-sdk","type":"module","exports":"./index.mjs"}`
	if err := os.WriteFile(filepath.Join(moduleDir, "package.json"), []byte(modulePackage), 0o600); err != nil {
		t.Fatal(err)
	}
	module := `
export async function listSessions() {
  return [{sessionId:"session-1", summary:"summary", firstPrompt:"prompt", cwd:"/workspace/project", createdAt:Date.parse("2026-08-01T00:00:00Z"), lastModified:Date.parse("2026-08-03T01:00:00Z")}];
}

export async function getSessionMessages(sessionId, options) {
  if (sessionId !== "session-1") throw new Error("session id was not forwarded");
  if (options.limit !== 25 || options.offset !== 50) throw new Error("message page was not forwarded");
  return [{type:"user", uuid:"user-1", message:{role:"user", content:"plain user text"}}];
}
`
	if err := os.WriteFile(filepath.Join(moduleDir, "index.mjs"), []byte(module), 0o600); err != nil {
		t.Fatal(err)
	}
	client := NewAgentSDKClient(node, sidecarPath)

	sessions, err := client.ListSessions(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(sessions) != 1 || sessions[0].ID != "session-1" || sessions[0].CWD != "/workspace/project" || sessions[0].LastModified.IsZero() {
		t.Fatalf("unexpected sessions: %#v", sessions)
	}
	messages, err := client.GetSessionMessages(context.Background(), "session-1", SessionMessagesRequest{Limit: 25, Offset: 50})
	if err != nil {
		t.Fatal(err)
	}
	if len(messages) != 1 || len(messages[0].Message.Content) != 1 || messages[0].Message.Content[0].Text != "plain user text" {
		t.Fatalf("unexpected messages: %#v", messages)
	}
}

func TestDefaultSidecarPathUsesConfiguredReleaseResource(t *testing.T) {
	resourceDir := filepath.Join(t.TempDir(), "resources", "claude")
	if err := os.MkdirAll(resourceDir, 0o755); err != nil {
		t.Fatal(err)
	}
	sidecarPath := filepath.Join(resourceDir, "sidecar.mjs")
	if err := os.WriteFile(sidecarPath, []byte("// release sidecar"), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv(claudeSidecarPathEnv, sidecarPath)

	got, err := DefaultSidecarPath()
	if err != nil {
		t.Fatal(err)
	}
	want, err := filepath.Abs(sidecarPath)
	if err != nil {
		t.Fatal(err)
	}
	if got != want {
		t.Fatalf("sidecar path = %q, want %q", got, want)
	}
}

func TestDefaultSidecarPathRejectsMissingConfiguredResource(t *testing.T) {
	t.Setenv(claudeSidecarPathEnv, filepath.Join(t.TempDir(), "missing.mjs"))
	if _, err := DefaultSidecarPath(); err == nil {
		t.Fatal("expected missing configured sidecar to fail")
	}
}

func TestReleaseSidecarPathsFollowExecutable(t *testing.T) {
	executable := filepath.Join("/opt", "mycode", "bin", "mycode")
	got := releaseSidecarPaths(executable)
	want := []string{
		filepath.Join("/opt", "mycode", "bin", "resources", "claude", "sidecar.mjs"),
		filepath.Join("/opt", "mycode", "resources", "claude", "sidecar.mjs"),
		filepath.Join("/opt", "mycode", "lib", "mycode", "claude", "sidecar.mjs"),
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("release candidates = %#v, want %#v", got, want)
	}
}
