package simulator

import (
	"bytes"
	"context"
	"errors"
	"reflect"
	"testing"

	"github.com/xianyu11-x/matchSystem/pkg/common"
	"github.com/xianyu11-x/matchSystem/pkg/identity"
	"github.com/xianyu11-x/matchSystem/pkg/matchsystem"
	"github.com/xianyu11-x/matchSystem/pkg/matchsystem/contract"
	"github.com/xianyu11-x/matchSystem/pkg/matchsystem/fact"
)

type typedNilMatchFactProvider struct{}

func (*typedNilMatchFactProvider) Initialize(context.Context, matchsystem.InitializeInput) (matchsystem.Facts, error) {
	panic("typed-nil provider must not be invoked")
}

func (*typedNilMatchFactProvider) OnJoin(context.Context, matchsystem.JoinInput) (matchsystem.Facts, error) {
	panic("typed-nil provider must not be invoked")
}

func (*typedNilMatchFactProvider) Describe() (matchsystem.ProviderDescriptor, error) {
	panic("typed-nil provider must not be described")
}

type failingDescribeObjectProvider struct{}

func (failingDescribeObjectProvider) Provide(_ *common.Ticket, _ int64, _ matchsystem.Facts, out matchsystem.ObjectFactWriter) error {
	return out.SetStrings("object_tag", []string{"raw"})
}

func (failingDescribeObjectProvider) Describe() (matchsystem.ProviderDescriptor, error) {
	return matchsystem.ProviderDescriptor{}, errors.New("test provider has no descriptor")
}

type simulatorTestDescribedTickProvider struct {
	provide    matchsystem.FactProvider
	descriptor matchsystem.ProviderDescriptor
}

func (p simulatorTestDescribedTickProvider) Provide(ctx context.Context, input matchsystem.TickFactInput) (matchsystem.Facts, error) {
	return p.provide(ctx, input)
}

func (p simulatorTestDescribedTickProvider) Describe() (matchsystem.ProviderDescriptor, error) {
	return p.descriptor.Clone(), nil
}

type simulatorTestObjectProvider struct {
	provide    matchsystem.ObjectFactProvider
	descriptor matchsystem.ProviderDescriptor
}

func (p simulatorTestObjectProvider) Provide(object *common.Ticket, now int64, tick matchsystem.Facts, out matchsystem.ObjectFactWriter) error {
	return p.provide(object, now, tick, out)
}

func (p simulatorTestObjectProvider) Describe() (matchsystem.ProviderDescriptor, error) {
	return p.descriptor.Clone(), nil
}

func simulatorTestObjectProviderFor(provide matchsystem.ObjectFactProvider, descriptor matchsystem.ProviderDescriptor) matchsystem.DescribedObjectFactProvider {
	return simulatorTestObjectProvider{provide: provide, descriptor: descriptor}
}

func simulatorTestObjectDescriptor(name string, maxValues int) matchsystem.ProviderDescriptor {
	return matchsystem.ProviderDescriptor{
		ID:      "test." + name,
		Version: "v1",
		Facts:   []matchsystem.FactSpec{{Name: name, Type: matchsystem.FactTypeStrings, Scope: matchsystem.FactScopeObject, MaxValues: maxValues}},
	}
}

func testScenario() (Scenario, identity.LogicalNodeKey) {
	key := identity.LogicalNodeKey{
		Rule:        identity.RuleKey{Namespace: testNamespace("test"), RuleID: 1},
		PlacementID: testPlacementID("p1"),
	}
	ruleJSON := []byte(`{
		"schemaVersion":"match-rule/v1",
		"ruleKey":{"namespace":"11495104353665842533","ruleId":1},
		"contract":{"schemaVersion":"logical-node-contract/v3","attributes":[],"facts":[{"name":"object_tag","type":"strings","scope":"object","maxValues":2}],"indexes":[]},
		"prefilter":{"schemaVersion":"prefilter/v3","bitmap":{"resultType":"bitmap","expr":{"op":"none"}}},
		"evaluation":{"schemaVersion":"evaluation/v3","canJoin":{"schemaVersion":"expression-scalar/v3","resultType":"bool","expr":{"op":"bool_literal","value":true}},"canComplete":{"schemaVersion":"expression-scalar/v3","resultType":"bool","expr":{"op":"bool_literal","value":true}}},
		"scoring":{"type":"created_at","params":{"direction":"descending"}},
		"seedSelection":{"type":"arrival","params":{}},
		"runtime":{"candidateScoringLimitPerSeed":500,"candidateLimitPerSeed":50,"maxPlayers":8,"attemptLimitPerProduceMatch":500,"attemptLimitPerMatchRound":500}
	}`)
	rule := NewRuleSpec(key, testPhysicalID("p1"), ruleJSON)
	rule.ObjectFactProvider = simulatorTestObjectProviderFor(func(_ *common.Ticket, _ int64, _ matchsystem.Facts, out matchsystem.ObjectFactWriter) error {
		return out.SetStrings("object_tag", []string{"demo"})
	}, simulatorTestObjectDescriptor("object_tag", 2))
	return Scenario{
		SchemaVersion: ScenarioSchemaVersion,
		PhysicalNodes: []PhysicalNodeSpec{{ID: testPhysicalID("p1"), Endpoint: "inproc://p1", Enabled: true}},
		Rules:         []RuleSpec{rule},
	}, key
}

