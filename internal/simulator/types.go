// Package simulator hosts the in-process simulator application around the
// matchsystem core. It owns scenario configuration, node orchestration,
// observations, deterministic data generation, and query-friendly snapshots.
package simulator

import (
	"encoding/json"
	"fmt"
	"sort"
	"strconv"
	"strings"

	"github.com/xianyu11-x/matchSystem/pkg/common"
	"github.com/xianyu11-x/matchSystem/pkg/identity"
	"github.com/xianyu11-x/matchSystem/pkg/matchsystem"
	"github.com/xianyu11-x/matchSystem/pkg/matchsystem/contract"
	"github.com/xianyu11-x/matchSystem/pkg/matchsystem/fact"
)

const (
	ScenarioSchemaVersion   = "simulator-scenario/v1"
	RuleSchemaVersion       = matchsystem.RuleJSONSchemaVersion
	ContractSchemaVersion   = "logical-node-contract/v3"
	ExpressionSchemaVersion = "expression-scalar/v3"
	PrefilterSchemaVersion  = "prefilter/v3"
	EvaluationSchemaVersion = "evaluation/v3"
	// DefaultRouteUpdateIntervalMS 是物理节点队列路由快照的默认更新周期。
	DefaultRouteUpdateIntervalMS int64 = 10000

	// MemberCountFactName is the simulator's standard Match-scoped Fact. It is
	// the number of Tickets in the Match being evaluated, including the seed
	// Ticket. The default Match Fact provider computes it when the Contract
	// declares it; a provider descriptor may still advertise it as an unused
	// extra for rules that do not consume it.
	MemberCountFactName = "memberCount"
	// FactNameMemberCount is a descriptive alias for callers that group the
	// simulator's built-in names under a FactName prefix.
	FactNameMemberCount = MemberCountFactName
)

// SelectorKind identifies a built-in PhysicalNode logical-node selector.
type SelectorKind string

const (
	SelectorRoundRobin    SelectorKind = "round_robin"
	SelectorLargestQueue  SelectorKind = "largest_queue"
	SelectorOldestWaiting SelectorKind = "oldest_waiting"
	SelectorWeighted      SelectorKind = "smooth_weighted_round_robin"
)

// RoutingAlgorithm 表示模拟器的客户端路由算法。
type RoutingAlgorithm string

const (
	RoutingWeightedRendezvous  RoutingAlgorithm = "weighted_rendezvous"
	RoutingQueueWeightedRandom RoutingAlgorithm = "queue_weighted_random"
	RoutingWeightedPriority    RoutingAlgorithm = "weighted_priority"
)

// RoutingConfig 描述客户端路由策略，空算法使用加权 Rendezvous。
type RoutingConfig struct {
	Algorithm   RoutingAlgorithm `json:"algorithm,omitempty"`
	TicketLimit int              `json:"ticketLimit,omitempty"`
}

// PhysicalNodeSpec is the JSON-friendly topology declaration for one
// simulator PhysicalNode. Selector is optional and defaults to round_robin.
type PhysicalNodeSpec struct {
	ID                    identity.PhysicalNodeID `json:"id,string"`
	Endpoint              common.Endpoint         `json:"endpoint"`
	Enabled               bool                    `json:"enabled"`
	Selector              SelectorKind            `json:"selector,omitempty"`
	RouteUpdateIntervalMS int64                   `json:"routeUpdateIntervalMs,omitempty"`
}

// NewPhysicalNodeSpec creates an enabled in-process node with the default
// round-robin selector.
func NewPhysicalNodeSpec(id identity.PhysicalNodeID, endpoint common.Endpoint) PhysicalNodeSpec {
	return PhysicalNodeSpec{ID: id, Endpoint: endpoint, Enabled: true, Selector: SelectorRoundRobin}
}

