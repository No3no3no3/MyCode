# 个人 AI 对话知识助手 V1 架构规划

## 1. 项目目标

这个系统的核心不是保存 AI 聊天记录，而是：

> 把用户和 ChatGPT、Codex、Claude 等 AI 的对话，转化成可以长期利用的个人知识、项目状态、决策、任务和学习记录。

系统最终希望回答这些问题：

```text
我最近学到了什么？

我最近在做什么？

某个项目做到哪一步了？

我之前做过哪些决定？

为什么当时这样决定？

还有哪些事情没完成？

哪些问题我还没有解决？
```

最终形成一个闭环：

```text
AI 对话
   ↓
分析和提炼
   ↓
个人知识库
   ↓
辅助新的 AI 对话
   ↓
产生新的知识、决策和任务
   ↓
继续更新知识库
```

---

# 2. 总体架构

```mermaid
flowchart TB
    User["User"] --> Router["Workflow Router"]

    Router --> Assistant["Assistant Workflow"]
    Router --> Processing["Conversation Processing"]

    Processing --> Reader["Conversation Reader"]
    Reader --> Windows["6-Turn Window Builder"]
    Windows --> Structurer["Conversation Structurer"]
    Structurer --> Fragments["UnitFragment Aggregation"]
    Fragments --> EvidenceNotes["Evidence Unit Notes + Index"]
    EvidenceNotes --> Synthesizer["Record Synthesizer"]
    Synthesizer --> Structured["Structured Knowledge Record"]
    Structured --> Planner["Markdown Planner"]
    Planner --> Writer["Markdown Writer"]

    Assistant --> Policy["Execution Policy"]
    Policy --> Direct["Direct Answer"]
    Policy --> ReAct["ReAct Runner"]
    Policy --> Plan["Plan-and-Resolve Runner"]
    Policy --> Subagent["Subagent Coordinator"]

    Subagent --> Worker["Subagent Worker"]
    Worker --> ReAct
    Worker --> Plan

    Structurer --> Capability["Model Capability Layer"]
    Fragments --> Capability
    EvidenceNotes --> Capability
    Synthesizer --> Capability
    Planner --> Capability
    Direct --> Capability
    ReAct --> Capability
    Plan --> Capability
    Worker --> Capability

    Capability --> OpenAI["OpenAI Adapter"]
    Capability --> Anthropic["Anthropic Adapter"]
```

`Workflow`、`执行策略`、`模型能力` 是三个不同层级：Router 只选择顶层 Workflow；Assistant 的 Execution Policy 再选择 Direct、ReAct、Plan-and-Resolve 或 Subagent；Conversation Processing 使用固定的结构化流水线，不进入 Agent Tool Loop。

T07 先落地 `StructuredGenerator` 能力以及 OpenAI / Anthropic Structured Outputs 适配。现有 `agent.RunTurn` 可以作为 ReAct Runner 的基础；Execution Policy、Direct、Plan-and-Resolve 和 Subagent 的完整运行时独立演进，不耦合进 Conversation Structurer 或 Record Synthesizer。

第一版只保留两个顶层 Workflow：

```text
1. Conversation Processing
2. Assistant Workflow
```

`Retriever` 不作为顶层 Workflow。

它是 Assistant 获取个人历史知识的一种能力。

---

# 3. Workflow Coordinator

## 3.1 定位

Workflow Coordinator 是整个系统的统一入口。

核心职责只有两个：

```text
Router
+
Executor
```

### Router

判断当前请求应该进入哪个 Workflow。

### Executor

负责真正调用后面的模块并管理执行过程。

它不负责：

```text
深入分析知识
生成最终回答
直接修改知识库
```

---

# 4. Workflow Router

第一版 Router 只需要判断：

```text
用户是在要求处理已有 AI 对话？

还是：

用户正在正常和 Assistant 交流？
```

即：

```text
Conversation Processing
        VS
Assistant Workflow
```

---

## 4.1 Conversation Processing

例如：

```text
把今天 Codex 的对话整理一下。

把这段 ChatGPT 对话加入知识库。

分析这个 Codex session。

把最近几段 AI 对话整理成笔记。
```

进入：

```text
Conversation Processing
```

---

## 4.2 Assistant Workflow

例如：

