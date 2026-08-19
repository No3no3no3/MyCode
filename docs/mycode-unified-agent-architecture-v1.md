# MyCode 统一 Agent 与知识库融合架构 V1

## 1. 文档目标

本文记录 MyCode Agent、Conversation、Knowledge Pipeline 与 Knowledge Store 的当前融合方向，作为后续逐项设计和实现的基础。

当前阶段坚持简单、可落地，不提前引入复杂事件系统、任务恢复或多套长期状态。

## 2. 核心定位

```text
MyCode Agent       = 唯一交互入口
Conversation       = Agent 可读取的 AI 对话素材来源
Knowledge Pipeline = 把对话素材编译成知识变更的能力
Knowledge Store    = Agent 与 Pipeline 共享的长期知识状态
```

这四部分不是互斥 Workflow。一个请求可以同时读取外部 AI 对话、更新知识库、读取项目状态、继续讨论和使用代码工具。

因此，不再把系统设计为：

```text
Router
├── MyCode Agent
└── Conversation Processing
```

所有自然语言请求统一进入 MyCode Agent，由 Agent 根据请求组合 Conversation、Knowledge 和代码工具。

## 3. 总体架构

```text
User
  ↓
MyCode Agent
  ├── Conversation Service
  │     ├── Codex Reader
  │     └── Claude Reader
  ├── Knowledge Store
  │     ├── Search
  │     ├── ReadProject
  │     ├── ReadUnit
  │     └── Apply
  ├── Knowledge Assimilation
  │     ├── Conversation -> Knowledge Proposal
  │     └── Commit -> Knowledge Store.Apply
  └── Code / File / MCP Tools
```

`Knowledge Query` 不作为独立的领域组件。Agent 使用的 `search_knowledge`、`read_project`、`read_unit` 等工具，只是 Knowledge Store 查询方法的工具层适配，不维护另一套查询状态或读取逻辑。

当前不实现 MyCode Session Adapter。知识沉淀的主要对话来源仍然是 Codex 和 Claude。

## 4. MyCode Agent

MyCode Agent 是系统唯一交互入口，负责：

- 与用户聊天并理解目标；
- 基于知识库和项目状态回答问题；
- 选择并组合 Conversation、Knowledge、Code、File 和 MCP 能力；
- 发起知识整理和写入；
- 在知识更新后继续读取最新状态并回答用户。

Agent 不负责：

- 自己解析和维护 Markdown 层级；
- 直接随意修改 `knowledge/` 下的文件；
- 自己维护 Catalog；
- 在 Agent 和 Conversation Processing 之间做互斥路由。

## 5. Conversation Service

Conversation Service 负责读取外部 AI 对话并统一为 `UnifiedConversation`。

当前来源：

```text
Codex Reader
Claude Reader
```

统一输出继续使用现有契约：

```go
type UnifiedConversation struct {
    ID       string
    Source   ConversationSource
    Title    string
    Messages []ConversationMessage
}
```

Conversation Service 只负责发现、读取、过滤和格式归一化，不负责知识提取或 Markdown 写入。

它的基础读取方法只接受一条会话标识和时间窗口：

```go
Read(ctx context.Context, key ConversationKey, window TimeWindow) (UnifiedConversation, error)
```

`ConversationSelection` 是 Agent/Application 层的选择结果。Summary Service 与 Knowledge Assimilation 通过 `LoadSelection` 将它展开成多次基础 `Read`；Conversation Service 不理解 Summary、Knowledge Proposal 或 Agent Selection。

当前明确不做：

- MyCode Session Adapter；
- MyCode 会话自动进入 Knowledge Pipeline；
- ChatGPT Reader，留到后续单独设计；
- 对话处理的复杂任务恢复和断点续跑。

## 6. Knowledge Assimilation

Knowledge Assimilation 是现有 Knowledge Pipeline 在整体架构中的职责名称。它负责把 `UnifiedConversation[]` 编译成结构化知识变更。

