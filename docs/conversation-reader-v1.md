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

`ConversationScope` 只包含时间窗口。Agent 列表工具不会传项目目录，也不会自动使用 MyCode 的启动 CWD 过滤外部会话。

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

候选会话额外保留来源提供的工作目录：

```go
type ConversationRef struct {
    Source       ConversationSource
    ID           string
    Title        string
    UpdatedAt    time.Time
    WorkspaceDir string
}
```

Codex 的 `WorkspaceDir` 来自 App Server 返回的 `cwd`；Claude 的 `WorkspaceDir` 来自 Agent SDK `SDKSessionInfo.cwd`。目录是帮助 Agent 选择候选的元数据，不是默认查询过滤条件。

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
- 保留 App Server 返回的 `cwd` 作为 `WorkspaceDir`。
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
listSessions() → ConversationRef
getSessionMessages(sessionID) → 会话正文
```

Claude Agent SDK 在不传 `dir` 时列出所有项目的会话，`getSessionMessages` 也会跨项目定位对应 Session；Reader 保留 `SDKSessionInfo.cwd` 作为 `WorkspaceDir`。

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

发布包必须把 Claude Reader 资源整体放在可执行文件旁：

```text
<release-root>/mycode
<release-root>/resources/claude/sidecar.mjs
<release-root>/resources/claude/node_modules/
```

启动时优先从该资源目录查找 sidecar；`/usr/local/bin/mycode` 这类系统安装同时支持 `/usr/local/lib/mycode/claude/sidecar.mjs`。开发源码路径只作为 `go run` 的回退，不参与发布定位。也可用 `MYCODE_CLAUDE_SIDECAR_PATH` 显式指定 sidecar 的绝对路径。

调用方将定位到的 Node 可执行文件和 `sidecar.mjs` 绝对路径传入 `NewAgentSDKClient`，再与 `FileTranscriptIndex` 一起创建 Provider。最终的生命周期管理和依赖注入由 MyCode 启动层负责，不在 Reader 内组装。

## Agent 工具链

Conversation Service 统一注册 Codex 和 Claude Provider。Provider 在第一次使用对应来源时懒加载，Reader 环境缺失不会阻止普通 MyCode 聊天启动。

Conversation Service 的基础读取边界是一条会话，不理解 Agent 的批量选择语义：

```go
Read(ctx context.Context, key ConversationKey, window TimeWindow) (UnifiedConversation, error)
```

`ConversationSelection` 属于 Agent/Application 层。需要批量读取时，由 `LoadSelection` 保持选择顺序，逐个调用基础 `Read`。正常的 `List -> LoadSelection` 链路会复用 Service 缓存的 `ConversationRef`，不会为每个 Key 重复扫描 Provider 列表。

```text
list_ai_conversations
  -> 输入 sources + window
  -> 返回 source、id、title、updated_at、workspace_dir
  -> 不返回消息正文

read_ai_conversation
  -> 输入 ConversationKey + window + page_token（第一页省略）
  -> 每页固定最多返回 100 条原始消息
  -> 返回 next_page_token，继续读取时原样传回

summarize_ai_conversations
  -> 输入 ConversationSelection + focus
  -> Application 层 LoadSelection 后分窗摘要和汇总
  -> 只向 Agent 返回压缩摘要
  -> 只输出 summary、key_points、sources，不判断 Decision、Task、Progress、OpenQuestion

plan_knowledge_proposal
  -> 输入 ConversationSelection
  -> Application 层 LoadSelection 后交给 Knowledge Assimilation.Plan
  -> 保存 Proposal，不返回原始消息，不写入 Markdown
```

统一选择结构：

```go
type ConversationKey struct {
    Source ConversationSource
    ID     string
}

type ConversationSelection struct {
    Conversations []ConversationKey
    Window        TimeWindow
}
```

Agent 可以根据轻量列表自动选择一个或多个 Key；标题或目录无法可靠对应用户所说项目时，应展示候选并让用户确认。

普通 Summary 只负责信息压缩。`focus` 可以让模型围绕“讨论了什么”“哪些方案被提及”等角度组织正文，但不会改变输出契约，也不能把建议或可能选项提升为项目决定和任务。强语义状态的提取、证据判断和结构化只属于 `KnowledgeAssimilation.Plan`。

`page_token` 对 Agent 完全不透明。Codex Provider 在其中保存 App Server 的 Turn cursor，并通过 `thread/turns/list` 从最新 Turn 向前读取，越过 `Window.Start` 后停止；Claude Provider 在其中保存 Agent SDK 的 message offset，并将固定 `limit` 和 offset 传给 `getSessionMessages`。两种来源共享 Conversation Service 的分页接口，但各自解释 token。

Claude Agent SDK 当前会先解析本地 transcript 再应用 `limit/offset`。因此分页可以限制 sidecar 返回给 Go 和 Agent 的消息量，但不保证减少 Node 进程读取 transcript 的底层 I/O；如需解决这一层，应另行增加 JSONL 倒序读取或持久索引。

## 暂不实现

- ChatGPT 网页 Conversation Reader：TODO，当前没有注册 Provider。
- 对正在生成的 Codex Turn 返回更细的结构化诊断；上层应决定提示跳过还是稍后重试。
- Reader 不负责 Structurer、Resolver、Composer、批内 FragmentID 去重或 Markdown Writer；这些阶段位于 `internal/knowledge/pipeline`。
- 不生成处理凭证、Fragment Ledger、持久化 TurnRefs 或跨批重复账本。