// RuleSpec joins one immutable match-rule/v1 definition to a LogicalNode
// placement and route. Dynamic Fact providers remain host dependencies; all
// matching decisions are owned by RuleJSON.
type RuleSpec struct {
	LogicalNode    identity.LogicalNodeKey `json:"logicalNode"`
	PhysicalNodeID identity.PhysicalNodeID `json:"physicalNodeId,string"`
	Weight         uint32                  `json:"weight"`
	Enabled        bool                    `json:"enabled"`
	RuleJSON       json.RawMessage         `json:"rule"`
	// TickFacts is the simulator-owned runtime Tick-scoped value layer used when
	// FactProvider is not supplied by the host. It is copied into every
	// matching attempt; the default simulator provider overlays dynamic built-in
	// values such as WaitingCountFactName when those Facts are declared. It is
	// runtime input only and never declares Provider capability.
	TickFacts FactSnapshot `json:"tickFacts,omitempty"`

	// The Provider fields remain process-local and are deliberately excluded
	// from Scenario JSON. Each Provider is a strongly typed, self-describing
	// port; its execution method and Describe method are implemented by the
	// same concrete value before it reaches the matchsystem core.
	FactProvider       matchsystem.TickProvider   `json:"-"`
	ObjectFactProvider matchsystem.ObjectProvider `json:"-"`
	MatchFactProvider  matchsystem.MatchProvider  `json:"-"`
	// PythonProvider is an optional persistent provider binding. The typed Go
	// Provider fields above remain available to in-process hosts; a scenario loaded from
	// JSON uses this binding to create one isolated Python worker for this
	// LogicalNode during runtime construction.
	PythonProvider *PythonProviderConfig `json:"pythonProvider,omitempty"`
}

// PythonProviderConfig describes the server-side process binding for one
// LogicalNode. Script and Runner are resolved by the simulator host; they are
// never interpreted as browser-local paths. An omitted Runner uses the
// built-in JSON-lines runner, while Python defaults to the host's Python
// executable discovery when it is empty.
//
// A binding is intentionally scoped to one RuleSpec/LogicalNode. Two
// placements that use the same script still receive separate interpreter
// processes and separate module state. Provider capabilities are obtained
// from the script's describe() handshake response.
type PythonProviderConfig struct {
	Python    string `json:"python,omitempty"`
	Runner    string `json:"runner,omitempty"`
	Script    string `json:"script"`
	TimeoutMS int64  `json:"timeoutMs,omitempty"`
}

// PythonProviderBinding is a descriptive alias used by hosts that call the
// scenario field a provider binding.
type PythonProviderBinding = PythonProviderConfig

// NewRuleSpec creates a match-rule/v1-backed placement with normal route
// defaults. Fact providers may be assigned after construction.
func NewRuleSpec(key identity.LogicalNodeKey, physical identity.PhysicalNodeID, ruleJSON []byte) RuleSpec {
	return RuleSpec{
		LogicalNode:    key,
		PhysicalNodeID: physical,
		Weight:         1,
		Enabled:        true,
		RuleJSON:       append(json.RawMessage(nil), ruleJSON...),
	}
}

// Scenario is the complete simulator topology and logical-node definition.
// A successful replacement builds a complete new runtime before swapping it
// into service. MatchHistoryLimit bounds the retained completed-Match tail;
// zero selects DefaultMatchHistoryLimit.
type Scenario struct {
	SchemaVersion     string             `json:"schemaVersion"`
	PhysicalNodes     []PhysicalNodeSpec `json:"physicalNodes"`
	Rules             []RuleSpec         `json:"rules"`
	MatchHistoryLimit int                `json:"matchHistoryLimit,omitempty"`
	Routing           RoutingConfig      `json:"routing,omitzero"`
}

// Clone returns an independent copy of scenario JSON and slices. Provider
// interface values intentionally remain bound to their caller-owned
// implementations.
func (s Scenario) Clone() Scenario {
	out := Scenario{
		SchemaVersion:     s.SchemaVersion,
		PhysicalNodes:     append([]PhysicalNodeSpec(nil), s.PhysicalNodes...),
		Rules:             make([]RuleSpec, len(s.Rules)),
		MatchHistoryLimit: s.MatchHistoryLimit,
		Routing:           s.Routing,
	}
	for i, rule := range s.Rules {
		out.Rules[i] = rule
		out.Rules[i].RuleJSON = append(json.RawMessage(nil), rule.RuleJSON...)
		out.Rules[i].TickFacts = rule.TickFacts.clone()
		if binding := rule.PythonProvider; binding != nil {
			copy := *binding
			out.Rules[i].PythonProvider = &copy
		}
	}
	return out
}

// FactSnapshot is the JSON-friendly representation of one typed Fact layer.
type FactSnapshot struct {
	StringLists map[string][]string `json:"strings,omitempty"`
	Uint64Lists map[string][]uint64 `json:"uint64s,omitempty"`
	Int64Values map[string]int64    `json:"int64s,omitempty"`
}

