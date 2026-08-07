package workflow

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"strings"
	"time"

	"mycode/internal/core/message"
)

type Kind string

const (
	Assistant              Kind = "assistant"
	ConversationProcessing Kind = "conversation_processing"
)

type RouteSource string

const (
	RouteSourceRule     RouteSource = "rule"
	RouteSourceLLM      RouteSource = "llm"
	RouteSourceFallback RouteSource = "fallback"
)

type Request struct {
	Input    string
	Messages []message.Message // 解决的是 MyCode 当前交互的上下文连续性
}

type RouteDecision struct {
	Workflow   Kind
	Intent     string
	Confidence float64
	Source     RouteSource
}

type Router interface {
	Route(context.Context, Request) (RouteDecision, error)
}

type HybridRouter struct {
	Model         message.Model
	Timeout       time.Duration
	MinConfidence float64
}

func NewRouter(model message.Model) *HybridRouter {
	return &HybridRouter{
		Model:         model,
		Timeout:       3 * time.Second,
		MinConfidence: 0.85,
	}
}

func (r *HybridRouter) Route(ctx context.Context, request Request) (RouteDecision, error) {
	if decision, matched := routeByRule(request.Input); matched {
		return decision, nil
	}
	if r.Model == nil {
		return fallbackDecision(), nil
	}

	timeout := r.Timeout
	if timeout <= 0 {
		timeout = 5 * time.Second
	}
	requestCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	step, err := r.Model.Next(requestCtx, routerMessages(request))
	if err != nil || step.Type != message.StepAssistant {
		return fallbackDecision(), nil
	}
	decision, err := parseRouteDecision(step.Content)
	if err != nil {
		return fallbackDecision(), nil
	}
	minimum := r.MinConfidence
	if minimum <= 0 || minimum > 1 {
		minimum = 0.85
	}
	if decision.Confidence < minimum {
		return fallbackDecision(), nil
	}
	decision.Source = RouteSourceLLM
	return decision, nil
}

// routeByRule 在调用 LLM 之前，用关键词规则对输入做快速路由，返回 (决策, 是否命中)。
// 命中时直接返回规则决策（Source=RouteSourceRule），避免额外的模型调用；
// 未命中时由调用方（HybridRouter.Route）继续走 LLM 路由或兜底到 Assistant。
//
// 规则按优先级从上到下依次判定，命中即返回：
//
//  1. 空输入 → Assistant(empty_input)，置信度 1.0
//  2. 明确的设计/开发/实现类请求 → Assistant(assistant_request)，
//     该组优先级最高，会覆盖后面可能命中的对话处理关键词
//     （见测试 TestRouterUsesRulesWithoutCallingModel 中 "什么是对话归档" 与
//     "帮我设计一个对话归档功能" 两个用例的对比）
//  3. 明确的知识问答（什么是/为什么/解释…）→ Assistant(assistant_request)
//  4. “处理动作 + 对话对象”同时出现 → ConversationProcessing
//  5. 只出现模糊动作（整理/总结/归档…）但缺少对话对象 → 不命中，
//     交由模型结合上下文做判断，避免误判
//  6. 其余情况 → 默认 Assistant(assistant_request)
func routeByRule(input string) (RouteDecision, bool) {
	normalized := strings.ToLower(strings.TrimSpace(input))

	// 1. 空输入：没有信息可判断，直接交给 Assistant
	if normalized == "" {
		return assistant("empty_input", 1.0), true
	}

	// 2. 明显是在讨论/设计系统，而不是实际处理 conversation
	// 注意：这组命中优先级最高，会覆盖后续“处理动作+对话对象”的判断
	metaAssistantHints := []string{
		"帮我设计",
		"继续设计",
		"设计一个",
		"实现一个",
		"开发一个",
		"怎么设计",
		"如何设计",
		"design a",
		"implement a",
		"build a",
	}

	if containsAny(normalized, metaAssistantHints) {
		return assistant("assistant_request", 0.99), true
	}

	// 3. 明确普通知识问答
	assistantQuestionHints := []string{
		"什么是",
		"为什么",
		"解释",
		"介绍",
		"比较",
		"what is",
		"why",
		"explain",
	}

	if containsAny(normalized, assistantQuestionHints) {
		return assistant("assistant_request", 0.99), true
	}

	// 4. 强 Conversation Processing：处理动作 + 对话对象同时命中才算，缺一不可
	processingActions := []string{
		"导入", "归档", "整理", "总结", "回顾", "处理", "分析",
		"import", "archive", "organize", "summarize",
		"review", "process", "analyze",
	}

	conversationObjects := []string{
		"ai 对话",
		"对话",
		"聊天",
		"聊天记录",
		"会话",
		"conversation",
		"chat history",
		"session",
	}

	if containsAny(normalized, processingActions) && containsAny(normalized, conversationObjects) {
		return RouteDecision{Workflow: ConversationProcessing, Intent: "process_conversation", Confidence: 0.99, Source: RouteSourceRule}, true
	}

	// 5. 模糊动作：只有动作、没有对话对象，交给模型结合上下文判断，规则不命中
	ambiguousHints := []string{
		"整理", "总结", "复盘", "回顾",
		"归档", "分析",
		"organize", "summarize",
		"review", "archive", "analyze",
	}

	if containsAny(normalized, ambiguousHints) {
		return RouteDecision{}, false
	}

	// 6. 默认 Assistant：兜底所有未命中的输入
	return assistant("assistant_request", 0.95), true
}

