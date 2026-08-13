# 个人 AI 对话知识助手当前架构规划

本文档只描述当前目标架构。知识沉淀管线以最终 Markdown 为唯一长期状态。

## 1. 产品边界

系统包含两个顶层 Workflow：

```text
Workflow Coordinator
├── Conversation Processing
└── Assistant Workflow
```

- Conversation Processing：读取 AI 会话并沉淀为 Topic、Project 或 Inbox Markdown。
- Assistant Workflow：根据用户请求直接回答、调用工具，或读取 Markdown 知识库。
- Retriever 是 Assistant 的能力，不是第三个顶层 Workflow。

产品不是聊天归档、事实数据库或聊天级 RAG。原始会话只作为当前批次源材料，最终 Markdown 才是长期知识产品。

## 2. 当前知识沉淀管线

```text
UnifiedConversation[]
  -> BuildConversationTurns
  -> ConversationTurn[]
  -> BatchCorpus（完整 Turn，仅当前批次）
  -> BuildConversationWindows
  -> Conversation Structurer V2
  -> UnitFragment[]
  -> FragmentID 精确去重
  -> OpenKnowledgeIndex（metadata freshness + catalog-v1.json）
  -> Topic: 代码唯一精确绑定 + Pending Unit Resolver
            -> 按需加载命中 H3 正文 -> Topic Unit Composer
  -> Project: 代码唯一精确绑定 + Pending Project Resolver
              -> 按需加载命中 ProjectState
              -> Project State Resolver -> Project Composer
  -> Inbox: Deterministic Builder
  -> MarkdownChangeSet[]
  -> Markdown Writer
  -> knowledge/{topics,projects,inbox}/*.md
  -> 增量刷新 catalog-v1.json + index.md
```

所有模型调用先完成，Writer 最后统一处理文件变化。模型不直接生成路径、byte span 或文件操作。

## 3. 长期状态与批内状态

### 3.1 长期状态

```text
knowledge/
├── index.md
├── .mycode/catalog-v1.json（派生缓存，可删除重建）
├── topics/*.md
├── projects/*.md
└── inbox/*.md
```

只有 Markdown 是权威知识状态：

- Catalog 正常从轻量派生缓存读取，只增量解析元数据变化的 Markdown；
- index.md 从 Catalog 确定性生成；
- 不维护权威 JSON 索引，`catalog-v1.json` 不包含正文或 ProjectState；
- 不保存跨批 TurnRefs；
- 不保存会话快照；
- 不保存 Fragment Ledger；
- 最终 Markdown 不写内部 ItemID、TurnRefs 或 HTML 管理标记。

### 3.2 批内状态

当前批次可以持有：

```text
BatchCorpus
SourceTurnRef
SourcedText / SourcedDecision / SourcedTask
UnitFragment
UnitGroup
ProjectGroup
ResolvedProjectState
TopicUnitDraft / ProjectState
MarkdownChangeSet
KnowledgeCatalog
```

批次结束后，TurnRefs、完整 Turns、FragmentID、ItemID 和 Resolver 候选 ID 都可以释放。

## 4. Turn、Window 与 BatchCorpus

一个 ConversationTurn 是：

```text
一条 User 消息
+
随后的一条或多条 Assistant 最终消息
```

默认 Window：

- 最多 6 个完整 Turn；
- 相邻 Window 重叠 1 个完整 Turn；
- 单个超大 Turn 独立成窗；
- Window 控制模型上下文，不定义知识边界。

BatchCorpus 保存当前批次的完整 Turn。Structurer 输出的每条内容绑定最小充分 TurnRefs，Resolver 与 Composer 再通过这些引用恢复原始讨论上下文。

Reader 保留单条消息可获得的 `OccurredAt`，Turn Builder 为完整 Turn 分配 Conversation 内稳定 `Index`。同一 Conversation 严格使用 Index 排序；不同 Conversation 只有在时间可靠时才按所选相关 Turn 中最晚的 User 消息时间从旧到新排列。

不同 Conversation 的 Turn 不拼成一场虚假的连续对话；恢复输入时按 Source 与 ConversationID 分组。时间缺失时不强行推断跨 Conversation 的覆盖关系。

统一契约不增加 Message `SourceOrder`，也不在 Turn 上增加 `StartedAt` / `CompletedAt`。状态项通过已有 ItemID + TurnRefs 派生时间位置，不增加 EventTurnID。

## 5. Conversation Structurer V2

Structurer 每次只处理一个 Window，输出 0..N 个 UnitFragment。

模型负责：

- 提取长期有价值的 Knowledge、Decision、Task、Progress 和 Question；
- 为每条内容选择当前 Window 中必要的 TurnID；
- 给出 Destination 和 UnitTitle；
- 保持连续提问、澄清、纠正和确认属于合理的语义 Unit。