// LogicalNodeFactMetadata keeps the two Fact concerns visible at the
// simulator boundary:
//
//   - ContractFacts are the rule-side metadata consumed by expressions;
//   - the three ProviderDescriptor fields are independent provider-side
//     handshake declarations;
//   - TickFacts is the simulator-owned runtime value layer.
//
// Object Fact values are ticket-scoped and are exposed on TicketView/Match
// member observations. Match Fact values are match-scoped and are exposed on
// MatchRecord. They are intentionally not folded into the provider
// declarations or the simulator's static Tick value layer.
type LogicalNodeFactMetadata struct {
	LogicalNode              identity.LogicalNodeKey
	ContractFacts            []matchsystem.FactSpec
	TickProviderDescriptor   *matchsystem.ProviderDescriptor
	ObjectProviderDescriptor *matchsystem.ProviderDescriptor
	MatchProviderDescriptor  *matchsystem.ProviderDescriptor
	// DescriptorSource records the implementation language that supplied the
	// effective runtime descriptor. It is empty for a scope without a
	// descriptor, "go" for Go Providers, and "python" for Python Providers.
	TickProviderDescriptorSource   string
	ObjectProviderDescriptorSource string
	MatchProviderDescriptorSource  string
	RuntimeTickFacts               FactSnapshot
}

func (f FactSnapshot) clone() FactSnapshot {
	out := FactSnapshot{
		StringLists: make(map[string][]string, len(f.StringLists)),
		Uint64Lists: make(map[string][]uint64, len(f.Uint64Lists)),
		Int64Values: make(map[string]int64, len(f.Int64Values)),
	}
	for name, values := range f.StringLists {
		out.StringLists[name] = append([]string(nil), values...)
	}
	for name, values := range f.Uint64Lists {
		out.Uint64Lists[name] = append([]uint64(nil), values...)
	}
	for name, value := range f.Int64Values {
		out.Int64Values[name] = value
	}
	return out
}

func (f FactSnapshot) values() matchsystem.Facts {
	return matchsystem.Facts{
		StringLists: cloneStringLists(f.StringLists),
		Uint64Lists: cloneUint64Lists(f.Uint64Lists),
		Int64Values: cloneInt64Values(f.Int64Values),
	}
}

func factSnapshot(values matchsystem.Facts) FactSnapshot {
	return FactSnapshot{
		StringLists: cloneStringLists(values.StringLists),
		Uint64Lists: cloneUint64Lists(values.Uint64Lists),
		Int64Values: cloneInt64Values(values.Int64Values),
	}
}

func cloneStringLists(values map[string][]string) map[string][]string {
	out := make(map[string][]string, len(values))
	for name, list := range values {
		out[name] = append([]string(nil), list...)
	}
	return out
}

func cloneUint64Lists(values map[string][]uint64) map[string][]uint64 {
	out := make(map[string][]uint64, len(values))
	for name, list := range values {
		out[name] = append([]uint64(nil), list...)
	}
	return out
}

func cloneInt64Values(values map[string]int64) map[string]int64 {
	out := make(map[string]int64, len(values))
	for name, value := range values {
		out[name] = value
	}
	return out
}

// TicketInput is the application-level Add Ticket request. ObjectFacts are
// kept outside common.Ticket because they are observations, not indexed
// attributes.
type TicketInput struct {
	Rule     identity.RuleKey `json:"rule"`
	TicketID common.TicketID  `json:"ticketId"`
	// AffinityKey 和 RequestID 使用规范十进制字符串，在构造路由请求时解析为 uint64。
	AffinityKey string              `json:"affinityKey,omitempty"`
	RequestID   string              `json:"requestId,omitempty"`
	CreatedAt   int64               `json:"createdAt"`
	StringLists map[string][]string `json:"strings,omitempty"`
	Uint64Lists map[string][]uint64 `json:"uint64s,omitempty"`
	Int64Values map[string]int64    `json:"int64s,omitempty"`
	ObjectFacts FactSnapshot        `json:"objectFacts,omitempty"`
}

// AddTicketRequest is a descriptive alias for HTTP/application callers.
type AddTicketRequest = TicketInput

func (in TicketInput) ticket() *common.Ticket {
	return &common.Ticket{
		TicketID:    in.TicketID,
		CreatedAt:   in.CreatedAt,
		StringLists: cloneStringLists(in.StringLists),
		Uint64Lists: cloneUint64Lists(in.Uint64Lists),
		Int64Values: cloneInt64Values(in.Int64Values),
	}
}

