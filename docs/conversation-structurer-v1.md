# Conversation Structurer V1

T07 的当前入口不是“完整会话直接生成一个最终 Record”，而是：

```text
UnifiedConversation
→ 6 个完整 Turn 分窗，相邻窗口重叠 1 Turn
→ ConversationStructurer.Structure(ConversationWindow)
→ UnitFragment[]
```

Structurer 只处理一个有界窗口。它不跨窗口归组、不读取已有笔记、不更新 Evidence Note，也不生成最终 `StructuredKnowledgeRecord`。

## 输入边界

`ConversationWindow` 保留三级结构：

```text
Window
└── Turn
    └── Message
```

每条模型输入消息同时包含本次请求内的局部 `message_index` 和 Provider 提供的 `message_id`。模型只返回局部下标和原文 Quote；代码校验后将其转换为可信的：

```text
source + conversation_id + message_id
```

模型不生成 `FragmentID`、Source 或 Message identity。

## 多 Unit 输出

一个 Window 可以产生多个独立 Unit：

```text
MySQL / 索引
MySQL / 事务
Redis / 一致性
```

其中 MySQL 的两个 Unit 可以在后续写入同一篇 Topic Note，但它们仍是两个独立语义单元。

分组规则：

- 同一目标下的连续追问、回答和确认保持在一个 Unit；
- 有独立目标或独立结果时拆 Unit；
- 可脱离项目复用的知识可以成为 Topic Unit；
- 项目专属实现、决定、任务和进度保留在 Project Unit；
- 多目标不再强制把整个 Window 降级为 Inbox，而是优先拆成多个 Unit；
- 同一条具体 Quote 不得重复进入多个 Unit。

## Destination

每个 Unit 独立分类：

| Type | 规则 |
|---|---|
| `project` | 推进明确项目、代码库、功能或交付目标；可以包含决定、持久任务和进度 |
| `topic` | 可长期复用的知识领域；不得包含 Decision、Task、Progress |
| `inbox` | 当前 Unit 上下文不足或目标仍无法可靠识别 |

`Destination.Name` 只是后续 Grouper/Planner 的候选名，不是已有 Markdown 文件的 canonical name。

## Evidence 与质量门禁

所有 Knowledge、Decision、Task、Progress 和未解决 Question 都必须携带原文引用：

```text
message_index
quote
```

Quote 必须是对应消息中的精确连续子串，不允许改写、补字、拼接或修改空格和标点。校验通过后，公开 `UnitFragment.Evidence` 使用稳定 Provider MessageID，不保存脆弱的数组下标。

Decision 与 Task 使用 Precision > Recall：

- Assistant 单方面建议不成为 Decision；
- active Decision 必须有用户直接声明或明确确认；
- Decision Reason 必须有用户因果证据；
- Task 必须有用户请求或承诺，并具有会话结束后的跟踪价值；
- 当前回答步骤和会话控制动作不进入长期 Task。

模型首次输出没有通过 Schema、Quote 或业务校验时，只修复一次。修复仍不合法则当前 Window 失败。网络和服务临时错误不属于语义修复，应由模型能力层的重试策略处理。

没有可沉淀 Unit 时返回 `ErrNoUnitFragments`。

## 稳定 Fragment ID

`FragmentID` 由代码根据以下信息计算：

```text
Destination Type/Name
+ Unit Title
+ 排序后的 Source/Conversation/Message/Quote
```

相邻窗口只重复读到完全相同的 Unit 和 Evidence 时会得到相同 ID；包含新增 Evidence 时会得到新的 Fragment，交给后续 overlap deduplication 和 Unit Grouper 合并。

## 后续链路

T07/T08 当前停在 `UnitFragment[]`：

```text
所有 Window 的 UnitFragment
→ overlap 去重
→ 跨窗口/跨会话 Unit Grouper
→ Evidence Unit Note Updater
→ Note Index
→ Record Synthesizer
→ StructuredKnowledgeRecord
```

这些后续步骤不在本阶段提前实现。

## 代码位置

```text
internal/workflow/processing/conversation_window.go
internal/workflow/processing/conversation_structurer.go
internal/workflow/processing/conversation_structurer_types.go
internal/workflow/processing/conversation_structurer_prompt.go
internal/workflow/processing/conversation_structurer_validate.go
internal/workflow/processing/evidence_contracts.go
```
