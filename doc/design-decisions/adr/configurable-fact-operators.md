# 通用 Fact 算子与配置型 Provider

- 状态：提议
- 日期：2026-11-30
- 范围：RuleJSON、匹配核心、Go 宿主、模拟器及规则回放

## 目标

规则作者通过配置选择输入属性、计算参数和输出 Fact，复用外部 Provider 提供的算子。例如，
把最大值的输入从 `AINum` 换到另一个 `int64` 属性，或修改黑名单失效时长，只需修改配置。
MatchSystem 负责解析和校验通用配置结构，并将计划交给宿主注入的编译器绑定为现有 Provider。
算子实现、算子目录及注册逻辑由核心包之外的 Go 或 Python Provider 实现持有。

本次落地顺序分两步。先用现有 Python Provider 接口实现并验证业务规则，作为通用算子验证时的
行为基准。本提案描述第二步的配置合同和代码改动。

## 规则作者如何使用

1. 在 `contract.attributes` 和 `contract.facts` 声明字段类型、Fact 作用域和集合容量。
2. 在可选的 `factDerivation` 段选择生成方式。计划按 `tick`、`object`、`match` 分组。
   每个启用的作用域应覆盖该作用域在 Contract 中声明的全部 Fact。
3. 在 Prefilter 和 Evaluation 中按现有的 `tick_facts`、`seed_facts`、`candidate_facts`、
   `match_facts` 引用结果。分差容差、黑名单双向判定、人数上限和开局条件留在原有规则段。
4. 将这份规则加载到已经接入算子实现的 Go 宿主或模拟器。核心解析计划，宿主注入的编译器
   解析各算子的参数并构造 Provider。规则库导出时一并保存计算参数。

以下是拟议的 `factDerivation` 段。`90000` 毫秒仅用于展示参数形状。

```json
{
  "schemaVersion": "fact-derivation/v1",
  "tick": [
    {"output": "blacklistExpireAfterMs", "op": "int64_constant", "params": {"value": 90000}}
  ],
  "object": [
    {"output": "waitingTime", "op": "elapsed_since_created_at", "params": {}},
    {
      "output": "effectiveBlackList",
      "op": "uint64s_expire_after_wait",
      "params": {
        "input": {"source": "ticket_attribute", "name": "BlackList"},
        "after": {"source": "tick_fact", "name": "blacklistExpireAfterMs"}
      }
    }
  ],
  "match": [
    {"output": "realCount", "op": "count_tickets", "params": {}},
    {
      "output": "maxAINum",
      "op": "int64_max",
      "params": {"input": {"source": "ticket_attribute", "name": "AINum"}}
    },
    {
      "output": "playerIDs",
      "op": "uint64s_union",
      "params": {"input": {"source": "ticket_attribute", "name": "PlayerID"}}
    },
    {
      "output": "activeBlackLists",
      "op": "uint64s_union",
      "params": {"input": {"source": "object_fact", "name": "effectiveBlackList"}}
    }
  ]
}
```

## 外部算子及执行语义

下表是业务侧计划提供的第一批算子，用于对齐现有 Python Provider 的行为。每个算子的
`params` 格式及语义由实现方定义。不同宿主可以注入不同目录，规则装载时检查所需算子是否齐全。

| 作用域与算子 | 初始化或每次取值 | 成员成功加入后 |
| --- | --- | --- |
| Tick `int64_constant` | 返回配置里的 `int64`，每次 `ProduceMatch` 获取一次 | 沿用本次 Tick 快照 |
| Object `elapsed_since_created_at` | `max(0, 本轮 Now - Ticket.CreatedAt)`，溢出时饱和到 `MaxInt64` | 读取此票在本次 `ProduceMatch` 中已物化的结果 |
| Object `uint64s_expire_after_wait` | 等待时间严格大于非负 `after` 时输出空集合，否则输出输入集合。两项时间值使用相同单位 | 读取候选自己的有效集合 |
| Match `count_tickets` | 种子计 `1` | 加 `1`，溢出时报错 |
| Match `int64_max` | 取种子的输入值，支持负数 | 取旧最大值和候选输入的较大值 |
| Match `uint64s_union` | 取种子输入的去重集合 | 对旧快照与候选输入做并集并去重 |

`ticket_attribute` 绑定当前票据的属性，`tick_fact` 读取当前 Tick 快照，`object_fact` 在
Match 阶段读取当前票据的 Object Fact。Match 初始化将「当前票据」解析为种子，`OnJoin`
解析为本次成功加入的候选。第一版只允许表中有明确语义的依赖方向。每个 Match 算子用上一次
快照中同名的输出增量更新，`OnJoin` 返回完整的 Match Fact 快照。集合输出即使为空也要保留键。

同一个作用域由一个 Provider 负责。某作用域启用计算配置时，节点装载注入的编译器所构造的 Provider。
同一作用域如果还直接绑定了一个 Provider，装载失败并指向冲突配置。未启用计算配置的作用域
继续从现有宿主绑定取得数据。由配置型 Provider 自描述它实际编译出的输出，并通过当前
名称、类型、作用域、`maxValues` 的握手校验。

## 编译、执行和回放边界