```text
什么是 Redis 缓存击穿？

我最近在研究什么？

XFeat Adapter 做到哪里了？

我之前为什么决定不用 Attention？

继续帮我设计这个个人知识助手。
```

全部进入：

```text
Assistant Workflow
```

是否需要查询个人知识，由 Assistant 后续自己决定。

---

# 5. Router 的实现

推荐：

```text
确定性规则
    ↓
无法判断
    ↓
Small LLM Router
```

## 5.1 确定性规则

如果用户明显表达：

```text
导入对话
整理对话
归档 AI 对话
加入知识库
分析 Codex session
分析 ChatGPT conversation
```

可以直接进入：

```text
Conversation Processing
```

否则默认：

```text
Assistant Workflow
```

第一版可以采用一个非常简单的原则：

```text
明确是 Processing
→ Processing

否则
→ Assistant
```

---

## 5.2 Small LLM Router

对于比较模糊的表达：

```text
帮我整理一下今天做的东西。
```

规则无法确定时，再让小模型判断。

小模型只输出：

```json
{
  "workflow": "assistant",
  "intent": "daily_review",
  "confidence": 0.84
}
```

Router 不负责回答用户问题。

---

# 6. Conversation Processing

## 6.1 定位

这个 Workflow 专门负责：

> 把已有 AI 对话转化成长期知识。

流程：

```text
AI Conversation
      ↓
Conversation Reader
      ↓
UnifiedConversation[]
      ↓
6-Turn Window Builder（重叠 1 Turn）
      ↓
Conversation Structurer（逐 Window）
      ↓
UnitFragment[]
      ↓
全量汇总 → overlap 去重 → 同 Unit 归并
      ↓
检索已有 Evidence Unit Note
      ↓
append / replace / skip
      ↓
Evidence Unit Notes + Note Index
      ↓
Record Synthesizer
      ↓
Structured Knowledge Record
      ↓
Markdown Planner → Markdown Writer
      ↓
Markdown Knowledge Base
```

旧的 `Analyzer.Analyze(UnifiedConversation) → StructuredConversationRecord` 已删除。完整
会话不再被一次性送入模型，也不再假设一个会话只能产生一个 Record。

这里真正重要的不是保存这段对话本身。

而是：

```text
这次聊天让我学到了什么？

形成了什么决定？

推进了什么项目？

产生了什么任务？

还有什么问题？
```

---

# 7. Conversation Reader

负责读取不同 AI 平台的对话格式。V1 的 T06 先实现：

```text
Codex App Server
Claude Agent SDK（Claude Code）
```

例如：

```text
Codex
Claude Code
ChatGPT Web（TODO）
```

按日读取不依赖会话创建日期。Reader 先查找在目标日期之后仍有更新的候选会话，再按每个 Turn / Message 的时间，只保留目标日期窗口 `[start, end)` 内的正文。因此旧会话今天继续使用时，今天的新内容仍会被读取。

Reader 的目标只是把不同格式统一成一个临时结构：

```json
{
  "id": "abc123",
  "source": "codex",
  "title": "个人 AI 知识助手架构讨论",
  "messages": [
    {
      "role": "user",
      "content": "..."
    },
    {
      "role": "assistant",
      "content": "..."
    }
  ]
}
```

这个统一 Conversation 先按完整 Turn 构建 `ConversationWindow`，再交给
`ConversationStructurer`；Structurer 不直接接收整段长期会话。

---

# 8. 原始 Conversation 的最新策略

第一版：

> 不长期保存完整原始 Conversation。

原因：

```text
体积大

大量重复

AI 输出本身价值密度不高

会让知识库越来越臃肿

检索时容易搜到大量无关聊天片段
```

处理完成后，系统内部只保留轻量处理凭证，不把来源元数据写入用户 Markdown：

```text
processing_key
status
processed_at
writes(file_path / item_id / section)
```

例如：

```json
{
  "processing_key": "codex:abc123:v1",
  "status": "completed",
  "processed_at": "2026-08-02T02:00:00Z",
  "writes": [
    {
      "file_path": "projects/personal-ai-assistant.md",
      "item_id": "decision-8d47f6",
      "section": "decisions"
    }
  ]
}
```

核心原则：

> 原始对话不是长期知识资产，提炼后的结果才是。