func TestSimulatorVerticalLifecycle(t *testing.T) {
	scenario, key := testScenario()
	sim, err := NewService(scenario)
	if err != nil {
		t.Fatalf("NewService: %v", err)
	}
	defer sim.Close()

	ctx := context.Background()
	input := TicketInput{
		Rule:      key.Rule,
		TicketID:  42,
		CreatedAt: 100,
		ObjectFacts: FactSnapshot{
			StringLists: map[string][]string{"object_tag": {"demo"}},
		},
	}
	view, err := sim.AddTicket(ctx, input)
	if err != nil {
		t.Fatalf("AddTicket: %v", err)
	}
	if view.Owner.LogicalNode != key || view.Owner.PhysicalNodeID != testPhysicalID("p1") {
		t.Fatalf("unexpected owner: %#v", view.Owner)
	}
	if view.ObjectFacts.StringLists["object_tag"][0] != "demo" {
		t.Fatalf("object Fact was not observed: %#v", view.ObjectFacts)
	}
	view.ObjectFacts.StringLists["object_tag"][0] = "mutated"
	page, err := sim.ListTickets(ctx, TicketQuery{Limit: 10})
	if err != nil {
		t.Fatalf("ListTickets: %v", err)
	}
	if len(page.Items) != 1 || page.Items[0].ObjectFacts.StringLists["object_tag"][0] != "demo" {
		t.Fatalf("registry leaked mutable state: %#v", page.Items)
	}
	for _, search := range []string{"42", "DEMO", "object_tag"} {
		filtered, filterErr := sim.ListTickets(ctx, TicketQuery{Limit: 10, Search: search})
		if filterErr != nil || filtered.Total != 1 {
			t.Fatalf("ListTickets search %q: total=%d err=%v", search, filtered.Total, filterErr)
		}
	}
	filtered, err := sim.ListTickets(ctx, TicketQuery{Limit: 10, Search: "missing"})
	if err != nil || filtered.Total != 0 {
		t.Fatalf("ListTickets missing search: total=%d err=%v", filtered.Total, err)
	}

	if err := sim.BeginRound(ctx, 1000); err != nil {
		t.Fatalf("BeginRound: %v", err)
	}
	result, err := sim.ProduceMatch(ctx)
	if err != nil {
		t.Fatalf("ProduceMatch: %v", err)
	}
	if result.Match == nil || len(result.Match.Tickets) != 1 || result.Match.Tickets[0].TicketID != input.TicketID {
		t.Fatalf("unexpected produced match: %#v", result)
	}
	if got := result.Match.Tickets[0].ObjectFacts.StringLists["object_tag"][0]; got != "demo" {
		t.Fatalf("default ObjectFactProvider snapshot: got %q, want %q", got, "demo")
	}
	waiting, err := sim.ListTickets(ctx, TicketQuery{Limit: 10})
	if err != nil {
		t.Fatalf("ListTickets after match: %v", err)
	}
	if len(waiting.Items) != 0 {
		t.Fatalf("matched Ticket remains waiting: %#v", waiting.Items)
	}
	matches, err := sim.ListMatches(ctx, MatchQuery{Limit: 10})
	if err != nil {
		t.Fatalf("ListMatches: %v", err)
	}
	if matches.Total != 1 || matches.Items[0].ID != result.Match.ID {
		t.Fatalf("unexpected match page: %#v", matches)
	}
	events, err := sim.Events(ctx, EventQuery{Limit: 10})
	if err != nil {
		t.Fatalf("Events: %v", err)
	}
	if len(events.Items) < 2 || events.Items[len(events.Items)-1].Type != "match_created" {
		t.Fatalf("missing match event: %#v", events.Items)
	}
}

