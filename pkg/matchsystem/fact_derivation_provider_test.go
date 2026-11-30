package matchsystem

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"reflect"
	"strings"
	"testing"

	"github.com/xianyu11-x/matchSystem/pkg/matchsystem/fact"
)

type derivationMatchFixture struct {
	initialize func(InitializeInput) (Facts, error)
	join       func(JoinInput) (Facts, error)
	descriptor ProviderDescriptor
}

func (p *derivationMatchFixture) Describe() (ProviderDescriptor, error) {
	return p.descriptor.Clone(), nil
}
func (p *derivationMatchFixture) Initialize(_ context.Context, input InitializeInput) (Facts, error) {
	return p.initialize(input)
}
func (p *derivationMatchFixture) OnJoin(_ context.Context, input JoinInput) (Facts, error) {
	return p.join(input)
}

func derivationFixtureSpec(t *testing.T) (LogicalNodeSpec, *derivationMatchFixture) {
	t.Helper()
	key := identityKeyForTrustedFactFlow()
	raw := testRuleJSON(t, key.Rule, `{
		"schemaVersion":"logical-node-contract/v3",
		"attributes":[
			{"name":"partition","type":"strings","maxValues":1},
			{"name":"score","type":"int64"},
			{"name":"blocked","type":"uint64s","maxValues":2}
		],
		"facts":[
			{"name":"tick-native","type":"int64","scope":"tick"},
			{"name":"tick-external","type":"int64","scope":"tick"},
			{"name":"object-wait","type":"int64","scope":"object"},
			{"name":"object-valid","type":"uint64s","maxValues":2,"scope":"object"},
			{"name":"object-external","type":"int64","scope":"object"},
			{"name":"match-count","type":"int64","scope":"match"},
			{"name":"match-total","type":"int64","scope":"match"},
			{"name":"match-external","type":"int64","scope":"match"}
		],
		"indexes":[{"type":"multi_value","name":"partition","keyType":"string","maxDocumentValues":1,"maxQueryValues":1}]
	}`, `{
		"schemaVersion":"prefilter/v3",
		"bitmap":{"resultType":"bitmap","expr":{
			"op":"lookup_string","index":"partition","values":{
				"schemaVersion":"expression-scalar/v3","resultType":"strings",
				"expr":{"op":"strings_literal","values":["blue"]}
			}
		}}
	}`, `{
		"schemaVersion":"evaluation/v3",
		"canJoin":{"schemaVersion":"expression-scalar/v3","resultType":"bool","expr":{"op":"bool_literal","value":true}},
		"canComplete":{"schemaVersion":"expression-scalar/v3","resultType":"bool","expr":{
			"op":"int64_gte","left":{"op":"int64_ref","source":"match_facts","name":"match-count"},"right":{"op":"int64_literal","value":2}
		}}
	}`, logicalNodeConfig{MaxPlayers: 2})
	var document map[string]json.RawMessage
	if err := json.Unmarshal(raw, &document); err != nil {
		t.Fatal(err)
	}
	document["factDerivation"] = json.RawMessage(`{
		"schemaVersion":"fact-derivation/v1",
		"tick":[{"output":"tick-native","op":"int64_constant","params":{"value":99}}],
		"object":[
			{"output":"object-wait","op":"elapsed_since_created_at","params":{}},
			{"output":"object-valid","op":"uint64s_expire_after_wait","params":{
				"input":{"source":"ticket_attribute","name":"blocked"},
				"after":{"source":"tick_fact","name":"tick-external"}
			}}
		],
		"match":[
			{"output":"match-count","op":"count_tickets","params":{}},
			{"output":"match-total","op":"int64_add","params":{"input":{"source":"object_fact","name":"object-external"}}}
		]
	}`)
	raw, err := json.Marshal(document)
	if err != nil {
		t.Fatal(err)
	}
	tickDescriptor := ProviderDescriptor{ID: "test.tick", Version: "v2", Facts: []FactSpec{
		{Name: "tick-external", Type: FactTypeInt64, Scope: FactScopeTick},
		{Name: "unused-tick", Type: FactTypeInt64, Scope: FactScopeTick},
	}}
	objectDescriptor := ProviderDescriptor{ID: "test.object", Version: "v2", Facts: []FactSpec{
		{Name: "object-external", Type: FactTypeInt64, Scope: FactScopeObject},
	}}
	match := &derivationMatchFixture{descriptor: ProviderDescriptor{ID: "test.match", Version: "v2", Facts: []FactSpec{
		{Name: "match-external", Type: FactTypeInt64, Scope: FactScopeMatch},
	}}}
	match.initialize = func(input InitializeInput) (Facts, error) {
		return Facts{Int64Values: map[string]int64{"match-external": input.SeedFacts.Int64Values["object-external"]}}, nil
	}
	match.join = func(input JoinInput) (Facts, error) {
		return Facts{Int64Values: map[string]int64{"match-external": input.MatchFactsBefore.Int64Values["match-external"] + input.CandidateFacts.Int64Values["object-external"]}}, nil
	}
	return LogicalNodeSpec{
		Key: key, RuleJSON: raw, MatchFactProvider: match, MatchFactSnapshotMode: MatchFactSnapshotModeDeepCopy,
		FactProvider: describedTickProvider(func(context.Context, TickFactInput) (Facts, error) {
			return Facts{Int64Values: map[string]int64{"tick-external": 1000}}, nil
		}, tickDescriptor),
		ObjectFactProvider: describedObjectProvider(func(ticket *Ticket, _ int64, tick Facts, out ObjectFactWriter) error {
			if tick.Int64Values["tick-native"] != 99 || tick.Int64Values["tick-external"] != 1000 {
				return fmt.Errorf("incomplete tick: %#v", tick)
			}
			return out.SetInt64("object-external", ticket.Int64Values["score"])
		}, objectDescriptor),
	}, match
}