后续如果真正出现“需要追溯原文”的需求，再增加原始会话归档能力。

---

# 9. Conversation Structurer

Conversation Structurer 是整个系统最重要的 LLM 模块之一。

它解决的问题是：

> 这个有界窗口中包含哪些可以独立聚合的语义 Unit？

它不是简单 Summary。

它需要提取三个维度。

## 完整目标链路

Conversation Structurer 只是新分析链路的第一段。完整目标流程是：

```text
UnifiedConversation[]
→ 构造完整 User→Assistant Turn
→ 每 6 Turn 分窗，相邻窗口重叠 1 Turn
→ 每个 Window 调用 Conversation Structurer
→ 汇总本次处理产生的全部 UnitFragment
→ 根据 source:messageID + quote 去除 overlap 重复 Evidence/Fragment
→ 按 Destination Type/Name + Unit Title 合并本轮相同 Unit
→ 每个 Unit 只检索一次已有 Evidence Unit Note
→ 对该 Note 选择 append / replace / skip
→ 一次性更新受影响的 Evidence Unit Note 与 Note Index
→ 用“当前 Unit + 检索到的历史相关 Unit”调用 Record Synthesizer
→ Structured Knowledge Record
→ Markdown Planner
→ Markdown Writer
→ Topic / Project / Inbox Markdown
```

这里的“一次性更新”指：不能每处理完一个 6-Turn Window 就立即改 Note。必须先完成
当前批次所有 Window 的提取、去重和 Unit 归并，再让每个 Unit 搜索和更新一次。否则
重叠 Turn 可能造成重复追加，同一批次中的相同 Unit 也会被多次检索和覆盖。

Evidence Unit Note 是内部结构化中间层，不是原始聊天副本，也不是最终用户笔记。正文
保存简洁但不丢关键细节的提炼结果；来源定位保存在 `UnitFragment` / Fragment Store 中，
使用 Provider 提供的 `source:messageID`，不在 Note YAML 中堆积 Source、版本和时间戳。

实现状态：Window Builder、Conversation Structurer、`UnitFragment`、Evidence 引用和
Evidence Note Index 基础契约已经存在；跨窗口 Grouper、Evidence Note Updater、Note
Index 持久化与 Record Synthesizer 尚未实现。

## T07/T08 实现与评测边界

T07 当前实现为分窗、多 Unit 的结构化提取：

```text
UnifiedConversation
→ 每 6 个完整 Turn 分窗，相邻窗口重叠 1 Turn
→ ConversationStructurer
→ 确定性 Evidence 校验
→ UnitFragment[]
```

同一个窗口可以产生多个 Project/Topic/Inbox Unit；不同目标不再因为共处一个窗口就
强制合成一个 Record 或整体降级为 Inbox。

T08 当前把真实 Codex 历史片段冻结为六个 `UnifiedConversation` Case，构造窗口后
调用真实 Structurer，并检查至少一个独立 Unit 命中期望的 `Destination.Type`。

```text
TestConversationStructurerDestinationLive
→ 使用当前 Runtime 模型直接运行真实 Case
→ 运行次数和 Case 过滤条件由测试文件常量配置
→ 每个 Case 默认重复三次并要求 3/3
```

本轮不实现跨窗口去重、Unit Grouper、Evidence Note 更新和最终 Record Synthesizer；
完整边界见 `docs/conversation-structurer-v1.md` 与
`docs/conversation-structurer-eval-v1.md`。

---

# 10. 第一维：归属

判断这段内容主要属于：

```text
Topic
Project
Inbox
```

## Topic

长期知识主题。

例如：

```text
MySQL
Redis
Agent
Memory
RAG
XFeat
```

特点：

```text
持续积累
没有明确结束时间
主要沉淀知识
```

---

## Project

一个有明确目标、进度和下一步的事情。

例如：

```text
个人 AI 对话知识助手

XFeat Descriptor Adapter

准备 Java 面试

完成毕业论文
```

特点：

```text
有目标
有进度
有决策
有任务
有结束状态
```

---

## Inbox

如果 Structurer 无法根据当前 Unit 可靠判断：

```text
属于哪个 Topic

属于哪个 Project

是否值得长期保存
```

则进入：

```text
Inbox
```

避免错误分类。

---

# 11. 第二维：用户在干什么

