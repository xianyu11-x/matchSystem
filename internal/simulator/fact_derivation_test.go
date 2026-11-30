package simulator

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/xianyu11-x/matchSystem/pkg/common"
	"github.com/xianyu11-x/matchSystem/pkg/matchsystem"
)

func derivationScenario(t *testing.T, pure bool) Scenario {
	t.Helper()
	scenario := formRuntimeScenario(t, `{"type":"arrival","params":{}}`, `{"type":"constant","params":{"value":0}}`, true)
	scenario.Rules[0].ObjectFactProvider = nil
	var rule map[string]any
	if err := json.Unmarshal(scenario.Rules[0].RuleJSON, &rule); err != nil {
		t.Fatal(err)
	}
	decode := func(raw string) any {
		var value any
		if err := json.Unmarshal([]byte(raw), &value); err != nil {
			t.Fatal(err)
		}
		return value
	}
	if pure {
		rule["contract"].(map[string]any)["facts"] = decode(`[
			{"name":"waitingCount","type":"int64","scope":"tick"},
			{"name":"waitingTime","type":"int64","scope":"object"},
			{"name":"memberCount","type":"int64","scope":"match"}]`)
		rule["factDerivation"] = decode(`{"schemaVersion":"fact-derivation/v1",
			"tick":[{"output":"waitingCount","op":"int64_constant","params":{"value":7}}],
			"object":[{"output":"waitingTime","op":"elapsed_since_created_at","params":{}}],
			"match":[{"output":"memberCount","op":"count_tickets","params":{}}]}`)
	} else {
		rule["contract"].(map[string]any)["facts"] = decode(`[
			{"name":"clock","type":"int64","scope":"tick"},
			{"name":"waitingCount","type":"int64","scope":"tick"},
			{"name":"waitingTime","type":"int64","scope":"object"},
			{"name":"latencyMs","type":"int64","scope":"object"},
			{"name":"realCount","type":"int64","scope":"match"},
			{"name":"peakLatency","type":"int64","scope":"match"},
			{"name":"memberCount","type":"int64","scope":"match"}]`)
		rule["factDerivation"] = decode(`{"schemaVersion":"fact-derivation/v1",
			"tick":[{"output":"clock","op":"int64_constant","params":{"value":7}}],
			"object":[{"output":"waitingTime","op":"elapsed_since_created_at","params":{}}],
			"match":[{"output":"realCount","op":"count_tickets","params":{}},
			{"output":"peakLatency","op":"int64_max","params":{"input":{"source":"object_fact","name":"latencyMs"}}}]}`)
	}
	var err error
	scenario.Rules[0].RuleJSON, err = json.Marshal(rule)
	if err != nil {
		t.Fatal(err)
	}
	return scenario
}

func addDerivationTickets(t *testing.T, sim *Simulator, scenario Scenario) {
	t.Helper()
	for _, id := range []uint64{1, 2} {
		_, err := sim.AddTicket(context.Background(), TicketInput{
			Rule: scenario.Rules[0].LogicalNode.Rule, TicketID: id, CreatedAt: 100,
			StringLists: map[string][]string{"pool": {"all"}},
			// 宿主输入仍由完整契约校验；派生算子负责实际结果。
			ObjectFacts: FactSnapshot{Int64Values: map[string]int64{"waitingTime": 999}},
		})
		if err != nil {
			t.Fatal(err)
		}
	}
}

