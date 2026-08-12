# Markdown 知识库规范 V1

## 1. 目标

知识库把 ChatGPT、Codex、Claude 等 AI 对话转化成两类长期资产：

- Topic：可跨项目复用的知识正文；
- Project：项目当前采用的方案、完成程度、任务和未决问题。

Markdown 是唯一知识本体。系统不维护第二份权威知识状态、会话快照或跨批 TurnRefs。

## 2. 目录

```text
knowledge/
├── index.md
├── topics/
│   └── <topic>.md
├── projects/
│   └── <project>.md
└── inbox/
    └── <inbox>.md
```

文件名由代码规范化。`index.md` 从 Markdown Catalog 确定性重建，不是第二份知识数据库。

## 3. Topic

Topic 的层级是：

```markdown
# Topic

## Category

### Unit

这里开始就是该知识点的正文。

可以使用自然段、列表、表格和代码块。

#### 可选的正文小标题

H4 只在正文较长、确实需要分段时使用。
```

- H1 是知识领域，例如 `MySQL`；
- H2 是分类，例如 `索引`、`事务`；
- H3 是具体知识点，也是最小独立更新单元；
- H3 以下是正文，不使用固定的 background、scenarios、process、decision、comparison、takeaway 模板；
- H4 是可选的自然正文结构，不是封闭枚举。

更新已有知识点时，Composer 使用“旧 H3 正文 + 当前批条目 + 条目关联的完整 Turns”重新综合，只替换目标 H3 的正文块，不重写整个 Topic 文件。

## 4. Project

Project 表达当前状态，使用固定 H2 模板，并在一个批次内只综合和写入一次：

```markdown
# 项目名称

## 项目概述

当前目标、采用方案和完成程度。

## 核心知识

### Unit

项目内需要长期保留的知识正文。

## 已确定方案

- [active] 已采用方案

## 当前进度

- 已经实际完成的结果

## 下一步

- [todo] 真实待办

## 待解决问题

- 尚未确定的问题
```

Decision 和 Task 使用封闭状态：

- Decision：`active`、`superseded`、`rejected`、`revoked`；
- Task：`todo`、`in_progress`、`completed`、`cancelled`。

AI 单方面建议不能自动成为 Decision；用户询问“怎么做”不能自动成为 Task；计划不能写成 Progress。

### 4.1 Project 身份归一

`Destination.Name` 是 Structurer 在局部 Window 中提出的项目名称，不直接等于最终项目身份。同一真实项目可能被写成“AI 对话知识库”“个人 AI 对话知识助手”等近义名称。

处理规则：

1. Destination 与 Catalog 中某个 Project H1 规范化后唯一精确匹配时，由代码直接绑定；
2. 其余 Project Fragment 一次性交给 Project Resolver；
3. Resolver 可以合并近义名称、绑定已有 Project，或在不确定时保持分开；
4. 每个 Pending FragmentID 必须恰好被解析一次，ExistingProjectID 必须来自 Catalog；
5. 绑定已有 Project 后，规范 H1、Catalog Project ID 和文件路径作为一个整体继续传给 Writer，不按标题二次猜测目标文件。

Project Catalog ID 只在当前扫描和模型输出白名单校验中使用，不写入 Markdown，也不是跨批业务主键。

### 4.2 Project 当前状态归并

Project Resolver 解决“这是哪个项目”；Project State Resolver 解决“这个项目现在怎样”。

State Resolver 处理当前批次中的 Decision、Task、Progress、Question。每个候选由代码附加：

```text
ItemID
Source
ConversationID
LatestTurnIndex
LatestAt
```

- 同一 Conversation 使用 `Turn.Index` 判断先后；
- 不同 Conversation 只有在双方时间可靠时才比较 `OccurredAt`；
- 时间缺失时不强行推断跨 Conversation 覆盖关系；
- 模型按 kind 建立 lineage，并从每个 lineage 选择当前 ItemID；
- 代码校验每个 ItemID 恰好分组一次、当前项属于该 lineage，并拒绝可比较顺序中的旧项覆盖新项。

最终状态边界：

- Decisions 只保留当前 `active` 项；
- Tasks 只保留当前 `todo` / `in_progress` 项，`completed` / `cancelled` 不进入“下一步”；
- Progress 保留去重后的实际完成结果；
- Question 已被后续明确结论解决时不再进入“待解决问题”。

### 4.3 Project Composer 权限