Conversation Structurer 还应该识别行为边界，用它判断内容是否仍属于同一个 Unit。

例如：

```text
学习

澄清

调研

比较

方案设计

计划

决策

实现

排错

验证

复盘
```

一段对话可以拥有多个行为。

例如：

```text
Project：
个人 AI 对话知识助手

行为：
架构设计
方案讨论
决策
```

---

# 12. 第三维：这次对话产生了什么

这是 Conversation Structurer 和后续 Record Synthesizer 最重要的语义输出。

建议提取：

```text
Knowledge
Decision
Task
Progress
Question
```

第一版可以暂时不重点做 Reference。

---

## Knowledge

表示：

> 我这次学到了什么、理解了什么。

例如：

```text
Retriever 应作为 Assistant 的能力，
而不是顶层 Workflow。
```

---

## Decision

表示：

> 经过讨论后，最终决定怎么做。

例如：

```text
顶层架构只保留：

Conversation Processing
Assistant Workflow
```

---

## Task

表示：

> 下一步具体要做什么。

例如：

```text
设计 Conversation Structurer Schema。
```

---

## Progress

表示：

> 当前已经做到哪里。

例如：

```text
个人 AI 知识助手的顶层架构已经基本确定。
```

区别：

```text
Task
= 要做什么

Progress
= 已经做到哪里
```

---

## Question

表示：

> 还有什么没有解决。

例如：

```text
Conversation Structurer 如何稳定区分 Decision 和普通讨论？

Topic 和 Project 如何自动匹配已有对象？
```

---

# 13. Structured Knowledge Record

Record Synthesizer 不直接修改最终知识库。它接收已经归并的当前 Unit，以及从 Evidence
Note Index 检索到的历史相关 Unit，生成一条面向最终笔记规划的语义记录：

```text
当前 Unit + 历史相关 Unit
→ Record Synthesizer
→ StructuredKnowledgeRecord
```

一个原始 Conversation 可以产生多个 `StructuredKnowledgeRecord`；多个 Conversation
中属于同一 Unit 的内容也可以先通过 Evidence Unit Note 集成，再生成质量更高的一条
Record。例如 MySQL/索引和 MySQL/事务是两个 Record，但最终都可以写入同一篇 MySQL
Topic Markdown 的不同 H3。

目标语义结构示例：

```json
{
  "title": "个人 AI 对话知识助手架构讨论",
  "summary": "本次讨论确定了个人 AI 知识助手的总体架构。",
  "unit_title": "总体架构",

  "destination": {
    "type": "project",
    "name": "个人 AI 对话知识助手"
  },

  "knowledge": [
    "Retriever 是 Assistant 的内部能力"
  ],

  "decisions": [
    {
      "content": "顶层只保留 Processing 和 Assistant 两个 Workflow",
      "reason": "Retriever 是 Assistant 获取个人知识的能力，不需要成为独立 Workflow",
      "status": "active"
    }
  ],

  "tasks": [
    {
      "content": "设计 Conversation Structurer Schema",
      "status": "todo"
    }
  ],

  "progress": [
    "顶层架构已经基本确定"
  ],

  "questions": [
    "Knowledge Base 数据模型如何设计"
  ]
}
```

来源、Conversation、Message identity 和各阶段版本不由模型生成，也不进入用户笔记；
它们由 `UnitFragment`、Fragment Store 和 `ProcessingReceipt` 维护。

当前代码中的 `StructuredConversationRecord` / `AnalyzedConversation` 是 T04/T09 已有
Planner 契约。旧的 `Analyzer.Analyze` 已删除；在实现 Record Synthesizer 时，需要明确
它如何升级或转换为 `StructuredKnowledgeRecord`，再接入现有 Markdown Planner。

---

# 14. Update Planner

Record Synthesizer 回答：

```text
这次发生了什么？
```

Update Planner 回答：

```text
这些新信息应该如何影响已有知识库？
```

T09 采用“确定性路径与契约 + 两个受限结构化判断”的混合方案：

```text
AnalyzedConversation
        ↓
只读已有 mycode 管理条目
        ↓
目标匹配：existing / new / ambiguous
        ↓
条目合并：append / replace / skip
        ↓
MarkdownUpdatePlan
```

