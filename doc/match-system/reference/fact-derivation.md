# 配置型 Fact 算子

`match-rule/v1` 的可选 `factDerivation` 段让核心通过内置算子计算 Tick、Object 或 Match Fact。
在 `contract.facts` 声明每项输出的名称、类型、作用域和集合容量，然后在原有的预筛选和评估
表达式中引用结果。配置与规则一起装载、导出和记录到时间线。

## 配置示例

下面是 `factDerivation` 段的内容。示例中的属性 `Score`、`AINum`、`PlayerID`、`BlackList`
及所有输出应在同一份 Contract 中声明。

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
    {"output": "maxAINum", "op": "int64_max", "params": {"input": {"source": "ticket_attribute", "name": "AINum"}}},
    {"output": "totalScore", "op": "int64_add", "params": {"input": {"source": "ticket_attribute", "name": "Score"}}},
    {"output": "playerIDs", "op": "uint64s_union", "params": {"input": {"source": "ticket_attribute", "name": "PlayerID"}}},
    {"output": "activeBlackLists", "op": "uint64s_union", "params": {"input": {"source": "object_fact", "name": "effectiveBlackList"}}}
  ]
}
```

至少配置一个作用域，每个出现的数组至少包含一项。每项包含 `output`、`op` 和 `params` 对象。
只需配置想交给内置算子计算的 Fact。

## 算子

| 作用域 / 算子 | 参数与结果 |
| --- | --- |
| Tick `int64_constant` | `value` 是 `int64`，作为每次 `ProduceMatch` 的 Tick Fact。 |
| Object `elapsed_since_created_at` | 空 `params`。返回 `max(0, Now - Ticket.CreatedAt)`，上溢时饱和到 `MaxInt64`。 |
| Object `uint64s_expire_after_wait` | `input` 来自 `uint64s` 票据属性，`after` 来自非负 `int64` Tick Fact。等待时间严格超过阈值后返回空集合。阈值与轮次时间使用相同单位。 |
| Match `count_tickets` | 空 `params`。种子计 `1`，每接受一张票加 `1`。 |
| Match `int64_max` | 种子初始化为其 `int64` 输入，每次加入后取旧值和候选输入的较大值。 |
| Match `int64_add` | 种子初始化为其 `int64` 输入，每次加入后加上候选输入。支持负值，溢出时报错。 |
| Match `uint64s_union` | 初始化为种子输入的去重集合，每次加入后合并候选输入。配置输出容量须覆盖输入容量与 `maxPlayers` 推导的上界。 |

Match 算子的 `input` 可以引用 `ticket_attribute` 或 `object_fact`。初始化时读取种子，
更新时读取成功加入的候选。Object Fact 可以消费同一 `ProduceMatch` 中的 Tick Fact，
Match 可以消费当前票的 Object Fact，来源可以是内置算子或外部 Provider。

## 外部 Provider 的接入

同一作用域可以有内置输出和外部输出。`CompiledRuleConfig.ExternalFactSpecs()` 列出外部部分，
宿主仍通过 `LogicalNodeSpec` 的三个 Provider 字段注入实现。外部 Provider 的 `Describe()`
要覆盖其负责的声明。同名归属在节点装载时报错。

混合 Match Provider 的 `Initialize` 和 `OnJoin` 返回外部部分的全部字段。`OnJoin` 读取的
`MatchFactsBefore` 仍是加入前的完整快照，两部分产物合并后一次性提交。匹配和观测只消费
合并结果。没有外部负责的 Fact 时可以直接装载使用内置算子的规则。

模拟器可继续使用场景的 `pythonProvider` 绑定。Worker 的握手和业务输出按其负责的 Fact
校验。场景 `tickFacts` 可以给外部 Tick Provider 提供静态值；通过 `int64_constant` 生成的
同名 Tick Fact 从规则取得，并随规则导出。

## 代码入口

- [`rule_config.go`](../../../pkg/matchsystem/rule_config.go) 解析 RuleJSON、编译计划并分出外部 Fact。
- [`factderivation`](../../../pkg/matchsystem/factderivation) 校验和执行内置算子。
- [`logical_node.go`](../../../pkg/matchsystem/logical_node.go) 装载并校验合成的 Provider。
- [Match Fact Provider](match-fact-provider.md) 说明回调输入、快照和生命周期。