func produceDerivationFixture(t *testing.T, spec LogicalNodeSpec, scores ...int64) (*LogicalNode, *Match, error) {
	t.Helper()
	node, err := NewLogicalNode(spec)
	if err != nil {
		return nil, nil, err
	}
	for i, score := range scores {
		ticket := &Ticket{
			TicketID: uint64(i + 1), CreatedAt: int64(i + 1),
			StringLists: map[string][]string{"partition": {"blue"}},
			Uint64Lists: map[string][]uint64{"blocked": {uint64(i + 5)}},
			Int64Values: map[string]int64{"score": score},
		}
		if err := node.Add(ticket); err != nil {
			t.Fatal(err)
		}
	}
	if err := node.BeginMatchRound(100); err != nil {
		t.Fatal(err)
	}
	match, err := node.ProduceMatch(context.Background())
	return node, match, err
}

func TestFactDerivationMixedLogicalNodeFlow(t *testing.T) {
	spec, external := derivationFixtureSpec(t)
	var initialized, joined Facts
	external.initialize = func(input InitializeInput) (Facts, error) {
		if input.TickFacts.Int64Values["tick-native"] != 99 || input.TickFacts.Int64Values["tick-external"] != 1000 {
			t.Fatalf("初始化收到不完整的 Tick: %#v", input.TickFacts)
		}
		value := input.SeedFacts.Int64Values["object-external"]
		input.SeedFacts.Int64Values["object-external"] = -1
		initialized = Facts{Int64Values: map[string]int64{"match-external": value}}
		return initialized, nil
	}
	external.join = func(input JoinInput) (Facts, error) {
		if input.MatchFactsBefore.Int64Values["match-count"] != 1 || input.MatchFactsBefore.Int64Values["match-total"] != 17 || input.MatchFactsBefore.Int64Values["match-external"] != 17 {
			t.Fatalf("加入前快照不完整: %#v", input.MatchFactsBefore)
		}
		value := input.MatchFactsBefore.Int64Values["match-external"] + input.MatchFactsBefore.Int64Values["match-count"] + input.CandidateFacts.Int64Values["object-external"]
		input.CandidateFacts.Int64Values["object-external"] = -1
		input.MatchFactsBefore.Int64Values["match-count"] = -1
		joined = Facts{Int64Values: map[string]int64{"match-external": value}}
		return joined, nil
	}
	node, match, err := produceDerivationFixture(t, spec, 17, 23)
	if err != nil || match == nil {
		t.Fatalf("混合匹配失败: match=%#v err=%v", match, err)
	}
	if got := match.Facts.Int64Values; !reflect.DeepEqual(got, map[string]int64{"match-count": 2, "match-total": 40, "match-external": 41}) {
		t.Fatalf("Match 合并结果错误: %#v", got)
	}
	if !reflect.DeepEqual(initialized.Int64Values, map[string]int64{"match-external": 17}) || !reflect.DeepEqual(joined.Int64Values, map[string]int64{"match-external": 41}) {
		t.Fatalf("合并修改了外部输出: init=%#v join=%#v", initialized, joined)
	}
	for id, want := range map[uint64]int64{1: 99, 2: 98} {
		got := match.ObjectFacts[id]
		if got.Int64Values["object-wait"] != want || len(got.Uint64Lists["object-valid"]) != 1 {
			t.Fatalf("对象事实合并错误 ticket=%d: %#v", id, got)
		}
	}
	for scope, descriptor := range map[string]*ProviderDescriptor{
		"tick": node.ProviderDescriptors().Tick, "object": node.ProviderDescriptors().Object, "match": node.ProviderDescriptors().Match,
	} {
		wantID := "matchsystem.fact-derivation." + scope + ".mixed." + base64.RawURLEncoding.EncodeToString([]byte("test."+scope))
		if descriptor == nil || descriptor.ID != wantID || descriptor.Version != "v1+djI" {
			t.Fatalf("%s 描述符错误: %#v", scope, descriptor)
		}
	}
	if node.Len() != 0 {
		t.Fatalf("成功匹配后未提交票据: %d", node.Len())
	}
}

