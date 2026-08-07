# Markdown 知识库 V1 规范

本文档定义 T05 的稳定契约，供 Markdown Planner、Markdown Writer 和 Retriever 复用。

T05 只定义笔记类型、Section、模板和路径规则，不实现对话分析、更新规划、文件增量写入或知识检索。

## 1. 目录与路径

知识库固定使用以下目录：

```text
knowledge/
├── topics/
├── projects/
└── inbox/
```

映射关系：

| NoteType | 知识库根目录内的目录 | 用途 |
| --- | --- | --- |
| `topic` | `topics/` | 长期积累某个知识领域的理解 |
| `project` | `projects/` | 维护有目标、进度、决策和任务的项目 |
| `inbox` | `inbox/` | 暂存无法可靠归类的对话整理结果 |

`MarkdownUpdatePlan.FilePath` 和 `ProcessingReceipt.Writes[].FilePath` 始终保存相对 `knowledge/` 的逻辑路径，例如：

```text
projects/个人-ai-对话知识助手.md
```

它们不保存 `knowledge/` 前缀或机器上的绝对路径。真正访问文件时，再由文件系统层将知识库根目录与逻辑路径组合。

## 2. 固定 Section

业务代码只能使用稳定的 Section ID，不依赖中文标题，也不允许 Planner 自由创建 Section ID。

| Section ID | Project Heading | Topic Heading | Inbox Heading |
| --- | --- | --- | --- |
| `overview` | 项目概述 | 概述 | 摘要 |
| `knowledge` | 核心知识 | 核心知识 | 核心知识 |
| `decisions` | 已确定方案 | 不支持 | 决策 |
| `progress` | 当前进度 | 不支持 | 进度 |
| `tasks` | 下一步 | 不支持 | 任务 |
| `questions` | 待解决问题 | 待解决问题 | 待解决问题 |

固定顺序：

```text
Project: overview → knowledge → decisions → progress → tasks → questions
Topic:   overview → knowledge → questions
Inbox:   overview → knowledge → decisions → tasks → progress → questions
```

`Project + progress` 合法，`Topic + progress` 非法。

“已确定方案”与“下一步”也可以保留已经失效的 Decision 和已经结束的 Task，用状态区分历史记录。只有 `active` Decision 表示当前方案；`superseded` 表示被新方案替代，`revoked` 表示已撤销且没有替代方案；只有 `todo`、`in_progress` Task 表示当前下一步。

## 3. 空笔记模板

### Project

```markdown
# {项目名称}

## 项目概述

<!-- mycode:id=summary -->

## 核心知识

## 已确定方案

## 当前进度

## 下一步

## 待解决问题
```

### Topic

```markdown
# {Topic 名称}

## 概述

<!-- mycode:id=summary -->

## 核心知识

## 待解决问题
```

### Inbox

```markdown
# {对话标题或整理结果标题}

## 摘要

<!-- mycode:id=summary -->

## 核心知识

## 决策

## 任务

## 进度

## 待解决问题
```

`overview` 是 Section ID，`summary` 是该 Section 内摘要条目的固定 Item ID。三个模板都预置不可见的 `summary` 锚点，以便 Planner 使用 `replace + target_item_id=summary`，而不需要 Writer 对摘要做另一套定位规则。

模板不包含 YAML Frontmatter、SourceMeta、标签或双向链接。

## 4. 系统维护条目

每个系统维护的条目前只有一行 HTML 注释作为不可见标识。用户在 Markdown 预览中只看到普通笔记内容。

Knowledge：

```markdown
<!-- mycode:id=knowledge-82af31 -->
- Retriever 是 Assistant 获取个人知识的内部能力。
```

Decision：

```markdown
<!-- mycode:id=decision-8d47f6 status=active -->
- **决定**：顶层只保留 Processing 和 Assistant 两个 Workflow。
  - **原因**：Retriever 不需要成为独立 Workflow。
```

如果原对话没有明确说明 Reason，则不输出原因行，也不输出“原因未知”等占位文本。

Task：

```markdown
<!-- mycode:id=task-cd8231 status=todo -->
- [ ] 设计 Conversation Analyzer Schema。
```

Progress：

```markdown
<!-- mycode:id=progress-3a34c1 -->
- 完成 T05 Markdown 知识库规范和测试。
```

Question：

```markdown
<!-- mycode:id=question-62ad11 -->
- Planner 如何识别语义上相同但名称不同的 Project？
```

V1 状态与可见 Markdown 的映射：

