package processing

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"mycode/internal/config"
	"mycode/internal/model"
	"mycode/internal/tools"
)

const (
	analyzerDestinationRuns       = 3
	analyzerDestinationCaseID     = ""
	analyzerDestinationRunTimeout = 30 * time.Minute
	analyzerDestinationFixture    = "testdata/analyzer-v1/destination_cases.json"
	analyzerDestinationCaseCount  = 6
)

type analyzerDestinationCase struct {
	ID           string                         `json:"id"`
	Description  string                         `json:"description"`
	Conversation UnifiedConversation            `json:"conversation"`
	Expect       analyzerDestinationExpectation `json:"expect"`
}

type analyzerDestinationExpectation struct {
	Outcome     string                             `json:"outcome"`
	Destination analyzerDestinationTypeExpectation `json:"destination"`
}

type analyzerDestinationTypeExpectation struct {
	TypeOneOf []DestinationType `json:"type_one_of"`
}

// TestAnalyzerDestinationAccuracyLive 使用真实模型重复运行 Project、Topic、Inbox 三类 Case。
// 它只比较 Destination.Type；候选 Name 和内容提取不参与语义得分。
func TestAnalyzerDestinationAccuracyLive(t *testing.T) {
	repositoryRoot, err := filepath.Abs(filepath.Join("..", "..", ".."))
	if err != nil {
		t.Fatalf("resolve repository root: %v", err)
	}
	if err := loadAnalyzerDestinationEnvironment(t, filepath.Join(repositoryRoot, ".env")); err != nil {
		t.Fatalf("load Analyzer destination environment: %v", err)
	}
	runtime, err := config.LoadRuntime(repositoryRoot)
	if err != nil {
		t.Fatalf("load model runtime: %v", err)
	}
	registry := tools.NewRegistry(nil, tools.Metadata{})
	t.Cleanup(func() {
		if err := registry.Dispose(context.Background()); err != nil {
			t.Errorf("dispose tool registry: %v", err)
		}
	})
	configuredModel, err := model.NewFromRuntime(runtime, registry)
	if err != nil {
		t.Fatalf("construct model: %v", err)
	}
	analyzer, err := NewAnalyzer(configuredModel, configuredModel)
	if err != nil {
		t.Fatalf("construct Analyzer: %v", err)
	}
	cases, err := loadAnalyzerDestinationCases()
	if err != nil {
		t.Fatalf("load destination cases: %v", err)
	}

	caseFilter := strings.TrimSpace(analyzerDestinationCaseID)
	t.Logf(
		"Analyzer destination eval: provider=%s model=%s version=%s runs=%d",
		runtime.Provider,
		runtime.Model,
		analyzer.Version(),
		analyzerDestinationRuns,
	)
	executed := 0
	for _, testCase := range cases {
		if caseFilter != "" && testCase.ID != caseFilter {
			continue
		}
		executed++
		t.Run(testCase.ID, func(t *testing.T) {
			passes := 0
			failureReports := make([]string, 0)
			for run := 1; run <= analyzerDestinationRuns; run++ {
				ctx, cancel := context.WithTimeout(context.Background(), analyzerDestinationRunTimeout)
				record, analyzeErr := analyzer.Analyze(ctx, testCase.Conversation)
				cancel()
				failures := evaluateAnalyzerDestinationCase(testCase, record, analyzeErr)
				if len(failures) == 0 {
					passes++
					continue
				}
				failureReports = append(failureReports, fmt.Sprintf("run %d: %s", run, strings.Join(failures, "; ")))
			}
			t.Logf("type passes=%d/%d required=%d", passes, analyzerDestinationRuns, analyzerDestinationRuns)
			if passes != analyzerDestinationRuns {
				t.Errorf(
					"destination type passed %d/%d runs; all runs are required:\n%s",
					passes,
					analyzerDestinationRuns,
					strings.Join(failureReports, "\n"),
				)
			}
		})
	}
	if executed == 0 {
		t.Fatalf("analyzerDestinationCaseID=%q did not match a destination case", caseFilter)
	}
}

