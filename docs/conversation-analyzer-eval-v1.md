# Conversation Analyzer Destination Eval V1

本文定义 T08 当前保留的 Destination 分类闭环。通用综合语义套件已经删除；当前只评测 Analyzer 能否正确判断 `project`、`topic`、`inbox`。

## 测试资产

首批 Case 全部来自真实 Codex 对话，冻结在：

```text
internal/workflow/processing/testdata/analyzer-v1/destination_cases.json
```

Case 只保存：

```go
type analyzerDestinationCase struct {
    ID           string
    Description  string
    Conversation UnifiedConversation
    Expect       analyzerDestinationExpectation
}
```

数据中不保存 `origin`、`tags`、`severity`、`required_passes`，也不保存 Summary、Name 或内容集合断言。

## 分类规则

```text
project
  明确推进项目、代码库或交付目标；
  或包含已确定方案、持久任务、已发生进度。

topic
  围绕可长期积累的连贯知识领域；
  没有项目执行、里程碑或交付语义。

inbox
  上下文不足、目标无法可靠判断；
  或多个互不相关目标混杂且没有单一主目标。
```

缺少 canonical note name 不能单独成为 Inbox 的理由。

## 真实 Case

```text
Project：T07 Analyzer 方案与模型能力层持续设计
Project：T06 Codex 与 Claude Code Conversation Reader 进入实现
Topic：Go 回调、函数值和闭包的连续学习窗口
Topic：跨存储重复处理与幂等性
Inbox：连续窗口从 OTA 代码与简历切换到 Codex Skill 更新
Inbox：连续窗口从成本核算简历整理切换到知识库配置任务
```

Conversation Title 可以作为 Destination 路由提示，但不能作为 Knowledge、Decision 等事实证据。

## 断言范围

每次 Analyzer 成功返回后，评测器先调用 `StructuredConversationRecord.Validate()`，保证结果满足 T04 公共契约；随后只比较：

```text
record.Destination.Type
```

以下内容不参与分类得分：

```text
Destination.Name
Title
Summary
Knowledge
Decision
Task
Progress
Question
```

这不代表这些字段不重要，只表示当前 T08 先单独把 Destination 分类做稳定。

## 真实模型测试

```bash
go test -timeout 60m -count=1 \
  -run '^TestAnalyzerDestinationAccuracyLive$' -v \
  ./internal/workflow/processing
```

运行配置位于 `analyzer_destination_live_test.go`：

```go
const (
    analyzerDestinationRuns = 3
    analyzerDestinationCaseID = ""
)
```

T08 不再提供独立静态测试。Live 测试启动时会先严格解析 JSON、校验 Case ID、Codex
来源和 `UnifiedConversation`，并确认 Project、Topic、Inbox 各有两个 Case；随后构造当前
Runtime 模型，通过两阶段 `Analyzer.Analyze` 真实调用 `StructuredGenerator`。

每个 Case 默认运行三次，当前门禁要求三次全部分类正确。该测试会调用真实模型 API，可能产生费用。

## 当前边界

本套件暂不评测：

- Summary、Knowledge、Decision、Task、Progress、Question 的准确率；
- Destination.Name 和已有笔记的匹配；
- T09 的 canonical note 匹配与歧义 Inbox fallback；
- Claude Code 对话；
- 跨模型排行榜和历史结果数据库。
