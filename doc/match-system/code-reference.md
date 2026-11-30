# `matchsystem` 代码索引

范围是根包当前生产代码。规则的唯一配置入口是 `match-rule/v1` RuleJSON；子包的详细
符号索引见同目录下的 `contract`、`expression`、`fact`、`jsonstrict`、`prefilter` 和
`evaluation` 文档。

`client` 路由器及其共享规则和部署身份、物理节点更新、选择器和主要入口见
[Client Router 路由与选择器](client-router.md#主要入口)。

## 1. 公共类型与 facade

根包公开类型覆盖 Ticket/Match 别名、Fact facade、Provider、节点生命周期、候选评分、
Seed runtime、PhysicalNode 选择器和诊断指标。Evaluation 的 `CanJoinInput`、
`CanCompleteInput` 与 `Error` 属于 `pkg/matchsystem/evaluation` 子包，不在根包重复导出。

| 文件 | 主要符号 | 用途 |
| --- | --- | --- |
| `ticket.go` | `TicketID`、`Ticket`、`Match` | 指向 `common` 的类型别名；根包不创建第二套 Ticket |
| `fact_types.go` | `FactType`、`FactSpec`、`FactScope`、`Facts`、`ObjectFactWriter`、`FactValidator`、`TickProvider`、`ObjectProvider`、`MatchProvider` | 指向 `fact`/`common` 的别名，以及按 Tick/Object/Match 作用域区分的强类型自描述 Provider 接口 |
| `rule_config.go` | `CompileRuleJSON`、`CompiledRuleConfig`、`RuleConfigError` | 解析并编译 RuleJSON，分出内置算子与外部 Provider 负责的 Fact |
| `evaluation_runtime.go` | `CandidateScoreContext`、`CandidateScorer` | 候选评分的只读运行时上下文与回调 |
| `candidate_scorer_builtin.go` | `NewCandidateScorer`、`decodeCandidateScorerParams` | 统一解码内置评分参数，按评分类型完成校验并构造评分回调。距离评分按数组项校验精确键名，并报告带下标的错误路径 |
| `provider_descriptor.go` | `ProviderHandshakeError`、`ProviderHandshake*` 错误码 | Provider 启动自描述与 Contract 校验的结构化失败边界 |
| `typed_heap.go` | `typedHeapOperations[T]`、`typedHeap*` | 仅以具体类型参数运行的泛型堆操作，供候选排序、Seed 顺序和 Ticket 等内部索引复用 |
| `seed_order_weighted.go` | `latestOldestWeightedSeedOrderPolicy` | 按相对权重选择最新入池或等待最久的 Seed，跨轮记账并复用轮内去重 |
| `produce_metrics.go` | `ProduceMatchMetrics`、`ProduceMatchWithMetrics` | 基准和诊断专用的聚合阶段耗时与计数 |

评分上下文只有 `Seed`、`Candidate`、`Now`、Tick/seed/candidate Facts；它不暴露 Match
或 Match-scoped Fact。上下文中的 Ticket/Facts 是 owner goroutine 在同步回调期间提供的
borrowed read-only 视图，不能保留或修改。内置评分必须返回有限 `float64`。

RuleJSON 的 `runtime.candidateScoringLimitPerSeed` 限制每个 seed 参与评分的候选数量，
Prefilter 结果按 DocID 升序超过上限时直接截断；`candidateLimitPerSeed` 再限制评分池
中保留的 Top-L 数量。前者和后者的默认基准分别为 500 和 50。`maxPlayers` 控制组大小，
两个 attempt limit 控制单次调用和整轮的 seed 消耗；所有运行时字段在编译时转换为
LogicalNode 的内部预算。

## 2. LogicalNode 配置与 API

`logical_node.go` 定义 `LogicalNodeSpec`：

| 字段 | 必填/语义 |
| --- | --- |
| `Key` | 必须通过 `identity.LogicalNodeKey.Validate`；Rule 部分必须与 RuleJSON.ruleKey 一致 |
| `RuleJSON` | 唯一且完整的 `match-rule/v1` 配置，包含所有规则行为和运行预算 |
| `MatchFactProvider` | Contract 含由外部提供的 `scope: match` Fact 时必填。由宿主注入 `MatchProvider`，并通过 `Describe()` 自描述能力 |
| `FactProvider` | 可选；每次 `ProduceMatch` 至多创建一次 Tick 层，由宿主注入 `TickProvider`；接收 `TickFactInput`（包含 `Now` 和只读 `Node` 快照），Provider 通过 `Describe()` 返回能力 |
| `ObjectFactProvider` | 可选；有 Object Fact 时每个 Ticket/generation 至多执行一次，由宿主注入 `ObjectProvider`，通过 `ObjectFactWriter` 同步写入 slot；无 Object Fact 时不建 slot且不调用 |
| `MatchFactSnapshotMode` | `None`（默认，只返回 Tickets）或 `DeepCopy`（在 Match 中携带 detached Match/Object Facts） |

三个 Provider 入口均要求业务回调和 `Describe()` 位于同一个具体实现上；旧函数形回调
不能直接赋给 `LogicalNodeSpec`，应由宿主定义显式 typed wrapper。`FactProvider` 的输入只暴露值快照，不暴露 `LogicalNode`、Ticket 指针、Store 或可
重入方法。`LogicalNodeSnapshot.WaitingCount` 是 provider 调用时节点仍持有的 active
Ticket 数量；匹配尚未提交，因此本次 seed 仍计入该值。`Key` 和 `State` 可用于复用同一
个 provider 实例处理多个节点。

主要状态与方法：

| 符号 | 说明 |
| --- | --- |
| `LogicalNodeState` / `LogicalNodeReady` / `LogicalNodeDraining` / `LogicalNodeStopped` | 节点状态 |
| `NewLogicalNode(spec)` | 编译一份 RuleJSON，创建私有 Plan、谓词、评分器和 Seed 顺序实例 |
| `(*LogicalNode).Add(ticket)` | 校验 ID、深拷贝并写入 Prefilter；仅返回错误，DocID 不越过节点边界 |
| `(*LogicalNode).Remove(ticketID)` | 删除 Ticket、索引 posting 和 arrival entry；不存在返回 false |
| `(*LogicalNode).Get(ticketID)` | 返回 Ticket 深拷贝 |
| `(*LogicalNode).Len()` | 当前池大小 |
| `(*LogicalNode).BeginMatchRound(now)` | 重置 round 时间/预算，并启动 runtime-owned seed stream |
| `(*LogicalNode).ProduceMatch(ctx)` | 消费本轮 seed，最多返回一个 Match |
| `(*LogicalNode).ProduceMatchWithMetrics(ctx)` | 执行相同流程并返回聚合指标；仅用于基准和诊断 |

顶层错误包括 `ErrDuplicateRuleKey`、`ErrLogicalNodeNotFound`、
`ErrLogicalNodeNotReady`、`ErrLogicalNodeNotEmpty`、`ErrWrongPhysicalNode`、
`ErrOwnerMismatch`、`ErrNoLogicalNodeAvailable` 和 `ErrMatchRoundNotStarted`。
Provider 握手失败通过 `ProviderHandshakeError` 返回，并使用稳定的
`MISSING_PROVIDER`、`MISSING_DESCRIPTOR`、`INVALID_DESCRIPTOR`、`MISSING_FACT`、
`FACT_TYPE_MISMATCH`、`FACT_SCOPE_MISMATCH`、
`FACT_MAX_VALUES_MISMATCH` 或 `DUPLICATE_FACT` code。
Provider Descriptor 的 Fact 集合可以是 Contract 集合的超集；Provider-only 的额外合法 Fact
不会触发握手错误。没有 Contract Fact 的 scope 也可以保留合法的非空 Descriptor，且不会因此
产生 Contract 义务。

RuleJSON 配置 `factDerivation` 时，节点在装载时按名称组合内置与外部输出。
见[配置型 Fact 算子](reference/fact-derivation.md#外部-provider-的接入)。

## 3. PhysicalNode API

`physical_node.go` 的公开入口：

```go
type PhysicalMatchResult struct {
    LogicalNode identity.LogicalNodeKey
    Match       *common.Match
}

type PhysicalNodeRouteSnapshot struct {
    PhysicalNodeID identity.PhysicalNodeID
    LogicalNodes   []LogicalNodeDescriptor
}

type PhysicalNodeOption func(*PhysicalNode) error
func WithLogicalNodeSelector(selector LogicalNodeSelector) PhysicalNodeOption
func NewPhysicalNode(id identity.PhysicalNodeID, options ...PhysicalNodeOption) (*PhysicalNode, error)
```

| 方法 | 语义 |
| --- | --- |
| `ID()` | 返回物理节点 ID |
| `Load(ctx, spec)` | 创建并加载 LogicalNode；RuleID 在本物理节点内唯一 |
| `Reconfigure(order, replacements, selector)` | 由目标节点的 owner 协程原子更新逻辑节点列表。`order` 给出最终完整顺序，`replacements` 提供由 `NewLogicalNode` 创建的新增或替换实例。`selector` 为 `nil` 时沿用当前调度器 |
| `Add/Remove/Get(ctx, OwnerRef, ...)` | 校验 owner 后转发到目标 LogicalNode；Add 仅返回错误，DocID 不暴露 |
| `ClearTickets(ctx)` | 在 owner 协程中清空当前物理节点内所有逻辑节点的等待 Ticket，返回实际移除数量。复用 Ticket 删除路径更新索引与种子顺序 |
| `BeginMatchRound(ctx, now)` | 为所有 LogicalNode 预检后启动新的 runtime seed stream |
| `ProduceMatch(ctx)` | selector 选择可运行节点并执行一次匹配尝试 |
| `BeginDrain(ctx, key)` | 将目标 LogicalNode 标为 Draining |
| `Stop(ctx, key)` | 仅空节点可停止并从调度顺序删除 |
| `Describe()` | 按当前加载顺序返回状态和 TicketCount 快照 |
| `RouteSnapshot()` | 在节点 owner 协程中读取物理节点 ID 和按当前部署顺序排列的逻辑节点描述。返回独立切片，包含 Draining 部署和每个部署的等待 Ticket 数 |

宿主使用路由快照中的身份、状态和队列数构造路由发布，具体步骤见
[从物理节点快照发布路由](client-router.md#从物理节点快照发布路由)。

`Reconfigure` 按 `RuleID` 去重，按 `RuleID` 和 `PlacementID` 核对部署。每个替换实例都须在
`order` 中有对应项。列表中其余节点沿用原实例，列表外的旧实例从物理节点移除。调用方须独占待
发布的实例，成功时将其所有权交给目标物理节点，由宿主释放被移除实例关联的外部资源。校验失败时
目标节点和待发布实例均保持提交前的状态。

物理节点构造选项 `WithLogger`、`WithTimeline` 和逻辑节点 `Withdraw` 支持结构化录制。事件由 [timeline.go](../../pkg/matchsystem/timeline.go) 定义，接入方法见 [Go 接入指南](go-consumer.md#记录逻辑节点时间线)。

## 4. 选择器与 Seed 选择

`logical_node_selector.go` 提供 `LogicalNodeSelector`、`FuncLogicalNodeSelector`
和四个内建构造器：`NewRoundRobinLogicalNodeSelector`、
`NewSmoothWeightedRoundRobinLogicalNodeSelector`、`NewLargestQueueLogicalNodeSelector`、
`NewOldestWaitingLogicalNodeSelector`。选择器只返回 Key，不执行匹配；自定义选择器
收到包含所有节点（含不可选节点）的 `LogicalNodeSelectContext`，必须返回当前 Eligible
节点。

`typed_heap.go` 提供带具体元素类型的泛型堆操作，避免内部匹配状态通过
`container/heap` 的动态值接口流转。`seed_order.go` 实现 RuleJSON `seedSelection` 的内置顺序。`SeedOrderRuntime` 接收
Ticket 生命周期事件（`Add`/`Remove`），并通过 `BeginRound(limit)`、`HasNext`、`Next`
提供有界且本轮不重复的 TicketID stream；DocID 只属于 ticketStore/Prefilter。四种
内置策略各自维护所需的 arrival/list、heap 或 dense-array 状态，不在 BeginMatchRound
时全量物化候选：

Provider、Fact/JSON 数据和运行时状态字段保持具体类型。结构化错误 helper 仍接受
`format string, args ...any`（prefilter 保留原有 `...interface{}` 形式），以便直接格式化
错误消息并保留 `%w` wrapping；该变参只属于错误消息构造边界。

| 常量/配置 | 行为 |
| --- | --- |
| `arrival` | 按加入顺序 |
| `oldest` | `CreatedAt` 升序，同值按到达顺序 |
| `int64_priority` | 读取指定 Ticket `Int64Values`，升/降序；缺失值排后 |
| `random` | 使用 `randomSeed` 的确定性随机顺序 |

`CompileRuleJSON` 会校验类型、参数、方向和 Contract Attribute 绑定；未知类型、空字段或
错误类型会被拒绝。内置 runtime 通过同一 owner 串行接收 `Add`/`Remove` 生命周期事件，
保证 active TicketID 唯一；每轮由策略把已返回 entry 暂存，下一轮恢复仍 active 的 entry。
`int64_priority` 的 field 必须是 Contract 声明的 int64 Attribute；`random` 的
`randomSeed` 保证相同生命周期下的 stream 可重放。宿主在 `BeginMatchRound` 到本轮
`ProduceMatch` 消费结束期间不得调用 `Add`；新 Ticket 由宿主暂存，下一轮开始前投递。
核心不提供轮内 `Add` 的快照或延迟缓冲保证。
PhysicalNode 的 `OldestWaiting` selector 另从 ticketStore 的 live waiting heap 读取
最早 `CreatedAt`；该 heap 是跨策略的调度指标，不是 `SeedOrderRuntime` 的 seed 缓存。

## 5. 运行时私有辅助

`seed_evaluator.go` 内部的 `fact.Frame`、`topCandidates`、bounded Top-L selection、
`initializeMatchFacts` 和 `onJoinMatchFacts` 固定运行顺序；当 effective candidate
limit >= scoring limit 时，Top-L selection 走 append+sort，否则走 bounded heap；
`ticket_store.go` 的 `Commit` 负责成功 Match 的原子消费。
内置评分配置错误在 `CompileRuleJSON` 阶段返回结构化 RuleConfig error；运行时非有限
分数和评分错误分别以 `NONFINITE_SCORE`、`SCORER_ERROR` 结构化为 Evaluation error。
Provider error/cancel 相应为 `PROVIDER_ERROR`、`PROVIDER_CANCELED`。Provider panic 不被
捕获或转换，直接传播；Fact Provider 是宿主动态依赖，不写入规则文件。

实现链接：[LogicalNode 生命周期](../../pkg/matchsystem/logical_node.go)、
[匹配评估](../../pkg/matchsystem/seed_evaluator.go)、
[Ticket 生命周期](../../pkg/matchsystem/ticket_store.go)、
[PhysicalNode](../../pkg/matchsystem/physical_node.go)、
[选择器](../../pkg/matchsystem/logical_node_selector.go)、
[Seed 策略](../../pkg/matchsystem/seed_order.go)。