精确规范路径直接复用；没有候选时创建新 Topic/Project；多个候选无法可靠消解时
稳定转入 Inbox，并通过 `PlanningNotice` 交给 T11 提示用户。模型只能选择代码提供的
候选 ID、来源 ID 和已有条目 ID，不能生成路径、Section、新条目 ID，也不能改写
Record Synthesizer 给出的 Content、Reason 或 Status。

`MarkdownUpdatePlan.CreateTitle` 只在创建新笔记时设置。Decision 的 Reason/Status
和 Task Status 位于各自的 `MarkdownOperation`，由 T10 按固定格式渲染。Planner
读取现有状态并判断同一事项是替换还是跳过；如果 Record Synthesizer 明确同时输出“旧决定已
superseded”和“新决定 active”，Planner 可以替换旧条目并追加新条目。Record Synthesizer 未
明确给出替代关系时，Planner 不自行推断旧决定已失效。

V1 不生成 remove；某个旧条目没有在本次 Record 输出中出现，不代表应删除。
完整契约见 `docs/markdown-planner-v1.md`。

---

# 15. Knowledge Executor

Knowledge Executor 尽量完全使用普通代码。

它负责执行：

```text
create_topic

update_topic

create_project

update_project

create_knowledge

create_decision

supersede_decision

create_task

complete_task

append_progress

create_question
```

它不负责判断内容对不对。

判断已经由 Update Planner 完成。

Knowledge Executor 负责：

```text
可靠执行
幂等
事务
日志
错误处理
状态更新
```

---

# 16. Knowledge Base

Knowledge Base 是系统真正长期保存的数据。

第一版建议核心对象为：

```text
Topic

KnowledgeItem

Project

Decision

Task

ProjectProgress

Question

```

这里不再长期保存完整 Conversation。

去重、重试和写入记录由内部 `ProcessingReceipt` 保存，不属于用户知识库对象，也不写入 Markdown 笔记。处理成功但没有知识变化时，`writes` 可以为空。

## 16.1 Markdown 知识库 V1 规范

完整规范见 `docs/knowledge-base-v1.md`。知识库固定目录为：

```text
knowledge/
├── topics/
├── projects/
└── inbox/
```

业务代码使用固定 Section ID，不依赖中文标题：

```text
Project：overview → knowledge → decisions → progress → tasks → questions
Topic：  overview → knowledge → questions
Inbox：  overview → knowledge → decisions → tasks → progress → questions
```

`MarkdownUpdatePlan.FilePath` 和 `ProcessingReceipt.Writes[].FilePath` 保存相对 `knowledge/` 的逻辑路径，例如：

```text
projects/个人-ai-对话知识助手.md
```

Topic / Project 名称经过确定性文件名规范化后生成路径，中文可以保留。Inbox 的唯一名称由后续 Planner 提供。文件名规范化不负责判断语义别名；已有笔记匹配和 canonical Destination Name 属于 T09。

三类空模板都在 `overview` Section 中预置：

```text
<!-- mycode:id=summary -->
```

其中 `overview` 是 Section ID，`summary` 是摘要条目的固定 Item ID。模板不包含 YAML Frontmatter 或 SourceMeta。

---

# 17. Topic

表示：

> 我长期在学习、研究什么。

例如：

```text
MySQL

Redis

AI Agent

XFeat

Memory / RAG
```

---

# 18. KnowledgeItem

表示 Topic 下面的一条具体知识。

例如：

```text
Topic：
Agent Architecture

KnowledgeItem：
Retriever 更适合作为 Assistant 的能力，
而不是顶层 Workflow。
```

关系：

```text
KnowledgeItem
      ↓
belongs_to
      ↓
Topic
```

---

# 19. Project

表示：

> 我正在完成什么事情。

例如：

```text
个人 AI 对话知识助手

XFeat Descriptor Adapter

毕业论文
```

Project 主要维护：

```text
目标

状态

当前方案

Decision

Task

Progress

Question
```

---

# 20. Decision

属于 Project。

回答：

> 这个项目决定怎么做？

例如：

```text
Project：
个人 AI 对话知识助手

Decision：
采用两个顶层 Workflow。
```

Decision 可以有：

```text
active
superseded
rejected
revoked
```

其中 `superseded` 表示曾生效但被新方案替代，`revoked` 表示曾生效但已撤销且没有替代方案。避免旧方案和新方案混在一起。

