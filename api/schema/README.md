# 匹配 DSL JSON Schema

本目录属于[匹配系统文档](../../doc/match-system/README.md)的机器可读契约入口；
面向配置作者的参数说明见[参数明细](../../doc/match-system/parameters.md)。

本目录保存给编辑器和 API tooling 使用的 JSON Schema 2020-12 文档：

- `match-rule/v1.schema.json`
- `match-rule-library/v1.schema.json`
- `logical-node-contract/v3.schema.json`
- `expression-scalar/v3.schema.json`
- `prefilter/v3.schema.json`
- `evaluation/v3.schema.json`
- `simulator-scenario/v1.schema.json`
- [match-timeline-event/v1.schema.json](match-timeline-event/v1.schema.json) 描述回放消息 JSON 载荷中 `timeline` 字段的形状。提取与回放用法见[模拟器时间线](../../doc/simulator/timeline-replay.md)。
- [match-timeline/v1.schema.json](match-timeline/v1.schema.json) 描述单个逻辑节点实例导出的时间线及可选 Object Fact 快照，引用上述事件 Schema；完整整数需保留原始精度，事件关联和连续性由回放器校验。

`match-rule/v1.schema.json` 是一份规则的统一配置入口，使用 `match-rule/v1` 作为
顶层版本，并在同一文件中关联 `ruleKey`、Contract、Prefilter、Evaluation、Scoring、
Seed Selection 和运行时参数。Contract、Prefilter 和 Evaluation 的内部结构继续复用
对应的 v3 schema。

可选 `factDerivation` 段描述内置 Fact 算子的配置。运算符参数的 JSON 形状由 Schema
校验，作用域、来源类型、输出归属和集合容量由 Go 编译器与节点装载校验。

Seed Selection 的 `latest_oldest_weighted` 同时要求 `latestWeight` 和 `oldestWeight`：
二者为 0 至 2147483647 的整数，且不能同时为 0。权重是相对值，0 表示禁用相应方向；
最新方向按入队顺序，最早方向按创建时间。

规则 ID 和部署身份使用 `uint64`。规则文档、场景和 HTTP 输出以规范十进制字符串保存 ID，
以便浏览器读取完整数值。Go 输入也可使用精确 JSON 整数。`namespace` 是可选文本别名，
规则身份只由 RuleID 决定。详见
[模拟器架构](../../doc/simulator/architecture.md#4-多物理节点运行时)。

`match-rule-library/v1.schema.json` 描述规则配置页导出的规则库文件，包含规则文档数组。
HTTP 规则库快照另带修订号，契约见 [OpenAPI](../openapi/simulator.yaml)。

跨 Schema 的 `$ref` 使用目标文件声明的规范 `$id`。离线校验时，按各自 `$id` 向
JSON Schema 2020-12 校验器注册上述文件，再编译场景或规则根 Schema；不需要为
`.schema.json` 文件路径额外注册别名。OpenAPI 仍通过仓库相对文件路径引用这些文档。

Schema 负责 JSON 形状、字段和基础类型的快速校验。以下语义仍只能由 Go 生产编译器
最终确认：Contract 内名称唯一性、Attribute/Fact 引用与 scope、index 绑定、Prefilter
scope lattice、复杂度预算、`int64_distance` 按字段名去重及权重总量边界、运行时 provider 绑定。

因此客户端的保存流程必须同时满足：

1. 本地 Ajv 校验通过；
2. 图编辑器的端口、基数和无环检查通过；
3. `POST /api/v1/rules/validate` 返回 `valid: true`。

Schema 只描述当前的 `match-rule/v1` 及其引用的 v3 子格式，不兼容
`doc/design-decisions/archive/` 中的旧格式。

- [attribute-generators/v1](attribute-generators/v1.schema.json)：批量属性生成配置；整数边界使用字符串。
- [simulator-traffic/v1](simulator-traffic/v1.schema.json)：持续流量配置；`mode=realtime` 使用墙钟，`mode=fixed` 使用 `steps`/`stepMs`/`startTimeMs` 推进有限虚拟时钟，运行状态不写入场景。

`simulator-scenario/v1.schema.json` 的 `routing` 和 `physicalNodes[*].routeUpdateIntervalMs`
配置模拟器的客户端路由算法和节点快照同步间隔。[路由配置](../../doc/simulator/routing.md)

`simulator-scenario/v1.schema.json` 的 `rules[*].pythonProvider` 是可选的服务端 Python
JSON-lines Worker 绑定；其 `script` 必填且按 API 服务器文件系统解析，`python`/`runner` 可省略
（或留空）以使用宿主发现/内建 runner，`timeoutMs` 为业务 RPC 的超时毫秒，0 或省略使用
2 秒宿主默认值；启动握手使用配置值与 2 秒中的较大值，为解释器启动保留时间。
Provider 能力描述来自启动自描述，场景只保存实现绑定和静态 `tickFacts`，不保存
`factProviderDescriptor`、`objectFactProviderDescriptor` 或 `matchFactProviderDescriptor`。
旧场景若仍包含这些字段，因 Schema 的 `additionalProperties: false` 应被拒绝，不能静默当作有效
配置。详细运行时语义见[模拟器 Fact 数据来源](../../doc/simulator/fact-sources.md)和
[Python Provider 示例](../../doc/simulator/python-provider.md)。

Python Provider 的 JSON-lines 协议版本仍为 `1`。通用 `StartPythonProvider` 入口使用握手请求
`{"Version":1,"Method":"handshake","Input":null}`；场景 runtime 则在同一握手的 `Input`
中传入当前 `ContractFacts` 和静态 `TickFacts`。内建 runner 将该上下文注入脚本模块的
`_provider_context` 后，调用无参数的
`describe()` 并返回 `{"Version":1,"Ready":true,"Descriptors":{"tick":...,"object":...,"match":...}}`。
每个 Descriptor 使用 `id`、`version`、`facts`，Fact 使用 `name`、`type`、`scope`、可选
`maxValues`/`description`。需要由 Provider 提供的每个 Contract scope 必须在握手描述中出现；
Ready-only 响应不能借助场景声明补齐能力。业务响应仍使用 PascalCase 的 `Facts` 值映射，且由
Rule Contract 中分配给外部 Provider 的部分独立校验。Descriptor 额外声明的合法能力不会扩展可返回的字段。
`Descriptors` 的 `tick`、`object`、`match` 键按脚本能力可选，但至少应声明一个范围；缺少
`describe()`、返回 `null`、空对象或非法 Descriptor 时握手失败，不会退回场景字段。
Go Provider 也在加载阶段通过进程内 `Describe()` 返回自身 `ProviderDescriptor`；核心只使用
自描述结果校验 Contract，不会从 Contract 反向合成 Provider 能力。`GET /api/v1/logical-nodes/facts` 的运行态
`providerDescriptors.*.source` 使用 `go`、`python` 或 `mixed` 标识实现来源。该元数据不会回写场景。