func TestSimulatorPureFactDerivationWithoutDefaultProviders(t *testing.T) {
	scenario := derivationScenario(t, true)
	sim, err := NewSimulator(scenario)
	if err != nil {
		t.Fatal(err)
	}
	defer sim.Close()
	metadata, err := sim.FactMetadata(context.Background(), scenario.Rules[0].LogicalNode)
	if err != nil {
		t.Fatal(err)
	}
	for scope, descriptor := range map[string]*matchsystem.ProviderDescriptor{
		"tick": metadata.TickProviderDescriptor, "object": metadata.ObjectProviderDescriptor, "match": metadata.MatchProviderDescriptor,
	} {
		if descriptor == nil || descriptor.ID != "matchsystem.fact-derivation."+scope || descriptor.Version != "v1" {
			t.Fatalf("%s 的原生描述符错误：%+v", scope, descriptor)
		}
	}
	if metadata.TickProviderDescriptorSource != "go" || metadata.ObjectProviderDescriptorSource != "go" || metadata.MatchProviderDescriptorSource != "go" || len(metadata.ContractFacts) != 3 {
		t.Fatalf("原生元数据错误：%+v", metadata)
	}
	addDerivationTickets(t, sim, scenario)
	result, err := sim.RunRound(context.Background(), 1000, 0)
	if err != nil || len(result.Matches) != 1 {
		t.Fatalf("纯原生规则执行失败：%+v, %v", result, err)
	}
	if result.Matches[0].Facts.Int64Values["memberCount"] != 2 || result.Matches[0].Tickets[0].ObjectFacts.Int64Values["waitingTime"] != 900 {
		t.Fatalf("原生结果错误：%+v", result.Matches[0])
	}
	invalid := scenario.Clone()
	invalid.Rules[0].TickFacts.Int64Values = map[string]int64{"waitingCount": 3}
	if report := ValidateScenario(invalid); report.Valid {
		t.Fatal("静态 Tick 值不应覆盖派生结果")
	}
}

func TestSimulatorMixedDefaultProvidersAndReplay(t *testing.T) {
	scenario := derivationScenario(t, false)
	sim, err := NewSimulator(scenario)
	if err != nil {
		t.Fatal(err)
	}
	defer sim.Close()
	metadata, err := sim.FactMetadata(context.Background(), scenario.Rules[0].LogicalNode)
	if err != nil {
		t.Fatal(err)
	}
	if len(metadata.ContractFacts) != 7 || metadata.TickProviderDescriptorSource != "mixed" || metadata.ObjectProviderDescriptorSource != "mixed" || metadata.MatchProviderDescriptorSource != "mixed" {
		t.Fatalf("混合元数据错误：%+v", metadata)
	}
	if metadata.ObjectProviderDescriptor == nil || !strings.Contains(metadata.ObjectProviderDescriptor.ID, ".mixed.") {
		t.Fatalf("混合描述符错误：%+v", metadata.ObjectProviderDescriptor)
	}
	ctx := context.Background()
	for _, id := range []uint64{1, 2} {
		_, err := sim.AddTicket(ctx, TicketInput{Rule: scenario.Rules[0].LogicalNode.Rule, TicketID: id, CreatedAt: 100,
			StringLists: map[string][]string{"pool": {"all"}},
			ObjectFacts: FactSnapshot{Int64Values: map[string]int64{"latencyMs": int64(id * 10), "waitingTime": 999}}})
		if err != nil {
			t.Fatal(err)
		}
	}
	result, err := sim.RunRound(ctx, 1000, 0)
	if err != nil || len(result.Matches) != 1 {
		t.Fatalf("混合规则执行失败：%+v, %v", result, err)
	}
	match := result.Matches[0]
	if match.Facts.Int64Values["memberCount"] != 2 || match.Facts.Int64Values["realCount"] != 2 || match.Facts.Int64Values["peakLatency"] != 20 || match.Tickets[0].ObjectFacts.Int64Values["waitingTime"] != 900 {
		t.Fatalf("混合结果错误：%+v", match)
	}
	var target map[string]any
	if err := json.Unmarshal(scenario.Rules[0].RuleJSON, &target); err != nil {
		t.Fatal(err)
	}
	target["ruleKey"].(map[string]any)["ruleId"] = 2
	targetJSON, err := json.Marshal(target)
	if err != nil {
		t.Fatal(err)
	}
	installReplayTarget(t, sim, targetJSON)
	extracted := extractedReplay(t, sim)
	replayed, err := sim.ReplayTimeline(ctx, ReplayRequest{TimelineJSON: extracted.TimelineJSON, TargetRuleID: "2"})
	if err != nil || replayed.Status != "completed" || replayed.Matches != 1 {
		t.Fatalf("混合规则回放失败：%+v, %v", replayed, err)
	}
}

