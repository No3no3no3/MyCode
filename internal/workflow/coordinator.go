package workflow

import (
	"context"
	"fmt"

	"mycode/internal/agent"
	"mycode/internal/core/message"
	"mycode/internal/tools"
)

type Events struct {
	OnRoute           func(RouteDecision)
	OnProgressMessage func(string)
	OnToolStart       func(string, any)
	OnToolResult      func(string, string, bool)
	OnAssistant       func(string)
}

type Result struct {
	Decision RouteDecision
	Messages []message.Message
}

type Handler interface {
	Handle(context.Context, Request, Events) (Result, error)
}

type Coordinator struct {
	router     Router
	assistant  Handler
	processing Handler
}

func NewCoordinator(router Router, assistant Handler, processing Handler) *Coordinator {
	return &Coordinator{router: router, assistant: assistant, processing: processing}
}

func (c *Coordinator) Handle(ctx context.Context, request Request, events Events) (Result, error) {
	if c == nil || c.router == nil {
		return Result{}, fmt.Errorf("workflow router is not configured")
	}
	decision, err := c.router.Route(ctx, request)
	if err != nil {
		return Result{}, err
	}
	if events.OnRoute != nil {
		events.OnRoute(decision)
	}

	var handler Handler
	switch decision.Workflow {
	case Assistant:
		handler = c.assistant
	case ConversationProcessing:
		handler = c.processing
	default:
		return Result{Decision: decision}, fmt.Errorf("unsupported workflow %q", decision.Workflow)
	}
	if handler == nil {
		return Result{Decision: decision}, fmt.Errorf("workflow %q is not configured", decision.Workflow)
	}
	result, err := handler.Handle(ctx, request, events)
	result.Decision = decision
	return result, err
}

type AssistantHandler struct {
	Model      message.Model
	Tools      *tools.Registry
	CWD        string
	Permission tools.PermissionManager
}

func (h AssistantHandler) Handle(ctx context.Context, request Request, events Events) (Result, error) {
	messages := append([]message.Message(nil), request.Messages...)
	messages = append(messages, message.UserMessage(request.Input))
	next, err := agent.RunTurn(ctx, agent.Args{
		Model:             h.Model,
		Tools:             h.Tools,
		Messages:          messages,
		CWD:               h.CWD,
		Permission:        h.Permission,
		OnProgressMessage: events.OnProgressMessage,
		OnToolStart:       events.OnToolStart,
		OnToolResult:      events.OnToolResult,
		OnAssistant:       events.OnAssistant,
	})
	return Result{Messages: next}, err
}

type UnavailableProcessingHandler struct{}

func (UnavailableProcessingHandler) Handle(_ context.Context, request Request, events Events) (Result, error) {
	const content = "已识别为对话处理请求，但 Conversation Processing 尚未实现。"
	messages := append([]message.Message(nil), request.Messages...)
	messages = append(messages, message.UserMessage(request.Input), message.AssistantMessage(content))
	if events.OnAssistant != nil {
		events.OnAssistant(content)
	}
	return Result{Messages: messages}, nil
}