Project Composer 只负责生成 `Overview` 和 `Knowledge` 正文。它的输入只包含：

- State Resolver 已确定的 `ResolvedProjectState`；
- 本批 Knowledge 条目及其完整 Turns；
- 已有 Project 的结构化“核心知识”H3（若存在）。

Fragment 的概括性 `Summary` 不传给 Project Composer，避免早期方案或旧任务通过摘要重新进入 Overview。Decisions、Tasks、Progress、Questions 由代码从 `ResolvedProjectState` 直接附加，模型无权恢复已排除的旧状态。

ItemID 是批内状态 lineage 和完整覆盖接口。状态时间位置从条目的 TurnRefs 派生，不增加 EventTurnID，也不持久化 ItemID。

当前版本不解析已有 Project Markdown 的状态 H2 作为跨批输入。再次整理重叠历史范围时，重新读取该范围的会话；已有 Project H1、文件路径和“核心知识”H3 仍可复用。

## 5. Inbox

Inbox 只暂存当前上下文不足、无法可靠归类的 Unit。每个 Unit 使用一个 H3，正文由代码按知识、决定、任务、进度、问题确定性渲染，不调用正文 Composer。

Inbox 不是永久分类。后续重新处理相关对话时，可以把内容解析到 Topic 或 Project。

## 6. Catalog 与身份

每次运行开始时扫描 `topics/`、`projects/`、`inbox/` 中的 Markdown：

- H1 确定文档标题；
- H2 确定 Category 或 Project 状态区；
- H3 确定 Unit；
- H3 正文保留为后续增量综合的历史知识。

Catalog 只存在于当前进程内。内部 Unit ID 由文件路径、Category 和 Unit 标题稳定计算；Project ID 由文件路径和 Project H1 稳定计算。两者都只用于本批 Resolver 白名单校验，不写入 Markdown。

最终 Markdown 不写消息索引、TurnRefs、ItemID 或 HTML 管理标记。用户关注的是知识正文和项目状态本身。

## 7. 写入规则

模型只产生语义 Draft，代码产生和执行 ChangeSet：

1. 所有模型调用先完成；
2. 同一文件的多个变更先在内存合并；
3. Topic 只定位并替换目标 H3 正文；
4. Project 一次渲染完整固定状态；已有项目直接使用 Project Resolver 选定的文件路径；
5. 内容写入同目录临时文件；
6. 重新解析并校验 H1/H2/H3、重复 Unit 和目标正文；
7. 校验成功后原子替换正式文件；
8. 重新扫描 Catalog 并生成 `index.md`。

失败时不把未通过校验的内容写入正式 Markdown。重复处理允许产生措辞调整，但不得追加重复 H3，不得改动未涉及的 Topic 区域。

当前 Writer 已实现候选内容校验、同文件临时写入和原子替换，但 `MarkdownChangeSet` 尚未包含 BaseRevision；扫描后到写入前的并发修改检测仍是后续收紧项。V1 不宣称提供多文件数据库事务。

## 8. 会话引用边界

每条 Structurer 内容绑定理解它所需的完整 TurnRefs。完整 Turn 可以覆盖原始问题、关键解释、追问、纠正、确认、最终方案、例子和状态变化。

TurnRefs 和完整 Turn 只保存在当前批次的 `BatchCorpus` 内存中。普通增量更新依靠旧 Markdown 正文承接历史知识；用户要求重新整理历史时，重新读取指定范围的原始会话，不自动持久化或检索跨批聊天引用。

同一 Conversation 的相关 Turns 按 `Turn.Index` 排序。不同 Conversation 始终保持独立 Bundle；时间可靠时按所选相关 Turns 中最晚的用户消息 `OccurredAt` 从旧到新排列，时间缺失时保持稳定顺序但不据此宣称覆盖关系。

## 9. 当前实现版本

```text
ConversationStructurerVersion = conversation-structurer-v2
UnitResolverVersion = unit-resolver-v2
ProjectResolverVersion = project-resolver-v1
TopicUnitComposerVersion = topic-unit-composer-v2
ProjectStateResolverVersion = project-state-resolver-v1
ProjectStateSynthesizerVersion = project-state-synthesizer-v3
MarkdownWriterVersion = markdown-writer-v1
```

代码类型仍叫 `ProjectStateSynthesizer`，但 V3 的职责已经收窄为 Project Composer：模型只产出 Overview 和 Knowledge，当前状态由 Resolver 与代码控制。
