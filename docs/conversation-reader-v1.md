# Conversation Reader V1

T06 把 Codex 与 Claude Code 的历史对话统一为 `UnifiedConversation`。Reader 只负责发现、读取、按时间筛选和格式归一化，不分析知识，也不写 Markdown。

## 统一读取契约

入口契约位于 `internal/workflow/processing/reader.go`：

```go
type ConversationProvider interface {
    Source() ConversationSource
    List(context.Context, ConversationScope) ([]ConversationRef, error)
    Read(context.Context, ConversationRef, ConversationScope) (UnifiedConversation, error)
}
```

`ConversationScope.Window` 使用半开区间 `[Start, End)`。例如“今天”应由调用方按用户时区构造当地零点到下一天零点；Provider 只比较时间点，不自行猜测时区。

`ProjectDir` 为空表示所有项目；非空时必须是绝对路径，并传给平台读取接口作为项目过滤条件。

发现候选会话时不能按创建日期筛选。一个一个月前建立、今天继续使用的会话，仍应被发现。Provider 先根据 `updated_at` / `lastModified` 找候选，再在 `Read` 中只保留时间窗内的内容。

## CodexProvider

数据来源是 Codex App Server：

```text
thread/list → ConversationRef
thread/read(includeTurns=true) → UnifiedConversation
```

规则：

- 同时读取普通与已归档任务，按 `updated_at desc` 分页。
- `cwd` 用于可选的项目过滤。
- 排除带 `parentThreadId` 的子任务。
- 只读取与时间窗相交且状态为 `completed` 的 Turn。
- 用户侧只保留 `userMessage` 的文本输入。
- 助手侧只保留 `agentMessage` 的 `final_answer`；兼容没有 `phase` 的旧记录。
- 排除 commentary、reasoning、工具调用与工具输出。

正在生成、失败或被中断的 Turn 不进入知识提取。若整段会话没有可用消息，返回可通过 `errors.Is` 判断的 `ErrNoMessagesInWindow`。

## ClaudeCodeProvider

主要数据来源是官方 Claude Agent SDK：

```text
listSessions({ dir }) → ConversationRef
getSessionMessages(sessionID, { dir }) → 会话正文
```

SDK 的历史消息不提供每条消息的时间戳，因此 Reader 额外读取 `~/.claude/projects/**/{sessionID}.jsonl` 的外层信封，只建立 `uuid → timestamp/filter metadata` 索引。JSONL 正文不是另一套 Conversation Parser，也不会作为用户笔记保存。

索引只使用：

```text
uuid
timestamp
sessionId
isSidechain
toolUseResult 是否存在
parent_tool_use_id
```

规则：

- 只保留时间窗内的 user / assistant 文本块。
- 排除 thinking、tool use、tool result、sidechain 和 subagent 内容。
- SDK 消息 UUID 在索引中找不到时直接报兼容性错误，避免静默生成不完整笔记。
- `CLAUDE_CONFIG_DIR` 可覆盖默认的 `~/.claude`。

Claude sidecar 依赖已由 `package-lock.json` 锁定。首次运行或构建发布包前执行：

```bash
cd internal/workflow/processing/readers/claudecode
npm ci
```

调用方需要向 `NewAgentSDKClient` 提供 Node 可执行文件和 `sidecar.mjs` 的绝对路径，再与 `FileTranscriptIndex` 一起创建 Provider。最终的生命周期管理和依赖注入属于 T11 Processing Handler，不在 T06 中组装。

## 暂不实现

- ChatGPT 网页 Conversation Reader：TODO，当前没有注册 Provider。
- Analyzer、Planner、Writer 与批处理编排。
- 对正在生成的 Codex Turn 返回结构化诊断；T11/T17 应决定是提示跳过还是稍后重试。
- Reader 结果的处理凭证、增量去重和重复写入保护；由 T12 负责。