func (in TicketInput) routeRequest() (common.RouteRequest, error) {
	affinity, err := parseRoutingValue(in.AffinityKey)
	if err != nil {
		return common.RouteRequest{}, fmt.Errorf("invalid affinityKey: %w", err)
	}
	requestID, err := parseRoutingValue(in.RequestID)
	if err != nil {
		return common.RouteRequest{}, fmt.Errorf("invalid requestId: %w", err)
	}
	return common.RouteRequest{
		Rule:        in.Rule,
		TicketID:    in.TicketID,
		AffinityKey: affinity,
		RequestID:   requestID,
	}, nil
}

// 路由字段允许省略；非空时必须为规范十进制 uint64。
func parseRoutingValue(value string) (uint64, error) {
	if value == "" {
		return 0, nil
	}
	id, err := strconv.ParseUint(value, 10, 64)
	if err != nil || strconv.FormatUint(id, 10) != value {
		return 0, fmt.Errorf("invalid uint64 identity %q", value)
	}
	return id, nil
}

// TicketStatus is the simulator observation state of one Ticket.
type TicketStatus string

const (
	TicketWaiting TicketStatus = "waiting"
	TicketMatched TicketStatus = "matched"
	TicketRemoved TicketStatus = "removed"
)

// TicketView is a detached, query-safe Ticket observation. It never exposes
// the core's private DocID or borrowed pointers.
type TicketView struct {
	Rule        identity.RuleKey     `json:"rule"`
	TicketID    common.TicketID      `json:"ticketId"`
	CreatedAt   int64                `json:"createdAt"`
	StringLists map[string][]string  `json:"strings,omitempty"`
	Uint64Lists map[string][]uint64  `json:"uint64s,omitempty"`
	Int64Values map[string]int64     `json:"int64s,omitempty"`
	ObjectFacts FactSnapshot         `json:"objectFacts,omitempty"`
	Owner       identity.OwnerRef    `json:"owner"`
	Decision    common.RouteDecision `json:"decision"`
	Status      TicketStatus         `json:"status"`
}

// MatchRecord is an immutable simulator match event and query result.
type MatchRecord struct {
	ID    string `json:"id"`
	Round uint64 `json:"round"`
	// Now is the round Unix timestamp in milliseconds for public simulator
	// entry points.
	Now int64 `json:"now"`
	// DurationMs is the queue wait duration of the oldest member at the
	// round timestamp: max(0, Now - min(Ticket.CreatedAt)). It is not engine
	// execution time.
	DurationMs int64 `json:"durationMs"`
	// ProcessingDurationNs is monotonic wall time around the successful
	// PhysicalNode.ProduceMatch call, including owner command dispatch,
	// scheduling, providers, core commit and result return.
	// Excludes prior failed attempts, round setup, simulator lock wait,
	// history recording and HTTP transport. It is not CPU time.
	ProcessingDurationNs int64                   `json:"processingDurationNs"`
	PhysicalNodeID       identity.PhysicalNodeID `json:"physicalNodeId,string"`
	LogicalNode          identity.LogicalNodeKey `json:"logicalNode"`
	Tickets              []TicketView            `json:"tickets"`
	Facts                FactSnapshot            `json:"facts"`
}

// NodeDescriptor is a query-safe PhysicalNode LogicalNode snapshot.
type NodeDescriptor struct {
	PhysicalNodeID identity.PhysicalNodeID `json:"physicalNodeId,string"`
	Key            identity.LogicalNodeKey `json:"key"`
	State          string                  `json:"state"`
	TicketCount    int                     `json:"ticketCount"`
}

// PhysicalNodeView is the topology representation returned to an HTTP layer.
type PhysicalNodeView struct {
	ID                    identity.PhysicalNodeID `json:"id,string"`
	Endpoint              common.Endpoint         `json:"endpoint"`
	Enabled               bool                    `json:"enabled"`
	RouteUpdateIntervalMS int64                   `json:"routeUpdateIntervalMs"`
	LogicalNodes          []NodeDescriptor        `json:"logicalNodes"`
}

type TopologySnapshot struct {
	PhysicalNodes []PhysicalNodeView `json:"physicalNodes"`
}

// ProduceResult is one core ProduceMatch attempt. Match is nil when the seed
// was consumed but no complete group was formed.
type ProduceResult struct {
	PhysicalNodeID identity.PhysicalNodeID `json:"physicalNodeId,string"`
	LogicalNode    identity.LogicalNodeKey `json:"logicalNode"`
	Match          *MatchRecord            `json:"match,omitempty"`
}