- 核心 `CompileRuleJSON` 严格解析 `factDerivation` 的版本、作用域和 `output`、`op`、`params`
  外壳。拒绝未知外层字段、重复或未声明的输出、作用域错配，以及已配置作用域内遗漏的
  Contract Fact。核心保留 `op` 和 `params`，用于指纹及后续绑定。
- 装载阶段，核心把规范化计划、Contract 和 `maxPlayers` 交给宿主注入的计划编译器。外部
  编译器通过自身目录解析 `op`，校验具体参数、输入来源和类型、依赖关系，以及输出容量。
  对并集可用 `maxPlayers × 单票来源容量` 推导上限，采用安全算术。缺少编译器、未知算子或
  无效参数都在发布节点前报错，错误应指向规则中的对应算子。配置验证入口也复用这一绑定步骤。
- 从编译结果生成按类型绑定的只读操作序列。Object 输出继续写入现有可复用 slot；Match
  复用完整快照和单 owner 串行流程。每票按原有 generation 缓存，每次成功加入才更新 Match
  聚合。运行时遇到缺值或超出声明容量时返回明确错误，集合保留完整业务语义。集合复制和
  并集成本随实际成员数和名单大小增长，需要由基准覆盖。
- `factDerivation` 按 RuleJSON 的规范化规则进入整体指纹。时间线的 `stream_start` 已记录
  原始 RuleJSON。回放宿主用同一版本的外部编译器和目标规则，在隔离实例中重新创建 Provider。
  Provider 身份版本表示算子的实现契约，计算参数在规则里留痕。同规则复现关注规则指纹及
  算子版本一致性，替代规则回放记录所使用的目标配置，并检查 Contract 和 Provider 兼容性。
  缺少所需外部实现时报告不可重建。Python 基准与新 Provider 的等价性使用相同输入独立对跑验证。

## 匹配核心需要改哪里

| 位置 | 实施内容 |
| --- | --- |
| [`pkg/matchsystem/rule_config.go`](../../../pkg/matchsystem/rule_config.go) | 增加可选 `factDerivation` 的通用结构解析、Contract 输出声明校验和整体指纹。`CompiledRuleConfig` 保留不可变计划。 |
| [`pkg/matchsystem/logical_node.go`](../../../pkg/matchsystem/logical_node.go) | 在 `LogicalNodeSpec` 增加可选计划编译器注入点。节点装载时调用它构造对应的 Provider、处理绑定冲突，随后执行现有握手。 |
| [`pkg/matchsystem/fact_types.go`](../../../pkg/matchsystem/fact_types.go) 与 [`fact/provider.go`](../../../pkg/matchsystem/fact/provider.go) | 设计最小编译器接口，使其返回现有的 `TickProvider`、`ObjectProvider`、`MatchProvider`。运行时回调继续使用现有 Tick 输入、对象 Writer 和 Match 快照。 |
| [`pkg/matchsystem/seed_evaluator.go`](../../../pkg/matchsystem/seed_evaluator.go) 与 [`fact/frame.go`](../../../pkg/matchsystem/fact/frame.go) | 作为集成测试边界验证初始化、拒绝候选、增量更新和缓存。计算通过 Provider 回调运行。 |

算子的注册表、参数 Schema、类型化执行器和 `count`、`max`、`union`、等待过期等具体实现在
核心包之外。外部 Go Provider 可以复用现有的公开类型和工具，Python Provider 可继续通过
Worker 协议提供 Fact。

## 宿主接入与实施验收

- **Go 宿主**在外部 Provider 库注册需要的算子，将库提供的计划编译器和 RuleJSON 一起注入
  `LogicalNodeSpec`。根据计划启用的作用域，编译器返回对应 Provider。节点加载后通过
  `ProviderDescriptors()` 检查实际绑定，通过 `MatchFactSnapshotModeDeepCopy` 观察最终聚合值。
- **规则协议和模拟器**新增 `api/schema/fact-derivation/v1.schema.json`，由 `match-rule/v1`
  引用。Schema 定义通用外壳，算子 ID 和参数能力由编译器提供。同步规则验证、表单及规则库
  导入导出。`internal/simulator` 的节点构造和回放路径注入同一外部实现，按计划作用域选择
  Provider；计划验证应区分通用结构检查与实际绑定检查。现有 Python Worker 仍可显式绑定，
  如需让 Python 执行此计划，再由宿主适配将计划传入 Worker。
- **先做核心解析与绑定，再接首个外部算子库和模拟器。** 核心测试用注入的测试算子验证
  结构、作用域冲突和 Provider 握手；外部实现测试覆盖参数、来源类型、容量和阈值边界。
  集成测试用本地 Python Provider 作对照，比较相同票据、逻辑时间和成组尝试产生的 Object
  Fact、Match Fact 和成员选择。验证一份配置只改输入字段或阈值时，更新后的规则能
  校验、导入、导出和回放。性能对比覆盖 Object 缓存命中和接近上限的黑名单并集。

现有接口与协议见 [Match Fact Provider](../../match-system/reference/match-fact-provider.md)
和 [Python Provider 接入](../../simulator/python-provider.md)。
