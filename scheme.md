# 个人 AI 对话知识助手 V1 任务计划

状态：

```text
✅ 已完成
⬜ 待开始
```

| ID  | 阶段          | 任务                              | 主要交付物                                                                 | 依赖              | 状态 |
| --- | ----------- | ------------------------------- | --------------------------------------------------------------------- | --------------- | -- |
| T01 | 路由          | Workflow Coordinator            | Workflow 统一入口与分发                                                      | 无               | ✅  |
| T02 | 路由          | Rule Router                     | Processing / Assistant / Ambiguous 路由                                 | T01             | ✅  |
| T03 | 路由          | Small LLM Router                | RouteDecision、超时、Fallback                                             | T02             | ✅  |
| T04 | 核心契约        | 定义 V1 数据结构                      | UnifiedConversation、AnalyzedConversation、StructuredConversationRecord、MarkdownUpdatePlan、ProcessingReceipt | T03             | ✅  |
| T05 | 笔记结构        | 定义 Markdown 知识库规范               | NoteSpec、固定 Section、topics / projects / inbox 模板及安全路径                 | T04             | ✅  |
| T06 | 对话读取        | Codex / Claude Code Conversation Reader | Codex App Server、Claude Agent SDK → UnifiedConversation              | T04             | ✅  |
| T07 | 对话结构化       | Conversation Structurer         | ConversationWindow → UnitFragment[]，稳定 Evidence 引用                        | T04、T06         | ✅  |
| T08 | Structurer 测试 | Structurer Live Case             | 真实 Codex 窗口的多 Unit 提取与 Destination 分类                                  | T07             | ✅  |
| T08A | Unit 聚合      | Unit Grouper                    | 全批次 UnitFragment 去重、同 Unit 归并                                      | T07、T08          | ⬜  |
| T08B | 证据中间层      | Evidence Note Updater / Index   | 每个 Unit 检索并 append / replace / skip，一次更新 Note 与 Index                 | T08A             | ⬜  |
| T08C | Record 综合   | Record Synthesizer              | 当前 Unit + 历史相关 Unit → StructuredKnowledgeRecord                       | T08B             | ⬜  |
| T09 | 笔记规划        | Markdown Planner                | AnalyzedConversation → MarkdownUpdatePlan（独立模块已完成，待接新 Record）          | T05             | ✅  |
| T10 | 笔记写入        | Markdown Writer                 | 创建、更新、合并 Markdown 笔记                                                  | T05、T09         | ⬜  |
| T11 | Processing  | Conversation Processing Handler | Reader → Window → Structurer → Grouper → Evidence Note → Synthesizer → Planner → Writer | T06、T08C、T09、T10 | ⬜  |
| T12 | 去重          | 来源与重复处理保护                       | processing key、ProcessingReceipt、稳定 item ID                         | T10、T11         | ⬜  |
| T13 | 知识检索        | Markdown Retriever              | Topic、Project、Decision、Task、Progress、Question 检索                      | T05             | ⬜  |
| T14 | Assistant   | Retriever 接入 Assistant          | Assistant 按需检索 Markdown 知识库                                           | T13             | ⬜  |
| T15 | 写入验收        | Processing E2E                  | AI Conversation → Markdown Notes                                      | T11、T12         | ⬜  |
| T16 | 查询验收        | Assistant E2E                   | Markdown Notes → Assistant Answer                                     | T14、T15         | ⬜  |
| T17 | 稳定性         | 日志、超时、错误、批处理                    | 失败隔离、并发处理                                                             | T15、T16         | ⬜  |
| T18 | 发布          | V1 最终验收                         | 完整 V1 核心闭环                                                            | T17             | ⬜  |

## 实施顺序

```text
M0 路由 ✅
T01 → T02 → T03

M1 核心格式 ✅
T04 ✅ → T05 ✅

M2 Conversation Processing
T06 ✅ → T07 ✅ → T08 ✅ → T08A → T08B → T08C
T09 ✅ → T10
T08C + T09 + T10 → T11 → T12 → T15

M3 Assistant
T13 → T14 → T16

M4 稳定与发布
T17 → T18
```

## T04 已完成

实现位置：

```text
internal/workflow/processing/contracts.go
internal/workflow/processing/contracts_test.go
```

T04 定义的是已有 Planner/Writer 契约，不再代表当前分析入口：

```text
StructuredConversationRecord + ProcessingContext
→ AnalyzedConversation
→ MarkdownUpdatePlan
→ ProcessingReceipt
```

旧的 `Analyzer.Analyze(UnifiedConversation)` 已删除。新的 Conversation 入口见下面的
“当前 Processing 目标链路”。

其中 `StructuredConversationRecord` 保留：

```text
Title
Summary

归属：
Topic / Project / Inbox

Knowledge
Decision(Content / Reason / Status)
Task(Content / Status)
Progress
Question
```

暂时删除：

```text
Activities
```

## T05 已完成

实现位置：

```text
docs/knowledge-base-v1.md
internal/knowledge/markdown/spec.go
internal/knowledge/markdown/path.go
internal/knowledge/markdown/render.go
internal/knowledge/markdown/spec_test.go
internal/knowledge/markdown/path_test.go
```

T05 固定了：

```text
NoteType：topic / project / inbox
MarkdownSection：overview / knowledge / decisions / progress / tasks / questions
NoteType 对应的目录、Section 顺序和中文 Heading
相对 knowledge 根目录的逻辑路径
保留中文的确定性文件名规范化
Project / Topic / Inbox 空模板
overview 内固定的 summary 锚点
```

