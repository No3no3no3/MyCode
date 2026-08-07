# 知识沉淀管线改进规划 V1

> 状态:规划文档(未实现)
> 范围:从 `UnitFragment` 汇总到最终 Markdown 知识库落盘的尾部链路
> 参考:[Obsidian LLM Wiki 方法论](https://github.com/helloianneo/obsidian-ai-second-brain)(Karpathy LLM Wiki 模式)、[Second Brain](https://github.com/NicholasSpisak/second-brain)

## 1. 背景与差距

### 1.1 当前完整链路

```text
AI Conversation
  ↓ Conversation Reader
UnifiedConversation[]
  ↓ 6-Turn Window Builder(重叠 1 Turn)
Conversation Structurer(逐 Window)
  ↓ UnitFragment[](中间数据,带 quote 级证据引用)
全量汇总 → overlap 去重 → 同 Unit 归并(GroupUnitFragments)
  ↓ 检索已有 Evidence Unit Note
EvidenceNoteUpdater:append / replace / skip(靠 fragment_ids 登记表短路)
  ↓ Evidence Unit Notes(内部,markdown 形态)
RecordSynthesizer(逐 Unit 重述)
  ↓ Structured Knowledge Record(条目列表)
Markdown Planner → Writer
  ↓
knowledge/{topics,projects,inbox} 用户笔记
```

### 1.2 差距:条目列表 vs 结构化文章

当前管线最终产出是 **bullet list 式条目笔记**:

```markdown
# MySQL / 两阶段提交
## 核心知识
- redo log 属于 InnoDB 存储引擎
- binlog 属于 MySQL Server 层
- 两阶段提交:先 prepare,再写 binlog,最后 commit
```

期望产出是 **结构化文章**:

```markdown
# redo log 与 binlog 为什么需要两阶段提交
## 背景
redo log:InnoDB 存储引擎
binlog:MySQL Server 层,直接依次写入

## 为什么需要两阶段提交
情况 1:redo 成功,binlog 失败
情况 2:binlog 成功,redo 未确认成功
结果:主从不一致。

## 两阶段提交流程
第一阶段 Prepare:InnoDB 将事务置为 prepared,redo log 记录 prepare
  ↓
写入并持久化 binlog
  ↓
第二阶段 Commit:InnoDB 将事务正式提交

## 崩溃恢复
redo 中处于 prepared 状态
  ↓
检查 binlog 是否存在完整事务
  ↓
有完整 binlog → 提交;没有 → 回滚
```

**差距本质**:现有链路里 Structurer 是保守提取(刻意 Precision > Recall,防幻觉),Updater 是合并条目,Synthesizer 是重述条目——三个环节都是"清单维护者",**没有任何环节把事实组织成文**。

## 2. 现状问题清单

| 编号 | 问题 | 位置 | 严重度 |
| --- | --- | --- | --- |
| P1 | **证据链断裂**:Evidence Note 只存渲染后 markdown,quote 级证据引用在 updater 渲染时丢失;Synthesizer 输入是纯文本,最终记录无法追溯到原文 | `evidence_note_updater.go` → `record_synthesizer.go` | 高 |
| P2 | **无成文环节**:输出只能是条目列表,无法产出多级结构化文章 | `record_synthesizer.go` | 高 |
| P3 | **Related 语义恒空**:`Related` 只匹配同一 unit key 的笔记,而同一单元只有一份笔记,返回值恒为空;跨单元语义相关(MySQL索引 ↔ MySQL事务)完全缺失 | `evidence_note_store.go:104` | 中 |
| P4 | **软匹配能力弱**:Planner 目标笔记匹配仅用字符 bigram 相似度,无法识别语义同义 | `planner.go:393` | 中 |
| P5 | **无索引层**:`knowledge/` 下没有 Obsidian 式索引/MOC,知识检索依赖逐文件全文搜索 | 无 | 低(规模增长后转高) |

## 3. 总体路线(三阶段,逐阶段可交付)

| 阶段 | 内容 | 模型调用变化 | 交付物 |
| --- | --- | --- | --- |
| **一** | 主题级综合(成文)+ 证据链修复 | Synthesizer 环节升级为综合成文(调用次数不变) | 结构化文章产出;证据可追溯 |
| **二** | 索引层(MOC)+ 目录级相关 | 无新增调用 | `index` 目录页;Related 修正为目录级相关 |
| **三** | 可插拔相关检索(embedding) | target selection / Related 可选接向量检索 | `RelatedFinder` 接口 + 默认实现 + 向量实现 |

**原则**:
- 相关性判断做成**可插拔接口**,不绑定具体向量库;
- 阶段一、二不引入新依赖,全部 Go 标准库;
- 提取层(Structurer)阶段一**不动**,它的保守输出是"事实来源",成文层在其之上组织。

---

## 4. 阶段一详细设计:主题级综合(成文)

### 4.1 定位

**升级 `RecordSynthesizer`,职责从"重述条目"变为"把同主题事实组织成结构化文章"。** 输入输出契约升级,模型调用次数不变(仍每 Unit 一次)。

### 4.2 输入契约:条目骨架 + 源语料

综合环节的输入是两层——**事实骨架(条目)+ 源讨论语料(原始消息)**,不再是渲染后的 markdown。这来自三层模型:

| 层 | 内容 | 谁生成 | 形态 |
| --- | --- | --- | --- |
| **事实层** | 原子事实 + 证据引用 | Structurer(保守提取) | 条目:"redo log 属于 InnoDB 存储引擎" |
| **语料层** | 引用的原始讨论消息(提问、澄清、例子、类比、误区纠正) | 提取时从窗口附带 | `Context`:源消息全文 |
| **组织层** | 骨架 + 连接词 + 概述 | 综合环节(组织,不新增事实) | 文章 |

条目是"要点提纲"(防写偏),语料是"参考资料"(补细节),组织语言让文章连贯——三者缺一不可。文章要写得有深度,靠的是语料层,不是条目层。

**语料来源:A 附带为主,B 回源兜底**:

- **A(fragment 增加 `Context` 字段)**:Structurer 提取时,把每条知识引用的源消息全文顺手附进 fragment——原文在窗口里,提取时附带零成本;
- **B(合成时回源)**:旧 fragment、磁盘上历史笔记缺 `Context` 时,合成器按 evidence refs(`ConversationID` + `MessageID`)回源重读;
- 两个来源统一为 `SynthesisSource` 接口(与 `RelatedFinder` 同思路,可插拔):

```go
// SynthesisSource 按证据引用取回源消息全文。
type SynthesisSource interface {
    Messages(ctx context.Context, refs []SourceMessageRef) ([]SourceMessage, error)
}
```

**设计决策(为什么 A 为主)**:

- 会话是 append-only 的历史记录,消息**永不变更** → "旧数据缺 Context"不是数据缺陷,回源随时可补齐;
- A 的实际缺点只剩复制成本(fragment 变大、模型输入 token 变多),个人知识库规模下微不足道;
- A 换来自足性:即使将来清理旧会话文件,知识库语料仍完整(B 在此场景会失去语料);
- A 让合成阶段自包含:不需要为 Synthesizer 引入 Reader 依赖和按 MessageID 定位的新能力,实现更简单;
- B 保留作兜底:需要比提取时更宽的上下文时,可按引用动态扩展。

**配套:P1 证据链修复**

- Evidence Unit Note 改为**双形态**:
  - 结构化形态(`note.json`):条目数组,每条带 `id`、`content`、`evidence_ids`、`context`、`status` 等
  - 渲染形态(`note.md`):用户/调试可读,HTML 注释保留 `mycode:id` 与 `mycode:evidence` 标记
- `EvidenceNoteStore` 索引同时指向两种形态;fragment_ids 登记表机制保留不变
- 最终用户笔记同样在条目后保留 `<!-- mycode:id=... evidence=... -->` 注释,保证全链可追溯

### 4.3 输出契约:主题文件四级结构 + 单元级文章 Schema

**主题文件 = 四级结构**,H2 Category 由 Markdown Planner 分配(见下):

```markdown
# MySQL                                   ← H1 Topic,文件名 = destination.name
## 日志                                   ← H2 Category(Planner 分配)
### redo log 与 binlog 为什么需要两阶段提交  ← H3 Unit(挂 mycode:id 稳定 ID)
#### 为什么需要两阶段提交                 ← H4 Article Section(background)
#### 提交流程                             ← H4 process
## 事务                                   ← H2 Category
## 待解决问题                             ← 末节:跨单元 unresolved 问题(确定性聚合,无模型)
```

- topic 模板**不再包含概述与核心知识固定节**(知识库规范 V1 §2 的 topic 模板需要升级);
- 每个单元 H3 的内容 = 围绕该知识点、基于形成该单元的 turn 语料生成的**单元文章**,节渲染为 H4;
- 单元 H3 挂稳定 ID(unit 身份哈希),标题漂移不影响 Writer 按 ID 增量写入;
- 待解决问题末节由各单元的 unresolved Question **确定性聚合**(纯代码,无模型)。

**Category 由 Markdown Planner 决定(设计决策)**:

- 理由:Category 是"知识库组织"概念,Planner 是唯一通过 NoteCatalog 看得见现有知识库结构的环节——能基于现有 H2 格局决策"复用已有 category 或新建",跨批次自然收敛;综合器只看本批次单元,逐批独立决策会漂移;
- 落点:并入 Planner 已有的目标选择环节(模型调用,零新增调用次数),输入增加现有 topic 文件的 H2 category 清单(纯代码从 catalog 读取);
- 校验:已有 category 复用优先;新建 category 有上限(如 ≤8)且必须有 ≥1 个单元支撑;category 名规范化;
- 好处:category 不出现在中间契约(`StructuredKnowledgeRecord` 无新增字段),改动面最小。

模型输出**约束的结构化文章类型**(单元级,渲染到对应 H3 下):

```go
type Article struct {
    Title    string          `json:"title"`     // 单元标题(渲染为 H3)
    Summary  string          `json:"summary"`   // 单元概述段(可选)
    Sections []ArticleSection `json:"sections"` // ≤ 8 节,渲染为 H4
}

type ArticleSection struct {
    Heading      string            `json:"heading"`       // 节标题,如"两阶段提交流程"
    SectionType  SectionType       `json:"section_type"`  // 枚举,见下
    Content      []SectionContent  `json:"content"`
    EvidenceIDs  []string          `json:"evidence_ids"`  // 支撑本节的事实 id
}

type SectionContent struct {  // 按 SectionType 对应不同字段
    Type      ContentType `json:"type"`     // paragraph / bullet / step / table_row / callout
    Text      string      `json:"text"`     // paragraph / bullet / callout 用
    Step      string      `json:"step"`     // step 用:"InnoDB 将事务置为 prepared"
    Result    string      `json:"result"`   // step 的可选结果:"redo log 记录 prepare"
    Compare   [][2]string `json:"compare"`  // table_row 用:"MySQL 索引" ↔ "MySQL 事务"
}
```

`SectionType` 枚举(封闭,验证器只认这些值):

| 类型 | 用途 | 对应你的 redo log 例子 |
| --- | --- | --- |
| `background` | 组件/概念定义 | "redo log:InnoDB 存储引擎" |
| `scenarios` | 失败场景/案例分析 | "情况 1:redo 成功,binlog 失败" |
| `process` | 分步流程(step 数组,支持箭头渲染) | "Prepare → 写 binlog → Commit" |
| `decision` | 条件分支(决策树) | "有完整 binlog → 提交;没有 → 回滚" |
| `comparison` | 对比表 | — |
| `takeaway` | 结论/要点 | — |

**为什么这样设计**:
- 枚举封闭 → 确定性校验可行(同 analyzer/structurer 的哲学);
- step 数组天然支持你的"箭头流程图"表达(渲染层把 step 列表连成 `↓`);
- 每条事实引用 evidence id → 幻觉被结构性限制;
- 节数上限(≤8)防止模型发散成自由写作。

**证据规则:事实句 vs 组织句**(配套三层模型):
- 事实性句子(结论、组件定义、流程步骤、对比断言)→ 必须引用输入事实集的条目 evidence id;
- 组织性句子(节引言、过渡句、连接词、概述语言)→ 不需要证据,但不得引入新事实;
- 校验:文章引用的 id 必须存在于输入事实集;规范化后事实句与所引条目内容的语义重叠 ≥ 阈值;
- 语料层消息是组织素材的来源:澄清过程、例子、类比可以从语料中还原,但还原出的句子仍须可追溯到所引消息。

### 4.4 Prompt 要点(相对现有 Synthesizer prompt 的变化)

- 定位:"把给定的可信事实组织成一篇结构化文章",**不得新增事实、不得改写事实语义、不得补外部知识**;
- 术语一致性:同一概念全文使用同一名称(可从输入事实中出现频次最高的表述选择);
- 结构先于内容:先定 section 骨架(背景 → 场景 → 流程 → 决策 → 结论),再填充;
- 保留对话主要语言;
- 只返回符合 Schema 的 JSON。

### 4.5 触发条件与 destination 分流(何时成文,何时保持清单)

成文按 **Destination 形态**分流——**结构化文章只属于 topic;project 是状态文档,不是叙事文章**:

| Destination | 笔记形态 | 成文范围 |
| --- | --- | --- |
| `topic` | **四级结构**:`{destination.name}.md`,Category = H2(Planner 分配),Unit = H3,节 = H4 | 每单元成文:rich 单元叙述化(Article),thin 单元条目清单 |
| `project` | **状态文档**(固定模板,见知识库规范 §2) | 唯一成文点 = **项目概述**段落;核心知识可选局部文章化;方案/进度/任务/问题**保持结构化条目 + 状态**,绝不叙述化 |
| `inbox` | 清单 | 不成文 |

**为什么 project 状态区绝不叙述化**:Decisions/Tasks/Progress 是结构化状态事实,更新需要的是精确的 add/replace/delete 操作;叙述性重写会丢状态、引歧义。项目概述是唯一需要综合文字能力的 section(复用 Article Schema 的 summary 能力)。

**topic 内容模式选择**(单元级,成本与噪声控制,先用常量后调优):
- Knowledge 条目 ≥ 3 **或** 跨 ≥ 2 个窗口/会话 → 叙述化(单元内 Article,节渲染 H4);
- 不足阈值 → 该单元保持条目清单形态(不调用成文环节,清单同样落在 H3 下,带 evidence 注释)。

**project overview 生成时机**:同一 project 单元新增了 Decisions/Tasks/Progress 或 Knowledge 时,随笔记更新一起综合 overview。

### 4.6 增量策略(跨批次累积)

- **初始版本:全量重写**——输入 = 该主题全部事实(条目 + 语料)+ 旧文章结构,模型重新组织。个人知识库单主题事实量可控(每主题数十条以内),全量重写简单且避免"新事实插入哪节"的局部决策问题;
- 预留优化(不实现):事实量超阈值后,允许只对新增事实做"插入 + 局部重组"。

### 4.7 效果对照验收

以 testdata 的 Go 回调/闭包用例为例,期望最终产出(**注意与提取条目对比:澄清过程、类比、例子来自语料层;四级结构**):

```markdown
# Go                                   ← H1 Topic(destination.name)
## 函数                                 ← H2 Category(Planner 分配)
### 回调函数与闭包                       ← H3 Unit
#### 背景                               ← H4 Article Section
回调函数作为参数传入函数,由函数在遍历过程中调用……

#### 传入 vs 调用
回调函数只传入一次,但可以调用多次:缓存有多少条匹配数据,就调用多少次。
"注册"是常见误解:更准确的说法是"传入并立即用于本次遍历",不是长期注册。

#### 生命周期
遍历结束后 iterate 不会保存回调函数;闭包可访问并修改外部变量……

## 待解决问题
- 闭包捕获循环变量时如何避免共享引用?
```

### 4.8 project 落地效果样例(验收参照)

project 笔记 = 状态文档,以本项目自己的对话为例:

```markdown
# 个人 AI 对话知识助手

## 项目概述
从 AI 对话中沉淀个人知识的系统:读取 Codex/Claude 会话,
分析成结构化记录,以 Markdown 形式持久化到知识库。
当前处于 T07-T08 阶段,两阶段 Analyzer 与 Structurer 已实现。

## 核心知识
- 证据必须可追溯:每条知识条目带 quote 级引用,防幻觉污染
- 两阶段优于单阶段:证据提取与最终综合分离,可独立升级
- 确定性校验兜底:模型输出必须过封闭枚举 Schema 才能落盘

## 已确定方案
- **决定**:采用两阶段 Analyzer(证据提取 → 最终综合)  [active]
- **决定**:持久化用 Markdown 文件,不用数据库              [active]

## 当前进度
- 完成 T05 Markdown 知识库规范
- 完成 T07 两阶段 Analyzer
- 完成 T08 Conversation Structurer + Unit Grouper

## 下一步
- [ ] T10 Markdown Writer(按 Item ID 增量写入)
- [ ] 主题级综合成文(讨论细节还原)

## 待解决问题
- Structurer 如何稳定区分 Decision 与普通讨论?
- 旧知识和新知识冲突时如何解决?
```

要点:概述保留(状态文档的概述是**状态综合**,不同于 topic 已移除的知识概述);方案/进度/任务/问题都是结构化状态条目 + status;核心知识区内的单元同理用 H3(挂稳定 ID);状态区随会话增量更新,概述随状态变化重写。

---

## 5. 阶段二:索引层(MOC)+ 目录级相关

### 5.1 索引结构(Obsidian 式,纯代码维护)

`knowledge/` 下增加索引文件,由管线在每次批量处理结束时**确定性更新**:

```text
knowledge/
├── index.md              # 全局索引:MOC 列表 + 各笔记一句话描述 + 状态
├── topics/
│   ├── mysql.md          # "MySQL 知识树"目录页:链接到 索引.md、事务.md、两阶段提交.md
│   ├── go.md
├── projects/
└── inbox/
```

索引内容:目录页 = 标题 + 链接列表(`[[笔记名]]` 语义)+ 状态标记(维护中/稳定/已归档)。

### 5.2 索引怎么建

- 目录页(mysql.md)由**代码级规则**维护:同前缀 Unit(单元标题含公共主题词)归入同一目录页;
- 全局 index.md 由管线列出全部笔记 + 目录页 + 更新计数;
- 不调用模型(索引是确定性产物,模型只管内容,不管组织骨架)。

### 5.3 Related 语义修正(接 P3)

- `Related` 从"同 unit key"改为**目录级相关**:同目录页/共享主题前缀的笔记集合;
- 纯代码实现(前缀匹配 + 目录页 membership),不做语义判断——语义判断留给阶段三;
- `RecordSynthesizer` 校验随之调整:允许跨单元输入,但必须标注来源 Unit 的 evidence。

---

## 6. 阶段三:可插拔相关检索(embedding)

### 6.1 接口设计(现在只定义接口,不实现向量)

```go
// RelatedFinder 找到与目标单元语义相关的已有笔记/单元。
type RelatedFinder interface {
    Find(ctx context.Context, destination Destination, unitTitle string, limit int) ([]RelatedHit, error)
}

type RelatedHit struct {
    NoteID    string
    Score     float64
    Reason    string // 命中原因,供审计:keyword | embedding | prefix
}
```

- 默认实现 `PrefixRelatedFinder`:复用阶段二的目录级规则,Score=1.0,Reason=prefix;
- 向量实现(将来):embedding 索引,可独立部署,通过同一接口替换;
- Planner 的 `selectNoteTarget` 也改为经 `NoteMatcher` 接口调用(现有 bigram 相似度为默认实现,向量为可选实现)。

### 6.2 向量库选型(阶段三时才决定)

| 选项 | 形态 | 备注 |
| --- | --- | --- |
| `sqlite-vec` / `sqlite-vss` | SQLite 扩展,文件型 | 与"文件即数据库"哲学一致,零服务 |
| `qdrant` / `milvus` | 独立服务 | 规模更大时 |
| embedding 来源 | 本地模型或 API | 独立于本项目决策 |

不提前绑定:接口 + 默认实现先行,向量作为替换实现。

---

## 7. 阶段一实现要点(供将来动手时参考)

- **文件改动**:
  - `conversation_structurer_types.go` / `unitFragmentsFromRaw`:fragment 增加 `Context` 字段(提取时附带引用源消息全文,含长度上限)
  - 新增 `synthesis_source.go`:`SynthesisSource` 接口 + 默认回源实现(按 `SourceMessageRef` 读会话文件并过滤 MessageID)
  - `record_synthesizer.go`:输入改为"条目 + 语料"(经 `SynthesisSource`),输出改为 `Article`(或新增 `article_synthesizer.go`,保留旧 Synthesizer 作 fallback)
  - `evidence_note_updater.go` / `evidence_note_store.go`:Evidence Note 双形态(结构化 + 渲染),新增 `renderArticleNote` 渲染文章形态
  - 新增 `article_schema.go`(Schema)、`article_validate.go`(封闭枚举 + evidence 校验 + 事实句/组织句规则)、`article_prompt.go`
  - `main.go`(examples/t01_t08):按 destination 分流(topic 成文 / project 状态文档 / inbox 清单)+ 触发阈值
  - **知识库规范升级**:`knowledge-base-v1.md` §2 topic 模板移除概述/核心知识固定节,改为"Category H2 序列(下挂 Unit H3 + 节 H4)+ 待解决问题末节";topic 文件渲染 = `{destination.name}.md`,Unit H3 挂稳定 ID(unit 身份哈希);project 模板不变(概述保留,核心知识区内单元 H3 化)
  - **Planner 扩展**:目标选择环节输入增加"现有 topic 文件 H2 category 清单"(catalog 读取),输出 category 归属;校验:复用优先、新建上限(≤8)、名称规范化;`StructuredKnowledgeRecord` 无新增字段
  - Writer(未来 T10):按 H3 单元节块增量更新,标题漂移时按稳定 ID 定位
- **测试**:
  - Schema 封闭性:非法 section_type/content_type 被拒
  - evidence 追溯:每段引用的 id 必须存在于输入事实集
  - 端到端:redo log 两阶段提交用例(构造多窗口 MySQL 会话)→ 期望结构:background/scenarios/process/decision 四节
  - 触发条件:阈值边界用例(2 条知识 → 清单;3 条 → 成文)
- **版本化**:新增 `ArticleSynthesizerVersion = "article-synthesizer-v1"`;记录契约版本(沿 `analysis_version` 惯例)

## 8. 验收标准(每阶段)

### 阶段一
- [ ] 单主题跨窗口会话 → 产出 `{destination.name}.md` 四级结构(Category H2 / Unit H3 / 节 H4),非条目列表
- [ ] 每个单元 H3 内容由形成该单元的 turn 语料生成(澄清/例子/类比可见),事实句可经 HTML 注释追溯到 source + quote
- [ ] H3 挂稳定 ID:同一单元跨批次标题漂移,Writer 按 ID 定位不重写
- [ ] Category 由 Planner 分配:复用现有 H2 优先,新建有上限且有单元支撑
- [ ] 内容模式选择生效:低密度单元保持清单,不额外调用模型
- [ ] 待解决问题末节由各单元 unresolved 问题确定性聚合
- [ ] 现有测试全部通过(Synthesizer 契约升级需同步更新测试)

### 阶段二
- [ ] 批量处理后 `knowledge/index.md` 与目录页存在且内容确定
- [ ] `Related` 返回目录级相关笔记(不再恒空)
- [ ] 全部纯代码,无模型调用

### 阶段三
- [ ] `RelatedFinder` 接口 + 默认实现落地,向量实现可在不触碰其余代码的情况下替换
- [ ] target selection 走 `NoteMatcher` 接口

## 9. 非目标(明确不做)

- 不引入向量库持久化(阶段三之前)
- 不做聊天级 RAG(检索问答是 Retriever 的事,与沉淀管线解耦)
- 不改 Structurer 提取层(阶段一);提取层升级(如更长的知识条目)另立文档
- 不做双链解析/图视图(Obsidian 式 `[[链接]]` 语法在 V1 不渲染,阶段二索引用纯文本链接)
- 不做用户自由编辑笔记与系统条目的冲突处理(属 T10 Writer 边界)

## 10. 后续任务边界

- T10 Writer:文章形态渲染、step 箭头、HTML 注释 `evidence` 标记解析
- T12:Item ID 规则扩展(article section id)
- T13 Retriever:按文章结构检索(节级引用)
