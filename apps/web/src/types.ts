import type { Edge, Node } from '@xyflow/react'

export type ValueType = 'bool' | 'int64' | 'strings' | 'uint64s' | 'bitmap'
export type FieldType = Exclude<ValueType, 'bool' | 'bitmap'>
export type FactScope = 'tick' | 'object' | 'match'

/** Authority for a provider descriptor exposed by the running LogicalNode. */
export type ProviderDescriptorSource = 'go' | 'python' | 'mixed'

export interface AttributeSpec {
  name: string
  type: 'strings' | 'uint64s' | 'int64'
  maxValues?: number
}

/** 服务端提供的内建属性，不属于用户声明的 Contract。 */
export interface BuiltinAttribute extends AttributeSpec {
  readOnly: boolean
  source: string
  indexTypes: IndexSpec['type'][]
}

export interface FactSpec extends AttributeSpec {
  scope: FactScope
  /** Human-readable meaning exposed by the LogicalNode Fact contract. */
  description?: string
}

/** Descriptor returned by a running Provider through the LogicalNode handshake. */
export interface FactProviderDescriptor {
  id: string
  version: string
  facts: FactSpec[]
  /** Runtime metadata only; it is never persisted in Scenario JSON. */
  source?: ProviderDescriptorSource
}

export interface ProviderDescriptorSet {
  tick?: FactProviderDescriptor
  object?: FactProviderDescriptor
  match?: FactProviderDescriptor
}

/**
 * Server side binding for the JSON-lines Python provider worker. Paths are
 * resolved by the simulator host; the browser only persists the values.
 * Presence of the binding enables the worker for the owning LogicalNode.
 */
export interface PythonProviderConfig {
  python?: string
  runner?: string
  script: string
  timeoutMs?: number
}

/** Simulator-owned runtime Fact layers exposed by the metadata endpoint. */
export interface RuntimeFactValues {
  tick: FactSnapshot
}

export interface LogicalNodeFactsResponse {
  logicalNode: unknown
  /** Compatibility alias for contractFacts. */
  facts: FactSpec[]
  contractFacts: FactSpec[]
  providerDescriptors: ProviderDescriptorSet
  runtimeFacts: RuntimeFactValues
}

export interface IndexSpec {
  type: 'multi_value' | 'int64_range'
  name: string
  keyType?: 'string' | 'uint64'
  maxDocumentValues?: number
  maxQueryValues?: number
}

export interface ContractLimits {
  maxBytes?: number
  maxDepth?: number
  maxChildren?: number
  maxStringBytes?: number
  maxIndexes?: number
  maxAttributes?: number
  maxFacts?: number
  maxValues?: number
  maxDocumentValues?: number
  maxQueryValues?: number
}

export interface LogicalNodeContract {
  schemaVersion: 'logical-node-contract/v3'
  attributes: AttributeSpec[]
  facts: FactSpec[]
  indexes: IndexSpec[]
  limits?: ContractLimits
}

export type JsonPrimitive = string | number | boolean | null
export type JsonValue = JsonPrimitive | JsonObject | JsonValue[]
export interface JsonObject {
  [key: string]: JsonValue
}

export interface ExpressionScalar {
  schemaVersion: 'expression-scalar/v3'
  resultType: ValueType extends never ? never : 'bool' | 'int64' | 'strings' | 'uint64s'
  expr: JsonObject
}

export interface PrefilterDocument {
  schemaVersion: 'prefilter/v3'
  bitmap: {
    resultType: 'bitmap'
    expr: JsonObject
  }
  runtime?: {
    containsProbeThreshold?: number
  }
}

export interface EvaluationDocument {
  schemaVersion: 'evaluation/v3'
  canJoin: ExpressionScalar
  canComplete: ExpressionScalar
}

export type ScoreDirection = 'ascending' | 'descending'