代码负责：

- 严格 JSON Schema；
- Destination、DecisionStatus、TaskStatus 封闭枚举；
- TurnID 白名单；
- 每条内容至少一个 TurnRef；
- Topic 不得包含 Decision、Task 或 Progress；
- ItemID、FragmentID 的稳定生成；
- 非法输出最多修复一次。

AI 单方面建议不能自动成为 Decision；用户仅询问“怎么做”不能自动成为 Task；计划不能写成 Progress。

## 6. Fragment Deduper

Fragment Deduper 是确定性阶段：

```text
UnitFragment[]
  -> FragmentID 精确去重
  -> Valid UnitFragment[]
```

它不按 UnitTitle 提前归组。UnitTitle 是模型输出，同标题 Fragment 仍可能属于不同知识点，必须保持可拆分直到 Resolver 完成语义判断。

## 7. Knowledge Catalog

KnowledgeCatalog 从 `catalog-v1.json` 构建轻量内存视图：

```go
type KnowledgeCatalog struct {
    Topics   []TopicCatalogEntry
    Projects []ProjectCatalogEntry
    Inbox    []InboxCatalogEntry
}
```

Index Builder 对新增或变化文件读取：

- H1：文档标题；
- Topic H2：动态 Category；
- Topic/Project Knowledge H3：Unit；
- H3 标题：Resolver 身份；
- 正文和 Project 固定 H2 状态不进入 Catalog，由 Loader 命中后读取。

Catalog Unit ID 由文件路径、Category 和 Unit 标题计算，只用于 Resolver 白名单校验，不写入 Markdown。`ContentRevision` 覆盖完整文件字节；`ResolverRevision` 只覆盖 Resolver 可见的路径、H1/H2/H3 身份。

## 8. Unit Resolver

Resolver 回答：

> 当前批次的 UnitFragment 最终属于哪个知识 Unit，应该更新哪个 H2 Category 和 H3 Unit？

处理顺序：

```text
UnitFragment[]
  -> 代码按 Destination + UnitTitle 唯一精确匹配已有 Topic/H3
     ├── 命中：直接产生 UnitGroup，不调用模型
     └── 未命中：保留为 Pending Fragment
  -> Pending Topic Fragment 一次批量结构化模型调用
  -> FragmentID / ExistingUnitID 白名单与完整覆盖校验
  -> UnitGroup[]
```

Resolver 同时负责：

- 绑定现有 Topic/H3；
- 合并当前批次明确同义的 Fragment；
- 为新 Topic Unit 选择已有或新 H2 Category；
- 保留 Catalog 中的规范 Topic、Category 和 Unit 标题；
- UnitTitle 相同但知识目标不同的 Fragment 保持分开；
- 代码强制禁止跨 Destination 合并。

模型只能返回输入中的 FragmentID 和候选 Unit ID，不能生成路径或定位信息。候选 ID 是本次请求内指针，不是持久身份。Inbox 使用精确 Destination + UnitTitle 的暂存目标。

### Project Resolver

Project Resolver 解析的是“真实项目身份”：

```text
Project Fragment[]
  -> Destination 与已有 Project H1 唯一精确匹配
     ├── 命中：代码直接绑定，不调用模型
     └── 未命中：保留为 Pending
  -> 全部 Pending 一次结构化模型调用
  -> FragmentID / ExistingProjectID 白名单与完整覆盖校验
  -> ProjectGroup[]
```

它可以把“AI 对话知识库”“个人 AI 对话知识助手”等近义名称归入同一真实项目。绑定已有项目时复用 Catalog 中的规范 H1 和文件路径；不隐式重命名旧项目。

## 9. Topic Unit Composer

Topic 的最小更新单元是 H3。

输入：

```text
旧 H3 正文（可空）
+ UnitGroup 的类型化条目
+ 条目 TurnRefs 对应的完整 ConversationExcerpts
```

输出：

```go
type TopicUnitDraft struct {
    BodyMarkdown        string
    UnresolvedQuestions []string
    UsedItemIDs         []string
}
```

约束：

- BodyMarkdown 是 H3 下正文，不包含 H1/H2/H3；
- 允许自然段、列表、表格、代码块和可选 H4；
- 更新时保留仍正确的重要旧知识；
- 明确纠正时允许修改旧内容；
- 多来源一致内容去重，互补内容合并；
- 未确认冲突必须保留；
- 不使用外部知识；
- UsedItemIDs 必须覆盖输入条目。

## 10. Project State

一个 Project 在一个批次内只综合和写入一次。

当前 Project 格式：

```markdown
# Project

## 项目概述

## 核心知识

### Unit

正文。

## 已确定方案

## 当前进度

## 下一步

## 待解决问题
```

规则：