type derivationTestMatchProvider struct{ joined *bool }

func (p derivationTestMatchProvider) Describe() (matchsystem.ProviderDescriptor, error) {
	return matchsystem.ProviderDescriptor{ID: "test.match", Version: "v1", Facts: []matchsystem.FactSpec{{Name: "memberCount", Type: matchsystem.FactTypeInt64, Scope: matchsystem.FactScopeMatch}}}, nil
}
func (p derivationTestMatchProvider) Initialize(_ context.Context, input matchsystem.InitializeInput) (matchsystem.Facts, error) {
	if input.TickFacts.Int64Values["clock"] != 7 || input.TickFacts.Int64Values["waitingCount"] != 2 || input.SeedFacts.Int64Values["waitingTime"] != 900 || input.SeedFacts.Int64Values["latencyMs"] != 7 {
		return matchsystem.Facts{}, fmt.Errorf("初始化未收到完整 Tick 和 Object 快照：%+v", input)
	}
	return matchsystem.Facts{Int64Values: map[string]int64{"memberCount": 1}}, nil
}
func (p derivationTestMatchProvider) OnJoin(_ context.Context, input matchsystem.JoinInput) (matchsystem.Facts, error) {
	if input.MatchFactsBefore.Int64Values["realCount"] != 1 || input.MatchFactsBefore.Int64Values["peakLatency"] != 7 || input.TickFacts.Int64Values["clock"] != 7 {
		return matchsystem.Facts{}, fmt.Errorf("加入回调未收到完整快照：%+v", input)
	}
	*p.joined = true
	return matchsystem.Facts{Int64Values: map[string]int64{"memberCount": input.MatchFactsBefore.Int64Values["realCount"] + 1}}, nil
}

func TestSimulatorMixedGoProvidersReceiveFullInputs(t *testing.T) {
	scenario := derivationScenario(t, false)
	joined := false
	scenario.Rules[0].MatchFactProvider = derivationTestMatchProvider{joined: &joined}
	scenario.Rules[0].ObjectFactProvider = simulatorTestObjectProviderFor(func(_ *common.Ticket, _ int64, tick matchsystem.Facts, out matchsystem.ObjectFactWriter) error {
		if tick.Int64Values["clock"] != 7 || tick.Int64Values["waitingCount"] != 2 {
			return fmt.Errorf("Object 回调未收到完整 Tick 快照：%+v", tick)
		}
		return out.SetInt64("latencyMs", tick.Int64Values["clock"])
	}, matchsystem.ProviderDescriptor{ID: "test.object", Version: "v1", Facts: []matchsystem.FactSpec{{Name: "latencyMs", Type: matchsystem.FactTypeInt64, Scope: matchsystem.FactScopeObject}}})
	sim, err := NewSimulator(scenario)
	if err != nil {
		t.Fatal(err)
	}
	defer sim.Close()
	addDerivationTickets(t, sim, scenario)
	result, err := sim.RunRound(context.Background(), 1000, 0)
	if err != nil || len(result.Matches) != 1 || !joined {
		t.Fatalf("Go 混合回调执行失败：%+v, %v", result, err)
	}
}

