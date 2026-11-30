# LogicalNode Fact 元数据

每个 `Fact` 的 `Spec` 都可以携带可选的 `description` 字段，用于说明该
Fact 的业务含义：

```json
{
  "name": "party-size",
  "type": "int64",
  "scope": "match",
  "description": "当前匹配组中的玩家数量"
}
```

`description` 是文档元数据，不属于 Provider 能力覆盖契约。LogicalNode 加载阶段
只比较 Fact 的名称、类型、scope 和 `maxValues`；Provider 和规则可以
使用不同的描述文案而不会导致启动失败。规则 Contract 是描述的权威来源，
ProviderDescriptor 中的描述仅用于展示。集合关系是 Contract Facts 必须是对应
Provider Descriptor Facts 的子集：Contract 使用的每个 Fact 必须在 Descriptor 中存在并
逐项匹配上述元数据，而 Descriptor 可以额外声明规则不使用的合法 Fact。没有 Contract
Fact 的 scope 也可以保留合法的非空 Descriptor。Python Provider 的脚本来源还会在
自描述阶段返回这些元数据。Go Provider 在进程内调用 `Describe()`，Python Provider 在
JSON-lines 握手中返回 `Descriptors`，内置算子从编译后的计划声明输出。查询响应的 `source`
表示当前作用域的有效来源，约定见[下文](#http-接口)。

## 核心查询接口

核心层提供按 LogicalNode 标识查询的快照接口：

```go
facts, err := physicalNode.FactSpecs(ctx, key)
```

`LogicalNode.FactSpecs`、`PhysicalNode.FactSpecs` 和
`Simulator.FactSpecs` 都返回独立切片，调用方可以修改返回值而不会影响
运行中的规则或节点。LogicalNode 不存在时返回对应的 not-found 错误。

## HTTP 接口

内置 Simulator API 提供：

```text
GET /api/v1/logical-nodes/facts?ruleId=1&placementId=1
```

`ruleId` 和 `placementId` 必填，两者共同定位逻辑部署。`namespace` 是响应中的可选展示别名。
成功响应示例：

```json
{
  "logicalNode": {
    "rule": {"namespace": "ranked", "ruleId": "1"},
    "placementId": "1"
  },
  "facts": [
    {
      "name": "party-size",
      "type": "int64",
      "scope": "match",
      "description": "当前匹配组中的玩家数量"
    }
  ],
  "contractFacts": [
    {
      "name": "party-size",
      "type": "int64",
      "scope": "match",
      "description": "当前匹配组中的玩家数量"
    }
  ],
  "providerDescriptors": {
    "match": {
      "id": "party-size-provider",
      "version": "v1",
      "source": "go",
      "facts": [
        {"name": "party-size", "type": "int64", "scope": "match"}
      ]
    }
  },
  "runtimeFacts": {"tick": {}}
}
```

HTTP 返回的 `type` 和 `scope` 使用字符串。`source` 用于说明有效 Descriptor 的来源。
`go` 包含 Go Provider 的进程内自描述和纯内置算子。`python` 表示 Python 启动握手。
`mixed` 表示同一作用域组合了内置算子与外部 Provider。场景文件通过规则和 Provider 绑定
表达来源，查询响应据此生成。
查询不存在的 LogicalNode 返回 `404 LOGICAL_NODE_NOT_FOUND`；缺少或非法查询
参数返回 `400 INVALID_QUERY`。未实现 `LogicalNodeFactService` 的自定义 HTTP
Service 返回 `501 NOT_IMPLEMENTED`。
模拟器 HTTP 查询还会明确返回独立的 `contractFacts`、
`providerDescriptors.tick/object/match` 和 `runtimeFacts.tick`。旧的 `facts` 字段
仍是 `contractFacts` 的兼容别名。Provider Descriptor 是有效的启动自描述；它只存在于
运行态查询，不会由 GET/PUT Scenario 持久化，`runtimeFacts` 是模拟器
的运行时值，三者不会互相推导。