type RoundResult struct {
	Round    uint64        `json:"round"`
	Now      int64         `json:"now"`
	Attempts int           `json:"attempts"`
	Matches  []MatchRecord `json:"matches"`
}

// TicketQuery supports deterministic cursor pagination over observations.
type TicketQuery struct {
	Cursor         string                  `json:"cursor,omitempty"`
	Limit          int                     `json:"limit,omitempty"`
	Search         string                  `json:"search,omitempty"`
	PhysicalNodeID identity.PhysicalNodeID `json:"physicalNodeId,omitempty,string"`
	Rule           *identity.RuleKey       `json:"rule,omitempty"`
	Status         TicketStatus            `json:"status,omitempty"`
}

type TicketPage struct {
	Items      []TicketView `json:"items"`
	NextCursor string       `json:"nextCursor,omitempty"`
	Total      int          `json:"total"`
}

type MatchQuery struct {
	Cursor string `json:"cursor,omitempty"`
	Limit  int    `json:"limit,omitempty"`
}

type MatchPage struct {
	Items      []MatchRecord `json:"items"`
	NextCursor string        `json:"nextCursor,omitempty"`
	Total      int           `json:"total"`
}

type Event struct {
	Sequence uint64         `json:"sequence"`
	Type     string         `json:"type"`
	Data     map[string]any `json:"data,omitempty"`
}

type EventQuery struct {
	Cursor string `json:"cursor,omitempty"`
	Limit  int    `json:"limit,omitempty"`
}

type EventPage struct {
	Items      []Event `json:"items"`
	NextCursor string  `json:"nextCursor,omitempty"`
	Total      int     `json:"total"`
}

// Capabilities describes the closed production vocabulary exposed to a rule
// editor. It intentionally contains no internal expression nodes or handles.
type Capabilities struct {
	SchemaVersions          []string                     `json:"schemaVersions"`
	ScenarioSchemaVersion   string                       `json:"scenarioSchemaVersion"`
	RuleSchemaVersion       string                       `json:"ruleSchemaVersion"`
	ContractSchemaVersion   string                       `json:"contractSchemaVersion"`
	ExpressionSchemaVersion string                       `json:"expressionSchemaVersion"`
	PrefilterSchemaVersion  string                       `json:"prefilterSchemaVersion"`
	EvaluationSchemaVersion string                       `json:"evaluationSchemaVersion"`
	Selectors               []string                     `json:"selectors"`
	CandidateScorers        []string                     `json:"candidateScorers"`
	SeedSelections          []string                     `json:"seedSelections"`
	FactTypes               []string                     `json:"factTypes"`
	FactScopes              []string                     `json:"factScopes"`
	IndexTypes              []string                     `json:"indexTypes"`
	BuiltinAttributes       []BuiltinAttributeCapability `json:"builtinAttributes,omitempty"`
	// ExpressionOps and BitmapOps retain the compact names used by older HTTP
	// adapters. The detailed catalogs below are the authoritative closed
	// vocabulary for a rule editor.
	ExpressionOps   []string             `json:"expressionOps"`
	BitmapOps       []string             `json:"bitmapOps"`
	ScalarOperators []OperatorCapability `json:"scalarOperators"`
	BitmapOperators []OperatorCapability `json:"bitmapOperators"`
}

// BuiltinAttributeCapability 描述只读的内建属性，不属于用户规则声明。
type BuiltinAttributeCapability struct {
	Name       string   `json:"name"`
	Type       string   `json:"type"`
	ReadOnly   bool     `json:"readOnly"`
	Source     string   `json:"source"`
	IndexTypes []string `json:"indexTypes"`
}

func builtinAttributeCapabilities() []BuiltinAttributeCapability {
	var result []BuiltinAttributeCapability
	for _, attribute := range contract.BuiltinAttributes() {
		var typeName string
		switch attribute.Type {
		case fact.TypeStrings:
			typeName = "strings"
		case fact.TypeInt64:
			typeName = "int64"
		case fact.TypeUint64s:
			typeName = "uint64s"
		default:
			continue
		}
		item := BuiltinAttributeCapability{Name: attribute.Name, Type: typeName, ReadOnly: attribute.ReadOnly, Source: attribute.Source, IndexTypes: make([]string, 0, len(attribute.IndexTypes))}
		for _, indexType := range attribute.IndexTypes {
			item.IndexTypes = append(item.IndexTypes, string(indexType))
		}
		result = append(result, item)
	}
	return result
}