const mixedDerivationPython = `def describe():
    names = {item["Name"] for item in _provider_context["ContractFacts"]}
    if names != {"waitingCount", "latencyMs", "memberCount"}:
        raise ValueError("unexpected external facts: " + repr(names))
    if _provider_context["TickFacts"]["Int64Values"]["waitingCount"] != 2:
        raise ValueError("missing static external tick fact")
    return {
        "tick": {"id": "python.tick", "version": "v1", "facts": [{"name": "waitingCount", "type": "int64", "scope": "tick"}]},
        "object": {"id": "python.object", "version": "v1", "facts": [{"name": "latencyMs", "type": "int64", "scope": "object"}]},
        "match": {"id": "python.match", "version": "v1", "facts": [{"name": "memberCount", "type": "int64", "scope": "match"}]},
    }

def provide(method, data):
    if method == "tick":
        return {"Int64Values": {"waitingCount": 2}}
    if method == "object":
        assert data["TickFacts"]["Int64Values"]["clock"] == 7
        assert data["TickFacts"]["Int64Values"]["waitingCount"] == 2
        assert data["ObjectFacts"]["Int64Values"]["waitingTime"] == 999
        return {"Int64Values": {"latencyMs": 7}}
    if method == "initialize":
        assert data["SeedFacts"]["Int64Values"]["waitingTime"] == 900
        assert data["TickFacts"]["Int64Values"]["clock"] == 7
        return {"Int64Values": {"memberCount": 1}}
    if method == "join":
        assert data["MatchFactsBefore"]["Int64Values"]["realCount"] == 1
        assert data["MatchFactsBefore"]["Int64Values"]["peakLatency"] == 7
        return {"Int64Values": {"memberCount": data["MatchFactsBefore"]["Int64Values"]["realCount"] + 1}}
    raise ValueError("unexpected method")
`

func mixedPythonScenario(t *testing.T, source string) Scenario {
	t.Helper()
	scenario := derivationScenario(t, false)
	scenario.Rules[0].TickFacts.Int64Values = map[string]int64{"waitingCount": 2}
	scenario.Rules[0].PythonProvider = &PythonProviderConfig{Python: testPythonExecutable(t), Script: writePythonProviderScript(t, source), TimeoutMS: 3000}
	return scenario
}

func TestSimulatorMixedPythonHandshakeCallbacksAndReplay(t *testing.T) {
	scenario := mixedPythonScenario(t, mixedDerivationPython)
	sim, err := NewSimulator(scenario)
	if err != nil {
		t.Fatal(err)
	}
	defer sim.Close()
	ctx := context.Background()
	metadata, err := sim.FactMetadata(ctx, scenario.Rules[0].LogicalNode)
	if err != nil || metadata.TickProviderDescriptorSource != "mixed" || metadata.ObjectProviderDescriptorSource != "mixed" || metadata.MatchProviderDescriptorSource != "mixed" {
		t.Fatalf("Python 混合来源错误：%+v, %v", metadata, err)
	}
	addDerivationTickets(t, sim, scenario)
	result, err := sim.RunRound(ctx, 1000, 0)
	if err != nil || len(result.Matches) != 1 || result.Matches[0].Facts.Int64Values["realCount"] != 2 || result.Matches[0].Facts.Int64Values["peakLatency"] != 7 {
		t.Fatalf("Python 混合规则执行失败：%+v, %v", result, err)
	}
	var target map[string]any
	if err := json.Unmarshal(scenario.Rules[0].RuleJSON, &target); err != nil {
		t.Fatal(err)
	}
	target["ruleKey"].(map[string]any)["ruleId"] = 2
	targetJSON, err := json.Marshal(target)
	if err != nil {
		t.Fatal(err)
	}
	installReplayTarget(t, sim, targetJSON)
	extracted := extractedReplay(t, sim)
	key := scenario.Rules[0].LogicalNode
	replayed, err := sim.ReplayTimeline(ctx, ReplayRequest{TimelineJSON: extracted.TimelineJSON, TargetRuleID: "2", ProviderLogicalNode: &key})
	if err != nil || replayed.Status != "completed" || replayed.Matches != 1 {
		t.Fatalf("Python 混合规则回放失败：%+v, %v", replayed, err)
	}
}

