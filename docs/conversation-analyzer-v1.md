# Conversation Analyzer V1

T07 把 T06 产出的 `UnifiedConversation` 转换为 T04 定义的
`StructuredConversationRecord`。Analyzer 只分析一段已经归一化的对话，不读取
Markdown、不匹配已有笔记、不生成文件路径，也不写入知识库。

## 质量目标

Analyzer 是知识写入链路中最需要保守判断的 LLM 环节。V1 的优先级为：

1. 所有最终条目都有原对话证据；
2. Decision 与 Task 的 Precision 高于 Recall；
3. Decision、Task、Question 的最终状态正确；
4. 最后才考虑提取覆盖率。

宁可省略证据不足的 Decision 或 Task，也不能把建议、假设和当前回答步骤写入长期知识库。

## 两阶段流水线

```text
UnifiedConversation
        ↓
代码为消息增加本次请求内的顺序编号
        ↓
Evidence Extraction（Structured Output）
        ↓
Evidence 校验
        ↓
Final Synthesis（Structured Output）
        ↓
Grounded Record 校验
        ↓
移除内部 Evidence 引用
        ↓
StructuredConversationRecord
```

两个阶段都使用模型层的 `StructuredGenerator`，不使用 Tool Calling 或 Agent Loop。
OpenAI Adapter 映射到 `response_format.json_schema`，Anthropic Adapter 映射到
`output_config.format.json_schema`。

## Evidence Extraction

第一阶段建立有原文引用的候选证据，不生成 Summary，不选择最终 Destination，也不把候选方案直接写成 Decision。

每条 Evidence 引用包含：

```text
message_index
quote
```

`message_index` 必须属于本次输入；`quote` 必须是对应消息内容的精确非空子串。
Evidence ID 由普通代码在解析后按顺序生成，模型不负责生成唯一 ID。

第一阶段区分：

```text
Decision: proposed / accepted / rejected / superseded / revoked / unclear
Task: suggested / conditional / committed / started / completed / cancelled / unclear
Question: unresolved / resolved / unclear
```

建议、推荐和假设方案可以作为候选证据保留，但不能在第一阶段被提升为最终 Decision。

`superseded` 还必须携带 `replacement_content` 和用户原文支持的
`replacement_refs`，而且替代内容必须对应另一个已采用或曾经生效的 Decision
Candidate。其他状态的 replacement 字段必须为空；因此 `revoked` 不会被误写成
“已有替代方案”。

## Final Synthesis

第二阶段只接收经过校验的 Evidence Bundle 和可信的对话标题，不重新读取完整原对话。
它首先生成带 `evidence_ids` 的内部 Grounded Record；只有引用关系和业务规则全部通过后，代码才移除引用并生成 T04 Record。

对话标题只承担路由提示、最终标题和 Destination 候选名称三个职责。它不会进入
Evidence Index，不能支撑 Summary、Knowledge、Decision、Reason、Task、Progress 或
Question；这些内容仍然必须来自带消息引用的 Evidence Candidate。

除 Summary 可以综合概括外，Knowledge、Decision、Reason、Task、Progress、Question
必须与被引用 Candidate 的内容一致，只允许大小写和空白规范化差异。这样第二阶段
负责筛选和归类，不能借一个合法 Evidence ID 改写出新的长期事实。

没有长期价值的结果返回 `ErrNoExtractableContent`，调用方应把它视为“分析成功但无需写入”，不能为了满足 T04 校验而编造 Knowledge。

## Decision 准入规则

最终 active Decision 至少需要以下一种证据链：

- User 明确采用一个具体方案；
- User 对紧邻且唯一的方案作出无歧义确认；
- User 明确委托 Assistant 选择，Assistant 随后作出具体选择；
- User 明确下达一个具有持续影响的设计约束。

以下内容不能成为 active Decision：

- Assistant 单方面的建议；
- 只讨论优缺点但没有选择；
- “也许”“可以考虑”“倾向于”等试探表达；
- 条件句、示例和假设；
- User 没有反对；
- 多个候选之后无法确定指向的“可以”；
- 必须依赖当前 Conversation 之外的信息才能理解的确认。

Decision 状态：