func TestSimulatorFactProviderReceivesNodeSnapshot(t *testing.T) {
	scenario, key := testScenario()
	var got matchsystem.TickFactInput
	scenario.Rules[0].FactProvider = simulatorTestDescribedTickProvider{provide: func(_ context.Context, input matchsystem.TickFactInput) (matchsystem.Facts, error) {
		got = input
		return matchsystem.Facts{}, nil
	}, descriptor: matchsystem.ProviderDescriptor{ID: "test.tick", Version: "v1"}}
	sim, err := NewSimulator(scenario)
	if err != nil {
		t.Fatalf("NewSimulator: %v", err)
	}
	defer sim.Close()

	ctx := context.Background()
	if _, err := sim.AddTicket(ctx, TicketInput{Rule: key.Rule, TicketID: 1, CreatedAt: 10}); err != nil {
		t.Fatalf("AddTicket: %v", err)
	}
	if err := sim.BeginRound(ctx, 100); err != nil {
		t.Fatalf("BeginRound: %v", err)
	}
	if _, err := sim.ProduceMatch(ctx); err != nil {
		t.Fatalf("ProduceMatch: %v", err)
	}
	if got.Now != 100 || got.Node.Key != key || got.Node.State != matchsystem.LogicalNodeReady || got.Node.WaitingCount != 1 {
		t.Fatalf("unexpected FactProvider input: %#v", got)
	}
}

func TestValidatingFactProviderChecksContract(t *testing.T) {
	validator, err := fact.NewValidator([]fact.Spec{
		{Name: "waiting-count", Type: fact.TypeInt64, Scope: fact.ScopeTick},
	})
	if err != nil {
		t.Fatalf("create Fact validator: %v", err)
	}
	provider := validatingTickProvider(simulatorTestDescribedTickProvider{
		provide: func(context.Context, matchsystem.TickFactInput) (matchsystem.Facts, error) {
			return matchsystem.Facts{StringLists: map[string][]string{"waiting-count": {"wrong-type"}}}, nil
		},
	}, validator)
	_, err = provider.Provide(context.Background(), matchsystem.TickFactInput{})
	if err == nil {
		t.Fatal("validating FactProvider accepted a value in the wrong type map")
	}
}

func TestRuntimeLogicalNodeSpecTreatsTypedNilMatchFactProviderAsAbsent(t *testing.T) {
	var provider *typedNilMatchFactProvider
	rule := RuleSpec{MatchFactProvider: provider}
	schema := contract.Contract{Facts: []fact.Spec{
		{Name: "match-count", Type: fact.TypeInt64, Scope: fact.ScopeMatch},
	}}
	spec := runtimeLogicalNodeSpec(rule, schema, schema.FactSpecs(), NewObservationRegistry(), identity.OwnerRef{}, nil)
	if spec.MatchFactProvider == nil {
		t.Fatal("typed-nil MatchFactProvider did not receive the simulator default provider")
	}
	descriptor, err := spec.MatchFactProvider.Describe()
	if err != nil || descriptor.ID == "" {
		t.Fatalf("simulator default MatchFactProvider descriptor: %#v err=%v", descriptor, err)
	}
	values, err := spec.MatchFactProvider.Initialize(context.Background(), matchsystem.InitializeInput{})
	if err != nil {
		t.Fatalf("default MatchFactProvider Initialize: %v", err)
	}
	if got := values.Int64Values["match-count"]; got != 1 {
		t.Fatalf("default MatchFactProvider value: got %d, want 1", got)
	}
}