// OperatorCapability describes one legal JSON operator. Inputs are result
// types (with [] denoting a variadic list) and Fields are the exact JSON keys
// accepted by the operator. The simulator exposes this rather than leaking
// expression compiler internals to a frontend palette.
type OperatorCapability struct {
	Name       string   `json:"name"`
	ResultType string   `json:"resultType"`
	Inputs     []string `json:"inputs,omitempty"`
	Fields     []string `json:"fields"`
}

func defaultCapabilities() Capabilities {
	scalar := scalarOperatorCapabilities()
	bitmap := bitmapOperatorCapabilities()
	expressionOps := make([]string, 0, len(scalar))
	for _, operator := range scalar {
		expressionOps = append(expressionOps, operator.Name)
	}
	bitmapOps := make([]string, 0, len(bitmap))
	for _, operator := range bitmap {
		bitmapOps = append(bitmapOps, operator.Name)
	}
	return Capabilities{
		ScenarioSchemaVersion:   ScenarioSchemaVersion,
		RuleSchemaVersion:       RuleSchemaVersion,
		SchemaVersions:          []string{ScenarioSchemaVersion, RuleSchemaVersion, ContractSchemaVersion, ExpressionSchemaVersion, PrefilterSchemaVersion, EvaluationSchemaVersion},
		ContractSchemaVersion:   ContractSchemaVersion,
		ExpressionSchemaVersion: ExpressionSchemaVersion,
		PrefilterSchemaVersion:  PrefilterSchemaVersion,
		EvaluationSchemaVersion: EvaluationSchemaVersion,
		Selectors:               []string{string(SelectorRoundRobin), string(SelectorLargestQueue), string(SelectorOldestWaiting), string(SelectorWeighted)},
		CandidateScorers:        []string{string(matchsystem.CandidateScorerConstant), string(matchsystem.CandidateScorerCreatedAt), string(matchsystem.CandidateScorerInt64Field), string(matchsystem.CandidateScorerInt64Distance)},
		SeedSelections:          []string{string(matchsystem.SeedOrderArrival), string(matchsystem.SeedOrderOldest), string(matchsystem.SeedOrderLatestOldestWeighted), string(matchsystem.SeedOrderInt64Priority), string(matchsystem.SeedOrderRandom)},
		FactTypes:               []string{"strings", "int64", "uint64s"},
		FactScopes:              []string{"tick", "object", "match"},
		IndexTypes:              []string{"multi_value", "int64_range"},
		BuiltinAttributes:       builtinAttributeCapabilities(),
		ExpressionOps:           expressionOps,
		BitmapOps:               bitmapOps,
		ScalarOperators:         scalar,
		BitmapOperators:         bitmap,
	}
}