func assistant(intent string, confidence float64) RouteDecision {
	return RouteDecision{
		Workflow:   Assistant,
		Intent:     intent,
		Confidence: confidence,
		Source:     RouteSourceRule,
	}
}

func routerMessages(request Request) []message.Message {
	const systemPrompt = `You are a workflow router. Decide whether the user explicitly wants to process an existing AI conversation or is making a normal assistant request.
Return JSON only with this exact shape:
{"workflow":"assistant|conversation_processing","intent":"short_snake_case","confidence":0.0}
Use conversation_processing only for importing, archiving, organizing, or analyzing existing ChatGPT, Codex, Claude, Gemini, or other AI conversation records. Questions, explanations, project work, and normal conversation use assistant. Do not answer the user and do not call tools.`

	parts := []string{}
	for i := len(request.Messages) - 1; i >= 0 && len(parts) < 2; i-- {
		current := request.Messages[i]
		if current.Role != message.RoleUser && current.Role != message.RoleAssistant {
			continue
		}
		parts = append(parts, string(current.Role)+": "+truncateText(current.Content, 500))
	}
	for left, right := 0, len(parts)-1; left < right; left, right = left+1, right-1 {
		parts[left], parts[right] = parts[right], parts[left]
	}
	userPrompt := "Current request:\n" + request.Input
	if len(parts) > 0 {
		userPrompt = "Recent context:\n" + strings.Join(parts, "\n") + "\n\n" + userPrompt
	}
	return []message.Message{message.SystemMessage(systemPrompt), message.UserMessage(userPrompt)}
}

func parseRouteDecision(content string) (RouteDecision, error) {
	raw := strings.TrimSpace(content)
	if strings.HasPrefix(raw, "```") {
		firstLine := strings.IndexByte(raw, '\n')
		if firstLine < 0 || !strings.HasSuffix(raw, "```") {
			return RouteDecision{}, fmt.Errorf("invalid fenced route response")
		}
		raw = strings.TrimSpace(strings.TrimSuffix(raw[firstLine+1:], "```"))
	}

	var parsed struct {
		Workflow   Kind    `json:"workflow"`
		Intent     string  `json:"intent"`
		Confidence float64 `json:"confidence"`
	}
	decoder := json.NewDecoder(strings.NewReader(raw))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&parsed); err != nil {
		return RouteDecision{}, err
	}
	if err := decoder.Decode(&struct{}{}); err != io.EOF {
		return RouteDecision{}, fmt.Errorf("route response contains trailing data")
	}
	if parsed.Workflow != Assistant && parsed.Workflow != ConversationProcessing {
		return RouteDecision{}, fmt.Errorf("unsupported workflow %q", parsed.Workflow)
	}
	if parsed.Confidence < 0 || parsed.Confidence > 1 {
		return RouteDecision{}, fmt.Errorf("confidence must be between 0 and 1")
	}
	parsed.Intent = strings.TrimSpace(parsed.Intent)
	if parsed.Intent == "" {
		return RouteDecision{}, fmt.Errorf("intent is required")
	}
	return RouteDecision{
		Workflow:   parsed.Workflow,
		Intent:     parsed.Intent,
		Confidence: parsed.Confidence,
	}, nil
}

func fallbackDecision() RouteDecision {
	return RouteDecision{
		Workflow:   Assistant,
		Intent:     "router_fallback",
		Confidence: 0,
		Source:     RouteSourceFallback,
	}
}

func containsAny(content string, hints []string) bool {
	for _, hint := range hints {
		if strings.Contains(content, hint) {
			return true
		}
	}
	return false
}

func truncateText(content string, limit int) string {
	runes := []rune(strings.TrimSpace(content))
	if len(runes) <= limit {
		return string(runes)
	}
	return string(runes[:limit]) + "..."
}