```text
UnifiedConversation[]
  -> Turn / Window / BatchCorpus
  -> Conversation Structurer
  -> UnitFragment[]
  -> Deduper
  -> Unit / Project Resolver
  -> Project State Resolver
  -> Topic / Project Composer
  -> Knowledge Proposal
```

V1 将当前 Pipeline 的生成、修改和写入拆成三个简单阶段：

```go
type KnowledgeAssimilation interface {
    Plan(
        ctx context.Context,
        conversations []UnifiedConversation,
    ) (KnowledgeProposal, error)

    Revise(
        ctx context.Context,
        proposal KnowledgeProposal,
        instruction string,
    ) (KnowledgeProposal, error)

    Commit(
        ctx context.Context,
        proposal KnowledgeProposal,
    ) (CommitResult, error)
}
```

### Plan

`Plan` 完成语义处理并生成知识变更提案，不修改正式 Markdown。

### Revise

`Revise` 根据用户对当前提案的明确反馈生成新提案。V1 只修改 Proposal 已有的正文或项目状态文本，不允许改变文件路径、Change Kind 或 BaseRevision。

### Commit

`Commit` 通过 Knowledge Store 校验并写入变更，然后刷新 Catalog 和 `index.md`。

当前运行的 MyCode Session 使用一个内存 `ProposalWorkspace` 保存待提交提案：

```text
Plan    -> 保存 Pending Proposal -> 展示
Revise  -> 读取 Pending Proposal -> 替换为新 Proposal
Commit  -> 读取 Pending Proposal -> Store.Apply -> 清除
```

`ProposalWorkspace` 不进入 Session Message 持久化，MyCode 重启后需要重新 Plan。当前不引入复杂审批、后台任务或中断恢复系统。

## 7. Knowledge Store

Knowledge Store 是 Agent 和 Knowledge Assimilation 共享的知识访问边界。

当前知识库继续保存在项目根目录：

```text
<WorkspaceRoot>/knowledge
```

Knowledge Store 负责：

- 搜索知识；
- 读取 Topic、Unit 和 Project 状态；
- 应用结构化 `MarkdownChangeSet`；
- 校验 Markdown 结构；
- 检查 `BaseRevision`；
- 写入后刷新 Catalog 和 `index.md`。

建议的最小接口：

```go
type KnowledgeStore interface {
    Search(
        ctx context.Context,
        query string,
    ) ([]KnowledgeHit, error)

    ReadProject(
        ctx context.Context,
        ref ProjectRef,
    ) (ProjectState, error)

    ReadUnit(
        ctx context.Context,
        ref UnitRef,
    ) (KnowledgeUnit, error)

    Apply(
        ctx context.Context,
        changes []MarkdownChangeSet,
    ) error
}
```

V1 的精确读取引用只保存定位所需字段，不暴露 Catalog 派生 ID：

```go
type ProjectRef struct {
    FilePath string
}

type UnitRef struct {
    FilePath string
    H2       string
    H3       string
}
```

`KnowledgeHit` 使用互斥的 `Project *ProjectRef` 和 `Unit *UnitRef` 表示下一步读取方式。Project 的 H2 状态命中返回 `ProjectRef`；Topic 或 Project 的 H3 知识单元命中返回 `UnitRef`。调用方不需要根据标题层级自行推断目标类型。

Agent 不应使用通用文件编辑工具直接修改 `knowledge/`，知识写入应统一经过 Knowledge Store，以保留现有结构校验、版本冲突检查和 Catalog 更新能力。

Agent 可以直接调用 `Search`、`ReadProject` 和 `ReadUnit` 完成知识问答。知识沉淀由 Knowledge Assimilation 生成 `MarkdownChangeSet`，再通过 `KnowledgeStore.Apply` 正式写入；`Apply` 不承担对话理解和知识提炼职责。

当前只读方法通过现有 `tools.Definition` 适配给 MyCode Agent：

