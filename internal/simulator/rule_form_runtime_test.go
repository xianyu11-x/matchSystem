package simulator

import (
	"context"
	"encoding/json"
	"reflect"
	"testing"

	"github.com/xianyu11-x/matchSystem/pkg/common"
)

// Exercise the same Scenario -> CompileRuleJSON -> LogicalNode path used by
// the form's PUT /scenario, observing actual match members instead of config.
func formRuntimeScenario(t *testing.T, seed, scoring string, pair bool) Scenario {
	t.Helper()
	scenario, _ := testScenario()
	var rule map[string]any
	if err := json.Unmarshal(scenario.Rules[0].RuleJSON, &rule); err != nil {
		t.Fatal(err)
	}
	decode := func(value string) any {
		var result any
		if err := json.Unmarshal([]byte(value), &result); err != nil {
			t.Fatal(err)
		}
		return result
	}
	rule["contract"] = decode(`{"schemaVersion":"logical-node-contract/v3","attributes":[{"name":"rating","type":"int64"},{"name":"level","type":"int64"},{"name":"pool","type":"strings","maxValues":1}],"facts":[],"indexes":[{"name":"pool","type":"multi_value","keyType":"string","maxDocumentValues":1,"maxQueryValues":1}]}`)
	rule["seedSelection"] = decode(seed)
	rule["scoring"] = decode(scoring)
	rule["runtime"] = decode(`{"maxPlayers":2,"candidateScoringLimitPerSeed":10,"candidateLimitPerSeed":1,"attemptLimitPerProduceMatch":10,"attemptLimitPerMatchRound":10}`)
	if pair {
		rule["contract"].(map[string]any)["facts"] = decode(`[{"name":"memberCount","type":"int64","scope":"match"}]`)
		rule["prefilter"] = decode(`{"schemaVersion":"prefilter/v3","bitmap":{"resultType":"bitmap","expr":{"op":"lookup_string","index":"pool","values":{"schemaVersion":"expression-scalar/v3","resultType":"strings","expr":{"op":"strings_literal","values":["all"]}}}}}`)
		rule["evaluation"].(map[string]any)["canComplete"] = decode(`{"schemaVersion":"expression-scalar/v3","resultType":"bool","expr":{"op":"int64_gte","left":{"op":"int64_ref","source":"match_facts","name":"memberCount"},"right":{"op":"int64_literal","value":2}}}`)
	}
	encoded, err := json.Marshal(rule)
	if err != nil {
		t.Fatal(err)
	}
	scenario.Rules[0].RuleJSON = encoded
	return scenario
}

func formRuntimeMembers(t *testing.T, scenario Scenario, count int) []common.TicketID {
	t.Helper()
	return formRuntimeMembersWithAttributes(t, scenario, count, []map[string]int64{
		{"rating": 0, "level": 0},
		{"rating": 10, "level": 100},
		{"rating": 20, "level": 0},
	})
}

func formRuntimeMembersWithAttributes(t *testing.T, scenario Scenario, count int, attributes []map[string]int64) []common.TicketID {
	t.Helper()
	return formRuntimeMembersWithCreatedAt(t, scenario, count, attributes, []int64{400, 300, 200})
}