`Reason` 只记录原对话明确表达的决策依据，可以缺省；不能为了填满结构而让 Structurer 或 Record Synthesizer 推测理由。

---

# 21. Task

属于 Project。

回答：

> 接下来要做什么？

例如：

```text
□ 设计 Conversation Structurer Schema

□ 设计数据库结构

□ 实现 Conversation Reader
```

状态：

```text
todo
in_progress
completed
cancelled
```

---

# 22. ProjectProgress

回答：

> 项目已经做到哪里？

例如：

```text
2026-08-02

完成：
Workflow Coordinator
Processing Workflow
Assistant Workflow
Retriever 定位
```

Progress 会逐步形成项目时间线。

---

# 23. Question

记录：

> 还有什么没有解决。

例如：

```text
Conversation Structurer 如何判断一个内容是真正的 Decision？

一个 Project 是否可以关联多个 Topic？

旧知识和新知识冲突如何处理？
```

Question 可以关联：

```text
Topic
或者
Project
```

---

# 24. 核心数据关系

知识线：

```text
AI Conversation
      ↓ Structurer → Unit Grouper → Evidence Note → Record Synthesizer
KnowledgeItem
      ↓
Topic
```

项目线：

```text
AI Conversation
      ↓ Structurer → Unit Grouper → Evidence Note → Record Synthesizer
 ┌────┼──────┬─────────┐
 ↓    ↓      ↓         ↓
Decision Task Progress Question
 └────┴──────┴─────────┘
             ↓
           Project
```

用户 Markdown 不保存 SourceMeta。Summary 使用文档内固定 ID `summary`；Knowledge、Decision、Task、Progress、Question 每条内容都保留不可见的稳定 item ID：

Planner 更新 Summary 时使用 `replace + target_item_id=summary`，其他条目使用各自的 item ID。

```text
Knowledge / Decision / Task / Progress / Question
           ↓
    <!-- mycode:id=... -->
```

例如：

```text
<!-- mycode:id=decision-8d47f6 -->
- 顶层只保留 Processing 和 Assistant 两个 Workflow。
  - 原因：Retriever 是 Assistant 的内部能力。
```

来源、分析版本与实际写入条目由内部 `ProcessingReceipt` 记录，用于去重和失败重试；Retriever 忽略这些内部状态。

---

# 25. Assistant Workflow

Assistant Workflow 负责用户日常和系统交流。

例如：

```text
什么是 Redis？

帮我分析这个架构。

我最近在研究什么？

继续之前的知识助手项目。
```

流程：

```text
User
 ↓
Assistant LLM
 ↓
是否需要个人历史？
 ↓
NO ─────────→ 直接回答

YES
 ↓
Retriever
 ↓
Knowledge Base
 ↓
相关知识
 ↓
Assistant LLM
 ↓
回答
```

---

# 26. Retriever

Retriever 是 Assistant 的工具，不是独立 Workflow。

第一版建议提供：

```text
search_knowledge()

get_project()

get_project_progress()

get_tasks()

get_decisions()

get_questions()

get_recent_activity()
```

例如用户说：

```text
我之前为什么把 Retriever 放到 Assistant 里？
```

Assistant 可以调用：

```text
get_decisions(
    project="个人 AI 对话知识助手"
)
```

Retriever 返回 Decision。

Assistant 再生成自然语言回答。

---

# 27. Assistant 对话也可以产生知识

用户正常和 Assistant 聊天后，如果产生了有价值的新内容：

```text
新知识

新 Decision

新 Task

新 Progress
```

也可以再次进入：

```text
Conversation Structurer
→ Unit Grouper
→ Evidence Unit Note
→ Record Synthesizer
→ Markdown Planner / Writer
→ Knowledge Base
```

形成完整闭环：

```text
Knowledge Base
      ↓
Assistant
      ↓
New Conversation
      ↓
Conversation Structurer → Record Synthesizer
      ↓
Knowledge Base
```

---

# 28. 并发设计

批量处理历史 AI Conversation 时，Window 级 Structurer 调用可以并发：

```text
Conversation A / Window 1 → Worker 1

Conversation A / Window 2 → Worker 2

Conversation B / Window 1 → Worker 3
```