| 对象 | 内部状态 | 可见形式 |
| --- | --- | --- |
| Decision | `active` | 普通决定，无额外标签 |
| Decision | `superseded` | 删除线，并显示“已替代” |
| Decision | `rejected` | 删除线，并显示“未采纳” |
| Decision | `revoked` | 删除线，并显示“已撤销” |
| Task | `todo` | `- [ ]` |
| Task | `in_progress` | `- [ ]`，并显示“进行中” |
| Task | `completed` | `- [x]` |
| Task | `cancelled` | `- [x]`、删除线，并显示“已取消” |

T05 只规定格式。具体条目渲染、状态同步和按 Item ID 增删改由 T10 Writer 实现。

Writer 后续必须遵守以下边界：

- 只自动修改带 `mycode:id` 标记的系统条目。
- 保留用户写入的无标记内容。
- 保留用户增加的未知 Section；未知 Section 不能成为 Planner 的写入目标。
- 固定 Heading 是结构契约；用户重命名后不再被识别为对应的系统 Section，Writer 不能根据相似标题猜测。
- 不依赖条目正文定位系统条目。

## 5. 文件名规范化

文件名由 Destination Name 确定性生成，只使用 Go 标准库：

1. 输入必须是有效 UTF-8，去除前后空白并转为 Unicode 小写。
2. 保留 Unicode 字母、数字和组合标记，因此中文可以原样保留；另外保留 `+` 和 `#`。
3. 空白、路径分隔符、点和其他标点折叠为一个 `-`，移除首尾 `-`。
4. 拒绝绝对路径、Windows 盘符路径，以及包含 `.` 或 `..` 路径段的输入。
5. 规范化结果为空或属于 Windows 保留文件名时返回错误，不使用 `untitled` 兜底。
6. 最终文件只允许位于对应 NoteType 的一级目录中，并使用小写 `.md` 扩展名。

示例：

```text
" 个人 AI 对话知识助手 " → 个人-ai-对话知识助手
"AI   Agent"              → ai-agent
"AI/ML"                   → ai-ml
"../outside"              → error
```

路径结果：

```text
topic   + "Redis"                       → topics/redis.md
project + "个人 AI 对话知识助手"          → projects/个人-ai-对话知识助手.md
inbox   + "2026-08-02 codex abc123"     → inbox/2026-08-02-codex-abc123.md
```

Inbox 的唯一名称由调用方提供，建议使用 Conversation ID，必要时附加日期。T05 不读取当前时间，也不生成随机 ID。

文件名规范化只能消除大小写、空格和非法字符等形式差异，不能判断“个人 AI 知识助手”和“AI 知识助手”是不是同一个项目。已有笔记匹配、语义别名和 canonical Destination Name 属于 T09 Planner。

当前路径校验是词法校验。T10 Writer 真正打开文件时，还需要防止符号链接将目标指向知识库目录之外。

## 6. Go API

实现位于 `internal/knowledge/markdown`，主要 API：

```go
GetNoteSpec(noteType NoteType) (NoteSpec, error)
SectionHeading(noteType NoteType, section MarkdownSection) (string, error)
ValidateSection(noteType NoteType, section MarkdownSection) error

NormalizeNoteName(name string) (string, error)
ValidateNoteName(name string) error
BuildNoteRelativePath(noteType NoteType, name string) (string, error)
ParseNoteRelativePath(relativePath string) (NoteType, error)
ValidateNoteRelativePath(noteType NoteType, relativePath string) error
BuildNotePath(root string, noteType NoteType, name string) (string, error)
ValidateNotePath(root string, noteType NoteType, target string) error

RenderEmptyNote(noteType NoteType, title string) (string, error)
```

`internal/knowledge/markdown` 是不依赖 Workflow 的基础规范包。`DestinationType` 到 `NoteType` 的转换由后续 Planner 在边界处显式完成并校验。

## 7. 后续任务边界

- T09 Planner：匹配已有 Topic/Project、确定 canonical Destination Name、生成 Inbox 唯一名、规划 Section 操作。
- T10 Writer：创建目录和文件、解析 Markdown、按 Item ID 更新条目、渲染状态、保留用户内容、原子写入和符号链接防护。
- T12：定义可安全写入 HTML 注释的 Item ID 字符规则，生成稳定 Item ID、处理幂等和保存 ProcessingReceipt；`summary` 只能作为 `overview` 的固定锚点。
- T13 Retriever：按固定 Note/Section 规范读取和检索 Markdown。