func TestFactDerivationNativeOnlyDoesNotCallExternalProviders(t *testing.T) {
	spec, external := derivationFixtureSpec(t)
	var document map[string]json.RawMessage
	if err := json.Unmarshal(spec.RuleJSON, &document); err != nil {
		t.Fatal(err)
	}
	document["factDerivation"] = json.RawMessage(`{
		"schemaVersion":"fact-derivation/v1",
		"tick":[
			{"output":"tick-native","op":"int64_constant","params":{"value":99}},
			{"output":"tick-external","op":"int64_constant","params":{"value":1000}}
		],
		"object":[
			{"output":"object-wait","op":"elapsed_since_created_at","params":{}},
			{"output":"object-external","op":"elapsed_since_created_at","params":{}},
			{"output":"object-valid","op":"uint64s_expire_after_wait","params":{
				"input":{"source":"ticket_attribute","name":"blocked"},"after":{"source":"tick_fact","name":"tick-external"}}}
		],
		"match":[
			{"output":"match-count","op":"count_tickets","params":{}},
			{"output":"match-external","op":"count_tickets","params":{}},
			{"output":"match-total","op":"int64_add","params":{"input":{"source":"ticket_attribute","name":"score"}}}
		]
	}`)
	var err error
	spec.RuleJSON, err = json.Marshal(document)
	if err != nil {
		t.Fatal(err)
	}
	calls := 0
	spec.FactProvider = describedTickProvider(func(context.Context, TickFactInput) (Facts, error) {
		calls++
		return Facts{}, errors.New("外部 Tick 不应执行")
	}, ProviderDescriptor{ID: "unused.tick", Version: "v1", Facts: []FactSpec{{Name: "unrelated-tick", Type: FactTypeInt64, Scope: FactScopeTick}}})
	spec.ObjectFactProvider = describedObjectProvider(func(*Ticket, int64, Facts, ObjectFactWriter) error {
		calls++
		return errors.New("外部 Object 不应执行")
	}, ProviderDescriptor{ID: "unused.object", Version: "v1", Facts: []FactSpec{{Name: "unrelated-object", Type: FactTypeInt64, Scope: FactScopeObject}}})
	external.descriptor.Facts = []FactSpec{{Name: "unrelated-match", Type: FactTypeInt64, Scope: FactScopeMatch}}
	external.initialize = func(InitializeInput) (Facts, error) { calls++; return Facts{}, errors.New("外部 Match 不应执行") }
	external.join = func(JoinInput) (Facts, error) { calls++; return Facts{}, errors.New("外部 Match 不应执行") }
	node, match, err := produceDerivationFixture(t, spec, 17, 23)
	if err != nil || match == nil || calls != 0 {
		t.Fatalf("纯原生匹配失败: match=%#v calls=%d err=%v", match, calls, err)
	}
	if match.Facts.Int64Values["match-total"] != 40 || match.Facts.Int64Values["match-external"] != 2 {
		t.Fatalf("纯原生 Match 输出错误: %#v", match.Facts)
	}
	descriptors := node.ProviderDescriptors()
	for scope, descriptor := range map[string]*ProviderDescriptor{"tick": descriptors.Tick, "object": descriptors.Object, "match": descriptors.Match} {
		if descriptor == nil || descriptor.ID != "matchsystem.fact-derivation."+scope || descriptor.Version != "v1" {
			t.Fatalf("%s 纯原生描述符错误: %#v", scope, descriptor)
		}
	}
	// 无外部输入时也允许完全不绑定任何外部 Provider。
	spec.FactProvider, spec.ObjectFactProvider, spec.MatchFactProvider = nil, nil, nil
	if _, match, err := produceDerivationFixture(t, spec, 17, 23); err != nil || match == nil {
		t.Fatalf("无外部 Provider 的原生匹配失败: match=%#v err=%v", match, err)
	}
}

