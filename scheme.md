# 个人 AI 对话知识助手当前任务计划

本文档只描述当前代码和当前目标管线，不承担已删除实现的兼容说明。

状态：

```text
✅ 已完成并保留
🛠 已有初版，继续收紧
⬜ 待开始
```

| ID | 阶段 | 任务 | 主要交付物 | 状态 |
| --- | --- | --- | --- | --- |
| T01 | 路由 | Workflow Coordinator 与 Router | Processing / Assistant 统一入口 | ✅ |
| T02 | 对话读取 | Codex / Claude Code Reader | `UnifiedConversation[]` | ✅ |
| T03 | 批内上下文 | Turn、Window、BatchCorpus | 完整 Turn、6-Turn Window、批内语料恢复 | 🛠 |
| T04 | 对话结构化 | Conversation Structurer V2 | `ConversationWindow -> UnitFragment[]`，每条内容绑定 TurnRefs | 🛠 |
| T05 | 批内去重 | Fragment Deduper | 只按 FragmentID 去除 Window 重叠重复 | ✅ |
| T06 | Markdown Catalog | 轻量 Catalog Index 与按需 Loader | 增量索引 H1/H2/H3、命中后读取正文 | 🛠 |
| T07 | Unit 解析 | Unit Resolver | 精确匹配 fast path、未解决候选的一次批量语义判断 | 🛠 |
| T08 | Topic 成文 | Topic Unit Composer | 一个 UnitGroup 生成一个 H3 正文 | 🛠 |
| T09 | Project 身份 | Project Resolver | 近义名称归一、已有 Project H1 精确绑定 | 🛠 |
| T10 | Project 状态 | Project State Resolver + Composer | 状态 lineage -> 当前状态 -> ProjectState | 🛠 |
| T11 | Inbox | Deterministic Inbox Builder | 无法可靠归类 Unit 的确定性清单 | 🛠 |
| T12 | Markdown 写入 | ChangeSet 与 Writer | 同文件合并、结构验证、单文件原子替换 | 🛠 |
| T13 | 批次编排 | Knowledge Pipeline | Reader 后处理到 Catalog/Index 重建的完整闭环 | 🛠 |
| T14 | 写入验收 | Processing E2E | 已真实写入；继续修正状态语义一致性 | 🛠 |
| T15 | 知识检索 | Markdown Retriever | Topic、Project 和 Inbox 检索 | ⬜ |
| T16 | Assistant | Retriever 接入 Assistant | 基于最终 Markdown 回答用户问题 | ⬜ |
| T17 | 稳定性 | 日志、超时、并发和错误隔离 | 可诊断、可恢复的批处理 | ⬜ |
| T18 | 发布 | 当前版本最终验收 | Processing 与 Assistant 两条闭环 | ⬜ |

## 实施顺序

```text
Reader
  -> Turn / Window / BatchCorpus
  -> Structurer V2
  -> FragmentID Deduper
  -> Knowledge Catalog
  -> Topic: Unit Resolver -> Topic Composer
  -> Project: Project Resolver -> Project State Resolver -> Project Composer
  -> Inbox: Deterministic Builder
  -> Markdown ChangeSet
  -> Writer
  -> Catalog + index.md
```

当前优先级：

```text
1. 冻结 Topic 动态 H2 / H3 Unit 与 Project 固定 H2 格式
2. Catalog 与 Writer 共用 byte-span Markdown Parser
3. ChangeSet 增加 base revision 和并发覆盖保护
4. 完成真实会话端到端验收
```

## 当前稳定边界

### Markdown 是唯一长期状态

```text
knowledge/
├── index.md
├── .mycode/catalog-v1.json
├── topics/
├── projects/
└── inbox/
```

- Catalog 缓存和 index.md 都可从 Markdown 重建。
- `catalog-v1.json` 是不含正文和 ProjectState 的派生缓存，不是第二份权威知识状态。
- 不保存跨批 TurnRefs、会话快照或 Fragment Ledger。
- 最终 Markdown 不写内部 ItemID、TurnRefs 或 HTML 管理标记。

### 时间与 Turn 顺序

```text
ConversationMessage.OccurredAt = 来源能提供的消息时间
ConversationTurn.Index         = Conversation 内稳定顺序
```

- Reader 不增加 `SourceOrder`，保持来源消息顺序。
- 同一 Conversation 的状态先后以 Turn.Index 为准。
- 不同 Conversation 只有在双方时间可靠时才用 OccurredAt 判断先后。
- 时间缺失时不强行判断跨 Conversation 覆盖关系。
- 不增加 StartedAt / CompletedAt 到统一 Turn 契约，也不增加 EventTurnID。

### Topic

```markdown
# Topic

## 动态 Category

### Unit

可长期阅读的知识正文。
```

- H2 是动态 Category。
- H3 是唯一独立更新单元。
- Composer 只生成 H3 下正文，可使用 H4。
- Writer 只替换目标 H3 正文，保留其他区域。

### Project

```markdown
# Project

## 项目概述

## 核心知识

### Unit

## 已确定方案

## 当前进度

## 下一步

## 待解决问题
```

- 六个 H2 固定且顺序固定。
- 只有“核心知识”使用 H3 Unit。
- 一个 Project 在一个批次内只综合、写入一次。
- 已有 Project H1 可作为精确身份复用，近义名称由 Project Resolver 归一。
- Catalog 解析已有 Project 的 Overview、Knowledge 和状态 H2；日常批次把它作为旧快照，与时间上更晚的本批增量归并。
- 更早或重叠历史 Scope 不能作为普通增量覆盖当前 Project；独立 rebuild 模式尚未实现。

