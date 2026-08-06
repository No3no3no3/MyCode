package claudecode

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os/exec"
	"strings"
	"time"
)

// SessionClient is the stable boundary between the Go reader and Claude's SDK.
type SessionClient interface {
	ListSessions(context.Context, string) ([]Session, error)
	GetSessionMessages(context.Context, string, string) ([]SessionMessage, error)
}

type Session struct {
	ID           string    `json:"id"`
	Summary      string    `json:"summary"`
	CustomTitle  string    `json:"customTitle"`
	FirstPrompt  string    `json:"firstPrompt"`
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
	Operation  string `json:"operation"`
	ProjectDir string `json:"projectDir,omitempty"`
	SessionID  string `json:"sessionId,omitempty"`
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

func NewAgentSDKClient(nodeBinary, scriptPath string) *AgentSDKClient {
	return &AgentSDKClient{NodeBinary: nodeBinary, ScriptPath: scriptPath}
}

func (c *AgentSDKClient) ListSessions(ctx context.Context, projectDir string) ([]Session, error) {
	var response sidecarResponse
	if err := c.call(ctx, sidecarRequest{Operation: "list_sessions", ProjectDir: projectDir}, &response); err != nil {
		return nil, err
	}
	return response.Sessions, nil
}

func (c *AgentSDKClient) GetSessionMessages(ctx context.Context, sessionID, projectDir string) ([]SessionMessage, error) {
	var response sidecarResponse
	request := sidecarRequest{Operation: "get_session_messages", ProjectDir: projectDir, SessionID: sessionID}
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
