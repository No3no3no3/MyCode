# Conversation Reader V1

Conversation Reader 把 Codex 与 Claude Code 的历史对话统一为 `UnifiedConversation`。Reader 只负责发现、读取、按时间筛选和格式归一化，不分析知识，也不写 Markdown。

`UnifiedConversation` 表示 Provider 在指定 `ConversationScope` 内读取并归一化后的会话消息集合，不表示来源中的整段完整历史会话。

## 统一读取契约

入口契约位于 `internal/conversation/provider.go`：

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

Reader 的统一消息契约保留来源能提供的最细消息时间：

```go
type ConversationMessage struct {
    MessageID  string
    Role       MessageRole
    Content    string
    OccurredAt time.Time
}
```

`OccurredAt` 是这条消息在来源中发生的时间；来源无法可靠提供时允许为零值。Reader 不增加 `SourceOrder`，也不在消息层重新排序。Provider 输出保持来源原始顺序，后续 Turn Builder 为完整 Turn 生成 Conversation 内稳定的 `Index`。

时间字段的职责边界：

- `ConversationRef.CreatedAt` / `UpdatedAt`：只服务会话发现、范围筛选和列表顺序；
- `ConversationMessage.OccurredAt`：服务相关 Turn 的跨 Conversation 时间判断；
- 同一 Conversation 的先后关系最终以 `ConversationTurn.Index` 为准，不依赖时间戳。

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
- 用户消息的 `OccurredAt` 来自 Codex Turn 的 `startedAt`；助手最终消息优先使用 `completedAt`，缺失时回退到 `startedAt`。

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
- 统一消息的 `OccurredAt` 来自 JSONL 外层信封的 `timestamp`。
- SDK 消息 UUID 在索引中找不到时直接报兼容性错误，避免静默生成不完整笔记。
- `CLAUDE_CONFIG_DIR` 可覆盖默认的 `~/.claude`。

Claude sidecar 依赖已由 `package-lock.json` 锁定。首次运行或构建发布包前执行：

```bash
cd internal/conversation/readers/claudecode
npm ci
```

调用方需要向 `NewAgentSDKClient` 提供 Node 可执行文件和 `sidecar.mjs` 的绝对路径，再与 `FileTranscriptIndex` 一起创建 Provider。最终的生命周期管理和依赖注入由上层 Knowledge Pipeline 负责，不在 Reader 内组装。

## 暂不实现

- ChatGPT 网页 Conversation Reader：TODO，当前没有注册 Provider。
- 对正在生成的 Codex Turn 返回更细的结构化诊断；上层应决定提示跳过还是稍后重试。
- Reader 不负责 Structurer、Resolver、Composer、批内 FragmentID 去重或 Markdown Writer；这些阶段位于 `internal/knowledge/pipeline`。
- 不生成处理凭证、Fragment Ledger、持久化 TurnRefs 或跨批重复账本。
