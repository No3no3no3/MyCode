# 知识沉淀管线改进规划 V1

> 状态：实施中（核心链路已有初版，工程边界继续收紧）
> 范围：从已读取的 AI 会话到最终 Markdown 知识库落盘
> 版本边界：只描述当前管线和当前 Markdown 格式，不提供已删除实现的兼容或迁移路径
> 当前基础：Reader、Turn/Window、Structurer V2、BatchCorpus、Fragment Deduper、Unit/Project/Project State Resolver、Composer、Catalog、Writer 与批次 Pipeline 已有初版

## 1. 产品目标与当前差距

### 1.1 产品目标

本项目用于把用户与 ChatGPT、Codex、Claude 等 AI 的对话，转化为可以长期利用的：

- 通用知识正文；
- 项目当前状态；
- 已采用与已废弃的方案；
- 决定及其原因；
- 任务、进度和待解决问题。

产品不是聊天归档、事实数据库或聊天级 RAG。原始会话是当前批次的源材料，Markdown 知识库是长期产品。

目标不是按会话生成摘要，而是把分散在多个 Window、多个会话和多个 AI 来源中的同一知识点，整理为当前最完整、最清楚的一份知识正文或项目状态。

### 1.2 当前链路

    AI Conversation
      ↓ Conversation Reader
    UnifiedConversation[]
      ↓ 完整 User → Assistant Turn
    ConversationTurn[]
      ↓ 6-Turn Window Builder（重叠 1 Turn）
    ConversationWindow[]
      ↓ Conversation Structurer（逐 Window）
    UnitFragment[]
      ↓ FragmentID 批内精确去重
    Valid UnitFragment[]
      ↓ 按 Destination.Type 分流
      ├── topic → KnowledgeCatalog + Unit Resolver → UnitGroup[] → Topic Unit Composer
      ├── project → Project Resolver → ProjectGroup[] → Project State Resolver → Project Composer
      └── inbox → Inbox Deterministic Builder
      ↓
    MarkdownChangeSet[]
      ↓ Markdown Writer
    knowledge/{topics,projects,inbox}/*.md + index.md

批次返回结构保留两类解析结果，便于诊断 Topic Unit 和真实 Project 的归组：

    type KnowledgePipelineResult struct {
        Fragments     []UnitFragment
        Groups        []UnitGroup
        ProjectGroups []ProjectGroup
        ChangeSets    []MarkdownChangeSet
        Catalog       KnowledgeCatalog
    }

### 1.3 当前待收紧的工程边界

| 编号 | 问题 | 本质 |
| --- | --- | --- |
| P1 | Catalog 的标题扫描使用行号切片，Writer 也维护定位逻辑 | 需要共享无损、fence-aware、基于 byte span 的 Parser |
| P3 | 多文件只能逐文件原子替换 | V1 明确只保证单文件原子性，并在提交前完成全部候选文件验证 |
| P4 | 同批已有明确 Decision 时，对应 Question 仍可能被保留 | State Resolver 需要加强跨 kind 的“问题已被决定解决”判断与一致性校验 |
| P5 | 瞬时项目状态可能被 Structurer 归入 Knowledge | 仅过滤状态数组不够，需要防止状态性 Knowledge 绕过 Resolver 污染 Overview/核心知识 |

## 2. 第一性原则

### 2.1 Markdown 是唯一知识本体

长期权威状态只有：

    knowledge/topics/*.md
    knowledge/projects/*.md
    knowledge/inbox/*.md

KnowledgeCatalog、`index.md` 和未来 MOC 均可从 Markdown 重建，不成为第二份知识数据库。

`knowledge/.mycode/catalog-v1.json` 是派生缓存，不是权威状态。正常运行先用 `size + mtime` 检查 freshness，只重新解析新增、修改或删除的文件；缓存缺失、损坏或版本不兼容时从 Markdown 全量重建。Resolver 只读取轻量 H1/H2/H3 身份，正文和 ProjectState 在目标命中后由 Loader 按需读取。

### 2.2 每条结构化内容绑定完整 TurnRefs

Structurer 不输出短 quote 引用，而是让每条结构化内容直接绑定完整 TurnRefs。

每条 Knowledge、Decision、Task、Progress、Question 直接绑定理解它所需的完整 TurnRefs：

    结构化内容
      +
    理解该内容所需的完整 User → Assistant Turns

TurnRefs 不是最终引用，也不渲染到 Markdown。它们只在当前批次中用于：

- 保留提问、解释、追问、澄清、纠正、例子和确认；
- 给 Topic Composer 提供正文语料；
- 给 Project State Resolver 与 Project Composer 提供完整状态上下文；
- 约束模型只能使用当前批次实际读取到的对话。

### 2.3 Conversation 是上下文边界，Unit 是知识边界

同一 Unit 可以由多个 ChatGPT、Codex、Claude 会话共同贡献。

不同 Conversation 的 Turn 不拼成一场虚假的连续对话；成文时按来源和 ConversationID 分组提供，但共同服务于同一个 Unit。

### 2.4 模型负责语义，代码负责边界

模型负责：

- 从 Window 中提取长期有价值的内容；
- 为每条内容选择所需 Turn；
- 判断 Fragment 是否属于同一 Unit；
- 判断近义 Project 名称是否属于同一真实项目；
- 按语义和时间位置归并 Project 状态条目的新旧关系；
- 把 Topic 内容组织成正文；
- 根据已解析的 Project 当前状态组织概述和知识正文。

代码负责：

- 读取会话和构建稳定身份；
- Window 与 Token 边界；
- Schema、枚举和 TurnRef 白名单校验；
- 批内去重；
- 已有 Unit 与 Project H1 的唯一精确绑定；
- Project 状态解析结果的 ItemID、类型和时间顺序校验；
- 轻量 Catalog freshness check、命中正文加载与派生缓存修复；
- H3 定位、ChangeSet、原子写入和写后验证；
- Index 重建。

### 2.5 Topic 与 Project 使用不同更新语义

- Topic 的产品是知识正文：按 Unit 更新一个 H3 正文块；
- Project 的产品是当前状态：按项目一次更新 Overview、Knowledge、Decisions、Tasks、Progress、Questions；
- Inbox 是暂存清单：不做叙事化综合。

### 2.6 不做长期处理记账

V1 不保存 Fragment Ledger：

- 批内按稳定 FragmentID 做精确重复过滤；
- ConversationScope 通常使用不重叠时间窗降低跨批重复概率；
- 重跑历史范围时允许再次提取和成文；
- Writer 保证同一目标不会追加重复 H3。

这不是整条模型管线的字节级幂等。V1 接受重复运行可能产生措辞调整，要求的是结构不重复、语义基本等价、旧知识不无故丢失。

### 2.7 不保存聊天快照和跨批 TurnRefs

TurnRefs 和 BatchCorpus 只在当前批次内有效。

普通增量更新使用：

    旧 Markdown 正文 + 当前批次新对话

用户要求重新整理历史时，重新读取用户指定时间范围内的历史会话，并将其作为一个新批次处理。

V1 不自动检索数月前的聊天，不保存 Message Snapshot Store，也不保存 Unit 到历史 Turn 的长期映射。

## 3. 目标管线

    UnifiedConversation[]
      ↓ BuildConversationTurns
    ConversationTurn[]
      ├── 注册到 BatchCorpus（完整 Turn，仅内存）
      ↓ BuildConversationWindows
    ConversationWindow[]
      ↓ Conversation Structurer（逐 Window）
    Sourced UnitFragment[]
      ↓ Schema / TurnRef 校验 + 批内精确去重
    Valid UnitFragment[]
      ↓ 扫描 Markdown 构建 KnowledgeCatalog
      ↓ 按 Destination.Type 分流
      ├── topic
      │     ↓ 代码唯一精确绑定已有 H3 + Pending Unit Resolver
      │   UnitGroup[] → Topic Unit Composer
      ├── project
      │     ↓ 代码唯一精确绑定已有 Project H1 + Pending Project Resolver
      │   ProjectGroup[] → Project State Resolver → Project Composer
      └── inbox → Deterministic List Builder
      ↓
    Markdown ChangeSet[]
      ↓ 按文件合并、写临时文件、解析验证、原子替换
    knowledge/{topics,projects,inbox}/*.md
      ↓ 重新扫描
    KnowledgeCatalog + index.md / MOC

## 4. 批内数据契约

### 4.1 BatchCorpus

Reader 输出会话后，先构建完整 Turn，并注册到当前批次的内存语料表。

    type SourceTurnRef struct {
        Source         ConversationSource
        ConversationID string
        TurnID         string
    }

    type BatchCorpus struct {
        Turns map[SourceTurnRef]ConversationTurn
    }

    type ConversationMessage struct {
        MessageID  string
        Role       MessageRole
        Content    string
        OccurredAt time.Time
    }

    type ConversationTurn struct {
        ID       string
        Index    int
        Messages []ConversationMessage
    }

SourceTurnRef 由代码生成。模型只从 Window 输入中复制 TurnID，不能生成 Source 或 ConversationID。

统一 Message 不增加 SourceOrder；Reader 保持来源顺序。统一 Turn 也不增加 StartedAt / CompletedAt，只保留 Conversation 内稳定 Index，并通过首条 User 消息的 OccurredAt 提供代表时间。

BatchCorpus 的职责：

- 通过 TurnRef 取回完整 User/Assistant 内容；
- 多个 Fragment 共享同一 Turn 时避免复制正文；
- 在 Composer 前恢复相关原始语料；
- 同一 Conversation 严格按 Turn.Index 排序；
- 不同 Conversation 在时间已知时按所选相关 Turn 中最晚的 User 消息 OccurredAt 从旧到新排列；
- 时间缺失时不强行推断跨 Conversation 的覆盖关系；
- 不同 Conversation 始终保持为独立 Source Bundle，不交叉拼接；
- 批次结束后整体释放。

### 4.2 Sourced Items

    type SourcedText struct {
        ItemID   string
        Content  string
        TurnRefs []SourceTurnRef
    }

    type SourcedDecision struct {
        ItemID   string
        Content  string
        Reason   string
        Status   DecisionStatus
        TurnRefs []SourceTurnRef
    }

    type SourcedTask struct {
        ItemID   string
        Content  string
        Status   TaskStatus
        TurnRefs []SourceTurnRef
    }

ItemID 由代码生成，仅用于当前批次的覆盖校验、状态 lineage 和诊断，不写入最终 Markdown。状态候选的时间位置可由 ItemID 对应条目的 TurnRefs 派生，不额外增加 EventTurnID。

每条内容的 TurnRefs 表达“理解这条内容所需的最小充分 Turn 集合”，可以包含：

- 用户原始目标；
- AI 的关键解释；
- 用户追问或不理解；
- 后续纠正、否定或确认；
- 最终采用的方案；
- 有长期价值的例子、对比和边界；
- 项目状态、任务和决定变化。

### 4.3 UnitFragment

    type UnitFragment struct {
        FragmentID  string
        Destination Destination
        UnitTitle   string
        Summary     string

        Knowledge []SourcedText
        Decisions []SourcedDecision
        Tasks     []SourcedTask
        Progress  []SourcedText
        Questions []SourcedText
    }

一个 UnitFragment 是“当前 Window 对某个知识点的局部贡献”，不是最终 H3，也不是完整文章。

Fragment 相关 Turn 可确定性派生：

    FragmentTurnRefs
      = Knowledge.TurnRefs
      ∪ Decisions.TurnRefs
      ∪ Tasks.TurnRefs
      ∪ Progress.TurnRefs
      ∪ Questions.TurnRefs

不再为 Fragment 单独保存短引用或额外的 RelevantTurns 字段。

### 4.4 FragmentID

FragmentID 只用于批内重复识别，建议由以下内容生成：

    Destination
      + 规范化 UnitTitle
      + 类型化、规范化条目内容
      + 排序后的 SourceTurnRefs
      → SHA-256

加入条目内容是为了避免同一组 Turn 中两个不同提取结果被错误视为完全相同。

### 4.5 Fragment 批内去重

`DeduplicateUnitFragments` 只过滤 FragmentID 完全相同的批内重叠结果。

UnitTitle 是 Structurer 的模型输出。即使两个 Fragment 的 Destination 和 UnitTitle 完全相同，也不能据此提前形成不可拆分的 UnitGroup；它们必须仍可由 Resolver 根据 Summary 和类型化条目分开。

### 4.6 KnowledgeCatalog

KnowledgeCatalog 从 `catalog-v1.json` 形成轻量内存视图：

    type KnowledgeCatalog struct {
        Topics   []TopicCatalogEntry
        Projects []ProjectCatalogEntry
        Inbox    []InboxCatalogEntry
    }

    type TopicCatalogEntry struct {
        FilePath   string
        TopicTitle string
        Categories []CategoryEntry
    }

    type CategoryEntry struct {
        Title string
        Units []UnitEntry
    }

    type UnitEntry struct {
        ID    string
        Title string
    }

Catalog 不包含 H3 正文、完整 Project Markdown 或 ProjectState。每个文件记录 `ContentRevision` 和只覆盖 Resolver 可见身份的 `ResolverRevision`：正文变化只刷新 Loader 输入；标题、层级或 Project 身份变化才使相关 Resolver 重跑。

### 4.7 UnitGroup

    type UnitGroup struct {
        Destination Destination
        UnitTitle   string
        Category    string

        ExistingUnit *ExistingUnitRef
        Fragments   []UnitFragment
    }

ExistingUnitRef 指向当前 Markdown 中的目标 H3。新 Unit 的 ExistingUnit 为空。

### 4.8 Composer Source Input

同一个 UnitGroup 中所有条目的 TurnRefs 经过去重后，从 BatchCorpus 取回完整 Turn，并按 Source + ConversationID 分组：

    type ConversationExcerpt struct {
        Source         ConversationSource
        ConversationID string
        Turns          []ConversationTurn
    }

    type UnitCompositionInput struct {
        Destination  Destination
        UnitTitle    string
        ExistingBody string
        Fragments    []UnitFragment
        Sources      []ConversationExcerpt
    }

不同 Conversation 保持独立边界，但共同作为同一 Unit 的成文资料。

Composer 输入不得静默截断 Turn。若同一 Unit 当前批次关联的完整 Turn 超过上下文预算，V1 返回结构化 overflow 诊断并保持旧 Markdown 不变；分层摘要或检索裁剪留到后续版本。

## 5. 各阶段详细设计

### 5.1 Turn 与 Window

Turn 定义保持：

    一条 User 消息 + 随后的一条或多条 Assistant 最终消息

Window 的目的只是控制模型上下文，不定义知识边界。

V1 初始参数：

- 最多 6 个完整 Turn；
- 重叠 1 个完整 Turn；
- 单个超大 Turn 独立成窗；
- 最终参数由真实会话测试决定，保留提高 overlap 或增加 Token 上限的能力。

### 5.2 Conversation Structurer

Structurer 每次只看一个 Window，输出 0..N 个 UnitFragment。

核心 Prompt 规则：

- 同一目标下连续的提问、回答、追问、澄清和确认保持为同一 Unit；
- 不按每个问题机械拆 Unit；
- 不查已有 Markdown，不决定目标 H3，不生成 Markdown；
- 只保留长期有价值的知识、决定、任务、进度和未解决问题；
- 每条内容必须列出理解它所需的 TurnIDs；
- TurnIDs 必须从输入 Window 原样复制；
- Topic 不得包含 Decisions、Tasks、Progress；
- AI 单方面建议不是 Project Decision；
- 用户没有确认时不得把建议升级为 Task 或 adopted solution；
- 不使用外部知识。

模型原始输出示例：

    {
      "units": [
        {
          "destination": {
            "type": "project",
            "name": "个人 AI 对话知识助手"
          },
          "unit_title": "知识正文的语料选择",
          "summary": "每条结构化内容绑定理解它所需的完整 Turn",
          "knowledge": [
            {
              "content": "短 quote 不再作为成文输入",
              "turn_ids": ["codex:user-message-3", "codex:user-message-4"]
            },
            {
              "content": "每个知识条目直接绑定完整 TurnRefs",
              "turn_ids": ["codex:user-message-4", "codex:user-message-5"]
            }
          ],
          "decisions": [
            {
              "content": "采用知识条目绑定 TurnRefs 的方案",
              "reason": "完整 Turn 能保留多轮讨论上下文",
              "status": "active",
              "turn_ids": ["codex:user-message-5"]
            }
          ]
        }
      ]
    }

代码校验：

- 所有必需数组存在；
- Destination、DecisionStatus、TaskStatus 使用封闭枚举；
- 每条内容非空且至少有一个 TurnID；
- TurnID 必须属于当前 Window 白名单；
- 同一条目内 TurnID 不重复；
- Unit 中至少包含一个有效条目；
- Topic 类型约束；
- 严格 JSON 解码；
- 非法输出最多 repair 一次，仍非法则拒绝该 Window。

TurnRef 白名单只能保证“该条内容指向模型实际看过的完整 Turn”，不能证明条目概括一定正确，更不能证明 AI 对话中的知识客观正确。V1 通过保守 Prompt、完整 Turn 上下文和真实会话验收控制语义质量；外部事实验证不属于本管线。

### 5.3 Unit Resolver

Unit Resolver 位于 Composer 之前，因为必须先知道目标 H3，才能读取旧正文并综合更新。

输入：

- 无法由代码唯一绑定已有 H3 的 Topic UnitFragment；
- 每个 Fragment 的 ID、候选 Destination、UnitTitle、Summary 和条目内容；
- 对应 Destination 下 KnowledgeCatalog 的现有 Topic、Category、H3 标题。

不输入完整原始 Turn，避免目标匹配被长语料干扰。

输出：

- 哪些 Fragment 属于同一语义 Unit；
- 绑定哪个既有 H3，或创建新 Unit；
- 最终 Destination 和 UnitTitle；
- 新 Topic Unit 的 H2 Category；
- 不确定时保持分开。

解析原则：

1. 代码只把 Destination + UnitTitle 唯一命中的已有 H3 直接绑定；
2. 其余 Topic Fragment 保持独立候选，UnitTitle 相同也不提前合并；
3. 同一批次 Fragment 只在语义明确一致时合并；
4. Destination 不同由代码强制禁止合并；
5. 错误合并比暂时重复更危险，因此 Precision 优先；
6. Resolver 只输出 FragmentID 和 Catalog 中存在的目标 ID，代码做白名单校验。

唯一精确命中的 Fragment 不调用模型；其余 Topic Fragment 在一次批量结构化调用中完成语义归组、既有 H3 绑定以及新 Topic Category 选择。Inbox 使用精确 Destination + UnitTitle 的暂存目标。Catalog Unit ID 只用于本批白名单校验，不持久化到 Markdown。

### 5.3.1 Project Resolver

Project Resolver 回答的是“这些近义名称是否指向同一个真实项目”，不处理项目状态的新旧关系。

处理顺序：

1. Destination 名称与 Catalog 中某个 Project H1 规范化后唯一精确匹配时，由代码直接绑定，不调用模型；
2. 其余 Project Fragment 作为独立候选，一次性交给 Resolver；
3. 模型可合并名称不同但目标相同的候选，也可绑定已有 Project；
4. 代码校验每个 FragmentID 恰好出现一次、ExistingProjectID 来自 Catalog 白名单；
5. 绑定已有 Project 时沿用 Catalog 中的 H1 和文件路径，不创建近义新文件，也不隐式重命名旧项目。

输出的 ProjectGroup 表示一个真实项目，可以包含来自多个 AI 来源和多个 Conversation 的 Fragment。Project Catalog ID 只在本次扫描与白名单校验中使用，不写入 Markdown。

### 5.4 Topic Unit Composer

Topic 的最小独立更新单元是 H3。

输入：

    旧 H3 正文（若有）
      +
    当前 UnitGroup 的类型化条目
      +
    条目 TurnRefs 对应的完整 ConversationExcerpts

模型输出：

    type TopicUnitDraft struct {
        BodyMarkdown        string
        UnresolvedQuestions []string
    }

解码成功后，代码把本组输入的全部 ItemID 按稳定顺序写入内部 `UsedItemIDs` 元数据。该字段不属于模型 Schema，也不要求模型回显；它只记录这次 Composer 的输入集合，不作为“模型在语义上逐条覆盖”的证明。

正文结构：

    # Topic
    ## Category
    ### Unit

    这里开始就是 Unit 正文。

    可以直接写段落、列表、代码和表格。

    #### 可选 H4 小标题

    仅在正文较长、确实存在子问题时使用。

H4 不绑定 background、scenarios、process、decision、comparison、takeaway 等封闭类型。文章结构应由当前知识点自然决定。

Composer 规则：

- 只更新一个 H3 正文，不重写整个 Topic 文件；
- 新建时把当前条目和完整 Turn 组织成可长期阅读的正文；
- 更新时在旧 H3 正文基础上补充、修正和重组；
- 不得无故删除旧正文的重要内容；
- 当前讨论明确纠正旧内容时允许修改；
- 多个 AI 内容一致时去重；
- 内容互补时合并；
- 内容冲突且用户未确认时保留差异或形成待解决问题；
- 不补充外部知识。

输出校验：

- BodyMarkdown 非空；
- 不允许 H1、H2、H3；
- 允许普通正文和可选 H4；
- 限制最大长度；
- 内部 UsedItemIDs 由代码从当前输入生成，模型不能决定或伪造；
- 失败时旧 H3 保持不变。

### 5.5 Project State Resolver 与 Composer

同一 Project 在一个批次内只解析、综合一次，不能按 Unit 多次重写项目文件。

State Resolver 输入已有 Project Markdown 解析出的当前快照、本批该 Project 的 Decision、Task、Progress、Question 条目，以及本批条目 TurnRefs 对应的完整 Turns。已有快照是上次成功批次的基线，本批 Scope 必须在时间上晚于它。代码为每个候选附加：

    ItemID
    Origin（existing / batch）
    Source
    ConversationID
    LatestTurnIndex
    LatestAt

`existing` 总是早于 `batch`；同一 Conversation 使用 Turn.Index 判断本批先后；不同 Conversation 只有在双方时间均可靠时才使用 OccurredAt。缺少跨会话时间时不强行认定一个 batch 候选覆盖另一个 batch 候选。

Resolver 按 kind 把同一项状态组成 lineage，并从每组选择当前 ItemID：

- Decision：只保留当前 active 决定；
- Task：只保留当前 todo / in_progress 任务，completed / cancelled 不再进入“下一步”；
- Progress：保留去重后的实际完成结果；
- Question：已被后续结论解决时可不保留当前项。

本批没有涉及的旧 lineage 保留原当前项；只有本批明确改变状态时才关闭旧项。

代码校验每个输入 ItemID 在同 kind 中恰好出现一次、当前 ItemID 必须属于其 lineage，并拒绝在可比较时间顺序中选择更旧条目。

Project Composer 只接收：

- 已解析的 ResolvedProjectState；
- 本批 Knowledge 条目及其完整 Turns；
- 已有 Project 的完整结构化状态，包括 Overview 与核心知识（若存在）。

Fragment Summary 不传给 Project Composer，避免早期方案或旧任务通过概括性文本绕过 State Resolver。Composer 模型只输出 Overview 和 Knowledge 正文。Decisions、Tasks、Progress、Questions 由代码直接从 ResolvedProjectState 附加，模型无权重新生成或恢复已排除的旧状态。

    type ProjectState struct {
        Overview  string
        Knowledge []ProjectKnowledge
        Decisions []Decision
        Tasks     []Task
        Progress  []Progress
        Questions []string
    }

当前增量模式只处理时间上向前推进的 Scope。把更早或重叠历史范围重新整理为最新状态需要独立 rebuild 模式；在该模式实现前，不应把历史回放结果作为普通增量覆盖当前 Project。

推荐 Project Markdown：

    # 项目名称

    ## 项目概述

    ## 核心知识

    ### Unit

    ## 已确定方案

    ## 当前进度

    ## 下一步

    ## 待解决问题

### 5.6 Inbox

Inbox 用于当前上下文不足、Destination 无法可靠确定的内容。

V1 只做：

- 规范化条目；
- 批内重复过滤；
- 确定性渲染；
- 后续允许重新归类。

Inbox 不调用正文 Composer。

### 5.7 Markdown Writer

模型只生成语义 Draft，不生成文件操作。

Writer 负责把全部 Draft 转成 Markdown ChangeSet：

    type MarkdownChangeSet struct {
        FilePath string
        Changes  []MarkdownChange
    }

Topic Writer：

- 定位或创建 H1 Topic 文件；
- 定位或创建 H2 Category；
- 按规范化标题定位 H3 Unit；
- 更新范围从目标 H3 后开始，到下一个 H3/H2/H1 前结束；
- 新 Unit 插入目标 H2；
- 保留同文件其他 H3 和未涉及内容。

Project Writer：

- 按固定 H2 模板更新；
- 同一项目本批所有状态一次落盘；
- 保持 Decision、Task、Progress 状态表达确定。

共享 Markdown Parser：

- Catalog 与 Writer 使用同一套 fence-aware 标题扫描规则；
- 使用 byte span 定位 H1/H2/H3，不通过整篇重新渲染来修改 Topic；
- Topic 的 H2 是动态 Category，H3 是唯一独立更新单元；
- Project 的六个固定 H2 必须各出现一次且顺序固定，只有“核心知识”允许 H3 Unit；
- 不符合当前规范时拒绝写入，不尝试兼容或迁移已删除格式。

写入协议：

1. 所有模型调用先完成，不边生成边写文件；
2. 同一文件的多个 Change 在内存中合并；
3. 渲染到同目录临时文件；
4. 重新解析临时文件；
5. 校验 H1/H2/H3 结构、重复 Unit 和目标变更；
6. 校验通过后原子替换目标文件；
7. 写入失败时原文件保持不变。

## 6. 增量更新语义

### 6.1 Topic

新 Unit：

    当前 UnitGroup + 当前批完整 Turns
      → 新 H3 正文

已有 Unit：

    旧 H3 正文
      + 当前 UnitGroup
      + 当前批完整 Turns
      → 更新后的 H3 正文
      → Replace 目标 H3 正文块

历史知识的长期载体是旧 H3 正文，不是历史 Fragment、事实数据库或历史 TurnRefs。

### 6.2 Project

    当前批 Project Fragments
      → Project Resolver 统一真实项目身份
      + 已有 Project 完整状态快照
      → Project State Resolver 合并并选出完整当前状态
      + Knowledge 条目及相关完整 Turns
      + 已有 Overview / 核心知识（若有）
      → Project Composer 生成 Overview / Knowledge
      → 代码附加当前 Decisions / Tasks / Progress / Questions
      → 新 ProjectState
      → 一次更新项目 Markdown

### 6.3 重跑历史

用户明确要求重新整理过去的会话时：

    重新读取指定 ConversationScope
      → 重新构建 BatchCorpus
      → 重新提取和归组
      → 旧 Markdown + 重读历史会话
      → Replace H3 / ProjectState

系统不依靠持久化 TurnRefs 回源。

### 6.4 语义收敛要求

重复运行不要求输出字节相同，要求：

- 不产生重复 H3；
- 新讨论的重要内容被覆盖；
- 旧知识不无故丢失；
- 已纠正内容得到更新；
- 未解决冲突不被擅自抹平；
- 项目当前方案、完成程度和下一步准确；
- 未涉及的 Markdown 区域不改变。

## 7. 阶段路线

### 阶段一：完成核心沉淀管线

交付：

- Sourced Item + TurnRefs 新契约；
- BatchCorpus；
- Unit Resolver；
- Project Resolver；
- Project State Resolver；
- Topic Unit Composer；
- Project Composer；
- Deterministic Writer；
- 轻量 Markdown Catalog 派生缓存、按需正文加载与基础 index.md。

模型调用：

- Structurer：逐 Window；
- Unit Resolver：全部 Pending Topic 候选一次；
- Project Resolver：全部 Pending Project 候选一次；
- Project State Resolver：逐 Project；
- Topic Composer：逐 Resolved Unit；
- Project Composer：逐 Project。

当前管线只保留上述模型阶段，不保留其他中间笔记。

### 阶段二：MOC 与目录级相关

交付：

- knowledge/index.md；
- Topic/Category MOC；
- 目录级 Related；
- 全部从 Markdown Catalog 确定性生成。

不增加模型调用。

### 阶段三：可插拔历史检索

真实需求出现后再考虑：

- 历史会话 Turn 索引；
- TF-IDF / BM25 / embedding；
- RelatedFinder / HistoricalTurnFinder；
- 跨批自动回找相关对话。

阶段三之前不保存跨批 TurnRefs，不引入向量库。

## 8. 当前实现与剩余工作

### 8.1 当前实现

- `internal/conversation/provider.go` 与 `readers/*`：会话读取；
- `internal/conversation/window.go`：完整 Turn 与 Window；
- `conversation_structurer*.go`：Sourced Item + TurnRefs；
- `internal/conversation/corpus.go`：批内完整 Turn 注册与恢复；
- `unit_fragment_deduper.go`：只做批内 FragmentID 精确去重；
- `catalog_index.go`：`catalog-v1.json`、元数据 freshness check 和增量索引修复；
- `catalog_loader.go`：命中 Unit 正文与 ProjectState 强 revision 校验和按需加载；
- `unit_resolver.go`：批量语义归并和既有 Unit 白名单绑定；
- `project_resolver.go`：近义项目身份归一和已有 Project H1 绑定；
- `project_state_resolver.go`：项目状态 lineage 与当前项解析；
- `topic_unit_composer.go`：Topic H3 正文综合；
- `project_state_synthesizer.go`：基于已解析当前状态生成 Project 概述和核心知识；
- `markdown_writer.go`：ChangeSet 合并、临时文件验证与原子替换；
- `pipeline.go`：完整批次编排和 index.md 重建。

### 8.2 剩余收紧项

- 抽出 Catalog/Writer 共用的 byte-span Markdown Parser；
- 明确同目标 Change 冲突、Project 单状态变更和多文件部分提交语义；
- 用 round-trip、fenced heading、重复 H2/H3 和并发 revision 测试覆盖边界。
- 加强 Decision / Question 跨 kind 一致性，使明确采用或授权能够关闭对应问题；
- 收紧 Project Knowledge 与瞬时状态的分类边界，避免旧授权、待办和运行状态进入长期核心知识。

### 8.3 当前版本不包含

- 权威 JSON 索引或第二份知识状态；`catalog-v1.json` 仅为可删除、可重建的派生缓存；
- 跨批 TurnRefs、会话快照或 Fragment Ledger；
- HTML 管理标记和持久 ItemID；
- 并行双写或历史格式迁移；
- embedding、向量库和跨文件事务。

### 8.4 版本标识

当前阶段标识：

    ConversationStructurerVersion = conversation-structurer-v2
    UnitResolverVersion = unit-resolver-v2
    ProjectResolverVersion = project-resolver-v1
    TopicUnitComposerVersion = topic-unit-composer-v2
    ProjectStateResolverVersion = project-state-resolver-v2
    ProjectStateSynthesizerVersion = project-state-synthesizer-v4
    MarkdownWriterVersion = markdown-writer-v2

实现类型仍名为 `ProjectStateSynthesizer`，但 V4 在架构中的角色是 Project Composer：模型只输出 Overview 与 Knowledge，状态字段由 Resolver 增量合并并由代码控制。

## 9. 测试与验收

### 9.1 Structurer 契约

- [ ] 每条 Knowledge、Decision、Task、Progress、Question 至少引用一个当前 Window TurnID；
- [ ] 模型生成不存在的 TurnID 被拒绝；
- [ ] 同一条目重复 TurnID 被拒绝或确定性去重；
- [ ] Topic 输出 Decision、Task 或 Progress 被拒绝；
- [ ] Decision / Task 非法状态被拒绝；
- [ ] 无长期价值的 Window 返回 units=[]；
- [ ] repair 一次后仍非法则不产生 Fragment。

### 9.2 多轮上下文

- [ ] 用户提出方案、AI 分析、用户追问、AI 修正、用户确认：同一 Decision 绑定完整必要 Turns；
- [ ] 一条长 Turn 同时贡献多个 Unit：允许不同条目引用同一 Turn；
- [ ] Window 内无关话题不会被绑定到目标条目；
- [ ] 同一知识点跨 overlap Window 时，重复 Turn 按 SourceTurnRef 去重。

### 9.3 Unit Resolver

- [ ] 相同标题归并；
- [ ] 近义标题在明确一致时归并；
- [ ] 同词但不同目标不归并；
- [ ] ChatGPT、Codex、Claude 的同一知识点归入同一 Unit；
- [ ] 优先绑定既有 H3；
- [ ] 不确定时创建分离 Unit，不强制污染既有正文。

### 9.4 Project Resolver

- [ ] 与已有 Project H1 唯一精确匹配时不调用模型；
- [ ] 同一真实项目的多个近义名称归为一个 ProjectGroup；
- [ ] 不确定的候选保持分离；
- [ ] 每个 Pending Fragment 恰好被解析一次；
- [ ] 绑定已有项目时复用规范 H1 和文件路径。

### 9.5 Topic Composer

- [ ] 产出 H3 下的正文，而非固定 bullet list；
- [ ] H4 可选且标题由内容自然决定；
- [ ] 澄清、例子、类比和纠正能够进入正文；
- [ ] 多来源一致内容去重；
- [ ] 多来源互补内容合并；
- [ ] 未解决冲突被保留，不擅自选择；
- [ ] 更新已有 H3 时旧知识不无故丢失；
- [ ] 输出不得包含 H1/H2/H3。

### 9.6 Project State

- [ ] AI 建议不会自动成为 active Decision；
- [ ] 用户确认采用后才写入已确定方案；
- [ ] 同一任务的完成项会覆盖旧 todo/in_progress，且不再进入“下一步”；
- [ ] 旧方案被明确替换或撤销时不再进入当前 Decisions；
- [ ] 可比较的时间顺序中，Resolver 不能选择更旧条目作为当前项；
- [ ] 跨 Conversation 时间缺失时不强行判断覆盖关系；
- [ ] Progress 只记录实际完成；
- [ ] 同一 Project 本批只综合和写入一次；
- [ ] Composer 不能重新生成或恢复 Resolver 已排除的状态；
- [ ] 明确 Decision 能关闭语义对应的 Question；
- [ ] 瞬时状态不会以 Knowledge 身份绕过 Resolver；
- [ ] Overview 与最终结构化状态一致。

### 9.7 Writer

- [ ] 新 Topic / Category / Unit 能正确创建；
- [ ] 已有 H3 只替换其正文范围；
- [ ] 同文件其他 H3 字节不变；
- [ ] 同批多个 Unit 更新同一文件时合并为一次写入；
- [ ] 重跑相同范围不产生重复 H3；
- [ ] 临时文件解析失败时原文件不变；
- [ ] 写后扫描能重建 Catalog 和 Index。

### 9.8 端到端真实会话

2026-08-10 已完成一次真实运行：2 个 Codex 会话产生 14 个 Fragment，Project Resolver 归一为 1 个 ProjectGroup，Writer 成功生成 Project Markdown 与 index.md。技术链路通过，但语义验收尚未通过：授权 Decision 已存在时授权 Question 仍被保留，且“仍需授权”等瞬时状态进入了 Overview/核心知识。

- [ ] 同一知识点连续追问五轮；
- [ ] 一个 Window 同时讨论三个 Unit；
- [ ] 同一 Unit 跨两个 Window；
- [ ] 三个 AI 分别讨论同一知识点；
- [ ] 三个 AI 对同一问题给出冲突答案；
- [ ] 用户先采用方案 A，后明确改为方案 B；
- [ ] 用户要求重新整理历史时间范围；
- [ ] 最终 Markdown 正确记录知识正文、当前项目方案、完成程度、下一步和待解决问题。

## 10. 非目标

- 不保存聊天正文副本；
- 不保存跨批 TurnRefs；
- 不做最终 Markdown 的原对话引用展示；
- 不做外部事实验证；
- 不做聊天级问答 RAG；
- 不引入向量数据库；
- 不做事实数据库、FactID 或额外的事实合并层；
- 不做严格 exactly-once 处理；
- 不解决用户自由编辑 H3 正文与系统重写之间的冲突；
- 不在 V1 自动回找任意历史会话。

## 11. 后续任务边界

- T14 Processing E2E：真实 AI Conversation 到 Markdown 的写入验收；
- T15 Retriever：只面向最终 Markdown 知识库检索；
- T16 Assistant：接入 Retriever 并基于最终 Markdown 回答；
- T17 稳定性：共享 byte-span Parser、BaseRevision、并发保护、错误隔离和诊断；
- T18 发布：当前 Processing 与 Assistant 两条闭环的最终验收；
- 历史原始会话检索另立阶段三设计，不与当前沉淀管线混合。