func TestFactDerivationRejectsDescriptorClaims(t *testing.T) {
	for _, test := range []struct {
		scope FactScope
		name  string
	}{
		{FactScopeTick, "tick-native"}, {FactScopeObject, "object-wait"}, {FactScopeMatch, "match-count"},
	} {
		t.Run(string(test.scope), func(t *testing.T) {
			spec, external := derivationFixtureSpec(t)
			claimed := FactSpec{Name: test.name, Type: FactTypeInt64, Scope: test.scope}
			switch test.scope {
			case FactScopeTick:
				p := spec.FactProvider.(testDescribedTickProvider)
				p.descriptor.Facts = append(p.descriptor.Facts, claimed)
				spec.FactProvider = p
			case FactScopeObject:
				p := spec.ObjectFactProvider.(testDescribedObjectProvider)
				p.descriptor.Facts = append(p.descriptor.Facts, claimed)
				spec.ObjectFactProvider = p
			case FactScopeMatch:
				external.descriptor.Facts = append(external.descriptor.Facts, claimed)
			}
			_, err := NewLogicalNode(spec)
			var handshake *ProviderHandshakeError
			if !errors.As(err, &handshake) || handshake.Code != ProviderHandshakeDuplicateFact || handshake.Name != test.name {
				t.Fatalf("未拒绝描述符冲突: %v", err)
			}
		})
	}
}

func TestFactDerivationOtherScopeRetainsExternalProviderBehavior(t *testing.T) {
	spec, _ := derivationFixtureSpec(t)
	var document map[string]json.RawMessage
	if err := json.Unmarshal(spec.RuleJSON, &document); err != nil {
		t.Fatal(err)
	}
	document["factDerivation"] = json.RawMessage(`{
		"schemaVersion":"fact-derivation/v1",
		"match":[
			{"output":"match-count","op":"count_tickets","params":{}},
			{"output":"match-total","op":"int64_add","params":{"input":{"source":"object_fact","name":"object-external"}}}
		]
	}`)
	var err error
	spec.RuleJSON, err = json.Marshal(document)
	if err != nil {
		t.Fatal(err)
	}
	tick := spec.FactProvider.(testDescribedTickProvider)
	tick.descriptor.Facts = append(tick.descriptor.Facts,
		FactSpec{Name: "tick-native", Type: FactTypeInt64, Scope: FactScopeTick},
		FactSpec{Name: "match-count", Type: FactTypeInt64, Scope: FactScopeTick},
	)
	tick.callback = func(context.Context, TickFactInput) (Facts, error) {
		return Facts{Int64Values: map[string]int64{"tick-native": 99, "tick-external": 1000, "unused-tick": 3}}, nil
	}
	spec.FactProvider = tick
	object := spec.ObjectFactProvider.(testDescribedObjectProvider)
	object.descriptor.Facts = append(object.descriptor.Facts,
		FactSpec{Name: "object-wait", Type: FactTypeInt64, Scope: FactScopeObject},
		FactSpec{Name: "object-valid", Type: FactTypeUint64s, Scope: FactScopeObject, MaxValues: 2},
	)
	object.callback = func(ticket *Ticket, now int64, tick Facts, out ObjectFactWriter) error {
		if tick.Int64Values["unused-tick"] != 3 {
			return errors.New("外部 Tick 的额外字段丢失")
		}
		if err := out.SetInt64("object-wait", now-ticket.CreatedAt); err != nil {
			return err
		}
		if err := out.SetUint64s("object-valid", ticket.Uint64Lists["blocked"]); err != nil {
			return err
		}
		return out.SetInt64("object-external", ticket.Int64Values["score"])
	}
	spec.ObjectFactProvider = object
	node, match, err := produceDerivationFixture(t, spec, 17, 23)
	if err != nil || match == nil || match.Facts.Int64Values["match-total"] != 40 {
		t.Fatalf("其他作用域的外部 Provider 行为改变: match=%#v err=%v", match, err)
	}
	descriptors := node.ProviderDescriptors()
	if descriptors.Tick.ID != "test.tick" || descriptors.Object.ID != "test.object" {
		t.Fatalf("未派生的作用域描述符发生变化: %#v", descriptors)
	}
}