```text
search_knowledge -> KnowledgeStore.Search
read_project     -> KnowledgeStore.ReadProject
read_unit        -> KnowledgeStore.ReadUnit
```

工具层只负责校验输入、调用 Store 和序列化结果，不维护独立的知识查询逻辑。

### 7.1 Search V1：Markdown + SQLite FTS5

Search V1 使用项目内 Markdown 作为唯一权威知识，使用 SQLite FTS5 作为可删除、可重建的派生搜索索引：

```text
Markdown
  -> 保存完整、可读、可编辑的知识正文

SQLite FTS5
  -> 保存 title + heading + content 形成的全文倒排索引
  -> 不作为知识正文读取来源
```

FTS5 使用 contentless 模式。正文仍然参与分词和检索，但 SQLite 不保存一份可供业务读取的 Markdown 原文。普通关系表只保存命中结果回到 Markdown 所需的定位信息：

```text
knowledge_search_ref
  - rowid
  - kind: project | topic
  - file_path
  - document_title
  - h2
  - h3
  - content_revision

knowledge_fts
  - title
  - heading
  - content
```

两张表使用同一个 `rowid` 对应。`rowid` 是 SQLite 内部索引身份，不进入 Markdown，也不成为外部稳定 Unit ID。V1 使用 `file_path + h2 + h3` 定位知识段落。

#### 搜索流程

```text
Search(query)
  -> 对查询执行与索引一致的中英文词项处理
  -> FTS5 同时检索 title、heading 和 content
  -> 使用 BM25 排序，title 权重大于 heading，heading 大于 content
  -> 取得排名靠前记录的 Markdown 定位信息
  -> 从 Markdown 读取对应段落并生成 Snippet
  -> 返回 KnowledgeHit[]
```

标题和 Heading 不包含查询词时，只要正文包含相关内容，仍然可以命中。Search 返回候选位置、简短原文片段和相关性分数；`ReadUnit`、`ReadProject` 继续负责读取完整、可信的 Markdown 内容。

V1 不让模型参与基础搜索和排序。英文进行小写化和单词切分；中文由应用层产生可检索词项，确保“死锁”等短词能够进入索引。向量召回和模型 rerank 只在 FTS5 搜索质量出现明确不足后再考虑。

#### 索引更新

每次 Markdown 写入成功后，按发生变化的文件刷新索引：

```text
KnowledgeStore.Apply
  -> 写入并校验 Markdown
  -> 计算新的 content_revision
  -> 在一个 SQLite 事务中删除该文件的旧记录
  -> 重新解析该文件的全部可搜索段落
  -> 写入新的 ref 和 FTS5 记录
```

V1 采用“修改一个 Markdown 文件，就重建这个文件的全部索引”，不实现 H3 Unit 级增量更新。用户直接编辑 Markdown 时，在打开搜索索引或执行搜索前比较文件元数据与 `content_revision`，只重建新增、修改或删除的文件。

Markdown 写入成功但索引刷新失败时，知识本身没有丢失。SQLite 始终被视为派生状态，可以在下次打开或搜索时根据 Markdown 修复或全量重建。

## 8. Workspace 与 Knowledge Root

当前不设计全局个人知识库，继续使用项目内知识库。

MyCode 应从当前 CWD 向上确定 Workspace Root，再定位：

```text
KnowledgeRoot = <WorkspaceRoot>/knowledge
```

这样即使用户从项目子目录启动 MyCode，也仍然使用项目根目录下的同一份知识库。

CWD 的职责是确定 Workspace 和 Knowledge Root。具体读取哪个 Project，可以先根据用户请求和 Knowledge Catalog 匹配；Workspace 与 Project 的长期绑定留到后续单独设计。

## 9. 典型执行流程

### 9.1 普通知识库问答

用户：

```text
MyCode 现在做到哪里了？
```

执行链路：