func TestDefaultMatchFactProviderComputesMemberCount(t *testing.T) {
	provider := defaultMatchFactProvider{specs: []fact.Spec{
		{Name: "memberCount", Type: fact.TypeInt64, Scope: fact.ScopeMatch},
		{Name: "other-count", Type: fact.TypeInt64, Scope: fact.ScopeMatch},
	}}
	initial, err := provider.Initialize(context.Background(), matchsystem.InitializeInput{})
	if err != nil {
		t.Fatalf("default MatchFactProvider Initialize: %v", err)
	}
	if got := initial.Int64Values[MemberCountFactName]; got != 1 {
		t.Fatalf("initial memberCount: got %d, want 1 for the seed Ticket", got)
	}
	joined, err := provider.OnJoin(context.Background(), matchsystem.JoinInput{MatchFactsBefore: initial})
	if err != nil {
		t.Fatalf("default MatchFactProvider OnJoin: %v", err)
	}
	if got := joined.Int64Values[MemberCountFactName]; got != 2 {
		t.Fatalf("memberCount after first candidate: got %d, want 2", got)
	}
	joined, err = provider.OnJoin(context.Background(), matchsystem.JoinInput{MatchFactsBefore: joined})
	if err != nil {
		t.Fatalf("default MatchFactProvider second OnJoin: %v", err)
	}
	if got := joined.Int64Values[MemberCountFactName]; got != 3 {
		t.Fatalf("memberCount after second candidate: got %d, want 3", got)
	}
	if got := joined.Int64Values["other-count"]; got != 3 {
		t.Fatalf("other Match Fact changed unexpectedly: got %d, want 3", got)
	}
}

func TestSimulatorDefaultMatchFactIncludesMemberCount(t *testing.T) {
	scenario, key := testScenario()
	scenario.Rules[0].RuleJSON = bytes.Replace(
		scenario.Rules[0].RuleJSON,
		[]byte(`],"indexes":[]}`),
		[]byte(`,{"name":"memberCount","type":"int64","scope":"match"}],"indexes":[{"type":"multi_value","name":"region","keyType":"string","maxDocumentValues":1,"maxQueryValues":1}]}`),
		1,
	)
	scenario.Rules[0].RuleJSON = bytes.Replace(
		scenario.Rules[0].RuleJSON,
		[]byte(`"attributes":[]`),
		[]byte(`"attributes":[{"name":"region","type":"strings","maxValues":1}]`),
		1,
	)
	scenario.Rules[0].RuleJSON = bytes.Replace(
		scenario.Rules[0].RuleJSON,
		[]byte(`"prefilter":{"schemaVersion":"prefilter/v3","bitmap":{"resultType":"bitmap","expr":{"op":"none"}}}`),
		[]byte(`"prefilter":{"schemaVersion":"prefilter/v3","bitmap":{"resultType":"bitmap","expr":{"op":"lookup_string","index":"region","values":{"schemaVersion":"expression-scalar/v3","resultType":"strings","expr":{"op":"strings_literal","values":["x"]}}}}}`),
		1,
	)
	scenario.Rules[0].RuleJSON = bytes.Replace(
		scenario.Rules[0].RuleJSON,
		[]byte(`"canComplete":{"schemaVersion":"expression-scalar/v3","resultType":"bool","expr":{"op":"bool_literal","value":true}}`),
		[]byte(`"canComplete":{"schemaVersion":"expression-scalar/v3","resultType":"bool","expr":{"op":"int64_gte","left":{"op":"int64_ref","source":"match_facts","name":"memberCount"},"right":{"op":"int64_literal","value":2}}}`),
		1,
	)
	sim, err := NewSimulator(scenario)
	if err != nil {
		t.Fatalf("NewSimulator: %v", err)
	}
	defer sim.Close()
	for ticketID := common.TicketID(1); ticketID <= 2; ticketID++ {
		if _, err := sim.AddTicket(context.Background(), TicketInput{
			Rule: key.Rule, TicketID: ticketID, CreatedAt: int64(ticketID),
			StringLists: map[string][]string{"region": {"x"}},
		}); err != nil {
			t.Fatalf("AddTicket %d: %v", ticketID, err)
		}
	}
	if err := sim.BeginRound(context.Background(), 100); err != nil {
		t.Fatalf("BeginRound: %v", err)
	}
	roundResult, err := sim.ProduceAll(context.Background(), 0)
	if err != nil {
		t.Fatalf("ProduceAll: %v", err)
	}
	if len(roundResult.Matches) != 1 || len(roundResult.Matches[0].Tickets) != 2 {
		t.Fatalf("unexpected Match result: %#v", roundResult)
	}
	if got := roundResult.Matches[0].Facts.Int64Values[MemberCountFactName]; got != 2 {
		t.Fatalf("memberCount: got %d, want len(Match.Tickets)=2", got)
	}
}