func TestFactDerivationDescriptorIdentityDoesNotDependOnRuleParameters(t *testing.T) {
	spec, _ := derivationFixtureSpec(t)
	first, err := NewLogicalNode(spec)
	if err != nil {
		t.Fatal(err)
	}
	spec.RuleJSON = []byte(strings.Replace(string(spec.RuleJSON), `"value":99`, `"value":98`, 1))
	second, err := NewLogicalNode(spec)
	if err != nil {
		t.Fatal(err)
	}
	before, after := first.ProviderDescriptors().Tick, second.ProviderDescriptors().Tick
	if before.ID != after.ID || before.Version != after.Version {
		t.Fatalf("规则参数影响描述符身份: before=%#v after=%#v", before, after)
	}
	p := spec.FactProvider.(testDescribedTickProvider)
	p.descriptor.ID, p.descriptor.Version = "another.tick", "v3"
	spec.FactProvider = p
	third, err := NewLogicalNode(spec)
	if err != nil {
		t.Fatal(err)
	}
	changed := third.ProviderDescriptors().Tick
	if before.ID == changed.ID || before.Version == changed.Version {
		t.Fatalf("外部实现身份未进入组合描述符: before=%#v after=%#v", before, changed)
	}
}

func TestFactDerivationMixedRejectsUnownedOutputs(t *testing.T) {
	for _, test := range []struct {
		name string
		edit func(*LogicalNodeSpec, *derivationMatchFixture)
	}{
		{"tick_derived_wrong_type", func(spec *LogicalNodeSpec, _ *derivationMatchFixture) {
			p := spec.FactProvider.(testDescribedTickProvider)
			p.callback = func(context.Context, TickFactInput) (Facts, error) {
				return Facts{StringLists: map[string][]string{"tick-native": {"collision"}}}, nil
			}
			spec.FactProvider = p
		}},
		{"tick_undeclared", func(spec *LogicalNodeSpec, _ *derivationMatchFixture) {
			p := spec.FactProvider.(testDescribedTickProvider)
			p.callback = func(context.Context, TickFactInput) (Facts, error) {
				return Facts{Int64Values: map[string]int64{"unused-tick": 1}}, nil
			}
			spec.FactProvider = p
		}},
		{"object_writer", func(spec *LogicalNodeSpec, _ *derivationMatchFixture) {
			p := spec.ObjectFactProvider.(testDescribedObjectProvider)
			p.callback = func(_ *Ticket, _ int64, _ Facts, out ObjectFactWriter) error { return out.SetInt64("object-wait", 1) }
			spec.ObjectFactProvider = p
		}},
		{"object_direct_map", func(spec *LogicalNodeSpec, _ *derivationMatchFixture) {
			p := spec.ObjectFactProvider.(testDescribedObjectProvider)
			p.callback = func(_ *Ticket, _ int64, _ Facts, out ObjectFactWriter) error {
				if err := out.SetInt64("object-external", 1); err != nil {
					return err
				}
				out.Values().Int64Values["object-wait"] = 1
				return nil
			}
			spec.ObjectFactProvider = p
		}},
		{"match_derived_wrong_type", func(_ *LogicalNodeSpec, p *derivationMatchFixture) {
			p.initialize = func(InitializeInput) (Facts, error) {
				return Facts{StringLists: map[string][]string{"match-count": {"collision"}}, Int64Values: map[string]int64{"match-external": 1}}, nil
			}
		}},
		{"match_missing", func(_ *LogicalNodeSpec, p *derivationMatchFixture) {
			p.initialize = func(InitializeInput) (Facts, error) { return Facts{}, nil }
		}},
		{"join_missing", func(_ *LogicalNodeSpec, p *derivationMatchFixture) {
			p.join = func(JoinInput) (Facts, error) { return Facts{}, nil }
		}},
	} {
		t.Run(test.name, func(t *testing.T) {
			spec, provider := derivationFixtureSpec(t)
			test.edit(&spec, provider)
			node, match, err := produceDerivationFixture(t, spec, 17, 23)
			var factErr *fact.Error
			if err == nil || !errors.As(err, &factErr) || match != nil || node.Len() != 2 {
				t.Fatalf("未拒绝非法输出或错误提交票据: match=%#v err=%v", match, err)
			}
		})
	}
}

