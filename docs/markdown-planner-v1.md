# Markdown Planner V1

本文档定义 T09：把 `AnalyzedConversation` 转换为可由 T10 安全执行的
`MarkdownUpdatePlan`。Planner 只读知识库，不创建或修改 Markdown 文件。

```text
AnalyzedConversation
        ↓
DirectoryNoteCatalog（只读系统维护条目）
        ↓
目标解析：精确路径 / 结构化语义匹配 / Inbox 回退
        ↓
条目规划：append / replace / skip
        ↓
MarkdownUpdatePlan + 可选 PlanningNotice
```

## 1. 职责边界

Analyzer 已经决定本次对话中有什么 Summary、Knowledge、Decision、Task、Progress
和 Question。Planner 不重新分析原始对话，也不改变这些条目的内容、Reason 或 Status。

Planner 负责：

- 把 `DestinationType` 映射为 T05 的 `NoteType`。
- 选择已有 Topic/Project，或创建新笔记。
- 目标有歧义时稳定转入 Inbox。
- 对已有系统条目规划 `append`、`replace` 或内部 `skip`。
- 合并已有摘要和新摘要。
- 生成由代码控制的稳定条目 ID。

Planner 不负责：

- 写文件、渲染 Markdown、加锁或原子替换（T10）。
- 编排 Reader/Analyzer/Writer 或向用户追问（T11）。
- ProcessingReceipt 和跨运行幂等（T12）。
- 自动把 Inbox 重新归类。

## 2. 目标笔记解析

Topic/Project 按以下顺序解析：

1. 使用 T05 的确定性名称规范生成期望路径；该路径已存在时直接复用，不调用模型。
2. 当前类型没有任何已有笔记时，按期望路径创建新笔记。
3. 有候选时，结构化输出只能返回 `existing`、`new` 或 `ambiguous`，以及代码提供的候选 ID。
4. `ambiguous` 不猜测目标，改写到稳定 Inbox 路径，并返回 `PlanningNotice`。

超过 20 篇同类型笔记时，V1 使用标题 Unicode bigram 相似度取前 20 个候选，避免
Prompt 无界增长。该排序只缩小候选集合，不自行确认语义匹配。

Inbox 路径由可信 `ProcessingContext.Source + ConversationID` 的 SHA-256 前缀生成：

```text
inbox/{source}-{12-hex}.md
```

相同来源和会话始终得到同一路径。歧义通知只交给 Workflow/UI，不写入 Markdown 或
`ProcessingReceipt`。

## 3. 只读 Note Catalog

`DirectoryNoteCatalog` 读取 T05 的固定目录、一级标题、摘要锚点和带
`<!-- mycode:id=... -->` 标记的条目。没有系统标记的用户内容不会进入模型上下文，
也不会成为 Planner 的替换目标。Decision/Task 标记中的 `status` 会一并读取。

目录读取会校验：

- 笔记路径必须符合 T05 的两层相对路径规范。
- 不跟随符号链接。
- 单文件最大 2 MiB。
- 标记 ID、Section、重复 ID 和 Status 合法。

## 4. 模型与普通代码的边界

模型只允许输出：

```text
目标阶段：existing / new / ambiguous + candidate_id
合并阶段：summary + 每个 source_id 的 append / replace / skip + target_item_id
```

模型不能输出或修改：

```text
FilePath
CreateTitle
Section
Content
Reason
DecisionStatus
TaskStatus
新 ItemID
```

代码要求每个来源条目恰好出现一次；`replace/skip` 必须引用同 Section 的已有 ID，
且一个已有 ID 不能被多个来源条目使用。非法结构化结果只允许修复一次。拒绝和截断
分别返回可通过 `errors.Is` 判断的错误。

## 5. MarkdownUpdatePlan

新建计划设置：

```text
FilePath
CreateTitle
Operations
```

已有笔记的 `CreateTitle` 为空。`CreateTitle` 只告诉 T10 用哪个一级标题初始化 T05
空模板，不承担语义匹配。

每条 `MarkdownOperation` 保留 Analyzer 的语义字段：

```text
Decision → Content + Reason + DecisionStatus
Task     → Content + TaskStatus
其他     → Content
```

摘要只能使用 `replace + overview + target_item_id=summary`。V1 Planner 不生成
`remove`；Analyzer 没有输出某个旧条目，不代表应该删除它。

默认 `ContentHashItemIDGenerator` 使用以下数据生成 12 位哈希后缀：

```text
relative file path + Section + normalized Content
```

因此相同目标和相同内容得到相同 ID，模型无法伪造 ID。T12 仍需负责处理键、收据、
中断重试和已完成处理的跳过策略。

如果摘要不变且全部来源条目都为 `skip`，Planner 返回 `ErrNoMarkdownChanges`，不会
制造空的写入计划。

## 6. T10 / T11 后续事项

- T10 必须在 `CreateTitle != ""` 时调用 T05 `RenderEmptyNote`，随后执行 Operations。
- T10 必须只修改系统标记条目，保留用户内容，并使用锁、临时文件和原子替换。
- T10 负责把 Decision Reason/Status、Task Status 渲染为 T05 的固定 Markdown 格式。
- T11 在收到 `NoticeAmbiguousNoteTarget` 时提示用户本次结果已进入 Inbox，并展示候选。
- T11 把 `ErrNoMarkdownChanges` 当作成功的无变化结果，而不是处理失败。
- 长期 alias/canonical-name 表、Inbox 自动重分类和 embedding 匹配不属于 V1 T09。

