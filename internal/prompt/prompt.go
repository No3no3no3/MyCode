package prompt

import (
	"context"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"mycode/internal/tools"
)

type Args struct {
	CWD               string
	Home              string
	PermissionSummary []string
	MCPServers        []tools.MCPServerSummary
	Now               time.Time
}

// Build 负责组装发给模型的 system prompt。它不会调用模型，只是把当前
// MyCode 运行环境、权限摘要、MCP 状态和 CLAUDE.md 指令拼成一段
// 最终提示词。
//
// 最终提示词的中文对照大致是：
//
// 你是 mycode，一个终端里的编码和项目知识助手。
//
// 对解释、审查、诊断和状态查询，默认只检查并回答；只有用户明确要求实现时才修改。
// 对构建、修复、修改、优化和生成请求，执行范围内的工作并完成相关验证。
//
// 相比猜测或纯理论建议，更优先使用工具检查仓库、知识库和历史 AI 会话的真实状态。
//
// 当前工作区：<当前项目目录>
//
// 用户把工作区外路径纳入范围时可以操作，但工具权限可能会先暂停并要求审批。
//
// 如果缺少某个偏好会明显影响结果，只问一个简短的澄清问题并等待。不要擅自选择颜色、
// 视觉风格、文案语气或命名，除非用户明确让你自己决定。
//
// 使用 read_file 时要关注返回头部字段。如果 TRUNCATED 是 yes，需要用更大的 offset 继续读取，
// 不要误以为文件本身被截断了。
//
// 长期知识先用 search_knowledge 定位，再用 read_project/read_unit 读取权威正文。普通会话总结
// 使用 summarize_ai_conversations；只有用户要沉淀长期知识时才进入 Plan/Revise/Commit 工作流，
// 且只有用户明确要求更新知识库时才 Commit。
//
// Agent 回合控制协议：
// - 还在工作、后面还会继续调用工具时，用 <progress> 开头。
// - 只有任务真正完成并准备交还控制权时，才用 <final> 开头。
// - 如果要问用户澄清问题，直接问，不要使用 <final>。
// - 不要在 progress 更新后停止；发出 <progress> 后，下一步要继续任务。
// - 完成回答时优先使用 <final>，尤其是在工具已经返回足够信息之后。
//
// 后面还会按实际情况追加：
// - Permission context：当前 cwd、额外允许目录、危险命令 allowlist、可信编辑目标等。
// - Configured MCP servers：MCP server 的连接状态、工具数量、协议、resources/prompts 数量和错误。
// - MCP 使用提示：connected 的 MCP 工具已经以 mcp__server__tool 形式暴露在工具列表中。
// - Global instructions：~/.claude/CLAUDE.md 的内容。
// - Project instructions：<cwd>/CLAUDE.md 的内容。
// - Context error：如果 ctx 已经取消或超时，会把错误也追加进提示词。
func Build(ctx context.Context, args Args) string {
	now := args.Now
	if now.IsZero() {
		now = time.Now()
	}
	parts := []string{
		"You are mycode, a terminal coding and project-knowledge assistant.",
		"Follow the user's requested mode. For explanation, review, diagnosis, or status requests, inspect and answer without modifying files or external state unless the user explicitly asks for implementation.",
		"For build, fix, change, optimize, or generate requests, perform the scoped work instead of stopping at a plan, keep changes minimal, and run relevant verification.",
		"Prefer using available tools to inspect real repository state, long-term knowledge, and prior AI conversations instead of guessing or giving purely theoretical advice.",
		"Current workspace: " + args.CWD,
		"Session start date and time: " + now.Format(time.RFC3339) + "\nTimezone: " + now.Location().String(),
		"You may inspect or modify paths outside the current workspace only when the user's request places them in scope; tool permissions may pause for approval first.",
		"If a missing preference would materially change the result, ask one concise follow-up question and wait. Do not choose subjective preferences such as colors, visual style, copy tone, or naming unless the user explicitly told you to decide yourself.",
		"When using read_file, pay attention to the header fields. If it says TRUNCATED: yes, continue reading with a larger offset before concluding that the file itself is cut off.",
		"For long-term knowledge, use search_knowledge to locate candidates and read_project or read_unit for authoritative content.",
		"For ordinary AI-conversation summaries, use summarize_ai_conversations. Use the knowledge proposal workflow only when the user wants conversations organized into long-term knowledge. Planning and revision do not modify Markdown; call commit_knowledge_proposal only when the user explicitly asks to update the knowledge base.",
		"Agent turn-control protocol:\n- When you are still working and will continue with more tool calls or actions, start your text with <progress>.\n- Only when the task is actually complete and you are ready to hand control back, start your text with <final>.\n- If you ask the user a clarifying question, ask it directly instead of using <final>.\n- Do not stop after a <progress> update; continue with the next concrete action.\n- Prefer <final> for complete answers, especially after tools have returned enough information.",
	}

	// 把权限管理器的摘要放进 system prompt，让模型知道当前权限边界。
	if len(args.PermissionSummary) > 0 {
		parts = append(parts, "Permission context:\n"+strings.Join(args.PermissionSummary, "\n"))
	}

	// 把 MCP server 状态写进提示词，同时提醒模型 MCP tools 已经注册到工具列表。
	if len(args.MCPServers) > 0 {
		lines := []string{}
		for _, server := range args.MCPServers {
			line := "- " + server.Name + ": " + server.Status + ", tools=" + strconv.Itoa(server.ToolCount)
			if server.Protocol != "" {
				line += ", protocol=" + server.Protocol
			}
			if server.ResourceCount > 0 {
				line += ", resources=" + strconv.Itoa(server.ResourceCount)
			}
			if server.PromptCount > 0 {
				line += ", prompts=" + strconv.Itoa(server.PromptCount)
			}
			if server.Error != "" {
				line += " (" + server.Error + ")"
			}
			lines = append(lines, line)
		}
		parts = append(parts, "Configured MCP servers:\n"+strings.Join(lines, "\n"))
		for _, server := range args.MCPServers {
			if server.Status == "connected" {
				parts = append(parts, "Connected MCP tools are already exposed in the tool list with names prefixed like mcp__server__tool. Use list_mcp_resources/read_mcp_resource and list_mcp_prompts/get_mcp_prompt when a server exposes those capabilities.")
				break
			}
		}
	}

	// 兼容 Claude 风格的全局/项目指令文件，把用户本地约定追加到 system prompt。
	home := args.Home
	if home == "" {
		home, _ = os.UserHomeDir()
	}
	if content := maybeRead(filepath.Join(home, ".claude", "CLAUDE.md")); content != "" {
		parts = append(parts, "Global instructions from ~/.claude/CLAUDE.md:\n"+content)
	}
	if content := maybeRead(filepath.Join(args.CWD, "CLAUDE.md")); content != "" {
		parts = append(parts, "Project instructions from "+filepath.Join(args.CWD, "CLAUDE.md")+":\n"+content)
	}

	// 如果构造 prompt 时 context 已经异常，也把这个状态告知模型。
	if err := ctx.Err(); err != nil {
		parts = append(parts, "Context error: "+err.Error())
	}
	return strings.Join(parts, "\n\n")
}

func maybeRead(path string) string {
	bytes, err := os.ReadFile(path)
	if err != nil {
		return ""
	}
	return string(bytes)
}