export type CandidateScoringConfig =
  | { type: 'constant'; params: { value: number } }
  | { type: 'created_at'; params: { direction: ScoreDirection; weight?: number } }
  | {
      type: 'int64_field'
      params: {
        field: string
        direction: ScoreDirection
        weight?: number
        missingScore?: number
      }
    }
  | { type: 'int64_distance'; params: { fields: Array<{ field: string; weight: number }> } }

export type SeedSelectionConfig =
  | { type: 'arrival'; params: Record<string, never> }
  | { type: 'oldest'; params: Record<string, never> }
  | { type: 'latest_oldest_weighted'; params: { latestWeight: number; oldestWeight: number } }
  | { type: 'int64_priority'; params: { field: string; direction: ScoreDirection } }
  | { type: 'random'; params: { randomSeed: number } }

export interface RuleRuntimeConfig {
  candidateScoringLimitPerSeed: number
  candidateLimitPerSeed: number
  maxPlayers: number
  attemptLimitPerProduceMatch: number
  attemptLimitPerMatchRound: number
}

export interface TypedAttributes {
  strings: Record<string, string[]>
  /** Large observed integers remain decimal strings. */
  uint64s: Record<string, Array<number | string>>
  int64: Record<string, number | string>
}

export type FactValue = string[] | number[] | number
export type FactSnapshot = Record<string, FactValue>

export interface OwnerRef {
  physicalNodeId: string
  logicalNodeKey: string
  ruleKey: string
  placementId: string
}

export type TicketStatus = 'waiting' | 'matched' | 'expired' | 'rejected'

export interface Ticket {
  ticketId: string
  createdAt: string
  attributes: TypedAttributes
  facts: FactSnapshot
  routeDecision?: {
    status: 'routed' | 'pending' | 'rejected'
    owner?: OwnerRef
    reason?: string
    decisionId?: string
    endpoint?: string
  }
  status: TicketStatus
  matchId?: string
}

export interface MatchRecord {
  matchId: string
  createdAt: string
  roundId: string
  /** Numeric round sequence returned by the retained Match endpoint. */
  round?: number
  /** PhysicalNode that produced the Match, when retained by the simulator. */
  physicalNodeId?: string
  ruleKey: string
  placementId: string
  ticketIds: string[]
  memberCount: number
  facts?: FactSnapshot
  /** Detached member observations returned by GET /matches/{matchId}. */
  members?: Ticket[]
  /** Oldest member queue wait at match commit; not matching engine CPU time. */
  durationMs?: number
  processingDurationNs?: number
  /** Numeric samples omitted because they exceed JavaScript's exact integer range. */
  excludedNumericSamples?: number
}

export interface TopologyNode {
  id: string
  name: string
  ruleKey: string
  placementId: string
  ticketCount: number
  state: 'healthy' | 'degraded' | 'stopped'
}

export interface PhysicalTopologyNode {
  id: string
  endpoint?: string
  enabled: boolean
  logicalNodes: TopologyNode[]
}

export interface Topology {
  updatedAt: string
  nodes: TopologyNode[]
  physicalNodes: PhysicalTopologyNode[]
  routes: Array<{ from: string; to: string; tickets: number }>
}

export interface PhysicalNodeCreateRequest {
  physicalNode: {
    id: string
    endpoint: string
    enabled: boolean
    selector?: string
    routeUpdateIntervalMs?: number
  }
  deployments: Array<{
    logicalNode: { rule: ApiRuleKey; placementId: string }
    weight: number
    enabled: boolean
    tickFacts?: JsonObject
    keepTickFacts?: boolean
    pythonProvider?: PythonProviderConfig
    applyLatest?: boolean
  }>
}

export type RoutingAlgorithm = 'weighted_rendezvous' | 'queue_weighted_random' | 'weighted_priority'

export interface RoutingConfig {
  algorithm?: RoutingAlgorithm
  ticketLimit?: number
}