`MarkdownUpdatePlan` 和 `ProcessingReceipt` 复用 T05 的 Section 与相对路径校验。用户 Markdown 不保存 SourceMeta。

## T07 已完成

实现位置：

```text
docs/conversation-structurer-v1.md
internal/core/message/structured.go
internal/model/openai.go
internal/model/anthropic.go
internal/workflow/processing/conversation_window.go
internal/workflow/processing/conversation_structurer.go
internal/workflow/processing/conversation_structurer_types.go
internal/workflow/processing/conversation_structurer_prompt.go
internal/workflow/processing/conversation_structurer_validate.go
internal/workflow/processing/conversation_structurer_test.go
```

T07 当前使用 `ConversationWindow → ConversationStructurer → UnitFragment[]`。一个窗口
可以拆成多个独立 Unit；原文 Quote、Decision / Task 状态和 Destination 都经过普通
代码确定性校验，局部 message index 在通过校验后转换为稳定 Provider MessageID。

完整会话先构造成 User→Assistant Turn，再按 6 Turn 分窗，相邻窗口重叠 1 Turn。
Conversation Title 只允许辅助 Destination 路由，不能作为 Knowledge / Decision 的事实证据。

## T08 已完成

实现位置：

```text
docs/conversation-structurer-eval-v1.md
internal/workflow/processing/conversation_structurer_live_test.go
internal/workflow/processing/testdata/structurer-v1/destination_cases.json
```

T08 使用六个真实 Codex 历史窗口调用
`TestConversationStructurerDestinationLive`。测试校验实际 `UnitFragment[]`，并确认至少
一个独立 Unit 命中预期 Destination Type；多目标窗口优先拆 Unit，不再强制整体 Inbox。

## T09 已完成

实现位置：

```text
docs/markdown-planner-v1.md
internal/workflow/processing/planner.go
internal/workflow/processing/planner_types.go
internal/workflow/processing/planner_prompt.go
internal/workflow/processing/planner_catalog.go
internal/workflow/processing/planner_test.go
```

T09 使用“确定性边界 + 结构化语义判断”的混合 Planner。精确路径直接复用；
候选语义匹配只允许选择代码提供的 ID；目标歧义时稳定转入 Inbox 并返回
`PlanningNotice`。Planner 只读带 `mycode:id` 的系统维护条目，保留上游 Record 给出的
Decision Reason/Status 和 Task Status，输出经过完整校验的 `MarkdownUpdatePlan`。
文件路径、Section、内容和稳定条目 ID 均由普通代码控制，模型只选择
`existing/new/ambiguous` 与 `append/replace/skip`；已有笔记的 Summary 合并是唯一允许
模型生成的新文本，且输入只包含旧 Summary 与本次 Record Summary。

T09 当前是可独立测试的 Planner 模块，仍接收 T04 的 `AnalyzedConversation`；它尚未与
`UnitFragment → Evidence Unit Note → StructuredKnowledgeRecord` 新链路连接，这个适配
属于 T08C/T11，而不是继续保留旧 Analyzer。

## 当前 Processing 目标链路

```text
用户：帮我整理今天 Codex / Claude Code 的对话
→ Conversation Reader
→ UnifiedConversation[]
→ 构造完整 User→Assistant Turn
→ 每 6 Turn 分窗，相邻窗口重叠 1 Turn
→ 每个 Window 调用 Conversation Structurer
→ 汇总所有 UnitFragment
→ 按 source:messageID + quote 去除 overlap 重复
→ 合并本轮相同 Unit
→ 每个 Unit 只检索一次已有 Evidence Unit Note
→ append / replace / skip
→ 一次更新每篇受影响的 Evidence Unit Note 和 Note Index
→ 当前 Unit + 历史相关 Unit
→ Record Synthesizer
→ StructuredKnowledgeRecord
→ Markdown Planner
→ MarkdownUpdatePlan
→ Markdown Writer
→ Topic / Project / Inbox Markdown
```

处理顺序必须是“所有 Window 先提取，再统一去重和归并”。不能每完成一个 Window 就
更新 Note，否则重叠 Turn 和跨会话相同 Unit 会造成重复检索、重复追加或相互覆盖。

Evidence Unit Note 是内部结构化中间笔记，只保存提炼结果，不复制完整 User/Assistant
对话。来源与 Quote 由 `UnitFragment` / Fragment Store 通过 Provider 的
`source:messageID` 保存；文件内容哈希由 Note Index 计算，各阶段版本进入
`ProcessingReceipt`，不塞进 Note YAML，也不展示给最终用户。

当前已完成到 `UnitFragment[]` 及 Evidence Note Index 基础契约；T08A、T08B、T08C
尚未实现。

## V1 最终知识库形式

```text
knowledge/
├── topics/
│   ├── mysql.md
│   ├── redis.md
│   └── agent.md
│
├── projects/
│   ├── personal-ai-knowledge-assistant.md
│   └── xfeat-descriptor-adapter.md
│
└── inbox/
    └── ...
```

核心写入链：

```text
AI Conversation
      ↓
UnifiedConversation[]
      ↓
6-Turn Windows（overlap 1）
      ↓
Conversation Structurer
      ↓
UnitFragment[]
      ↓
去重 / Unit Grouper
      ↓
Evidence Unit Notes + Note Index
      ↓
Record Synthesizer
      ↓
StructuredKnowledgeRecord
      ↓
Markdown Planner → MarkdownUpdatePlan
      ↓
Markdown Writer
      ├──→ Topic / Project / Inbox Markdown
      └──→ ProcessingReceipt（内部状态）
```