func TestSimulatorNearestLookupRule(t *testing.T) {
	for _, tc := range []struct {
		direction string
		want      common.TicketID
	}{{"left", 3}, {"right", 4}, {"both", 3}} {
		t.Run(tc.direction, func(t *testing.T) {
			scenario, key := testScenario()
			rule := scenario.Rules[0].RuleJSON
			rule = bytes.Replace(rule, []byte(`"attributes":[]`), []byte(`"attributes":[{"name":"level","type":"int64"}]`), 1)
			rule = bytes.Replace(rule, []byte(`],"indexes":[]}`), []byte(`,{"name":"memberCount","type":"int64","scope":"match"}],"indexes":[{"type":"int64_range","name":"level"}]}`), 1)
			rule = bytes.Replace(rule,
				[]byte(`"prefilter":{"schemaVersion":"prefilter/v3","bitmap":{"resultType":"bitmap","expr":{"op":"none"}}}`),
				[]byte(`"prefilter":{"schemaVersion":"prefilter/v3","bitmap":{"resultType":"bitmap","expr":{"op":"lookup_nearest","index":"level","target":{"schemaVersion":"expression-scalar/v3","resultType":"int64","expr":{"op":"int64_ref","source":"seed_attributes","name":"level"}},"direction":"`+tc.direction+`","limit":1}}}`), 1)
			rule = bytes.Replace(rule,
				[]byte(`"canComplete":{"schemaVersion":"expression-scalar/v3","resultType":"bool","expr":{"op":"bool_literal","value":true}}`),
				[]byte(`"canComplete":{"schemaVersion":"expression-scalar/v3","resultType":"bool","expr":{"op":"int64_gte","left":{"op":"int64_ref","source":"match_facts","name":"memberCount"},"right":{"op":"int64_literal","value":2}}}`), 1)
			scenario.Rules[0].RuleJSON = rule
			sim, err := NewSimulator(scenario)
			if err != nil {
				t.Fatalf("NewSimulator: %v", err)
			}
			defer sim.Close()
			ctx := context.Background()
			for index, level := range []int64{30, 20, 28, 32} {
				id := common.TicketID(index + 1)
				if _, err := sim.AddTicket(ctx, TicketInput{Rule: key.Rule, TicketID: id, CreatedAt: int64(id), Int64Values: map[string]int64{"level": level}}); err != nil {
					t.Fatalf("AddTicket %d: %v", id, err)
				}
			}
			if err := sim.BeginRound(ctx, 100); err != nil {
				t.Fatalf("BeginRound: %v", err)
			}
			result, err := sim.ProduceMatch(ctx)
			if err != nil {
				t.Fatalf("ProduceMatch: %v", err)
			}
			if result.Match == nil || len(result.Match.Tickets) != 2 || result.Match.Tickets[0].TicketID != 1 || result.Match.Tickets[1].TicketID != tc.want {
				t.Fatalf("unexpected nearest result: %#v", result.Match)
			}
		})
	}
}

func TestSimulatorRejectsGoProviderWhenDescribeFailsAtHandshake(t *testing.T) {
	scenario, _ := testScenario()
	scenario.Rules[0].ObjectFactProvider = failingDescribeObjectProvider{}
	_, err := NewSimulator(scenario)
	if err == nil {
		t.Fatal("NewSimulator accepted a Go Provider whose Describe failed")
	}
	var validationErr *ValidationError
	if !errors.As(err, &validationErr) {
		t.Fatalf("error=%T %v, want simulator validation error", err, err)
	}
	for _, issue := range validationErr.Issues {
		if issue.Code == matchsystem.ProviderHandshakeDescribeFailed {
			return
		}
	}
	t.Fatalf("validation issues=%#v, want DESCRIBE_FAILED", validationErr.Issues)
}

func TestSimulatorAllowsProviderDescriptorSuperset(t *testing.T) {
	scenario, _ := testScenario()
	descriptor := simulatorTestObjectDescriptor("object_tag", 2)
	descriptor.Facts = append(descriptor.Facts, matchsystem.FactSpec{
		Name: "provider-only-object-fact", Type: matchsystem.FactTypeInt64, Scope: matchsystem.FactScopeObject,
	})
	scenario.Rules[0].ObjectFactProvider = simulatorTestObjectProviderFor(func(_ *common.Ticket, _ int64, _ matchsystem.Facts, out matchsystem.ObjectFactWriter) error {
		return out.SetStrings("object_tag", []string{"demo"})
	}, descriptor)
	if sim, err := NewSimulator(scenario); err != nil {
		t.Fatalf("NewSimulator rejected a provider descriptor superset: %v", err)
	} else {
		sim.Close()
	}
}

