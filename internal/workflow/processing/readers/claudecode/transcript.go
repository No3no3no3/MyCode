package claudecode

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"time"
)

const maxTranscriptLineBytes = 64 * 1024 * 1024

type TranscriptIndex interface {
	Load(context.Context, string) (map[string]TranscriptEntry, error)
}

type TranscriptEntry struct {
	Timestamp       time.Time
	IsSidechain     bool
	HasToolResult   bool
	ParentToolUseID string
}

type FileTranscriptIndex struct {
	ConfigDir string
}

func NewFileTranscriptIndex(configDir string) (*FileTranscriptIndex, error) {
	if configDir == "" {
		configDir = os.Getenv("CLAUDE_CONFIG_DIR")
	}
	if configDir == "" {
		home, err := os.UserHomeDir()
		if err != nil {
			return nil, fmt.Errorf("locate Claude config directory: %w", err)
		}
		configDir = filepath.Join(home, ".claude")
	}
	return &FileTranscriptIndex{ConfigDir: configDir}, nil
}

func (i *FileTranscriptIndex) Load(ctx context.Context, sessionID string) (map[string]TranscriptEntry, error) {
	path, err := i.find(ctx, sessionID)
	if err != nil {
		return nil, err
	}
	file, err := os.Open(path)
	if err != nil {
		return nil, fmt.Errorf("open Claude transcript %q: %w", path, err)
	}
	defer file.Close()
	return parseTranscript(ctx, file, path, sessionID)
}

func (i *FileTranscriptIndex) find(ctx context.Context, sessionID string) (string, error) {
	if strings.TrimSpace(sessionID) == "" || filepath.Base(sessionID) != sessionID {
		return "", fmt.Errorf("invalid Claude session id %q", sessionID)
	}
	root := filepath.Join(i.ConfigDir, "projects")
	target := sessionID + ".jsonl"
	var matches []string
	err := filepath.WalkDir(root, func(path string, entry fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		if !entry.IsDir() && entry.Name() == target {
			matches = append(matches, path)
		}
		return nil
	})
	if err != nil {
		return "", fmt.Errorf("locate Claude transcript %q: %w", sessionID, err)
	}
	switch len(matches) {
	case 0:
		return "", fmt.Errorf("Claude transcript for session %q was not found under %q", sessionID, root)
	case 1:
		return matches[0], nil
	default:
		return "", fmt.Errorf("multiple Claude transcripts found for session %q", sessionID)
	}
}

type transcriptEnvelope struct {
	Type            string          `json:"type"`
	UUID            *string         `json:"uuid"`
	Timestamp       *string         `json:"timestamp"`
	SessionID       *string         `json:"sessionId"`
	IsSidechain     *bool           `json:"isSidechain"`
	ToolUseResult   json.RawMessage `json:"toolUseResult"`
	ParentToolUseID string          `json:"parent_tool_use_id"`
}

func parseTranscript(ctx context.Context, reader io.Reader, path, sessionID string) (map[string]TranscriptEntry, error) {
	entries := make(map[string]TranscriptEntry)
	scanner := bufio.NewScanner(reader)
	buffer := make([]byte, 64*1024)
	// Tool results can make a transcript envelope much larger than Scanner's
	// default limit even though the reader only retains its outer metadata.
	scanner.Buffer(buffer, maxTranscriptLineBytes)
	for line := 1; scanner.Scan(); line++ {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		var envelope transcriptEnvelope
		if err := json.Unmarshal(scanner.Bytes(), &envelope); err != nil {
			return nil, fmt.Errorf("parse Claude transcript %q line %d: %w", path, line, err)
		}
		if envelope.Type != "user" && envelope.Type != "assistant" {
			continue
		}
		if envelope.UUID == nil || strings.TrimSpace(*envelope.UUID) == "" {
			return nil, fmt.Errorf("Claude transcript %q line %d is missing uuid", path, line)
		}
		if envelope.Timestamp == nil || strings.TrimSpace(*envelope.Timestamp) == "" {
			return nil, fmt.Errorf("Claude transcript %q line %d is missing timestamp", path, line)
		}
		if envelope.SessionID == nil || strings.TrimSpace(*envelope.SessionID) == "" {
			return nil, fmt.Errorf("Claude transcript %q line %d is missing sessionId", path, line)
		}
		if *envelope.SessionID != sessionID {
			return nil, fmt.Errorf("Claude transcript %q line %d has sessionId %q, expected %q", path, line, *envelope.SessionID, sessionID)
		}
		if envelope.IsSidechain == nil {
			return nil, fmt.Errorf("Claude transcript %q line %d is missing isSidechain", path, line)
		}
		timestamp, err := time.Parse(time.RFC3339Nano, *envelope.Timestamp)
		if err != nil {
			return nil, fmt.Errorf("Claude transcript %q line %d has invalid timestamp: %w", path, line, err)
		}
		if _, exists := entries[*envelope.UUID]; exists {
			return nil, fmt.Errorf("Claude transcript %q contains duplicate uuid %q", path, *envelope.UUID)
		}
		entries[*envelope.UUID] = TranscriptEntry{
			Timestamp:       timestamp,
			IsSidechain:     *envelope.IsSidechain,
			HasToolResult:   hasJSONValue(envelope.ToolUseResult),
			ParentToolUseID: envelope.ParentToolUseID,
		}
	}
	if err := scanner.Err(); err != nil {
		return nil, fmt.Errorf("read Claude transcript %q: %w", path, err)
	}
	return entries, nil
}

func hasJSONValue(value json.RawMessage) bool {
	return len(value) > 0 && string(value) != "null"
}