func scalarOperatorCapabilities() []OperatorCapability {
	const (
		boolType    = "bool"
		int64Type   = "int64"
		stringsType = "strings"
		uint64sType = "uint64s"
	)
	return []OperatorCapability{
		{Name: "bool_literal", ResultType: boolType, Fields: []string{"op", "value"}},
		{Name: "bool_and", ResultType: boolType, Inputs: []string{"bool[]"}, Fields: []string{"op", "children"}},
		{Name: "bool_or", ResultType: boolType, Inputs: []string{"bool[]"}, Fields: []string{"op", "children"}},
		{Name: "bool_not", ResultType: boolType, Inputs: []string{boolType}, Fields: []string{"op", "value"}},
		{Name: "int64_literal", ResultType: int64Type, Fields: []string{"op", "value"}},
		{Name: "int64_ref", ResultType: int64Type, Fields: []string{"op", "source", "name"}},
		{Name: "int64_step", ResultType: int64Type, Inputs: []string{int64Type}, Fields: []string{"op", "input", "steps"}},
		{Name: "int64_clamp", ResultType: int64Type, Inputs: []string{int64Type, int64Type, int64Type}, Fields: []string{"op", "value", "min", "max"}},
		{Name: "int64_add", ResultType: int64Type, Inputs: []string{int64Type, int64Type}, Fields: []string{"op", "left", "right"}},
		{Name: "int64_sub", ResultType: int64Type, Inputs: []string{int64Type, int64Type}, Fields: []string{"op", "left", "right"}},
		{Name: "int64_min", ResultType: int64Type, Inputs: []string{int64Type, int64Type}, Fields: []string{"op", "left", "right"}},
		{Name: "int64_max", ResultType: int64Type, Inputs: []string{int64Type, int64Type}, Fields: []string{"op", "left", "right"}},
		{Name: "strings_literal", ResultType: stringsType, Fields: []string{"op", "values"}},
		{Name: "strings_ref", ResultType: stringsType, Fields: []string{"op", "source", "name"}},
		{Name: "strings_union", ResultType: stringsType, Inputs: []string{"strings[]"}, Fields: []string{"op", "items"}},
		{Name: "uint64s_literal", ResultType: uint64sType, Fields: []string{"op", "values"}},
		{Name: "uint64s_ref", ResultType: uint64sType, Fields: []string{"op", "source", "name"}},
		{Name: "uint64s_union", ResultType: uint64sType, Inputs: []string{"uint64s[]"}, Fields: []string{"op", "items"}},
		{Name: "int64_eq", ResultType: boolType, Inputs: []string{int64Type, int64Type}, Fields: []string{"op", "left", "right"}},
		{Name: "int64_neq", ResultType: boolType, Inputs: []string{int64Type, int64Type}, Fields: []string{"op", "left", "right"}},
		{Name: "int64_lt", ResultType: boolType, Inputs: []string{int64Type, int64Type}, Fields: []string{"op", "left", "right"}},
		{Name: "int64_lte", ResultType: boolType, Inputs: []string{int64Type, int64Type}, Fields: []string{"op", "left", "right"}},
		{Name: "int64_gt", ResultType: boolType, Inputs: []string{int64Type, int64Type}, Fields: []string{"op", "left", "right"}},
		{Name: "int64_gte", ResultType: boolType, Inputs: []string{int64Type, int64Type}, Fields: []string{"op", "left", "right"}},
		{Name: "strings_eq", ResultType: boolType, Inputs: []string{stringsType, stringsType}, Fields: []string{"op", "values", "other"}},
		{Name: "strings_neq", ResultType: boolType, Inputs: []string{stringsType, stringsType}, Fields: []string{"op", "values", "other"}},
		{Name: "strings_is_empty", ResultType: boolType, Inputs: []string{stringsType}, Fields: []string{"op", "values"}},
		{Name: "strings_contains", ResultType: boolType, Inputs: []string{stringsType}, Fields: []string{"op", "values", "needle"}},
		{Name: "strings_contains_any", ResultType: boolType, Inputs: []string{stringsType, stringsType}, Fields: []string{"op", "values", "other"}},
		{Name: "strings_contains_all", ResultType: boolType, Inputs: []string{stringsType, stringsType}, Fields: []string{"op", "values", "other"}},
		{Name: "strings_intersects", ResultType: boolType, Inputs: []string{stringsType, stringsType}, Fields: []string{"op", "values", "other"}},
		{Name: "uint64s_eq", ResultType: boolType, Inputs: []string{uint64sType, uint64sType}, Fields: []string{"op", "values", "other"}},
		{Name: "uint64s_neq", ResultType: boolType, Inputs: []string{uint64sType, uint64sType}, Fields: []string{"op", "values", "other"}},
		{Name: "uint64s_is_empty", ResultType: boolType, Inputs: []string{uint64sType}, Fields: []string{"op", "values"}},
		{Name: "uint64s_contains", ResultType: boolType, Inputs: []string{uint64sType}, Fields: []string{"op", "values", "needle"}},
		{Name: "uint64s_contains_any", ResultType: boolType, Inputs: []string{uint64sType, uint64sType}, Fields: []string{"op", "values", "other"}},
		{Name: "uint64s_contains_all", ResultType: boolType, Inputs: []string{uint64sType, uint64sType}, Fields: []string{"op", "values", "other"}},
		{Name: "uint64s_intersects", ResultType: boolType, Inputs: []string{uint64sType, uint64sType}, Fields: []string{"op", "values", "other"}},
	}
}