func TestValidateScenarioDefersPythonDescribeUntilRuntime(t *testing.T) {
	scenario, _ := testScenario()
	rule := &scenario.Rules[0]
	rule.PythonProvider = &PythonProviderConfig{Script: "provider.py"}
	if report := ValidateScenario(scenario); !report.Valid {
		t.Fatalf("Python describe handshake was validated before runtime startup: %#v", report.Issues)
	}
}

func TestSimulatorBatchIsDeterministicAndRoutes(t *testing.T) {
	scenario, key := testScenario()
	sim, err := NewSimulator(scenario)
	if err != nil {
		t.Fatalf("NewSimulator: %v", err)
	}
	defer sim.Close()
	spec := BatchGeneratorSpec{
		Rule:           key.Rule,
		Count:          5,
		Seed:           77,
		FirstTicketID:  100,
		CreatedAtStart: 10,
		CreatedAtStep:  2,
		AffinityPrefix: "5",
		ObjectFacts:    FactSnapshot{StringLists: map[string][]string{"object_tag": {"batch"}}},
	}
	left, err := GenerateBatch(spec)
	if err != nil {
		t.Fatalf("GenerateBatch: %v", err)
	}
	right, err := GenerateBatch(spec)
	if err != nil {
		t.Fatalf("GenerateBatch second run: %v", err)
	}
	if !reflect.DeepEqual(left, right) {
		t.Fatalf("same seed generated different data:\nleft=%#v\nright=%#v", left, right)
	}
	result, err := sim.AddBatch(context.Background(), spec)
	if err != nil {
		t.Fatalf("AddBatch: %v", err)
	}
	if result.Added != spec.Count || len(result.Decisions) != spec.Count {
		t.Fatalf("unexpected batch result: %#v", result)
	}
	page, err := sim.ListTickets(context.Background(), TicketQuery{Limit: 20})
	if err != nil {
		t.Fatalf("ListTickets: %v", err)
	}
	if page.Total != spec.Count {
		t.Fatalf("batch Tickets not visible: %#v", page)
	}
	for _, item := range page.Items {
		if item.Decision.Owner.LogicalNode != key || item.ObjectFacts.StringLists["object_tag"][0] != "batch" {
			t.Fatalf("batch Ticket has wrong observation: %#v", item)
		}
	}
}

func TestBatchRoutingIdentitiesAreCanonicalAndCheckedBeforeInsertion(t *testing.T) {
	scenario, key := testScenario()
	sim, err := NewSimulator(scenario)
	if err != nil {
		t.Fatal(err)
	}
	defer sim.Close()

	for _, test := range []struct {
		name, affinity, request string
		start                   uint64
		count                   int
	}{
		{"旧前缀", "route-", "", 1, 1},
		{"前导零", "0", "", 1, 1},
		{"请求前缀含空白", "", " 1", 1, 1},
		{"批次最后身份溢出", "184467440737095516", "", 14, 3},
		{"请求身份溢出", "", "184467440737095516", 14, 3},
	} {
		t.Run(test.name, func(t *testing.T) {
			spec := BatchGeneratorSpec{Rule: key.Rule, FirstTicketID: test.start, Count: test.count, AffinityPrefix: test.affinity, RequestIDPrefix: test.request}
			result, err := sim.AddBatch(context.Background(), spec)
			if !errors.Is(err, ErrInvalidBatchSpec) || result.Added != 0 {
				t.Fatalf("无效批次未在插入前拒绝: result=%+v err=%v", result, err)
			}
		})
	}
	page, err := sim.ListTickets(context.Background(), TicketQuery{Limit: 20})
	if err != nil || page.Total != 0 {
		t.Fatalf("无效批次留下 Ticket: page=%+v err=%v", page, err)
	}
	inputs, err := GenerateBatch(BatchGeneratorSpec{Rule: key.Rule, FirstTicketID: 14, Count: 2, AffinityPrefix: "184467440737095516", RequestIDPrefix: "6"})
	if err != nil || len(inputs) != 2 || inputs[1].AffinityKey != "18446744073709551615" || inputs[1].RequestID != "615" {
		t.Fatalf("规范前缀或 uint64 上限生成失败: inputs=%+v err=%v", inputs, err)
	}
	for _, invalid := range []string{"legacy", "01", "+1", "18446744073709551616"} {
		if _, err := (TicketInput{Rule: key.Rule, TicketID: 1, AffinityKey: invalid}).routeRequest(); err == nil {
			t.Fatalf("错误接受 affinityKey %q", invalid)
		}
		if _, err := (TicketInput{Rule: key.Rule, TicketID: 1, RequestID: invalid}).routeRequest(); err == nil {
			t.Fatalf("错误接受 requestId %q", invalid)
		}
	}
	request, err := (TicketInput{Rule: key.Rule, TicketID: 1}).routeRequest()
	if err != nil || request.AffinityKey != 0 || request.RequestID != 0 {
		t.Fatalf("省略的路由身份应为零值: request=%+v err=%v", request, err)
	}
}

