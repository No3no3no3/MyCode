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
	structurerDestinationRuns       = 3
	structurerDestinationCaseID     = ""
	structurerDestinationRunTimeout = 30 * time.Minute
	structurerDestinationFixture    = "testdata/structurer-v1/destination_cases.json"
	structurerDestinationCaseCount  = 6
)

type structurerDestinationCase struct {
	ID           string                           `json:"id"`
	Description  string                           `json:"description"`
	Conversation UnifiedConversation              `json:"conversation"`
	Expect       structurerDestinationExpectation `json:"expect"`
}

type structurerDestinationExpectation struct {
	Outcome     string                               `json:"outcome"`
	Destination structurerDestinationTypeExpectation `json:"destination"`
}

type structurerDestinationTypeExpectation struct {
	TypeOneOf []DestinationType `json:"type_one_of"`
}

// TestConversationStructurerDestinationLive 使用真实模型重复运行 Project、Topic 和混合窗口 Case。
// 它验证 Structurer 能被真实模型调用，并且至少产生一个期望类型的独立 Unit；候选 Name 不参与语义得分。
func TestConversationStructurerDestinationLive(t *testing.T) {
	repositoryRoot, err := filepath.Abs(filepath.Join("..", "..", ".."))
	if err != nil {
		t.Fatalf("resolve repository root: %v", err)
	}
	if err := loadStructurerDestinationEnvironment(t, filepath.Join(repositoryRoot, ".env")); err != nil {
		t.Fatalf("load Structurer destination environment: %v", err)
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
	structurer, err := NewConversationStructurer(configuredModel)
	if err != nil {
		t.Fatalf("construct Conversation Structurer: %v", err)
	}
	cases, err := loadStructurerDestinationCases()
	if err != nil {
		t.Fatalf("load destination cases: %v", err)
	}

	caseFilter := strings.TrimSpace(structurerDestinationCaseID)
	t.Logf(
		"Conversation Structurer destination eval: provider=%s model=%s version=%s runs=%d",
		runtime.Provider,
		runtime.Model,
		structurer.Version(),
		structurerDestinationRuns,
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
			for run := 1; run <= structurerDestinationRuns; run++ {
				ctx, cancel := context.WithTimeout(context.Background(), structurerDestinationRunTimeout)
				conversation := conversationWithFixtureMessageIDs(testCase.Conversation)
				windows, windowErr := BuildDefaultConversationWindows(conversation)
				if windowErr != nil {
					cancel()
					failureReports = append(failureReports, fmt.Sprintf("run %d: build window: %v", run, windowErr))
					continue
				}
				fragments := make([]UnitFragment, 0)
				var structureErr error
				for _, window := range windows {
					var windowFragments []UnitFragment
					windowFragments, structureErr = structurer.Structure(ctx, window)
					if structureErr != nil {
						break
					}
					fragments = append(fragments, windowFragments...)
				}
				cancel()
				failures := evaluateStructurerDestinationCase(testCase, fragments, structureErr)
				if len(failures) == 0 {
					passes++
					if encoded, encodeErr := json.Marshal(fragments); encodeErr == nil {
						t.Logf("run %d fragments: %s", run, encoded)
					}
					continue
				}
				failureReports = append(failureReports, fmt.Sprintf("run %d: %s", run, strings.Join(failures, "; ")))
			}
			t.Logf("type passes=%d/%d required=%d", passes, structurerDestinationRuns, structurerDestinationRuns)
			if passes != structurerDestinationRuns {
				t.Errorf(
					"destination type passed %d/%d runs; all runs are required:\n%s",
					passes,
					structurerDestinationRuns,
					strings.Join(failureReports, "\n"),
				)
			}
		})
	}
	if executed == 0 {
		t.Fatalf("structurerDestinationCaseID=%q did not match a destination case", caseFilter)
	}
}

func loadStructurerDestinationCases() ([]structurerDestinationCase, error) {
	contents, err := os.ReadFile(filepath.FromSlash(structurerDestinationFixture))
	if err != nil {
		return nil, fmt.Errorf("read structurer destination fixture: %w", err)
	}
	decoder := json.NewDecoder(strings.NewReader(string(contents)))
	decoder.DisallowUnknownFields()
	var cases []structurerDestinationCase
	if err := decoder.Decode(&cases); err != nil {
		return nil, fmt.Errorf("decode structurer destination fixture: %w", err)
	}
	var trailing any
	if err := decoder.Decode(&trailing); !errors.Is(err, io.EOF) {
		if err == nil {
			return nil, errors.New("structurer destination fixture contains trailing JSON")
		}
		return nil, fmt.Errorf("decode structurer destination fixture trailing data: %w", err)
	}
	if err := validateStructurerDestinationCases(cases); err != nil {
		return nil, err
	}
	return cases, nil
}

func validateStructurerDestinationCases(cases []structurerDestinationCase) error {
	if len(cases) != structurerDestinationCaseCount {
		return fmt.Errorf("structurer destination fixture contains %d cases, want %d", len(cases), structurerDestinationCaseCount)
	}
	seenIDs := make(map[string]struct{}, len(cases))
	coveredTypes := make(map[DestinationType]bool, structurerDestinationCaseCount)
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
		if testCase.Expect.Outcome != "fragments" {
			return fmt.Errorf("%s.expect.outcome must be fragments", prefix)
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
	for _, destinationType := range []DestinationType{DestinationProject, DestinationTopic} {
		if !coveredTypes[destinationType] {
			return fmt.Errorf("structurer destination fixture does not cover %q", destinationType)
		}
	}
	return nil
}

func evaluateStructurerDestinationCase(testCase structurerDestinationCase, fragments []UnitFragment, structureErr error) []string {
	if structureErr != nil {
		return []string{fmt.Sprintf("outcome: Structure returned %v", structureErr)}
	}
	if len(fragments) == 0 {
		return []string{"outcome: Structure returned no fragments"}
	}
	want := testCase.Expect.Destination.TypeOneOf[0]
	actual := make([]string, 0, len(fragments))
	for index, fragment := range fragments {
		if err := fragment.Validate(); err != nil {
			return []string{fmt.Sprintf("fragments[%d] validation: %v", index, err)}
		}
		actual = append(actual, string(fragment.Destination.Type))
		if fragment.Destination.Type == want {
			return nil
		}
	}
	return []string{fmt.Sprintf("destination.type: got %v, want at least one %q", actual, want)}
}

func conversationWithFixtureMessageIDs(conversation UnifiedConversation) UnifiedConversation {
	conversation.Messages = append([]ConversationMessage(nil), conversation.Messages...)
	for index := range conversation.Messages {
		conversation.Messages[index].MessageID = fmt.Sprintf("%s/message-%d", conversation.ID, index)
	}
	return conversation
}

func loadStructurerDestinationEnvironment(t *testing.T, path string) error {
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