func formRuntimeMembersWithCreatedAt(t *testing.T, scenario Scenario, count int, attributes []map[string]int64, createdAt []int64) []common.TicketID {
	t.Helper()
	service, err := NewService(scenario)
	if err != nil {
		t.Fatal(err)
	}
	defer service.Close()
	ctx := context.Background()
	for index, created := range createdAt {
		_, err := service.AddTicket(ctx, TicketInput{Rule: scenario.Rules[0].LogicalNode.Rule, TicketID: common.TicketID(index + 1), CreatedAt: created, StringLists: map[string][]string{"pool": {"all"}}, Int64Values: attributes[index]})
		if err != nil {
			t.Fatal(err)
		}
	}
	if err := service.BeginRound(ctx, 1000); err != nil {
		t.Fatal(err)
	}
	var members []common.TicketID
	for range count {
		result, err := service.ProduceMatch(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if result.Match == nil {
			t.Fatal("expected a match")
		}
		for _, ticket := range result.Match.Tickets {
			members = append(members, ticket.TicketID)
		}
	}
	return members
}

func TestRuleFormSeedSelectionReachesRuntime(t *testing.T) {
	for _, test := range []struct {
		name, seed string
		want       []common.TicketID
	}{
		{"arrival", `{"type":"arrival","params":{}}`, []common.TicketID{1, 2, 3}},
		{"oldest", `{"type":"oldest","params":{}}`, []common.TicketID{3, 2, 1}},
		{"weighted latest only", `{"type":"latest_oldest_weighted","params":{"latestWeight":80,"oldestWeight":0}}`, []common.TicketID{3, 2, 1}},
		{"weighted oldest only", `{"type":"latest_oldest_weighted","params":{"latestWeight":0,"oldestWeight":20}}`, []common.TicketID{3, 2, 1}},
		{"priority ascending", `{"type":"int64_priority","params":{"field":"rating","direction":"ascending"}}`, []common.TicketID{1, 2, 3}},
		{"priority descending", `{"type":"int64_priority","params":{"field":"rating","direction":"descending"}}`, []common.TicketID{3, 2, 1}},
	} {
		t.Run(test.name, func(t *testing.T) {
			got := formRuntimeMembers(t, formRuntimeScenario(t, test.seed, `{"type":"constant","params":{"value":0}}`, false), 3)
			if !reflect.DeepEqual(got, test.want) {
				t.Fatalf("members=%v want %v", got, test.want)
			}
		})
	}
	scenario := formRuntimeScenario(t, `{"type":"random","params":{"randomSeed":57}}`, `{"type":"constant","params":{"value":0}}`, false)
	first, second := formRuntimeMembers(t, scenario, 3), formRuntimeMembers(t, scenario, 3)
	if !reflect.DeepEqual(first, second) {
		t.Fatalf("random seed did not reproduce: %v / %v", first, second)
	}
}

func TestRuleFormWeightedSeedOrdersUseArrivalAndCreation(t *testing.T) {
	attributes := []map[string]int64{{"rating": 0}, {"rating": 10}, {"rating": 20}}
	for _, test := range []struct {
		name, seed string
		want       []common.TicketID
	}{
		{"latest arrival", `{"type":"latest_oldest_weighted","params":{"latestWeight":80,"oldestWeight":0}}`, []common.TicketID{3, 2, 1}},
		{"oldest creation", `{"type":"latest_oldest_weighted","params":{"latestWeight":0,"oldestWeight":20}}`, []common.TicketID{1, 2, 3}},
		{"equal weights", `{"type":"latest_oldest_weighted","params":{"latestWeight":1,"oldestWeight":1}}`, []common.TicketID{3, 1, 2}},
	} {
		t.Run(test.name, func(t *testing.T) {
			scenario := formRuntimeScenario(t, test.seed, `{"type":"constant","params":{"value":0}}`, false)
			got := formRuntimeMembersWithCreatedAt(t, scenario, 3, attributes, []int64{100, 200, 300})
			if !reflect.DeepEqual(got, test.want) {
				t.Fatalf("members=%v want %v", got, test.want)
			}
		})
	}
}

func TestRuleFormCandidateScoringReachesRuntime(t *testing.T) {
	for _, test := range []struct {
		name, scoring string
		candidate     common.TicketID
	}{
		{"constant", `{"type":"constant","params":{"value":3.5}}`, 2},
		{"created ascending", `{"type":"created_at","params":{"direction":"ascending","weight":2}}`, 3},
		{"created descending", `{"type":"created_at","params":{"direction":"descending","weight":2}}`, 2},
		{"field ascending", `{"type":"int64_field","params":{"field":"rating","direction":"ascending","weight":2,"missingScore":-100}}`, 2},
		{"field descending", `{"type":"int64_field","params":{"field":"rating","direction":"descending","weight":2,"missingScore":-100}}`, 3},
		{"weighted distance", `{"type":"int64_distance","params":{"fields":[{"field":"rating","weight":1},{"field":"level","weight":0.2}]}}`, 3},
	} {
		t.Run(test.name, func(t *testing.T) {
			got := formRuntimeMembers(t, formRuntimeScenario(t, `{"type":"arrival","params":{}}`, test.scoring, true), 1)
			if !reflect.DeepEqual(got, []common.TicketID{1, test.candidate}) {
				t.Fatalf("members=%v, expected seed 1 and candidate %d", got, test.candidate)
			}
		})
	}
}

func TestRuleFormDistanceMissingAttributeSortsLast(t *testing.T) {
	scenario := formRuntimeScenario(t, `{"type":"arrival","params":{}}`, `{"type":"int64_distance","params":{"fields":[{"field":"rating","weight":1},{"field":"level","weight":1}]}}`, true)
	got := formRuntimeMembersWithAttributes(t, scenario, 1, []map[string]int64{
		{"rating": 0, "level": 0},
		{"rating": 1},
		{"rating": 10, "level": 0},
	})
	if !reflect.DeepEqual(got, []common.TicketID{1, 3}) {
		t.Fatalf("members=%v, expected complete candidate 3 before missing candidate 2", got)
	}
}