func TestScenarioReplacementIsAtomicOnValidationFailure(t *testing.T) {
	scenario, key := testScenario()
	sim, err := New(scenario)
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	defer sim.Close()
	invalid := scenario.Clone()
	invalid.Rules[0].RuleJSON = []byte(`{"schemaVersion":"match-rule/v1","unexpected":true}`)
	if err := sim.ReplaceScenario(context.Background(), invalid); err == nil {
		t.Fatal("invalid replacement unexpectedly succeeded")
	}
	if _, err := sim.AddTicket(context.Background(), TicketInput{Rule: key.Rule, TicketID: 1}); err != nil {
		t.Fatalf("old scenario was not preserved: %v", err)
	}
}

func TestValidateScenarioRejectsDifferentConfigsForOneRuleKey(t *testing.T) {
	scenario, key := testScenario()
	scenario.PhysicalNodes = append(scenario.PhysicalNodes, NewPhysicalNodeSpec(testPhysicalID("p2"), "inproc://p2"))
	second := NewRuleSpec(
		identity.LogicalNodeKey{Rule: key.Rule, PlacementID: testPlacementID("p2")},
		testPhysicalID("p2"),
		scenario.Rules[0].RuleJSON,
	)
	second.ObjectFactProvider = scenario.Rules[0].ObjectFactProvider
	second.RuleJSON = bytes.Replace(second.RuleJSON, []byte(`"direction":"descending"`), []byte(`"direction":"ascending"`), 1)
	scenario.Rules = append(scenario.Rules, second)
	report := ValidateScenario(scenario)
	if report.Valid {
		t.Fatal("same RuleKey with different match-rule/v1 documents was accepted")
	}
	found := false
	for _, issue := range report.Issues {
		if issue.Code == "RULE_CONFIG_MISMATCH" {
			found = true
			break
		}
	}
	if !found {
		t.Fatalf("RULE_CONFIG_MISMATCH issue not found: %#v", report.Issues)
	}
}

func TestValidateScenarioPrefixesAggregateRuleIssuePath(t *testing.T) {
	scenario, _ := testScenario()
	scenario.Rules[0].RuleJSON = bytes.Replace(
		scenario.Rules[0].RuleJSON,
		[]byte(`"type":"created_at"`),
		[]byte(`"type":"unsupported"`),
		1,
	)
	report := ValidateScenario(scenario)
	if report.Valid || len(report.Issues) == 0 {
		t.Fatal("invalid scorer unexpectedly passed validation")
	}
	if got, want := report.Issues[0].Path, "$.rules[0].rule.scoring.type"; got != want {
		t.Fatalf("issue path = %q, want %q; issues=%#v", got, want, report.Issues)
	}
}