所有 Worker 的 `UnitFragment` 必须先汇入同一个批次，再统一去重和归并。Evidence Note
更新按 Unit 串行或加锁，不能让两个 Conversation 同时覆盖同一篇 Note。

第一版不需要：

```text
一个 Conversation
同时让多个 Agent 分析
```

避免：

```text
成本过高
结果冲突
还需要额外 Merge
```

---

# 29. 第一版真正需要 LLM 的地方

建议只集中在：

```text
Small Router

Conversation Structurer

歧义 Unit Grouper / Evidence Note Updater

Record Synthesizer

Update Planner

Assistant LLM
```

其他：

```text
Reader

Executor

Retriever

Database Update

Queue

Retry

Logging
```

尽量使用普通代码。

核心原则：

> LLM 负责理解和判断，代码负责执行和状态管理。

---

# 30. 第一版暂时不做

第一版不要急着加入：

```text
完整 AI Conversation 长期存储

所有 Conversation 全量 Embedding

知识图谱

复杂 Multi-Agent

多个 Structurer 投票

复杂 Memory 权重算法

自动任务执行 Agent
```

先把最核心链路跑稳定。

---

# 31. V1 最小闭环

第一版最重要的完整链路：

```text
用户：
“把今天 Codex 对话整理一下。”
        ↓
Workflow Coordinator
        ↓
Conversation Processing
        ↓
Reader
→ Window Builder
→ Conversation Structurer（逐 Window）
→ UnitFragment 全量汇总、去重、归并
→ Evidence Unit Note + Note Index
→ Record Synthesizer
→ Structured Knowledge Record
→ Markdown Planner
→ Markdown Writer
        ↓
Knowledge Base
```

然后：

```text
用户：
“我最近这个项目做到哪了？”
        ↓
Assistant
        ↓
get_project()
get_progress()
get_tasks()
        ↓
Retriever
        ↓
Knowledge Base
        ↓
Assistant
        ↓
回答
```

这两条链路跑通，V1 就已经有核心价值。

---

# 32. V1 成功标准

不要用：

```text
用了几个 Agent

用了什么向量数据库

接了多少模型
```

判断成功。

真正应该测试：

系统导入一批真实 AI 对话后，是否能够稳定回答：

```text
我最近主要在学什么？

我有哪些正在进行的项目？

某个项目做到哪里了？

下一步是什么？

我之前做过什么决定？

为什么这么决定？

哪些问题还没有解决？

某个 Topic 下我已经积累了哪些知识？
```

如果这些问题回答得好，核心产品逻辑就成立。

---

# 33. 当前 V1 架构原则

最终先定以下原则：

```text
1. 顶层只有两个 Workflow：
   Processing + Assistant。

2. Retriever 属于 Assistant，不是顶层 Workflow。

3. Workflow Coordinator = Router + Executor。

4. Router：
   Rule 优先，小模型兜底。

5. Conversation Structurer：
   从有界 Window 中提取一个或多个有 Evidence 的 UnitFragment。

6. Unit Grouper + Evidence Note Updater：
   先跨窗口、跨会话集成同一 Unit，再一次性更新内部结构化中间笔记。

7. Record Synthesizer：
   用当前 Unit 与历史相关 Unit 生成面向最终知识库的语义 Record。

8. Markdown Planner：
   判断“知识库应该怎么变化”。

9. Markdown Writer：
   可靠执行变化。

10. 不长期保存完整 AI Conversation。

11. 用户 Markdown 不保存 SourceMeta；内部保留 Fragment Store、Note Index 和轻量 ProcessingReceipt。

12. 长期保存的是：
    Topic
    Knowledge
    Project
    Decision
    Task
    Progress
    Question

13. LLM 负责理解与判断。

14. 普通代码负责身份、Evidence 校验、状态和副作用。
```

---

# 34. 最终一句话定义

这个系统不是：

```text
AI 聊天记录仓库
```

而是：

> 一个把用户的 AI 对话持续转化为个人知识、项目状态和学习轨迹，并在未来对话中重新利用这些积累的个人 AI 知识助手。

核心方向只有两个：

```text
AI 对话
   ↓
Knowledge Base
```

以及：

```text
Knowledge Base
   ↓
Assistant
```

两者组成整个系统的核心闭环。
