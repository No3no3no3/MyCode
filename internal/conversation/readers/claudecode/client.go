package claudecode

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"
)

// SessionClient is the stable boundary between the Go reader and Claude's SDK.
type SessionClient interface {
	ListSessions(context.Context) ([]Session, error)
	GetSessionMessages(context.Context, string, SessionMessagesRequest) ([]SessionMessage, error)
}

type SessionMessagesRequest struct {
	Limit  int
	Offset int
}

type Session struct {
	ID           string    `json:"id"`
	Summary      string    `json:"summary"`
	CustomTitle  string    `json:"customTitle"`
	FirstPrompt  string    `json:"firstPrompt"`
	CWD          string    `json:"cwd"`
	CreatedAt    time.Time `json:"createdAt"`
	LastModified time.Time `json:"lastModified"`
}

type SessionMessage struct {
	Type            string      `json:"type"`
	UUID            string      `json:"uuid"`
	ParentToolUseID string      `json:"parentToolUseId"`
	Message         MessageBody `json:"message"`
}

type MessageBody struct {
	Role    string         `json:"role"`
	Content []ContentBlock `json:"content"`
}

type ContentBlock struct {
	Type string `json:"type"`
	Text string `json:"text"`
}

type sidecarRequest struct {
	Operation string `json:"operation"`
	SessionID string `json:"sessionId,omitempty"`
	Limit     int    `json:"limit,omitempty"`
	Offset    int    `json:"offset,omitempty"`
}

type sidecarResponse struct {
	Sessions []Session        `json:"sessions"`
	Messages []SessionMessage `json:"messages"`
}

// AgentSDKClient invokes the small Node sidecar that owns the JavaScript SDK.
type AgentSDKClient struct {
	NodeBinary string
	ScriptPath string
}

const claudeSidecarPathEnv = "MYCODE_CLAUDE_SIDECAR_PATH"

func NewAgentSDKClient(nodeBinary, scriptPath string) *AgentSDKClient {
	return &AgentSDKClient{NodeBinary: nodeBinary, ScriptPath: scriptPath}
}

// DefaultSidecarPath locates the Claude sidecar bundled beside an installed
// MyCode executable. A source-tree fallback keeps go run and local development
// working, but is never the primary release path.
func DefaultSidecarPath() (string, error) {
	if configured := strings.TrimSpace(os.Getenv(claudeSidecarPathEnv)); configured != "" {
		path, err := existingSidecarPath([]string{configured})
		if err != nil {
			return "", fmt.Errorf("%s: %w", claudeSidecarPathEnv, err)
		}
		return path, nil
	}

	candidates := []string{}
	// os.Executable 获取当前正在运行的程序本身的路径
	if executable, err := os.Executable(); err == nil {
		if resolved, resolveErr := filepath.EvalSymlinks(executable); resolveErr == nil {
			executable = resolved
		}
		candidates = append(candidates, releaseSidecarPaths(executable)...)
	}
	if _, sourceFile, _, ok := runtime.Caller(0); ok {
		candidates = append(candidates, filepath.Join(filepath.Dir(sourceFile), "sidecar.mjs"))
	}
	return existingSidecarPath(candidates)
}

func releaseSidecarPaths(executable string) []string {
	directory := filepath.Dir(executable)
	return []string{
		filepath.Join(directory, "resources", "claude", "sidecar.mjs"),
		filepath.Join(directory, "..", "resources", "claude", "sidecar.mjs"),
		filepath.Join(directory, "..", "lib", "mycode", "claude", "sidecar.mjs"),
	}
}

func existingSidecarPath(candidates []string) (string, error) {
	for _, candidate := range candidates {
		info, err := os.Stat(candidate)
		if err == nil && info.Mode().IsRegular() {
			return filepath.Abs(candidate)
		}
	}
	return "", fmt.Errorf("Claude Agent SDK sidecar was not found; install resources/claude beside MyCode or set %s", claudeSidecarPathEnv)
}

func (c *AgentSDKClient) ListSessions(ctx context.Context) ([]Session, error) {
	var response sidecarResponse
	if err := c.call(ctx, sidecarRequest{Operation: "list_sessions"}, &response); err != nil {
		return nil, err
	}
	return response.Sessions, nil
}

func (c *AgentSDKClient) GetSessionMessages(ctx context.Context, sessionID string, page SessionMessagesRequest) ([]SessionMessage, error) {
	if page.Limit < 0 || page.Offset < 0 {
		return nil, fmt.Errorf("Claude message limit and offset must not be negative")
	}
	var response sidecarResponse
	request := sidecarRequest{Operation: "get_session_messages", SessionID: sessionID, Limit: page.Limit, Offset: page.Offset}
	if err := c.call(ctx, request, &response); err != nil {
		return nil, err
	}
	return response.Messages, nil
}

func (c *AgentSDKClient) call(ctx context.Context, request sidecarRequest, response *sidecarResponse) error {
	if strings.TrimSpace(c.NodeBinary) == "" {
		return fmt.Errorf("Claude Agent SDK node binary is required")
	}
	if strings.TrimSpace(c.ScriptPath) == "" {
		return fmt.Errorf("Claude Agent SDK sidecar path is required")
	}
	input, err := json.Marshal(request)
	if err != nil {
		return fmt.Errorf("encode Claude Agent SDK request: %w", err)
	}

	command := exec.CommandContext(ctx, c.NodeBinary, c.ScriptPath)
	command.Stdin = bytes.NewReader(input)
	var stdout bytes.Buffer
	var stderr bytes.Buffer
	command.Stdout = &stdout
	command.Stderr = &stderr
	if err := command.Run(); err != nil {
		detail := strings.TrimSpace(stderr.String())
		if detail == "" {
			detail = err.Error()
		}
		return fmt.Errorf("Claude Agent SDK sidecar failed: %s", detail)
	}
	if err := json.Unmarshal(stdout.Bytes(), response); err != nil {
		return fmt.Errorf("decode Claude Agent SDK response: %w", err)
	}
	return nil
}