func TestSimulatorPythonAndDerivationAcrossScopes(t *testing.T) {
	scenario := derivationScenario(t, true)
	var rule map[string]any
	if err := json.Unmarshal(scenario.Rules[0].RuleJSON, &rule); err != nil {
		t.Fatal(err)
	}
	delete(rule["factDerivation"].(map[string]any), "match")
	var err error
	scenario.Rules[0].RuleJSON, err = json.Marshal(rule)
	if err != nil {
		t.Fatal(err)
	}
	script := writePythonProviderScript(t, `def describe():
    assert [item["Name"] for item in _provider_context["ContractFacts"]] == ["memberCount"]
    return {"match": {"id": "python.match", "version": "v1", "facts": [{"name": "memberCount", "type": "int64", "scope": "match"}]}}

def provide(method, data):
    assert data["TickFacts"]["Int64Values"]["waitingCount"] == 7
    if method == "initialize":
        assert data["SeedFacts"]["Int64Values"]["waitingTime"] == 900
        return {"Int64Values": {"memberCount": 1}}
    if method == "join":
        return {"Int64Values": {"memberCount": data["MatchFactsBefore"]["Int64Values"]["memberCount"] + 1}}
    raise ValueError("unexpected method")
`)
	scenario.Rules[0].PythonProvider = &PythonProviderConfig{Python: testPythonExecutable(t), Script: script, TimeoutMS: 3000}
	sim, err := NewSimulator(scenario)
	if err != nil {
		t.Fatal(err)
	}
	defer sim.Close()
	metadata, err := sim.FactMetadata(context.Background(), scenario.Rules[0].LogicalNode)
	if err != nil || metadata.TickProviderDescriptorSource != "go" || metadata.ObjectProviderDescriptorSource != "go" || metadata.MatchProviderDescriptorSource != "python" {
		t.Fatalf("跨作用域来源错误：%+v, %v", metadata, err)
	}
	addDerivationTickets(t, sim, scenario)
	result, err := sim.RunRound(context.Background(), 1000, 0)
	if err != nil || len(result.Matches) != 1 || result.Matches[0].Facts.Int64Values["memberCount"] != 2 {
		t.Fatalf("Python 与原生跨作用域执行失败：%+v, %v", result, err)
	}
}

