# 设计变更记录

本页按任务记录代码结构、功能更新和重要决策中的“发生了什么”和“当前影响”。
同一任务的相关变化可合并记录，不按文件或逐提交记流水账；条目应链接权威说明或 ADR。
未提交的变化须明确标注，历史提交记录保持原样；实现细节以对应提交、ADR 和当前源码为准。

| 日期 | 提交 | 设计变化 | 当前影响 |
| --- | --- | --- | --- |
| 2026-12-03 | 本次提交 | 修正 Fact 声明比较对重复名称的处理 | `SameSpecs` 任一侧有重复名称时返回 false，名称唯一时继续忽略顺序并比较完整声明。见 [Fact 代码索引](../match-system/fact/code-reference.md)和[验证记录](testing/functional-validation.md#2026-12-03-fact-声明比较验证)。 |
| 2026-12-03 | 本次提交 | 修正手动轮次旧配额参数的错误字段 | `matchLimit` 为负数时，HTTP 错误指出该字段；两项均为负数时仍优先指出 `maxMatches`。配额兼容规则不变。见[手动轮次说明](../simulator/interface-guide.md#运行一轮)和[验证记录](testing/functional-validation.md#2026-12-03-手动轮次负数错误定位)。 |
| 2026-12-01 | 本次提交 | 时间线精简、配置节拍和目录聚合 | 目录关键事件按队列聚合。可打开同一来源的连续段，以原始票据输入和可配置节拍计算候选成局。见[时间线回放](../simulator/timeline-replay.md)和[回放 ADR](adr/structured-logging-and-match-replay.md#2026-12-01-配置节拍与观察数据)。 |
| 2026-11-30 | 本次提交 | 明确同 RuleID 的规则库与部署之间的回放 Fact 来源冲突 | 当规则库要求外部 Provider 提供 Fact 而所选部署在规则内生成该 Fact 时，握手缺失错误提示核对并保存对应的 RuleJSON。见[同规则回放](../simulator/timeline-replay.md#使用录制时的规则回放)和[验证记录](testing/functional-validation.md#混编规则的同规则回放)。 |
| 2026-11-30 | 本次提交 | 支持内置 Fact 算子与外部 Provider 共存 | `factDerivation` 按名称声明内置输出，其他 Fact 由外部 Provider 提供。Match 支持 `int64_add`。见[算子配置](../match-system/reference/fact-derivation.md)和[ADR](adr/configurable-fact-operators.md)。 |
| 2026-11-30 | `a117c7a` | 以相对权重混合最新入池和等待最久的种子 | `latest_oldest_weighted` 按有效尝试跨轮累计权重，两种顺序共享队列和轮内去重。见[种子策略参数](../match-system/parameters.md#seedselection)和[功能验证](testing/functional-validation.md#加权种子策略)。 |
| 2026-11-30 | `a117c7a` | 提议外部 Fact 算子与核心配置解析 | 初始提案计划由宿主注入算子编译器。后续采用[核心内置算子与外部 Provider 共存](adr/configurable-fact-operators.md)。 |
| 2026-11-30 | `a117c7a` | 候选评分支持多属性加权距离 | `int64_distance` 在现有评分预算内优先保留距离种子更近的候选。Go、规则 Schema、Web 规则表单和离线校验器支持相同配置。距离评分复用内置评分的[通用参数解码](../match-system/code-reference.md#1-公共类型与-facade)，保留数组项的结构化诊断。见[评分参数](../match-system/parameters.md#int64_distance-多属性距离)、[ADR](adr/weighted-candidate-distance.md)和[功能验证](testing/functional-validation.md#多属性加权距离评分)。 |
| 2026-11-24 | 本次提交 | 新增 Python Fact Provider 创建技能 | 可基于已有规则创建或适配内建 runner 使用的脚本，并指导场景绑定与验证；规则生成技能按需提示该入口，模拟器协议和运行时行为不变。验收：随附的 [member_count_provider.py](../../Skills/create-match-python-provider/assets/member_count_provider.py) 已通过模拟器 HTTP 绑定，`match` Descriptor 显示 `source: python`，FIFO 八票成一局且 `memberCount=8`。见[技能说明](../../Skills/create-match-python-provider/SKILL.md)和[Python Provider 接入](../simulator/python-provider.md)。 |
| 2026-11-24 | 本次提交 | 匹配规则生成技能同步当前规则契约 | 识别内建 `createTime` 与 `lookup_nearest`，澄清八票示例、票数预算和可选回放条件；本地验证器支持最近值查询与保留名。见[技能说明](../../Skills/create-match-rule-json/SKILL.md)和[需求映射](../../Skills/create-match-rule-json/references/requirements-and-mapping.md)。 |
| 2026-11-24 | `3225839` | 时间轴增加全域缩略图和时间范围选区 | 拖动两端手柄调整显示跨度，拖动选区或抓手平移；源时间线与回放结果独立操作。见[时间轴使用](../simulator/timeline-replay.md#阅读事件时间轴)和[功能验证](testing/functional-validation.md#时间轴范围选择与缩放)。 |
| 2026-11-24 | `3225839` | 时间线改为可缩放的横向事件视图 | 源事件及替代规则回放按时间和类型展示；密集事件可聚合并逐条定位，选中后查看轮次、票据和成局明细。见[时间轴使用](../simulator/timeline-replay.md#阅读事件时间轴)和[功能验证](testing/functional-validation.md#横向事件时间轴)。 |
| 2026-11-24 | `17a7020`、`143dfd8`、`71f663b` | 回放日志固定消息正文并兼容外部日志 | 回放消息正文固定为 `[match_replay] ` 加单行 JSON，无标记开关；宿主负责日志外层，历史 JSONL 仍可导入。模拟器每次运行生成 `.log` 文件。见[外部日志格式](../simulator/timeline-replay.md#外部日志格式)、[ADR](adr/structured-logging-and-match-replay.md)和[验证记录](testing/functional-validation.md#固定回放消息与外部日志兼容)。 |
| 2026-11-24 | `71f663b` | 模拟器日志按运行持久化到磁盘 | 桌面版写入程序同级 `Logs/`，独立 API 默认写入工作目录 `Logs/` 并支持 `--log-dir`；历史 JSONL 可上传提取时间线，升级旧日志留在目录备份。见[日志使用](../simulator/timeline-replay.md#自动记录与文件位置)、[ADR](adr/structured-logging-and-match-replay.md)和[功能验证](testing/functional-validation.md#模拟器日志持久化)。 |
| 2026-11-24 | `bc54fe3` | 增加独立的八票 FIFO 示例规则 | 规则 `91002` 与四票规则 `91001` 并存，沿用原有筛选和预算，可用于替代规则回放；严格顺序边界见[使用指南](../simulator/usage-guide.md#试用-fifo-规则)，验证结果见[功能验证](testing/functional-validation.md#八票-fifo-示例规则)。 |
| 2026-11-24 | `17a7020`、`143dfd8`、`8702818`、`3225839` | 新增逻辑节点日志录制、提取和替代规则回放 | 宿主可注入 Logger。模拟器 Web、HTTP 和 CLI 共用提取与隔离回放逻辑，在替换规则前检查属性、Fact 契约及 Provider。见[使用指南](../simulator/timeline-replay.md)、[ADR](adr/structured-logging-and-match-replay.md)和[验证记录](testing/functional-validation.md#逻辑节点时间线与规则替换)。 |
| 2026-11-24 | 本次提交 | 物理节点独立计算模拟器成局上限 | 手动和定时轮次在每个物理节点独立计数。持续流量的上限为 `0` 时只注入。见[手动匹配](../simulator/interface-guide.md#运行一轮)、[持续流量](../simulator/continuous-traffic.md)、[ADR](adr/simulator-round-match-limits.md)和[验证记录](testing/functional-validation.md#2026-11-24-物理节点匹配配额验证)。 |
| 2026-11-24 | 本次提交 | 票据创建时间作为内建属性 | `createTime` 直接读取 `Ticket.CreatedAt`，可用于表达式、字段排序和 `int64_range` 索引。Go 目录与模拟器能力接口公开该只读字段。见[属性契约](../match-system/reference/logical-node-contract.md#内建属性)、[ADR](adr/builtin-create-time.md)和[验证记录](testing/functional-validation.md#2026-11-24-内建创建时间验证)。 |
| 2026-11-24 | 本次提交 | 模拟器规则编辑器支持最近值查询 | 能力列表、规则表单和画布识别 `lookup_nearest`，并保留目标表达式、方向和限制。见[规则表单](../simulator/rule-forms.md)和[验证记录](testing/functional-validation.md#2026-11-24-prefilter-最近值验证)。 |
| 2026-11-24 | 本次提交 | Prefilter 最近值查询与 AND 分层 | `lookup_nearest` 在 `int64_range` 索引内沿指定方向选最近的不同值。直属最近值查询在本层 AND 的普通条件之后执行，外层条件通过独立子树组合。见[规则参考](../match-system/reference/prefilter.md#查找最近的-int64-值)和[ADR](adr/prefilter-nearest-lookup.md)。 |
| 2026-11-23 | 本次提交 | 场景及规则 JSON 导出时确认保存位置 | 总览导出场景、规则配置导出单条规则或整库时均先选择保存位置，写入完成后显示路径或文件名。见[操作说明](../simulator/interface-guide.md#场景-json-导入与导出)、[ADR](adr/simulator-form-configuration.md#场景与规则文件保存位置)和[验收记录](testing/simulator-enhancements-acceptance.md#2026-11-23-场景与规则导出目录)。 |
| 2026-11-23 | 本次提交 | 路由策略嵌入拓扑面板 | 算法、队列阈值和应用操作归入运行总览的拓扑面板，随面板宽度换行。见[路由配置](../simulator/routing.md)和[验收记录](testing/simulator-enhancements-acceptance.md#2026-11-23-拓扑路由策略布局)。 |
| 2026-11-23 | 本次提交 | 模拟器同步物理节点路由快照并支持算法配置 | 每个节点可设置同步间隔，默认 10 秒。总览可切换三种路由策略，保留既有队列和匹配历史。见[配置说明](../simulator/routing.md)、[ADR](adr/simulator-routing.md)和[验收记录](testing/simulator-enhancements-acceptance.md#2026-11-23-模拟器路由同步与算法配置)。 |
| 2026-11-23 | 本次提交 | 物理节点路由快照与队列选路 | 宿主读取部署状态和 Ticket 数，补齐配置后发布给 Router。创建 Router 时可选择队列加权随机或权重优先与队列阈值。见[路由接入](../match-system/client-router.md)、[ADR](adr/client-router-queue-strategies.md)和[验证记录](testing/public-go-packages-validation.md#2026-11-23-路由快照与队列选路验证)。 |
| 2026-11-23 | 本次提交 | 界面自动生成物理节点端点 | 新节点使用 `inproc://<id>`，编辑已有节点沿用原端点。见[节点管理](../simulator/interface-guide.md#运行时物理节点)、[ADR](adr/simulator-runtime-physical-nodes.md#界面自动生成节点端点)和[验证记录](testing/simulator-enhancements-acceptance.md#2026-11-23-自动生成物理节点端点)。 |
| 2026-11-23 | 本次提交 | 按物理节点清空等待 Ticket | 拓扑可清空所选节点的各部署队列，服务端同步核心和观测并返回清除数量。见[节点管理](../simulator/interface-guide.md#运行时物理节点)和[ADR](adr/simulator-runtime-physical-nodes.md#清空等待队列)。 |
| 2026-11-23 | 本次提交 | 自动暂存 Ticket 生成配置 | 重新打开界面恢复本机投递目标、生成器和流量设置，字段草稿按 RuleID 和 Contract 校验。见[生成表单](../simulator/interface-guide.md#匹配对象)和[ADR](adr/simulator-form-configuration.md#ticket-生成草稿)。 |
| 2026-11-23 | 本次提交 | Ticket 注入支持指定规则或指定节点 | 单条、批量和持续流量共享投递目标。指定规则使用 Router 的部署权重，指定节点定位确切部署。持续任务在启动时绑定所选节点。见[界面操作](../simulator/interface-guide.md#匹配对象)、[ADR](adr/simulator-ticket-targets.md)和[验收](testing/simulator-enhancements-acceptance.md#2026-11-23-ticket-投递目标)。 |
| 2026-11-23 | 本次提交 | 在总览导入和导出场景 JSON | 完整场景文件保留原始数值文本，支持读取场景响应和裸场景。见[操作说明](../simulator/interface-guide.md#场景-json-导入与导出)。 |
| 2026-11-23 | 本次提交 | 直接批量重配置物理节点 | `PhysicalNode.Reconfigure` 接收最终顺序、已准备逻辑节点和可选调度器。模拟器在现有 owner 协程内提交，沿用节点的队列和轮次进度。见 [PhysicalNode API](../match-system/code-reference.md#3-physicalnode-api)、[ADR](adr/simulator-rule-library.md#物理节点更新入口)和[验证记录](testing/simulator-enhancements-acceptance.md#2026-11-23-直接重配置物理节点)。 |
| 2026-11-23 | 本次提交 | 规则身份收敛为 RuleID 并精简共享类型 | `Namespace` 改为可选字符串别名。按 RuleID 定位、去重、选路和统计，改名无需重新部署。共享身份提供校验和组合键字符串表示，输入在使用处解析。见[路由身份](../match-system/client-router.md#路由身份)、[ADR](adr/client-router-identities.md)和[验证记录](testing/public-go-packages-validation.md#ruleid-唯一身份与别名验证)。 |
| 2026-11-23 | 本次提交 | 身份输入统一为规范十进制 | 删除文本名称自动映射，将本地保存场景内的规则键和部署引用改为原来对应的十进制 ID。规则编译器、模拟器、HTTP、前端和离线规则校验使用统一的输入格式。见[规则参数](../match-system/parameters.md#rulekey)、[共享身份 ADR](adr/client-router-identities.md)和[验证记录](testing/public-go-packages-validation.md#规范十进制身份与现有规则迁移验证)。 |
| 2026-11-23 | 本次提交 | 检查公开 Go 包的同仓导入边界 | `pkg/` 源码和测试的本仓库导入限于 `pkg/`，含当前平台未启用的文件。消费者脚本同时检查实际依赖。见[Go 接入指南](../match-system/go-consumer.md#包与宿主边界)、[ADR](adr/public-go-packages.md)和[验证记录](testing/public-go-packages-validation.md#公开包导入边界验证)。 |
| 2026-11-23 | 本次提交 | 精简身份编解码 | 身份输出使用标准库的 JSON 标签和文本编码，旧输入解析集中到 `pkg/identity`，删除独立的 `internal/routehash`。见[共享身份 ADR](adr/client-router-identities.md)和[验证记录](testing/public-go-packages-validation.md#身份编解码精简验证)。 |
| 2026-11-23 | 本次提交 | 简化模拟器与路由的直接连接 | 场景校验直接构造路由表，移除无调用方的端口接口与透传入口。Ticket 投递直接返回包含路由结果的观察记录。见[运行时架构](../simulator/architecture.md#4-多物理节点运行时)和[ADR](adr/client-router-identities.md)。 |
| 2026-11-23 | 本次提交 | 匹配规则库与节点部署分离 | 保存和导入规则库独立于运行场景；拓扑为每台物理节点配置多个单规则逻辑部署。编辑节点仅重载变化的部署，保留其余队列和 Match 历史。见[规则配置](../simulator/rule-forms.md)、[节点编辑](../simulator/interface-guide.md#运行时物理节点)、[ADR](adr/simulator-rule-library.md)和[验证记录](testing/simulator-enhancements-acceptance.md#2026-11-23-独立规则库与节点部署)。 |
| 2026-11-23 | 本次提交 | 匹配核心与 Client Router 统一 `uint64` 身份 | 路由请求、部署、选择器和模拟器共用身份类型，移除模拟器路由桥。JSON 输出使用规范十进制字符串，可导入旧版整数和文本名称。见[路由接入](../match-system/client-router.md#路由身份)、[ADR](adr/client-router-identities.md)和[验证记录](testing/public-go-packages-validation.md#2026-11-23-共享-uint64-身份验证)。 |
| 2026-11-20 | 本次提交 | 模拟器支持运行时增删物理节点 | 总览和 HTTP API 可添加节点及规则部署、删除节点及其等待 Ticket。其他节点、已完成 Match 历史、轮次和持续流量运行状态继续由当前场景持有。见[架构](../simulator/architecture.md#运行时管理物理节点)、[界面操作](../simulator/interface-guide.md#运行时物理节点)、[ADR](adr/simulator-runtime-physical-nodes.md)和[验证记录](testing/simulator-enhancements-acceptance.md#2026-11-20-运行时增删物理节点)。 |
| 2026-11-20 | 本次提交 | Client Router 支持按物理节点更新路由 | 在单一 owner 协程内新增或完整替换节点及其全部规则部署，空列表使节点下线；校验失败保留旧视图，其他 Router 保持原有视图。多节点原子变更继续使用 `Replace`，下线后该节点的已保存 Owner 无法解析。见[路由接入](../match-system/client-router.md#按物理节点更新路由)、[ADR](adr/client-router-physical-updates.md)和[验证记录](testing/public-go-packages-validation.md#2026-11-20-物理节点级路由更新验证)。 |
| 2026-11-20 | 本次提交 | Client Router 采用数值身份并支持注入选择器 | 路由 Go API 使用 uint64 身份，宿主负责映射到核心身份；默认选择算法保留加权 Rendezvous，数值编码可能改变新路由分配，DecisionID 为可能碰撞的非零 uint64。模拟器保留场景和 HTTP 字段格式，在边界转换并以十进制字符串传输 DecisionID。见[路由接入](../match-system/client-router.md)、[模拟器架构](../simulator/architecture.md#4-多物理节点运行时)、[ADR](adr/client-router-identities.md)及[验证记录](testing/public-go-packages-validation.md#2026-11-20-client-router-验证)。 |
| 2026-11-06 | 本次提交 | 将四个匹配核心包从 `internal/` 迁至根模块的 `pkg/`，并使用仓库地址作为模块路径 | 外部宿主可导入四个公开包及六个子包；原模块和导入路径需要迁移，规则及 JSON 契约保持不变。详见 [Go 接入指南](../match-system/go-consumer.md)、[独立消费者示例](../../examples/go-consumer)、[公开包 ADR](adr/public-go-packages.md)和[验证记录](testing/public-go-packages-validation.md)。 |
| 2026-11-05 | 本次提交 | 完成 Python Provider 主干合入检查，修正研究测试解释器探测及场景依赖的跨 Schema 引用，并补齐握手契约说明 | 生产支持范围保持可信本机脚本；场景 Schema 可按规范 ID 独立注册编译，新增 17 项回归；核对场景/API/UI、三类 Fact、自描述、生命周期、固定时钟、参考实现及核心重构。实际测试结果和未验证边界见[合入验收记录](testing/python-provider-integration.md#2026-11-05-主干合入检查) |
| 2026-09-10 | 本次提交 | 收紧 Go Provider 入口为 Tick/Object/Match 强类型自描述接口，并用 `Describe` 约束的泛型 helper 合并启动握手公共逻辑 | `LogicalNodeSpec` 不再用 `any` 接收 Provider；typed-nil 仍只做 nil 检测，Descriptor clone、Describe 错误和握手校验语义保持。参见 [Provider Descriptor](../match-system/reference/provider-descriptor.md) |
| 2026-09-10 | 本次提交 | 增加与 Go 内建 Provider 对齐的 Python 参考实现，并明确其固定 Descriptor 目录、握手启动上下文和 Object Facts 传递 | `examples/simulator/builtin_provider.py` 可通过现有 `pythonProvider.script` 显式绑定；Contract 只筛选业务响应，能力不从 Contract 合成，默认 Go Provider 仍保持不变。参见 [Python Provider 接入](../simulator/python-provider.md)、[Fact 数据来源](../simulator/fact-sources.md) 和 [示例说明](../../examples/simulator/README.md) |
| 2026-09-10 | 本次提交 | 清理 `matchsystem` 核心的动态值边界 | `RuleSpec` 的三个 Provider 字段、Fact/JSON 数据变量与核心入口保持强类型；候选/Seed/Ticket 堆改用具体类型的泛型辅助。错误 helper 保留 `format string, args ...any`（prefilter 兼容原有 `...interface{}`）用于消息格式化和 `%w` wrapping，这是受限的错误构造例外，不是 Provider 或数据入口。参见 [核心代码索引](../match-system/code-reference.md) 与 [模拟器 Fact 数据来源](../simulator/fact-sources.md)。验证：`$env:PYTHON_PROVIDER_EXECUTABLE='C:\Users\yidingxie\AppData\Local\Programs\Python\Python314\python.exe'; go test ./... -count=1`、`go vet ./...` 和 `powershell -NoProfile -ExecutionPolicy Bypass -File scripts/check-expression-deps.ps1` 通过。 |
| 2026-09-09 | 本次提交 | 将 Python Provider 从研究适配器接入场景/API/UI，并补齐 fixed traffic 虚拟时钟 | `rules[*].pythonProvider` 进入 `simulator-scenario/v1`，场景 GET/PUT 保留服务端脚本绑定；每个 LogicalNode 启动独立 JSON-lines Worker，握手、超时、Fact 校验失败会 fail closed，替换/关闭回收进程；traffic request 增加 `mode=fixed`、`steps`、`stepMs`、`startTimeMs`，与 realtime 墙钟模式并列，固定逻辑时间与实际 RPC 耗时分开。参见[Python Provider 接入](../simulator/python-provider.md)、[持续流量](../simulator/continuous-traffic.md)、[生产接入 ADR](adr/python-provider-integration.md)与[接入验收](testing/python-provider-integration.md) |
| 2026-09-09 | 本次提交 | 按用户明确要求统一 Provider 自描述：Go Provider 通过进程内 `Describe()` 返回能力，Python Provider 通过 JSON-lines `describe()` 握手返回能力；移除场景手工 Descriptor 与 Python `descriptorSource` 开关 | `simulator-scenario/v1` 不再接受 `factProviderDescriptor`、`objectFactProviderDescriptor`、`matchFactProviderDescriptor` 或 `pythonProvider.descriptorSource`，旧 JSON 不静默生效；Contract 仍是规则侧独立契约，能力不从 Contract 合成。运行态 Facts 元数据的 `providerDescriptors.*.source` 统一为 `go`/`python`，GET/PUT 场景不回填描述。旧 Ready-only/场景声明基线仅保留在历史验收说明中，当前行为见[Provider Descriptor](../match-system/reference/provider-descriptor.md)、[Python Provider 接入](../simulator/python-provider.md)、[Fact 数据来源](../simulator/fact-sources.md)和[统一 Provider 自描述 ADR](adr/python-provider-integration.md)。 |
| 2026-09-08 | 未提交 | Windows 发布拆分便携 ZIP 与安装包 | ZIP 仅含便携版及说明、清单和校验文件；NSIS、可选 MSI 和外部 SHA-256 清单独立上传 Release Assets，保留 ZIP 命名与更新器兼容布局；见[客户端发布说明](../simulator/client-build.md#github-release-assets)与[打包验收](testing/client-release-packaging.md) |
| 2026-09-06 | 本次变更 | Windows 便携客户端完整更新 | GitHub 稳定版检查、ZIP 校验、目录备份替换、启动确认和失败恢复；参见[ADR](adr/portable-desktop-update.md) |
| 2026-09-06 | 本次提交 | 便携更新事务迁移为 Rust `Updater.exe` | Tauri 负责下载、SHA-256 校验和三个 PE 架构检查；原生更新器通过 `protocol_version=1` 事务 JSON 执行等待、替换、健康确认和回滚；不含断电自动恢复、签名或 MSI 自动升级；参见[客户端构建与发布](../simulator/client-build.md#客户端检查更新与便携包升级)和[ADR](adr/portable-desktop-update.md) |
| 2026-08-29 | `bcc88a5` | 引入全栈匹配模拟器 | 建立 Web → HTTP/SSE → simulator → matchsystem 的独立宿主边界 |
| 2026-08-30 | `a0fa65a` | 规则配置收敛为 `match-rule/v1` | RuleKey、Contract、Prefilter、Evaluation、评分、Seed 与预算统一发布/回滚 |
| 2026-08-30 | `d1dfeac` | 模拟器 API 与规则编辑器迁移到统一 RuleJSON | 客户端不再维护另一套规则形状，保存前调用生产校验入口 |
| 2026-08-31 | `adb0c65` | 收紧 trusted Fact 流程 | 生产热路径信任同仓库 Provider，契约完整性在启动和测试边界检查 |
| 2026-08-31 | `949b738` | 增加 Provider Descriptor 握手 | Tick/Object/Match Provider 按 scope 覆盖 Contract Facts；使用项元数据必须对齐，Descriptor 可包含额外合法 Fact |
| 2026-09-01 | `5da0988` | Provider 声明与运行时 Fact 值分离 | Contract、Descriptor、Runtime Values 三层不再互相推导 |
| 2026-08-31 | `e159a22` | 暴露 LogicalNode Fact 元数据 | API 可分别查询规则声明、Provider 能力和运行时 Tick 值 |
| 2026-08-31 | `eb15674` | 保留并查看已完成 Match | 模拟器增加内存有界、可展开成员的 Match 快照 |
| 2026-09-01 | `09be902` | 增加 Match History 分析 | 客户端可基于历史快照计算等待时间和分布，不改变核心提交语义 |
| 2026-09-01 | `6c176b1` | 增加 ProduceMatch 阶段指标 | 诊断路径可返回聚合耗时/计数，默认生产路径不承担 metrics 分配 |
| 2026-09-04 | `34dbf7d` | 候选排序限制可参数化 | 基准可独立验证 scoring 上限与 Top-L 路径，运行参数由 RuleJSON 管理 |
| 2026-09-06 | 本次提交 | 明确文档分类、同步义务与任务完成条件 | 代码结构、功能和重要决策须同任务记录；见[执行规范](../../AGENTS.md)与[文档维护约定](../README.md#文档维护约定) |

| 2026-09-06 | 本次变更 | [成局等待与调用耗时分离](adr/match-processing-observation.md) | 独立记录成功成局调用实测耗时，Web 支持选定多局聚合与等待/处理 P95；核心隔离不变 |

## 兼容性结论

2026-09-06：独立研究分支新增 [Python Provider 原型与决策](adr/python-provider-research.md)，
证明三类 Provider 可通过宿主进程适配参与模拟器成局，保持核心 Go 不变。覆盖重载、
精度、异常、超时回收与节点隔离，记录调用成本。该条目是历史基线；2026-09-09 的
[生产接入 ADR](adr/python-provider-integration.md) 已将绑定纳入当前场景、HTTP 和 UI，
当前使用说明以[Python Provider 接入](../simulator/python-provider.md)为准。其早期
Ready-only 与场景 Descriptor 方案已被 2026-09-09 的统一 Provider 自描述契约替代，
不再是当前行为。

- pre-v3 文档和配置只保留在[历史归档](archive/2026-08-27-pre-v3/README.md)。
- 当前运行时没有旧格式双读或自动迁移；旧配置必须离线转换并重新编译。
- 改动版本化契约、默认值、所有权或提交语义时，应新增 ADR，而不是只追加本表。

## 2026-09-06 属性分布与集合抽样

新增逐属性生成界面、四种确定性分布、多值数量与放回策略、精确 uint64 区间，保持旧生成调用兼容。参见[属性生成配置](../simulator/attribute-generation.md)。
## 2026-09-06：持续流量

新增恒定、泊松、周期突发注入与独立匹配间隔，复用批量生成器配置；替换/关闭取消任务，数量仅为规则允许时的上限。见[持续流量](../simulator/continuous-traffic.md)。

## 2026-09-06 属性关联来源

新增当前 Ticket ID 与同类型属性共享来源，客户端支持来源选择；生成前检测引用环、缺失来源和类型/范围冲突，依赖优先执行并复制列表。参见[属性生成配置](../simulator/attribute-generation.md)。

## 2026-09-06 联动验收

前五项以独立提交整合，补充生成配置→持续注入→成局观察的真实 HTTP 回归测试及客户端操作验证。完整命令、提交与边界见[模拟器增强验收记录](testing/simulator-enhancements-acceptance.md)。

| 2026-09-06 | 本次变更 | [模拟器输入界面与配置完整性](../simulator/interface-guide.md) | 单条/批量分组、窄屏导航、明确整数错误、运行锁定与接续编号、批量共同事实和时间/路由参数接入 |
## 2026-09-06 比赛分析图表与导出

多局选择、时间窗口和图表导出共用分析范围；增加柱状/折线、指标与分组统计配置、PNG/SVG 图片和 CSV 数据保存、缺失值空态与下载失败提示。总览改为真实保留历史的最近 30 分钟成局数量，不再使用硬编码曲线。见[Match 历史与图表保存](../simulator/match-history.md#图表与保存)。

界面联调将逐局选择移至图表前方、折叠详细统计，并修正总览空时间桶的数据行标识；同步批量事实/时间与流量界限。

对象列表补齐服务端游标分页与页大小选择；统一表单字号、网格对齐和键盘焦点，见[界面操作](../simulator/interface-guide.md)。
## 2026-09-06 桌面图表下载核验

在真实 Tauri/WebView2 中验证现有 PNG/SVG/CSV 下载可直接落盘，内容与自有 sidecar 生成的比赛一致；保留现有实现，无新增原生命令或权限。明确下载请求提示不等于保存成功，取消不算成功。见[桌面导出实测](testing/simulator-enhancements-acceptance.md#2026-09-06-tauriwebview2-桌面导出实测)。
## 2026-09-06 规则与场景完整表单

规则页以类型化表单覆盖全部 46 个表达式操作、SeedOrder、候选评分、预算、Provider
声明、Tick 值及物理节点/规则部署参数，移除 JSON 文本编辑入口。统一保存当前规则与
场景草稿，保留无关配置；回归验证实际种子顺序和评分对匹配成员的影响。
见[规则与场景表单](../simulator/rule-forms.md)。

总览修正 Ready/Stopped 状态映射、逻辑节点计数及多规则同部署名的唯一标识，移除无测量依据的负载百分比。

字符串候选集合改为逐项表单，保留逗号/空字符串/空白的精确值，修正前端集合基数校验。
## 2026-09-06 规则生命周期与多规则草稿

规则页补齐安全空规则新建、复制、删除及空场景入口；切换前写回当前编辑器，统一
保存全部规则和部署草稿，保存失败保留草稿并显示错误。默认进入配置表单，规则图
作为高级视图，NodeInspector 仅随图显示。见[规则与场景表单](../simulator/rule-forms.md)。

界面增强已完成主工作区联合验收，见[验收记录](testing/simulator-enhancements-acceptance.md#2026-09-06-界面优化主工作区联调)与[表单交互 ADR](adr/simulator-form-configuration.md)。

2026-09-06（本次变更）：修复客户端留白与更新弹窗遮挡。统一输入面板和运行表单边距、趋势状态区；更新窗口使用顶层 dialog。见[界面说明](../simulator/interface-guide.md)与[验收记录](testing/simulator-enhancements-acceptance.md)。

2026-09-06（本次变更）：表达式配置只显示一级，通过子输入按钮逐级编辑；高级规则图同步选择和定位下一级节点。见[规则表单](../simulator/rule-forms.md#表达式逐级编辑)与[验收记录](testing/simulator-enhancements-acceptance.md)。

2026-09-06（本次变更）：比赛分析接入 Ticket 成员属性，支持按规则筛选、数值统计、分类成员分布及图表导出。见[Ticket 属性统计](../simulator/match-history.md#ticket-成员属性分析)与[验收记录](testing/simulator-enhancements-acceptance.md)。

2026-09-06（本次变更）：int64 属性生成新增可配置正态分布，打通均值/标准差的表单、HTTP、Schema 与后端抽样，批量和持续流量共用。见[属性生成](../simulator/attribute-generation.md#可配置正态分布)与[验收记录](testing/simulator-enhancements-acceptance.md)。

2026-09-06（本次变更）：检查四个页面及规则页全部标签的响应式样式，统一图表与数据列表留白，修复全局筛选框宽度污染、卡片拉伸和面板间距。见[界面说明](../simulator/interface-guide.md)与[全页面验收记录](testing/simulator-enhancements-acceptance.md)。