- 六个 H2 固定、唯一且顺序固定；
- 只有“核心知识”使用 H3 Unit；
- Decision、Progress、Task 和 Question 在各自 H2 下使用当前规范的可见列表格式；
- Writer 不输出内部管理标记。

Project State Resolver 把已有 Project Markdown 解析出的当前快照作为 `existing` 基线，再与本批 `batch` Decision、Task、Progress、Question 建立语义 lineage。代码为每个候选附加 ItemID、Origin、Source、ConversationID、Turn.Index 和可用的 OccurredAt；`existing` 在时间上早于 `batch`，模型只选择每个 lineage 的当前 ItemID，代码校验完整覆盖、类型边界与可比较时间顺序。

Project Composer 随后只根据 ResolvedProjectState、Knowledge 条目和相关完整 Turns 生成 Overview 与 Knowledge。Decisions、Tasks、Progress、Questions 由代码直接附加，Composer 不能恢复 Resolver 已排除的旧方案或过期任务。

具体输出边界：Decisions 只保留 active；Tasks 只保留 todo / in_progress；completed / cancelled 不进入“下一步”；已解决 Question 可以没有当前项。Fragment Summary 不传给 Composer，避免旧状态经概括性文本绕过 Resolver。

本批未提及的旧状态默认保留；只有本批明确替换、撤销、完成、取消或解决时才关闭旧项。普通增量要求 Scope 在时间上向前推进；更早或重叠历史的 rebuild 模式暂未实现。

绑定已有 Project 时，ProjectGroup 携带 Catalog ID、规范 H1、文件路径和完整结构化 ProjectState。Writer 直接使用该文件路径，不再按标题二次查找目标文件。

ProjectState 包含：

```go
type ProjectState struct {
    Overview  string
    Knowledge []ProjectKnowledge
    Decisions []Decision
    Tasks     []Task
    Progress  []ProjectProgress
    Questions []string
}
```

## 11. Inbox

Inbox 用于上下文不足或 Destination 无法可靠确定的 Unit。

- 不调用正文 Composer；
- 按 Knowledge、Decision、Task、Progress、Question 确定性渲染；
- 每个 Unit 使用 H3；
- 后续批次可以重新归类。

## 12. Markdown Parser

Catalog 与 Writer 必须共享同一个 source-preserving Parser。

核心结构：

```go
type Span struct {
    Start int
    End   int
}

type HeadingNode struct {
    Level      int
    Title      string
    HeaderSpan Span
    BodySpan   Span
}
```

要求：

- 使用 byte offset，不使用模型或模糊标题定位；
- 忽略 fenced code block 中的伪标题；
- 正确处理 CRLF、EOF 和可选 H4；
- H3 Body 到下一个 H3/H2/H1 或 EOF；
- H2 Body 到下一个 H2/H1 或 EOF；
- Topic 的规范化 H2/H3 不得重复；
- Project 固定 H2 必须完整、唯一、顺序正确；
- Topic 更新通过 source span 拼接，不能整篇 AST 重渲染。

## 13. ChangeSet 与 Writer

模型只生成语义 Draft，代码生成 MarkdownChangeSet。

```go
type MarkdownChangeSet struct {
    FilePath         string
    BaseRevision     string
    CheckBaseRevision bool
    Changes          []MarkdownChange
}
```

Pipeline 为每个 ChangeSet 附加 Loader/Index 看到的 `BaseRevision`。Writer 在生成临时文件前和原子替换前校验当前内容 hash，变化时拒绝覆盖。

同文件合并规则：

- Topic 可以更新多个不同 H3；
- 同一个 Topic H3 出现两个 Change 时拒绝；
- 一个 Project 文件必须恰好有一个完整 ProjectState Change；
- 新 Unit 的规范化标题不得与现有或同批新 Unit 重复；
- 不使用 last-write-wins 掩盖上游归并错误。

写入流程：

```text
所有 Draft 完成
  -> 按 FilePath 合并 ChangeSet
  -> 校验冲突
  -> 在内存应用变化
  -> 重新解析所有候选文件
  -> 校验结构、目标正文和未涉及区域
  -> 写同目录临时文件
  -> fsync
  -> atomic rename
  -> 增量刷新受影响的 Catalog Entry
  -> 重建 index.md
```

V1 只保证单文件原子性。多文件批次会在任何 rename 前完成全部候选文件验证，但不宣称拥有数据库式跨文件事务。

当前 Writer 已实现同文件合并、候选内容校验、临时文件、原子替换和 BaseRevision 校验。

2026-08-10 真实 E2E 已证明 Project Resolver 能把 14 个 Fragment 归一到 1 个 ProjectGroup 并成功落盘。但状态语义仍有两个待收紧边界：已经存在授权 Decision 时，对应授权 Question 仍被保留；瞬时状态如果被 Structurer 分类为 Knowledge，仍可能绕过 State Resolver 出现在 Overview 或核心知识。