func TestReplayReportsSameRuleWithStaleDerivedFactConfiguration(t *testing.T) {
	scenario := derivationScenario(t, true)
	var rule map[string]any
	if err := json.Unmarshal(scenario.Rules[0].RuleJSON, &rule); err != nil {
		t.Fatal(err)
	}
	facts := rule["contract"].(map[string]any)["facts"].([]any)
	facts[0].(map[string]any)["name"] = "blacklistExpireAfterMs"
	derivation := rule["factDerivation"].(map[string]any)
	derivation["tick"].([]any)[0].(map[string]any)["output"] = "blacklistExpireAfterMs"
	delete(derivation, "match")
	currentRule, err := json.Marshal(rule)
	if err != nil {
		t.Fatal(err)
	}
	scenario.Rules[0].RuleJSON = currentRule
	script := writePythonProviderScript(t, `def describe():
    return {"match": {"id": "python.match", "version": "v1", "facts": [{"name": "memberCount", "type": "int64", "scope": "match"}]}}
def provide(method, data):
    if method == "initialize":
        return {"Int64Values": {"memberCount": 1}}
    if method == "join":
        return {"Int64Values": {"memberCount": data["MatchFactsBefore"]["Int64Values"]["memberCount"] + 1}}
    raise ValueError("unexpected method")
`)
	scenario.Rules[0].PythonProvider = &PythonProviderConfig{Python: testPythonExecutable(t), Script: script, TimeoutMS: 3000}
	sim, err := NewSimulator(scenario)
	if err != nil {
		t.Fatal(err)
	}
	defer sim.Close()
	ctx := context.Background()
	addDerivationTickets(t, sim, scenario)
	result, err := sim.RunRound(ctx, 1000, 0)
	if err != nil || len(result.Matches) != 1 {
		t.Fatalf("源规则执行失败：%+v, %v", result, err)
	}
	extracted := extractedReplay(t, sim)
	key := scenario.Rules[0].LogicalNode
	ruleID := fmt.Sprint(key.Rule.RuleID)

	// 规则库保存了同一 ID 的旧配置，运行场景仍使用内置 Tick 算子。
	delete(derivation, "tick")
	staleRule, err := json.Marshal(rule)
	if err != nil {
		t.Fatal(err)
	}
	rule["ruleKey"].(map[string]any)["ruleId"] = 2
	otherRule, err := json.Marshal(rule)
	if err != nil {
		t.Fatal(err)
	}
	library, err := sim.RuleLibrary(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = sim.ReplaceRuleLibrary(ctx, library.Revision, []json.RawMessage{staleRule, otherRule}); err != nil {
		t.Fatal(err)
	}
	request := ReplayRequest{TimelineJSON: extracted.TimelineJSON, TargetRuleID: ruleID, ProviderLogicalNode: &key}
	_, err = sim.ReplayTimeline(ctx, request)
	if err == nil || !strings.Contains(err.Error(), "PROVIDER_INCOMPATIBLE") || !strings.Contains(err.Error(), "blacklistExpireAfterMs") || !strings.Contains(err.Error(), "来源不一致") {
		t.Fatalf("同 ID 旧规则缺少具体提示：%v", err)
	}
	request.TargetRuleID = "2"
	_, err = sim.ReplayTimeline(ctx, request)
	if err == nil || !strings.Contains(err.Error(), "MISSING_FACT") || strings.Contains(err.Error(), "来源不一致") {
		t.Fatalf("不同规则应保留原有握手错误：%v", err)
	}

	// 规则库更新后使用同一份规则可以重放，并保持 Python Provider 隔离。
	library, err = sim.RuleLibrary(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = sim.ReplaceRuleLibrary(ctx, library.Revision, []json.RawMessage{currentRule, otherRule}); err != nil {
		t.Fatal(err)
	}
	request.TargetRuleID = ruleID
	replayed, err := sim.ReplayTimeline(ctx, request)
	if err != nil || replayed.Status != "completed" || replayed.Provider != "python" || replayed.Matches != 1 {
		t.Fatalf("更新规则库后同规则回放失败：%+v, %v", replayed, err)
	}
}

func TestSimulatorMixedPythonRejectsDerivedOutputAndDescriptor(t *testing.T) {
	t.Run("输出包含派生名称", func(t *testing.T) {
		source := strings.Replace(mixedDerivationPython, `return {"Int64Values": {"waitingCount": 2}}`, `return {"Int64Values": {"waitingCount": 2, "clock": 8}}`, 1)
		scenario := mixedPythonScenario(t, source)
		sim, err := NewSimulator(scenario)
		if err != nil {
			t.Fatal(err)
		}
		defer sim.Close()
		addDerivationTickets(t, sim, scenario)
		if _, err := sim.RunRound(context.Background(), 1000, 0); err == nil {
			t.Fatal("Python Provider 不应返回派生名称")
		}
	})
	t.Run("描述符包含派生名称", func(t *testing.T) {
		source := strings.Replace(mixedDerivationPython, `{"name": "waitingCount", "type": "int64", "scope": "tick"}]`, `{"name": "waitingCount", "type": "int64", "scope": "tick"}, {"name": "clock", "type": "int64", "scope": "tick"}]`, 1)
		scenario := mixedPythonScenario(t, source)
		if sim, err := NewSimulator(scenario); err == nil {
			sim.Close()
			t.Fatal("显式描述符不应声明派生名称")
		}
	})
}
