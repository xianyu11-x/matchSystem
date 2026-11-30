# 通用 Fact 算子与外部 Provider 共存

- 状态：已实施
- 日期：2026-11-30
- 范围：RuleJSON、匹配核心、Go 宿主、模拟器及规则回放

## 背景

等待时间、人数、最大值、字段累加和集合并集会出现在多条规则中。用配置指定来源、参数和输出，
可以复用这些计算。业务仍可通过 Go 或 Python Provider 实现自定义的 Fact。

## 决策

1. 通用算子随匹配核心发布。规则通过可选的 `factDerivation` 选择算子，并在 `contract.facts`
   声明输出。规则编译阶段校验来源、作用域、类型与容量，将算子编译成不可变计划。
2. 以 **Fact 名称**划分同一作用域中的输出归属。计划声明的名称属于内置算子，其余 Contract
   Fact 由宿主注入的 Provider 负责。同名声明在握手阶段报错，实际输出也按归属检查。
3. 保留 Tick、Object 和 Match 三种 Provider 接入接口。混合的 Match 更新使用同一份加入前
   的聚合快照和本次候选信息，两部分结果合成一份完整的快照。`CanJoin` 通过后才更新 Match。
4. `int64_add` 以种子的输入值初始化，成功加入时累加候选的输入值，溢出时报错。它适用于总
   积分、总人数等对字段求和的业务。`count_tickets` 仍按成功入组的 Ticket 计数。
5. 模拟器按外部 Provider 管理的 Fact 列表校验外部产物。匹配和观测使用完整契约。时间线保存
   RuleJSON 中的算子配置，回放用目标规则重新编译，同时按已有握手要求绑定需要的外部 Provider。

## 取舍

之前提案把算子目录放在宿主，要求为同一作用域选择一个实现。将常用算子内置后，业务可通过
RuleJSON 配置它们，Go 宿主和模拟器共享同一套编译与执行。相应地，新增通用算子要随核心和
Schema 发布。外部 Provider 为业务自定义计算保留灵活性。同一作用域混用增加了合并及归属检查，
尤其需要关注并集和快照复制随名单大小增长的代价。

## 实现位置与验收

- `pkg/matchsystem/rule_config.go` 解析可选配置并将其纳入规则指纹。
- `pkg/matchsystem/factderivation/` 持有算子编译和增量执行。
- `pkg/matchsystem/logical_node.go` 构造有效 Provider；使用现有 Fact 缓存、候选评估和提交生命周期。
- `internal/simulator` 负责按外部 Fact 列表启动 Python Worker、校验结果和恢复回放绑定。
- 覆盖纯内置、纯外部和同一作用域混合，以及同名冲突、缺值、容量、溢出和拒绝候选后的状态。

配置与接入见 [Fact 算子参考](../../match-system/reference/fact-derivation.md)。