### Unit Resolver

```text
UnitFragment[]
  -> FragmentID 精确去重
  -> 代码唯一精确匹配已有 Topic/H3
     -> 命中：直接形成 UnitGroup，不调用模型
     -> 未命中：保留为 Pending Fragment
  -> Pending Topic Fragment 一次批量结构化模型判断
  -> FragmentID / ExistingUnitID 白名单和完整覆盖校验
  -> UnitGroup[]
```

Resolver 负责：

- 把当前 Fragment 绑定到现有 Topic/H3；
- 合并当前批次明确同义的 Fragment；
- 为新 Topic Unit 选择或创建 H2 Category；
- UnitTitle 相同也允许按内容分开；
- 代码强制禁止跨 Destination 合并。

Catalog Unit ID 只在当前扫描和 Resolver 请求中有效，不写入 Markdown。

### Project Resolver 与状态归并

```text
Project Fragment[]
  -> Destination 与已有 Project H1 唯一精确匹配
     -> 命中：代码直接绑定
     -> 未命中：一次 Project Resolver 调用
  -> ProjectGroup[]
  -> Project State Resolver
     -> Decision / Task / Progress / Question lineage
     -> 当前有效状态
  -> Project Composer
     -> 只生成 Overview 与 Knowledge
  -> 代码附加已解析状态
```

- 同一 Conversation 用 Turn.Index 判断先后。
- 不同 Conversation 仅在时间可靠时用 OccurredAt；缺失时不强行覆盖。
- ItemID 只作为批内 lineage 与完整覆盖接口，不持久化。
- Composer 无权恢复 State Resolver 已排除的旧方案和过期任务。
- Decisions 只保留 active；Tasks 只保留 todo / in_progress；已解决 Question 可以没有当前项。
- Project Composer 不接收 Fragment Summary，只接收 Knowledge、ResolvedProjectState 和相关 Turns。
- 绑定已有项目后，Catalog ID、规范 H1 和文件路径直接传给 Writer，不按标题重新解析文件身份。

### Writer

```text
全部模型 Draft 完成
  -> 按 FilePath 合并 ChangeSet
  -> 拒绝重复目标
  -> 内存应用变更
  -> 重新解析并验证
  -> 同目录临时文件
  -> fsync + atomic rename
  -> 重建 Catalog 和 index.md
```

- Topic 文件可以包含多个不同 H3 变更。
- Project 文件必须恰好包含一个完整状态变更。
- V1 只保证单文件原子性，不宣称多文件数据库事务。
- Writer 使用 `BaseRevision` 拒绝覆盖 Loader 之后发生的并发修改。

## 当前实现位置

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
conversation-structurer-v2
unit-resolver-v2
project-resolver-v1
topic-unit-composer-v2
project-state-resolver-v2
project-state-synthesizer-v4
markdown-writer-v2
```

实现中的类型名仍是 `ProjectStateSynthesizer`，但 V4 已按 Project Composer 使用：模型只生成 Overview 与 Knowledge，状态字段由 Resolver 合并旧快照与本批增量后交给代码控制。

## 验收重点

- 每条 Sourced Item 的 TurnRef 必须属于当前 Window。
- 精确 Unit 匹配不产生模型调用。
- Resolver 输出必须覆盖每个 Pending Fragment 恰好一次。
- 同标题 Fragment 在 Resolver 前保持可拆分。
- Resolver 跨 Destination 合并必须被代码拒绝。
- 精确 Project H1 匹配不产生模型调用。
- 近义 Project 名称能够合并到同一 ProjectGroup。
- Project State Resolver 必须覆盖每个状态 ItemID 恰好一次。
- 可比较时间顺序中不能选择更旧条目作为当前状态。
- Project Composer 不能恢复 Resolver 已排除的旧状态。
- Writer 必须使用 Resolver 选中的已有 Project 文件路径。
- Topic 重跑不产生重复 H3。
- 更新一个 H3 时同文件其他区域保持不变。
- Project 固定 H2 缺失、重复或错序时拒绝写入。
- 同文件重复目标 Change 被拒绝。
- 正文 revision 变化但 Resolver 身份不变时按最新正文成文。
- Resolver revision 变化时只重跑受影响的 Resolver。
- Loader 后文件 revision 再变化时 Writer 拒绝覆盖。
- 临时文件验证失败时正式文件保持不变。

## 当前验证状态

已通过：

- `internal/conversation/...` 与 `internal/knowledge/pipeline` 全部非 Live 测试；
- Codex Reader 与 Claude Code Reader 测试；
- model 结构化输出与重试相关测试；
- 全仓库 compile-only 检查；
- `git diff --check`。
- 2026-08-10 真实 t01_t08 运行：读取 2 个 Codex 会话，提取 14 个 Fragment，归一为 1 个 ProjectGroup，写入 1 个 Project Markdown 和 index.md，退出成功。

尚未完成：

- Project 状态语义验收：同批已经出现授权 Decision 时，授权 Question 仍被保留；
- 瞬时项目状态被提取为 Knowledge 后，仍可能绕过 State Resolver 进入 Overview 或核心知识；
- 共享 byte-span Markdown Parser；
- 共享 byte-span Markdown Parser。
