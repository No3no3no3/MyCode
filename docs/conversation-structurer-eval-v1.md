# Conversation Structurer Live Eval V1

T08 当前验证真实模型能否调用 `ConversationStructurer`，把一个真实 Codex 窗口拆成一个或多个合法 `UnitFragment`，并为每个 Unit 判断 Destination Type。

## 测试资产

真实 Codex 片段位于：

```text
internal/workflow/processing/testdata/structurer-v1/destination_cases.json
```

Case 只保存会话、描述和至少应出现的一种 Destination Type，不约束已有笔记名称。

多目标窗口不再要求整体归为 Inbox。Structurer 应优先拆 Unit，例如：

```text
成本核算简历整理
+ 知识库配置分析
→ 两个 Project Unit
```

## Live 测试

```bash
go test -timeout 60m -count=1 \
  -run '^TestConversationStructurerDestinationLive$' -v \
  ./internal/workflow/processing
```

每个 Case 默认运行三次。每次运行会：

1. 为冻结 Fixture 补充确定性的 Provider MessageID；
2. 构建完整 Turn 和默认 Window；
3. 真实调用 `ConversationStructurer.Structure`；
4. 校验每个 `UnitFragment` 的公共契约；
5. 确认至少一个 Unit 命中期望 Destination Type；
6. 打印实际 Fragment JSON，供人工检查拆分、分类和内容提取。

当前不评测：

- 跨 Window overlap 去重；
- 跨会话 Unit Grouper；
- Evidence Note 更新；
- Destination canonical note 匹配；
- Record Synthesizer 和最终 Markdown 写入。