```text
CWD -> WorkspaceRoot -> knowledge/
  -> Knowledge Store.Search 搜索 MyCode Project
  -> Knowledge Store.ReadProject 读取项目状态
  -> Agent 基于状态回答
  -> 保存现有 MyCode Session
```

普通聊天不自动写入知识库。

### 9.2 整理外部 AI 对话并继续讨论

用户：

```text
整理今天 Codex 关于 MyCode 的对话，更新项目状态，然后告诉我下一步。
```

执行链路：

```text
Agent
  -> list_ai_conversations
  -> 选择 ConversationKey[]
  -> plan_knowledge_proposal
  -> Application.LoadSelection
  -> Conversation Service.Read(key, window)
  -> Knowledge Assimilation.Plan
  -> Knowledge Assimilation.Commit
  -> Knowledge Store.Apply
  -> Knowledge Store.ReadProject
  -> Agent 基于最新项目状态回答
```

这是同一次 Agent 请求中的能力组合，请求始终由 MyCode Agent 处理。

### 9.3 查看原文与普通总结

```text
查看原文
  -> list_ai_conversations
  -> read_ai_conversation
  -> 每页最多 100 条消息

普通总结
  -> list_ai_conversations
  -> summarize_ai_conversations
  -> 工具内部读取并压缩
  -> 只返回 summary、key_points、sources
  -> 不生成 Proposal，不修改知识库
```

“总结一下”默认走普通总结；它只做信息压缩，不提取 Decision、Task、Progress、OpenQuestion。“整理进知识库”才走包含状态判断和知识结构化的 Plan；只有用户明确要求更新时才 Commit。

### 9.4 预览、修改后提交

```text
用户要求先预览
  -> Knowledge Assimilation.Plan
  -> ProposalWorkspace 保存 Proposal V1
  -> Agent 展示

用户下一轮提出修改并要求更新
  -> ProposalWorkspace 读取 Proposal V1
  -> Knowledge Assimilation.Revise
  -> ProposalWorkspace 保存 Proposal V2
  -> Knowledge Assimilation.Commit
  -> Knowledge Store.Apply
  -> ProposalWorkspace 清除
```

## 10. MyCode Session 当前边界

当前继续使用现有 Session 消息数组，不引入 `InteractionEvent`、`SchemaVersion` 或额外的 `MessageKind`。

现有 `Role` 已经可以区分：

```text
RoleUser
RoleAssistant
RoleAssistantProgress
RoleAssistantToolCall
RoleToolResult
```

Session 上下文恢复已经具备初步能力，暂不为 UI 完整重放、MyCode 会话知识沉淀、复杂审计或中断任务恢复扩展持久化模型。

是否为 `Message` 增加稳定 ID 和时间字段，等后续出现明确消费者时再单独决定，不在本阶段提前设计。

## 11. 当前非目标

当前阶段不实现：

- MyCode Session Adapter；
- MyCode 会话自动沉淀；
- 完整事件存储；
- UI 全过程重放；
- 后台任务断点恢复；
- 复杂审计和重试系统；
- 全局个人知识库；
- 向量数据库和 reranker；
- 大量新的顶层 Workflow Kind。

## 12. 建议实施顺序

1. 从现有 Pipeline 中抽出共享 Knowledge Store。
2. 实现 Knowledge Store 的 Search、ReadProject 和 ReadUnit。
3. 把 Knowledge Store 的查询方法包装成 Agent 工具并注册给 MyCode Agent。
4. 将现有 Pipeline 拆分为 Plan、Revise 和 Commit，并加入内存 ProposalWorkspace。
5. 将 Codex、Claude Reader 与 Knowledge Assimilation 工具正式接入 Agent。（已完成代码接线）
6. 验证真实环境中的“读取外部对话 -> 普通总结或预览/修改 Proposal -> 更新知识库 -> 继续回答”完整链路。
7. Conversation Reader 工具稳定后，删除仅用于兼容的 `routerModel` 配置字段。

后续每一项的接口、状态和迁移方式单独讨论，不在本文提前展开。