func loadAnalyzerDestinationCases() ([]analyzerDestinationCase, error) {
	contents, err := os.ReadFile(filepath.FromSlash(analyzerDestinationFixture))
	if err != nil {
		return nil, fmt.Errorf("read analyzer destination fixture: %w", err)
	}
	decoder := json.NewDecoder(strings.NewReader(string(contents)))
	decoder.DisallowUnknownFields()
	var cases []analyzerDestinationCase
	if err := decoder.Decode(&cases); err != nil {
		return nil, fmt.Errorf("decode analyzer destination fixture: %w", err)
	}
	var trailing any
	if err := decoder.Decode(&trailing); !errors.Is(err, io.EOF) {
		if err == nil {
			return nil, errors.New("analyzer destination fixture contains trailing JSON")
		}
		return nil, fmt.Errorf("decode analyzer destination fixture trailing data: %w", err)
	}
	if err := validateAnalyzerDestinationCases(cases); err != nil {
		return nil, err
	}
	return cases, nil
}

func validateAnalyzerDestinationCases(cases []analyzerDestinationCase) error {
	if len(cases) != analyzerDestinationCaseCount {
		return fmt.Errorf("analyzer destination fixture contains %d cases, want %d", len(cases), analyzerDestinationCaseCount)
	}
	seenIDs := make(map[string]struct{}, len(cases))
	coveredTypes := make(map[DestinationType]bool, analyzerDestinationCaseCount)
	for index, testCase := range cases {
		prefix := fmt.Sprintf("cases[%d]", index)
		if strings.TrimSpace(testCase.ID) == "" {
			return fmt.Errorf("%s.id is required", prefix)
		}
		if _, exists := seenIDs[testCase.ID]; exists {
			return fmt.Errorf("%s.id %q is duplicated", prefix, testCase.ID)
		}
		seenIDs[testCase.ID] = struct{}{}
		if strings.TrimSpace(testCase.Description) == "" {
			return fmt.Errorf("%s.description is required", prefix)
		}
		if err := testCase.Conversation.Validate(); err != nil {
			return fmt.Errorf("%s.conversation: %w", prefix, err)
		}
		if testCase.Conversation.Source != SourceCodex {
			return fmt.Errorf("%s.conversation.source must be codex", prefix)
		}
		if testCase.Expect.Outcome != "record" {
			return fmt.Errorf("%s.expect.outcome must be record", prefix)
		}
		if len(testCase.Expect.Destination.TypeOneOf) != 1 {
			return fmt.Errorf("%s.expect.destination.type_one_of must contain exactly one type", prefix)
		}
		destinationType := testCase.Expect.Destination.TypeOneOf[0]
		switch destinationType {
		case DestinationProject, DestinationTopic, DestinationInbox:
			coveredTypes[destinationType] = true
		default:
			return fmt.Errorf("%s.expect.destination.type_one_of[0] is invalid", prefix)
		}
	}
	for _, destinationType := range []DestinationType{DestinationProject, DestinationTopic, DestinationInbox} {
		if !coveredTypes[destinationType] {
			return fmt.Errorf("analyzer destination fixture does not cover %q", destinationType)
		}
	}
	return nil
}

func evaluateAnalyzerDestinationCase(testCase analyzerDestinationCase, record StructuredConversationRecord, analyzeErr error) []string {
	if analyzeErr != nil {
		return []string{fmt.Sprintf("outcome: Analyze returned %v", analyzeErr)}
	}
	if err := record.Validate(); err != nil {
		return []string{fmt.Sprintf("record validation: %v", err)}
	}
	want := testCase.Expect.Destination.TypeOneOf[0]
	if record.Destination.Type != want {
		return []string{fmt.Sprintf("destination.type: got %q, want %q", record.Destination.Type, want)}
	}
	return nil
}

func loadAnalyzerDestinationEnvironment(t *testing.T, path string) error {
	t.Helper()
	content, err := os.ReadFile(path)
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		return err
	}

	for index, rawLine := range strings.Split(string(content), "\n") {
		line := strings.TrimSpace(rawLine)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		line = strings.TrimSpace(strings.TrimPrefix(line, "export "))
		name, value, found := strings.Cut(line, "=")
		name = strings.TrimSpace(name)
		if !found || name == "" {
			return fmt.Errorf("%s:%d must use NAME=VALUE format", path, index+1)
		}
		if _, exists := os.LookupEnv(name); exists {
			continue
		}
		value = strings.TrimSpace(value)
		if len(value) >= 2 && ((value[0] == '"' && value[len(value)-1] == '"') ||
			(value[0] == '\'' && value[len(value)-1] == '\'')) {
			value = value[1 : len(value)-1]
		}
		t.Setenv(name, value)
	}
	return nil
}