export interface RoundRecord {
  roundId: string
  startedAt: string
  completedAt?: string
  seed: number
  matchCount: number
  ticketCount: number
  status: 'running' | 'completed' | 'failed'
}

export interface Scenario {
  scenarioId: string
  name: string
  updatedAt: string
  activeRuleKey: string
  rules: RuleSummary[]
  tickFacts: FactSnapshot
  rawScenario?: JsonObject
  revision?: string
}

export interface RuleSummary {
  ruleKey: string
  apiRule?: ApiRuleKey
  placementId: string
  placementIdValid?: boolean
  physicalNodeId?: string
  physicalNodeEnabled?: boolean
  displayName: string
  enabled: boolean
  contract: LogicalNodeContract
  prefilter: PrefilterDocument
  evaluation: EvaluationDocument
  factDerivation?: FactDerivation
  scoring?: CandidateScoringConfig
  seedSelection?: SeedSelectionConfig
  runtime?: RuleRuntimeConfig
  tickFacts?: FactSnapshot
  pythonProvider?: PythonProviderConfig
}

export interface RuleGraphNodeData {
  [key: string]: unknown
  label: string
  nodeType: CapabilityNodeType
  outputType: ValueType
  inputTypes: ValueType[]
  maxInputs?: number
  /** Number of input handles that are required by the current AST shape. */
  requiredInputs?: number
  /** True for children/items arrays that may accept additional inputs. */
  variadic?: boolean
  /** Type expected by the one synthetic "next input" handle on variadic nodes. */
  variadicInputType?: ValueType
  config: Record<string, JsonValue>
  /** Human-readable explanation of why this node is part of the rule. */
  comment?: string
  astPath?: string
  valid?: boolean
  error?: string
}

export type RuleGraphNode = Node<RuleGraphNodeData, 'rule'>
export type RuleGraphEdge = Edge<{ valueType: ValueType; valid?: boolean }, string>

export interface RuleGraphDocument {
  nodes: RuleGraphNode[]
  edges: RuleGraphEdge[]
}

export interface RuleDocument {
  /** The editor keeps graph/placement metadata beside the portable rule fields. */
  schemaVersion: 'match-rule/v1'
  ruleKey: string
  placementId: string
  contract: LogicalNodeContract
  prefilter: PrefilterDocument
  evaluation: EvaluationDocument
  factDerivation?: FactDerivation
  scoring: CandidateScoringConfig
  seedSelection: SeedSelectionConfig
  runtime: RuleRuntimeConfig
  graph: RuleGraphDocument
  apiRule?: ApiRuleKey
  tickFacts?: FactSnapshot
  /** Optional process-backed provider binding stored on the Scenario row. */
  pythonProvider?: PythonProviderConfig
}

/** RuleID 决定规则身份，namespace 是可选的文本别名。 */
export interface ApiRuleKey {
  namespace?: string
  ruleId: string | number
}

/** 规则中按作用域配置的 Fact 派生算子。 */
export interface FactDerivation {
  schemaVersion: 'fact-derivation/v1'
  tick?: FactDerivationEntry[]
  object?: FactDerivationEntry[]
  match?: FactDerivationEntry[]
}

export interface FactDerivationEntry {
  output: string
  op: string
  params: JsonObject
}

/** Complete portable rule configuration sent as `RuleSpec.rule` on the API. */
export interface MatchRuleDocument {
  schemaVersion: 'match-rule/v1'
  ruleKey: ApiRuleKey
  contract: LogicalNodeContract
  prefilter: PrefilterDocument
  evaluation: EvaluationDocument
  factDerivation?: FactDerivation
  scoring: CandidateScoringConfig
  seedSelection: SeedSelectionConfig
  runtime: RuleRuntimeConfig
}