func TestFactDerivationMixedPropagatesProviderErrors(t *testing.T) {
	sentinel := errors.New("外部 Provider 失败")
	for _, test := range []struct {
		name string
		edit func(*LogicalNodeSpec, *derivationMatchFixture)
	}{
		{"tick", func(spec *LogicalNodeSpec, _ *derivationMatchFixture) {
			p := spec.FactProvider.(testDescribedTickProvider)
			p.callback = func(context.Context, TickFactInput) (Facts, error) { return Facts{}, sentinel }
			spec.FactProvider = p
		}},
		{"object", func(spec *LogicalNodeSpec, _ *derivationMatchFixture) {
			p := spec.ObjectFactProvider.(testDescribedObjectProvider)
			p.callback = func(*Ticket, int64, Facts, ObjectFactWriter) error { return sentinel }
			spec.ObjectFactProvider = p
		}},
		{"initialize", func(_ *LogicalNodeSpec, p *derivationMatchFixture) {
			p.initialize = func(InitializeInput) (Facts, error) { return Facts{}, sentinel }
		}},
		{"join", func(_ *LogicalNodeSpec, p *derivationMatchFixture) {
			p.join = func(JoinInput) (Facts, error) { return Facts{}, sentinel }
		}},
	} {
		t.Run(test.name, func(t *testing.T) {
			spec, provider := derivationFixtureSpec(t)
			test.edit(&spec, provider)
			node, match, err := produceDerivationFixture(t, spec, 17, 23)
			if !errors.Is(err, sentinel) || match != nil || node.Len() != 2 {
				t.Fatalf("错误未传播或票据被提交: match=%#v err=%v", match, err)
			}
		})
	}
}

func TestFactDerivationNativeMatchFailureDoesNotCommit(t *testing.T) {
	spec, provider := derivationFixtureSpec(t)
	joinCalls := 0
	provider.join = func(JoinInput) (Facts, error) { joinCalls++; return Facts{}, nil }
	node, match, err := produceDerivationFixture(t, spec, math.MaxInt64, 1)
	if err == nil || !strings.Contains(err.Error(), "overflow") || match != nil || node.Len() != 2 || joinCalls != 0 {
		t.Fatalf("溢出未中止或调用外部更新: match=%#v err=%v calls=%d", match, err, joinCalls)
	}
}

func TestFactDerivationMergeAndDetectsCrossTypeCollision(t *testing.T) {
	external := Facts{StringLists: map[string][]string{"external": {"a"}}}
	derived := Facts{Uint64Lists: map[string][]uint64{"native": {1}}}
	merged, err := mergeFactValues("facts.match", external, derived)
	if err != nil {
		t.Fatal(err)
	}
	snapshot := fact.Clone(merged)
	snapshot.StringLists["external"][0] = "changed"
	snapshot.Uint64Lists["native"][0] = 2
	if external.StringLists["external"][0] != "a" || derived.Uint64Lists["native"][0] != 1 {
		t.Fatalf("合并结果仍引用输入: external=%#v derived=%#v", external, derived)
	}
	_, err = mergeFactValues("facts.match", external, fact.Values{Int64Values: map[string]int64{"external": 1}})
	var factErr *fact.Error
	if !errors.As(err, &factErr) || factErr.Code != "DUPLICATE_FACT_WRITE" {
		t.Fatalf("跨类型重名未被拒绝: %v", err)
	}
}