| 状态 | 语义 |
|---|---|
| `active` | 已采纳且当前有效 |
| `rejected` | 被明确拒绝，从未生效 |
| `superseded` | 曾经生效，后来被新方案替代 |
| `revoked` | 曾经生效，后来撤销，但没有替代方案 |

`Reason` 必须有独立的 User 原文依据。Assistant 给出理由而 User 只简单接受方案时，可以生成 Decision，但 Reason 必须为空。

## Task 与 Progress

Task 必须是具体、可执行、有明确请求或承诺，并且在当前对话结束后仍有跟踪价值的动作。

以下内容不能成为最终 Task：

- “以后可以做”等建议；
- 条件事项或模糊愿望；
- Assistant 的“我先检查文件”“接下来运行测试”等当前回答步骤；
- “继续”“重新回答”等会话控制指令；
- 没有被接受的下一步建议；
- 只是在询问如何完成某事的问题。

Progress 记录已经发生的成果、里程碑或当前状态，不记录未来计划。同一事实不能用相同内容同时写入 Task 和 Progress。

## Question

Question 只保留对话结束时仍未解决的问题。已经回答、已经通过 Decision 解决、修辞性问句和指向不清的问题不会写入最终 `Questions`。

## Destination

Destination 分类和已有笔记匹配是两个不同问题。T07 只判断当前对话的语义类型；
T09 才读取现有知识库并寻找 canonical note。

| Type | 判定规则 | 不应这样判定 |
|---|---|---|
| `project` | 围绕明确正在推进的项目、代码库或交付目标；或者保留了已确定方案、持久任务、已发生进度 | 不能因不知道已有笔记的准确文件名而降级为 Inbox |
| `topic` | 围绕可长期积累的连贯知识领域，只保留 Knowledge 和/或未解决 Question，没有项目执行、里程碑或交付语义 | 不能包含 Decision、Task、Progress |
| `inbox` | 上下文片段不足、目标确实无法判断，或多个互不相关目标混杂且没有单一主目标 | 不能把“缺少 canonical name”本身当作归入 Inbox 的理由 |

Topic 不允许包含 Decision、Task、Progress。出现这种组合时不能静默丢弃条目；Final Synthesis 只允许修复一次，仍不合法则整次分析失败。

`Destination.Name` 是路由候选名，不是 canonical name：

- 三种 Type 都可以直接使用 Conversation Title；此时 `destination.evidence_ids=[]`；
- Topic / Project 也可以使用消息正文中明确出现、类型相容的 Destination Signal Name，
  并引用对应的 Destination Signal ID；
- Analyzer 不猜已有文件名，不做别名匹配，也不因候选名称不够准确而改变 Type；
- T09 后续负责已有笔记匹配，以及匹配歧义时的 Inbox fallback。本任务不改变该逻辑。

## 错误与重试

- Provider refusal 返回 `ErrAnalyzerRefused`；
- 输出被截断返回 `ErrAnalyzerTruncated`；
- 第一阶段没有任何可长期保留的 Evidence 时返回 `ErrNoExtractableContent`；
- 第一阶段已有可提取内容、但第二阶段返回空记录时，视为校验失败并只修复一次，不能静默跳过；
- Evidence Schema、引用或业务校验失败时，只修复 Evidence 阶段一次；
- Grounded Record 校验失败时，保留原 Evidence，只修复 Synthesis 阶段一次；
- 网络、取消、超时、拒绝和截断不能降级为 Inbox；
- 不允许无限重试，也不因证据不足而反复请求模型寻找 Decision。

## 数据边界

Evidence、原文 Quote 和模型响应只用于当前 Analyzer 调用，不进入：

- `StructuredConversationRecord`；
- Markdown；
- `ProcessingReceipt`；
- 默认业务日志。

T11 使用 `conversation.Source`、`conversation.ID` 和 `Analyzer.Version()` 构造可信的 `ProcessingContext`。
T09 只接收最终 `AnalyzedConversation`，不需要了解 Evidence。

## 版本

`AnalyzerVersion` 同时覆盖：

- Evidence Prompt 与 Schema；
- Synthesis Prompt 与 Schema；
- Decision、Task、Question 和 Destination 规则；
- 引用和跨字段校验规则。

任何会改变最终语义结果的修改都必须升级 Analyzer Version。