## 14. 模型与普通代码边界

需要模型的阶段：

```text
Small Router
Conversation Structurer
Unit Resolver（仅未精确解决项）
Project Resolver（仅未精确解决项）
Project State Resolver
Topic Unit Composer
Project Composer
Assistant LLM
```

普通代码负责：

```text
Reader
Turn / Window / BatchCorpus
Schema 和白名单校验
FragmentID 去重
Catalog metadata freshness check
命中正文强 revision 校验与按需加载
精确 Unit 匹配
精确 Project H1 匹配
状态 ItemID、类型和时间顺序校验
Markdown Parser
ChangeSet 合并
revision 校验
临时文件、fsync、原子替换
Index 重建
```

## 15. 并发与错误语义

- Window 级 Structurer 可以并发；
- 所有 Fragment 必须先汇总，再统一去重、归组和解析；
- 同一 Topic H3 只生成一个最终 Draft；
- 同一 Project 每批只运行一次 State Resolver 和 Composer；
- Writer 按文件合并后写入；
- 正文变化但 ResolverRevision 不变时使用最新正文继续成文；
- ResolverRevision 变化时只重跑受影响的 Resolver；
- Loader 后文件再次变化时 Writer 按 BaseRevision 拒绝覆盖；
- 模型输出非法时最多修复一次；
- 语料超过上下文预算时返回结构化 overflow，不静默截断；
- 候选 Markdown 验证失败时正式文件保持不变。

## 16. 非目标

- 不保存聊天正文副本；
- 不保存跨批 TurnRefs；
- 不做最终 Markdown 的原对话引用展示；
- 不做外部事实验证；
- 不做聊天级 RAG；
- 不引入向量数据库；
- 不做事实数据库；
- 不做严格 exactly-once；
- 不实现历史 Markdown 格式迁移；
- 不实现多文件数据库事务；
- 不自动回找任意历史会话。

## 17. 当前实现位置

```text
docs/knowledge-base-v1.md
docs/pipeline-improvement-plan-v1.md

internal/conversation/corpus.go
internal/knowledge/pipeline/conversation_structurer*.go
internal/knowledge/pipeline/unit_fragment.go
internal/knowledge/pipeline/unit_fragment_deduper.go
internal/knowledge/pipeline/catalog.go
internal/knowledge/pipeline/catalog_index.go
internal/knowledge/pipeline/catalog_loader.go
internal/knowledge/pipeline/unit_resolver.go
internal/knowledge/pipeline/project_resolver.go
internal/knowledge/pipeline/project_state_resolver.go
internal/knowledge/pipeline/topic_unit_composer.go
internal/knowledge/pipeline/project_state_synthesizer.go
internal/knowledge/pipeline/markdown_writer.go
internal/knowledge/pipeline/pipeline.go
```

当前阶段版本：

```text
ConversationStructurerVersion = conversation-structurer-v2
UnitResolverVersion = unit-resolver-v2
ProjectResolverVersion = project-resolver-v1
TopicUnitComposerVersion = topic-unit-composer-v2
ProjectStateResolverVersion = project-state-resolver-v2
ProjectStateSynthesizerVersion = project-state-synthesizer-v4
MarkdownWriterVersion = markdown-writer-v2
```

代码类型仍名为 `ProjectStateSynthesizer`，但 V4 的模型职责是 Project Composer，只生成 Overview 与 Knowledge。

## 18. 当前验收标准

- Structurer 的每条内容引用当前 Window 的有效 TurnID；
- 精确 Unit 匹配不调用 Resolver 模型；
- Resolver 覆盖每个 Pending Fragment 恰好一次；
- 同标题 Fragment 在 Resolver 前保持可拆分；
- 跨 Destination 合并被确定性校验拒绝；
- 精确 Project H1 匹配不调用 Project Resolver 模型；
- 近义 Project 名称能归入同一个真实项目；
- Project State Resolver 覆盖每个状态 ItemID 恰好一次；
- 可比较时间顺序中不能选择更旧状态作为当前项；
- Project Composer 不能恢复已排除的旧状态；
- 明确 Decision 必须能够关闭语义对应的 Question；
- 瞬时授权、待办和运行状态不得作为长期 Knowledge 绕过 State Resolver；
- 多来源同一 Unit 只生成一个 H3 Draft；
- Topic 更新不产生重复 H3；
- 更新目标 H3 时其他区域保持不变；
- Project 固定 H2 缺失、重复或错序时拒绝；
- 同文件重复目标 Change 被拒绝；
- base revision 变化时拒绝覆盖；
- 临时文件解析失败时正式文件不变；
- 重跑相同会话范围时结构不重复、旧知识不无故丢失。