func bitmapOperatorCapabilities() []OperatorCapability {
	return []OperatorCapability{
		{Name: "none", ResultType: "bitmap", Fields: []string{"op"}},
		{Name: "and", ResultType: "bitmap", Inputs: []string{"bitmap[]"}, Fields: []string{"op", "children"}},
		{Name: "or", ResultType: "bitmap", Inputs: []string{"bitmap[]"}, Fields: []string{"op", "children"}},
		{Name: "exclude", ResultType: "bitmap", Inputs: []string{"bitmap"}, Fields: []string{"op", "value"}},
		{Name: "if", ResultType: "bitmap", Inputs: []string{"bool", "bitmap", "bitmap"}, Fields: []string{"op", "when", "then", "else"}},
		{Name: "lookup_string", ResultType: "bitmap", Inputs: []string{"strings"}, Fields: []string{"op", "index", "values"}},
		{Name: "lookup_uint64", ResultType: "bitmap", Inputs: []string{"uint64s"}, Fields: []string{"op", "index", "values"}},
		{Name: "lookup_range", ResultType: "bitmap", Inputs: []string{"int64", "int64"}, Fields: []string{"op", "index", "min", "max"}},
		{Name: "lookup_nearest", ResultType: "bitmap", Inputs: []string{"int64"}, Fields: []string{"op", "index", "target", "direction", "limit"}},
	}
}

// ValidationIssue is one structured scenario/rule validation failure.
type ValidationIssue struct {
	Path    string `json:"path"`
	Code    string `json:"code"`
	Message string `json:"message"`
}

type ValidationError struct {
	Issues []ValidationIssue `json:"issues"`
}

func (e *ValidationError) Error() string {
	if e == nil || len(e.Issues) == 0 {
		return "simulator validation failed"
	}
	first := e.Issues[0]
	return fmt.Sprintf("simulator validation failed at %s [%s]: %s", first.Path, first.Code, first.Message)
}

type ValidationReport struct {
	Valid       bool              `json:"valid"`
	Issues      []ValidationIssue `json:"issues,omitempty"`
	Fingerprint string            `json:"fingerprint,omitempty"`
}

func (r ValidationReport) Err() error {
	if r.Valid {
		return nil
	}
	return &ValidationError{Issues: append([]ValidationIssue(nil), r.Issues...)}
}

// Int64Range controls one deterministic integer field in a batch generator.
type Int64Range struct {
	Min int64 `json:"min"`
	Max int64 `json:"max"`
}

// BatchGeneratorSpec is evaluated server-side. Choices and ranges are sampled
// using Seed, so the same scenario and request can be replayed exactly.
type BatchGeneratorSpec struct {
	AttributeGenerators map[string]AttributeGenerator `json:"attributeGenerators,omitempty"`
	Rule                identity.RuleKey              `json:"rule"`
	Count               int                           `json:"count"`
	Seed                int64                         `json:"seed"`
	FirstTicketID       common.TicketID               `json:"firstTicketId"`
	CreatedAtStart      int64                         `json:"createdAtStart"`
	CreatedAtStep       int64                         `json:"createdAtStep"`
	AffinityPrefix      string                        `json:"affinityPrefix,omitempty"`
	RequestIDPrefix     string                        `json:"requestIdPrefix,omitempty"`
	StringChoices       map[string][]string           `json:"stringChoices,omitempty"`
	Uint64Choices       map[string][]uint64           `json:"uint64Choices,omitempty"`
	Int64Ranges         map[string]Int64Range         `json:"int64Ranges,omitempty"`
	StringLists         map[string][]string           `json:"strings,omitempty"`
	Uint64Lists         map[string][]uint64           `json:"uint64s,omitempty"`
	Int64Values         map[string]int64              `json:"int64s,omitempty"`
	ObjectFacts         FactSnapshot                  `json:"objectFacts,omitempty"`
}

type GeneratorSpec = BatchGeneratorSpec

type BatchResult struct {
	Seed      int64                  `json:"seed"`
	Requested int                    `json:"requested"`
	Added     int                    `json:"added"`
	TicketIDs []common.TicketID      `json:"ticketIds"`
	Decisions []common.RouteDecision `json:"decisions"`
}

type NodeProduceResult struct {
	PhysicalNodeID identity.PhysicalNodeID
	LogicalNode    identity.LogicalNodeKey
	Match          *common.Match
}

func sortPhysicalIDs(nodes map[identity.PhysicalNodeID]*physicalNodeAdapter) []identity.PhysicalNodeID {
	ids := make([]identity.PhysicalNodeID, 0, len(nodes))
	for id := range nodes {
		ids = append(ids, id)
	}
	sort.Slice(ids, func(i, j int) bool { return ids[i] < ids[j] })
	return ids
}

func normalizeSelector(value SelectorKind) SelectorKind {
	value = SelectorKind(strings.ToLower(strings.TrimSpace(string(value))))
	if value == "" {
		return SelectorRoundRobin
	}
	return value
}