func TestCapabilitiesExposeClosedOperatorVocabulary(t *testing.T) {
	sim, err := NewSimulator(Scenario{})
	if err != nil {
		t.Fatalf("NewSimulator empty scenario: %v", err)
	}
	defer sim.Close()
	caps, err := sim.Capabilities(context.Background())
	if err != nil {
		t.Fatalf("Capabilities: %v", err)
	}
	if len(caps.ScalarOperators) < 30 || len(caps.BitmapOperators) != 9 {
		t.Fatalf("incomplete operator catalog: scalar=%d bitmap=%d", len(caps.ScalarOperators), len(caps.BitmapOperators))
	}
	if !contains(caps.ExpressionOps, "strings_intersects") || !contains(caps.BitmapOps, "lookup_range") || !contains(caps.BitmapOps, "lookup_nearest") {
		t.Fatalf("flat operator names are incomplete: %#v %#v", caps.ExpressionOps, caps.BitmapOps)
	}
	if !contains(caps.CandidateScorers, "int64_distance") {
		t.Fatalf("weighted distance scorer missing from capability catalog: %v", caps.CandidateScorers)
	}
	if !contains(caps.SeedSelections, "latest_oldest_weighted") {
		t.Fatalf("weighted seed selection missing from capability catalog: %v", caps.SeedSelections)
	}
	var containsFields, rangeFields []string
	var nearest OperatorCapability
	for _, operator := range caps.ScalarOperators {
		if operator.Name == "strings_contains" {
			containsFields = operator.Fields
		}
	}
	for _, operator := range caps.BitmapOperators {
		if operator.Name == "lookup_range" {
			rangeFields = operator.Fields
		}
		if operator.Name == "lookup_nearest" {
			nearest = operator
		}
	}
	if !contains(containsFields, "needle") || !contains(rangeFields, "min") || !contains(rangeFields, "max") {
		t.Fatalf("operator field metadata is incomplete: contains=%v range=%v", containsFields, rangeFields)
	}
	if nearest.ResultType != "bitmap" || !reflect.DeepEqual(nearest.Inputs, []string{"int64"}) || !reflect.DeepEqual(nearest.Fields, []string{"op", "index", "target", "direction", "limit"}) {
		t.Fatalf("nearest operator metadata is incorrect: %#v", nearest)
	}
}

func TestEventSubscriptionReceivesAndCloses(t *testing.T) {
	scenario, key := testScenario()
	sim, err := NewSimulator(scenario)
	if err != nil {
		t.Fatalf("NewSimulator: %v", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	stream, err := sim.SubscribeEvents(ctx, EventQuery{Limit: 10})
	if err != nil {
		t.Fatalf("SubscribeEvents: %v", err)
	}
	if _, err := sim.AddTicket(context.Background(), TicketInput{Rule: key.Rule, TicketID: 1}); err != nil {
		t.Fatalf("AddTicket: %v", err)
	}
	select {
	case event := <-stream:
		if event.Type != "ticket_added" {
			t.Fatalf("event type = %q", event.Type)
		}
	case <-context.Background().Done():
		t.Fatal("unreachable")
	}
	if err := sim.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	select {
	case _, open := <-stream:
		if open {
			t.Fatal("event stream stayed open after Close")
		}
	case <-context.Background().Done():
		t.Fatal("unreachable")
	}
}

func contains(values []string, want string) bool {
	for _, value := range values {
		if value == want {
			return true
		}
	}
	return false
}

func TestDeleteTicketRejectsAmbiguousObservation(t *testing.T) {
	scenario, key := testScenario()
	second := scenario.Rules[0]
	second.LogicalNode.PlacementID = testPlacementID("p2")
	second.PhysicalNodeID = testPhysicalID("p2")
	scenario.PhysicalNodes = append(scenario.PhysicalNodes, PhysicalNodeSpec{ID: testPhysicalID("p2"), Endpoint: "inproc://p2", Enabled: true})
	scenario.Rules = append(scenario.Rules, second)
	sim, err := NewSimulator(scenario)
	if err != nil {
		t.Fatalf("NewSimulator: %v", err)
	}
	defer sim.Close()
	// AddRoutedTicket intentionally creates the same TicketID at two owners;
	// DeleteTicket must not guess which waiting Ticket the caller meant.
	for _, physical := range []string{"p1", "p2"} {
		owner := identity.OwnerRef{LogicalNode: identity.LogicalNodeKey{Rule: key.Rule, PlacementID: testPlacementID(physical)}, PhysicalNodeID: testPhysicalID(physical)}
		decision, err := sim.RouteNew(context.Background(), common.RouteRequest{Rule: key.Rule, TicketID: 900, AffinityKey: testNumericID(physical)})
		if err != nil {
			t.Fatalf("RouteNew %s: %v", physical, err)
		}
		decision.Owner = owner
		decision.Endpoint = common.Endpoint("inproc://" + physical)
		if _, err := sim.AddRoutedTicket(context.Background(), decision, TicketInput{Rule: key.Rule, TicketID: 900}); err != nil {
			t.Fatalf("AddRoutedTicket %s: %v", physical, err)
		}
	}
	if _, err := sim.DeleteTicket(context.Background(), 900); !errors.Is(err, ErrTicketAmbiguous) {
		t.Fatalf("DeleteTicket error = %v, want ErrTicketAmbiguous", err)
	}
}