export type CapabilityNodeType =
  | 'source.attribute'
  | 'source.fact'
  | 'literal.string'
  | 'literal.int64'
  | 'literal.uint64'
  | 'literal.bool'
  | 'compare.int64'
  | 'compare.strings'
  | 'compare.uint64'
  | 'expression.generic'
  | 'logic.and'
  | 'logic.or'
  | 'logic.not'
  | 'prefilter.lookup'
  | 'prefilter.exclude'
  | 'prefilter.combine'
  | 'prefilter.generic'
  /** Fixed sink representing the final bitmap produced by Prefilter. */
  | 'prefilter.output'
  | 'evaluation.join'
  | 'evaluation.complete'

export interface CapabilityNode {
  type: CapabilityNodeType
  op?: string
  label: string
  description: string
  category: 'source' | 'literal' | 'expression' | 'prefilter' | 'evaluation'
  outputType: ValueType
  inputTypes: ValueType[]
  maxInputs: number
  /** Whether the operation accepts a contiguous, append-only input list. */
  variadic?: boolean
  /** Result type accepted by the synthetic next-input handle. */
  variadicInputType?: ValueType
  allowedScopes?: FactScope[]
  fields?: string[]
}

export interface Capabilities {
  schemaVersions: string[]
  sources: string[]
  nodeTypes: CapabilityNode[]
  limits: ContractLimits
  candidateScorers: string[]
  seedSelections: string[]
  expressionOps?: string[]
  bitmapOps?: string[]
  indexTypes?: string[]
  builtinAttributes?: BuiltinAttribute[]
  factTypes?: string[]
  scalarOperators?: Array<{
    name: string
    resultType: string
    inputs?: string[]
    fields: string[]
  }>
  bitmapOperators?: Array<{
    name: string
    resultType: string
    inputs?: string[]
    fields: string[]
  }>
}

export interface TicketsPage {
  items: Ticket[]
  nextCursor?: string
  prevCursor?: string
  total?: number
}

export interface MatchesPage {
  items: MatchRecord[]
  nextCursor?: string
  total?: number
}

export interface ValidationIssue {
  path: string
  message: string
  keyword?: string
  source?: 'schema' | 'graph' | 'backend'
  severity?: 'error' | 'warning'
}

export interface ValidationResponse {
  valid: boolean
  errors: ValidationIssue[]
  warnings?: ValidationIssue[]
}

export interface TicketInput {
  createdAt?: number
  ticketId?: string
  rule?: ApiRuleKey
  placementId?: string
  affinityKey?: string
  attributes: TypedAttributes
  facts: FactSnapshot
}

export interface AttributeGenerator {
  type: 'strings' | 'uint64s' | 'int64'
  source?: 'sample' | 'ticketId' | 'shared'
  ref?: string
  values?: string[]
  set?: string
  min?: string
  max?: string
  count?: number
  replacement?: boolean
  distribution?: 'uniform' | 'low' | 'high' | 'triangular' | 'normal'
  mean?: number
  stdDev?: number
}

export interface BatchGeneratorSpec {
  createdAtStart?: number
  createdAtStep?: number
  affinityPrefix?: string
  requestIdPrefix?: string
  objectFacts?: {
    stringLists: Record<string, string[]>
    uint64Lists: Record<string, number[]>
    int64Values: Record<string, number>
  }
  atomic?: boolean
  attributeGenerators?: Record<string, AttributeGenerator>
  count: number
  seed: number
  startTicketId?: number
  ruleKey: string
  rule?: ApiRuleKey
  placementId?: string
  /** Optional deterministic choices constrained by the selected Contract. */
  stringChoices?: Record<string, string[]>
  uint64Choices?: Record<string, number[]>
  int64Ranges?: Record<string, { min: number; max: number }>
}

export interface BatchGeneratorResponse {
  accepted: number
  rejected: number
  generatorId: string
  seed: number
}

export interface RunRoundInput {
  now?: number
  matchLimit?: number
}

export interface RunRoundResponse {
  round: RoundRecord
  matches: MatchRecord[]
}
