package workflow

import (
	"context"
	"os"
	"testing"

	"mycode/internal/config"
	"mycode/internal/core/message"
	"mycode/internal/model"
	"mycode/internal/tools"
)

func TestRouterUsesRulesWithoutCallingModel(t *testing.T) {
	cases := []struct {
		name     string
		input    string
		workflow Kind
	}{
		{name: "processing", input: "把今天 Codex 的对话整理一下。", workflow: ConversationProcessing},
		{name: "assistant question", input: "什么是 Redis 缓存击穿？", workflow: Assistant},
		{name: "assistant project work", input: "继续帮我设计这个个人知识助手。", workflow: Assistant},
		{name: "assistant question takes priority", input: "什么是对话归档？", workflow: Assistant},
		{name: "archive feature design", input: "帮我设计一个对话归档功能。", workflow: Assistant},
		{name: "processing design conversation", input: "把关于架构设计的 Codex 对话整理进知识库。", workflow: ConversationProcessing},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			decision, err := NewRouter(nil).Route(context.Background(), Request{Input: tc.input})
			t.Logf("input=%q decision=%+v err=%v", tc.input, decision, err)
			if err != nil {
				t.Fatal(err)
			}
			if decision.Workflow != tc.workflow || decision.Source != RouteSourceRule {
				t.Fatalf("unexpected decision: %#v", decision)
			}
		})
	}
}

type liveLoggingModel struct {
	t        *testing.T
	delegate message.Model
}

func (m liveLoggingModel) Next(ctx context.Context, messages []message.Message) (message.Step, error) {
	step, err := m.delegate.Next(ctx, messages)
	m.t.Logf("raw model response: type=%s content=%q err=%v", step.Type, step.Content, err)
	return step, err
}

func TestRouterUsesModelForAmbiguousInput(t *testing.T) {
	cwd, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	runtime, err := config.LoadRuntime(cwd)
	if err != nil {
		t.Fatal(err)
	}
	if runtime.RouterModel != "" {
		runtime.Model = runtime.RouterModel
	}
	if runtime.MaxOutputTokens == 0 || runtime.MaxOutputTokens > 256 {
		runtime.MaxOutputTokens = 256
	}
	adapter, err := model.NewFromRuntime(runtime, tools.NewRegistry(nil, tools.Metadata{}))
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("provider=%s routerModel=%s", runtime.Provider, runtime.Model)

	cases := []struct {
		name     string
		context  string
		input    string
		workflow Kind
	}{
		{
			name:     "existing AI conversation",
			context:  "我刚导出了一段 Codex 对话，准备把其中的内容沉淀到个人知识库。",
			input:    "帮我整理一下今天做的东西。",
			workflow: ConversationProcessing,
		},
		{
			name:     "normal work summary",
			context:  "今天主要完成了 Go Router 代码，现在想回顾开发进展，不是在导入 AI 对话。",
			input:    "帮我整理一下今天做的东西。",
			workflow: Assistant,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			router := NewRouter(liveLoggingModel{t: t, delegate: adapter})
			decision, err := router.Route(context.Background(), Request{
				Input:    tc.input,
				Messages: []message.Message{message.UserMessage(tc.context)},
			})
			t.Logf("input=%q context=%q decision=%+v err=%v", tc.input, tc.context, decision, err)
			if err != nil {
				t.Fatal(err)
			}
			if decision.Source != RouteSourceLLM {
				t.Fatalf("expected live LLM route, got %#v", decision)
			}
			if decision.Workflow != tc.workflow {
				t.Fatalf("expected workflow %q, got %#v", tc.workflow, decision)
			}
		})
	}
}

func TestParseRouteDecisionAcceptsFencedJSON(t *testing.T) {
	decision, err := parseRouteDecision("```json\n{\"workflow\":\"assistant\",\"intent\":\"question\",\"confidence\":0.9}\n```")
	if err != nil {
		t.Fatal(err)
	}
	if decision.Workflow != Assistant || decision.Intent != "question" {
		t.Fatalf("unexpected decision: %#v", decision)
	}
}

type staticRouter struct {
	decision RouteDecision
}

func (r staticRouter) Route(context.Context, Request) (RouteDecision, error) {
	return r.decision, nil
}

type recordingHandler struct {
	calls int
}

func (h *recordingHandler) Handle(_ context.Context, request Request, _ Events) (Result, error) {
	h.calls++
	return Result{Messages: append(request.Messages, message.AssistantMessage("handled"))}, nil
}

// TestCoordinatorDispatchesSelectedWorkflow
// 测试协调员调度选定工作流程
func TestCoordinatorDispatchesSelectedWorkflow(t *testing.T) {
	assistant := &recordingHandler{}
	processing := &recordingHandler{}
	decision := RouteDecision{Workflow: ConversationProcessing, Source: RouteSourceRule, Confidence: 1}
	coordinator := NewCoordinator(staticRouter{decision: decision}, assistant, processing)
	var routed RouteDecision
	result, err := coordinator.Handle(context.Background(), Request{Input: "import"}, Events{
		OnRoute: func(decision RouteDecision) {
			routed = decision
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	if assistant.calls != 0 || processing.calls != 1 {
		t.Fatalf("unexpected handler calls: assistant=%d processing=%d", assistant.calls, processing.calls)
	}
	if result.Decision.Workflow != ConversationProcessing || routed.Workflow != ConversationProcessing {
		t.Fatalf("route decision was not propagated: result=%#v event=%#v", result.Decision, routed)
	}
}
