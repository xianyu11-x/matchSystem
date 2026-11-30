package matchsystem

import (
	"context"
	"math/rand"
	"reflect"
	"strings"
	"testing"

	"github.com/xianyu11-x/matchSystem/pkg/identity"
)

func newWeightedSeedRuntime(t *testing.T, latest, oldest int64) *latestOldestWeightedSeedOrderPolicy {
	t.Helper()
	runtime, err := NewSeedOrderPolicy(SeedOrderPolicyConfig{
		Kind: SeedOrderLatestOldestWeighted, LatestWeight: latest, OldestWeight: oldest,
	})
	if err != nil {
		t.Fatalf("create weighted runtime: %v", err)
	}
	return runtime.(*latestOldestWeightedSeedOrderPolicy)
}

func TestWeightedSeedOrderMaintainsRatioAcrossSingleAttemptRounds(t *testing.T) {
	runtime := newWeightedSeedRuntime(t, 51, 49)
	runtime.Add(&Ticket{TicketID: 1, CreatedAt: 1})
	runtime.Add(&Ticket{TicketID: 2, CreatedAt: 2})
	counts := map[TicketID]int{}
	for round := 0; round < 100; round++ {
		runtime.BeginRound(1)
		if !runtime.HasNext() {
			t.Fatalf("round %d has no seed", round)
		}
		id, ok := runtime.Next()
		if !ok || (id != 1 && id != 2) {
			t.Fatalf("round %d: got %d, ok=%v", round, id, ok)
		}
		counts[id]++
		if runtime.HasNext() {
			t.Fatalf("round %d exceeded limit", round)
		}
	}
	if counts[2] != 51 || counts[1] != 49 {
		t.Fatalf("latest:oldest counts=%d:%d, want 51:49", counts[2], counts[1])
	}
}

func TestWeightedSeedOrderMaintainsRatioAcrossShortRounds(t *testing.T) {
	runtime := newWeightedSeedRuntime(t, 80, 20)
	for id := TicketID(1); id <= 10; id++ {
		runtime.Add(&Ticket{TicketID: id, CreatedAt: int64(id)})
	}
	want := [][]TicketID{{10, 9}, {1, 10}, {10, 9}, {10, 1}, {10, 9}}
	for round, expected := range want {
		runtime.BeginRound(2)
		if got := collectRuntimeSeeds(runtime); !reflect.DeepEqual(got, expected) {
			t.Fatalf("round %d: got %v, want %v", round, got, expected)
		}
	}
}

func TestWeightedSeedOrderDeduplicatesOppositeSortAxes(t *testing.T) {
	runtime := newWeightedSeedRuntime(t, 1, 1)
	const count = 2000
	const limit = 500
	for id := TicketID(1); id <= count; id++ {
		// 创建时间越小，反而越晚 Add；两种排序的队首重合。
		runtime.Add(&Ticket{TicketID: id, CreatedAt: count + 1 - int64(id)})
	}
	runtime.BeginRound(limit)
	for index := 0; index < limit; index++ {
		if !runtime.HasNext() {
			t.Fatalf("stream stopped at %d", index)
		}
		got, ok := runtime.Next()
		if want := TicketID(count - index); !ok || got != want {
			t.Fatalf("seed %d: got %d, ok=%v, want %d", index, got, ok, want)
		}
	}
	if runtime.HasNext() || len(runtime.oldest.held) != limit || runtime.oldest.entries.Len() != count-limit {
		t.Fatalf("capped round state: hasNext=%v held=%d heap=%d", runtime.HasNext(), len(runtime.oldest.held), runtime.oldest.entries.Len())
	}
	steps := 0
	for element := runtime.arrival.entries.Back(); element != runtime.latestCursor; element = element.Prev() {
		if element == nil {
			t.Fatal("latest cursor is not in the arrival index")
		}
		steps++
	}
	if steps > limit {
		t.Fatalf("latest cursor traversed %d elements for %d yielded seeds", steps, limit)
	}
	assertOldestHeapIndexes(t, &runtime.oldest)

	runtime.BeginRound(count + 1)
	ids := collectRuntimeSeeds(runtime)
	if len(ids) != count || !uniqueSeedIDs(ids) {
		t.Fatalf("full overlapping round: got %d seeds, unique=%v", len(ids), uniqueSeedIDs(ids))
	}
	if runtime.HasNext() {
		t.Fatal("exhausted stream exposed another seed")
	}
}

func TestWeightedSeedOrderZeroWeightsAndStableTies(t *testing.T) {
	for _, test := range []struct {
		name           string
		latest, oldest int64
		want           []TicketID
	}{
		{name: "latest only", latest: 1, oldest: 0, want: []TicketID{3, 2, 1}},
		{name: "oldest only", latest: 0, oldest: 1, want: []TicketID{2, 3, 1}},
		{name: "equal weights tie chooses latest", latest: 1, oldest: 1, want: []TicketID{3, 2, 1}},
		{name: "sum larger than int32", latest: 2147483647, oldest: 2147483647, want: []TicketID{3, 2, 1}},
	} {
		t.Run(test.name, func(t *testing.T) {
			runtime := newWeightedSeedRuntime(t, test.latest, test.oldest)
			runtime.Add(&Ticket{TicketID: 1, CreatedAt: 2})
			runtime.Add(&Ticket{TicketID: 2, CreatedAt: 1})
			runtime.Add(&Ticket{TicketID: 3, CreatedAt: 1})
			runtime.BeginRound(5)
			if got := collectRuntimeSeeds(runtime); !reflect.DeepEqual(got, test.want) {
				t.Fatalf("got %v, want %v", got, test.want)
			}
		})
	}
}

func TestWeightedSeedOrderRemovalAndEmptyRounds(t *testing.T) {
	runtime := newWeightedSeedRuntime(t, 1, 1)
	for id := TicketID(1); id <= 6; id++ {
		runtime.Add(&Ticket{TicketID: id, CreatedAt: int64(id)})
	}
	runtime.BeginRound(0)
	if runtime.HasNext() {
		t.Fatal("zero limit must not expose a seed")
	}
	if _, ok := runtime.Next(); ok || runtime.latestCurrent != 0 || runtime.oldestCurrent != 0 {
		t.Fatal("zero-limit Next advanced state")
	}
	runtime.BeginRound(6)
	if got, ok := runtime.Next(); !ok || got != 6 {
		t.Fatalf("latest seed: got %d, ok=%v", got, ok)
	}
	if got, ok := runtime.Next(); !ok || got != 1 {
		t.Fatalf("oldest seed: got %d, ok=%v", got, ok)
	}
	// 删除游标位置、堆内条目以及 held 条目。
	runtime.Remove(5)
	runtime.Remove(4)
	runtime.Remove(1)
	runtime.Remove(6)
	runtime.Remove(6)
	if got := collectRuntimeSeeds(runtime); !reflect.DeepEqual(got, []TicketID{3, 2}) {
		t.Fatalf("seeds after removal: got %v", got)
	}
	assertOldestHeapIndexes(t, &runtime.oldest)
	runtime.BeginRound(6)
	if got := collectRuntimeSeeds(runtime); !reflect.DeepEqual(got, []TicketID{3, 2}) {
		t.Fatalf("held seeds were not restored: got %v", got)
	}
	runtime.Remove(2)
	runtime.Remove(3)
	beforeLatest, beforeOldest := runtime.latestCurrent, runtime.oldestCurrent
	runtime.BeginRound(6)
	if runtime.HasNext() {
		t.Fatal("empty runtime exposed a seed")
	}
	if _, ok := runtime.Next(); ok || runtime.latestCurrent != beforeLatest || runtime.oldestCurrent != beforeOldest {
		t.Fatal("empty Next advanced state")
	}
	runtime.Add(&Ticket{TicketID: 6, CreatedAt: 1})
	runtime.BeginRound(6)
	if got, ok := runtime.Next(); !ok || got != 6 || runtime.HasNext() {
		t.Fatalf("re-added singleton: got=%d ok=%v hasNext=%v", got, ok, runtime.HasNext())
	}
}

func TestWeightedSeedOrderRandomizedLifecycle(t *testing.T) {
	type referenceEntry struct {
		created  int64
		sequence int
	}
	rng := rand.New(rand.NewSource(12345))
	runtime := newWeightedSeedRuntime(t, 7, 3)
	live := make(map[TicketID]referenceEntry)
	latestCurrent, oldestCurrent, sequence := 0, 0, 0
	for round := 0; round < 1000; round++ {
		for update := 0; update < 3; update++ {
			id := TicketID(rng.Intn(12) + 1)
			if rng.Intn(3) == 0 {
				runtime.Remove(id)
				delete(live, id)
			} else {
				sequence++
				created := int64(rng.Intn(5))
				runtime.Add(&Ticket{TicketID: id, CreatedAt: created})
				live[id] = referenceEntry{created: created, sequence: sequence}
			}
		}
		limit := rng.Intn(7)
		runtime.BeginRound(limit)
		used := make(map[TicketID]bool)
		for yielded := 0; ; yielded++ {
			if rng.Intn(4) == 0 {
				id := TicketID(rng.Intn(12) + 1)
				runtime.Remove(id)
				delete(live, id)
			}
			var latestID, oldestID TicketID
			var latestEntry, oldestEntry referenceEntry
			for id, entry := range live {
				if used[id] {
					continue
				}
				if latestID == 0 || entry.sequence > latestEntry.sequence {
					latestID, latestEntry = id, entry
				}
				if oldestID == 0 || entry.created < oldestEntry.created ||
					(entry.created == oldestEntry.created && entry.sequence < oldestEntry.sequence) {
					oldestID, oldestEntry = id, entry
				}
			}
			available := yielded < limit && latestID != 0
			if runtime.HasNext() != available {
				t.Fatalf("round %d seed %d: HasNext=%v, want %v", round, yielded, runtime.HasNext(), available)
			}
			if !available {
				if _, ok := runtime.Next(); ok {
					t.Fatalf("round %d seed %d: Next succeeded after exhaustion", round, yielded)
				}
				break
			}
			latestCurrent += 7
			oldestCurrent += 3
			expected := oldestID
			if latestCurrent >= oldestCurrent {
				expected = latestID
				latestCurrent -= 10
			} else {
				oldestCurrent -= 10
			}
			got, ok := runtime.Next()
			if !ok || got != expected {
				t.Fatalf("round %d seed %d: got %d ok=%v, want %d", round, yielded, got, ok, expected)
			}
			used[got] = true
		}
		assertOldestHeapIndexes(t, &runtime.oldest)
		if active, entries := seedRuntimeIndexSizes(runtime); active != len(live) || entries != len(live) {
			t.Fatalf("round %d: live=%d active=%d entries=%d", round, len(live), active, entries)
		}
	}
}

func TestWeightedSeedOrderFactoryRejectsInvalidWeights(t *testing.T) {
	for _, test := range []struct{ latest, oldest int64 }{
		{0, 0}, {-1, 1}, {1, -1}, {2147483648, 1}, {1, 2147483648},
	} {
		_, err := NewSeedOrderPolicy(SeedOrderPolicyConfig{Kind: SeedOrderLatestOldestWeighted, LatestWeight: test.latest, OldestWeight: test.oldest})
		if err == nil {
			t.Fatalf("factory accepted weights %d:%d", test.latest, test.oldest)
		}
	}
}

func TestWeightedSeedSelectionRuleJSONValidation(t *testing.T) {
	const original = `"seedSelection":{"type":"arrival","params":{}}`
	for _, test := range []struct {
		name, params, path, code string
	}{
		{"missing latest", `{"oldestWeight":1}`, "$.seedSelection.params.latestWeight", "MISSING_FIELD"},
		{"missing oldest", `{"latestWeight":1}`, "$.seedSelection.params.oldestWeight", "MISSING_FIELD"},
		{"null latest", `{"latestWeight":null,"oldestWeight":1}`, "$.seedSelection.params.latestWeight", "NULL_NOT_ALLOWED"},
		{"null oldest", `{"latestWeight":1,"oldestWeight":null}`, "$.seedSelection.params.oldestWeight", "NULL_NOT_ALLOWED"},
		{"fractional", `{"latestWeight":1.5,"oldestWeight":1}`, "$.seedSelection.params.latestWeight", "TYPE_MISMATCH"},
		{"string", `{"latestWeight":1,"oldestWeight":"1"}`, "$.seedSelection.params.oldestWeight", "TYPE_MISMATCH"},
		{"negative latest", `{"latestWeight":-1,"oldestWeight":1}`, "$.seedSelection.params.latestWeight", "INVALID_VALUE"},
		{"negative oldest", `{"latestWeight":1,"oldestWeight":-1}`, "$.seedSelection.params.oldestWeight", "INVALID_VALUE"},
		{"large latest", `{"latestWeight":2147483648,"oldestWeight":1}`, "$.seedSelection.params.latestWeight", "INVALID_VALUE"},
		{"large oldest", `{"latestWeight":1,"oldestWeight":2147483648}`, "$.seedSelection.params.oldestWeight", "INVALID_VALUE"},
		{"both zero", `{"latestWeight":0,"oldestWeight":0}`, "$.seedSelection.params", "INVALID_VALUE"},
		{"unknown", `{"latestWeight":1,"oldestWeight":1,"extra":0}`, "$.seedSelection.params.extra", "UNKNOWN_FIELD"},
		{"duplicate", `{"latestWeight":1,"oldestWeight":1,"latestWeight":2}`, "$.seedSelection.params.latestWeight", "DUPLICATE_KEY"},
	} {
		t.Run(test.name, func(t *testing.T) {
			selection := `"seedSelection":{"type":"latest_oldest_weighted","params":` + test.params + `}`
			_, err := CompileRuleJSON([]byte(strings.Replace(validRuleJSON(), original, selection, 1)))
			expectRuleConfigError(t, err, test.path, test.code)
		})
	}
	for _, params := range []string{
		`{"latestWeight":0,"oldestWeight":1}`,
		`{"latestWeight":1,"oldestWeight":0}`,
		`{"latestWeight":2147483647,"oldestWeight":2147483647}`,
	} {
		selection := `"seedSelection":{"type":"latest_oldest_weighted","params":` + params + `}`
		if _, err := CompileRuleJSON([]byte(strings.Replace(validRuleJSON(), original, selection, 1))); err != nil {
			t.Fatalf("valid weights %s: %v", params, err)
		}
	}
}

func TestWeightedSeedOrderLogicalNodeCommitAndFailure(t *testing.T) {
	const selection = `{"type":"latest_oldest_weighted","params":{"latestWeight":80,"oldestWeight":20}}`
	const failedEvaluation = `{
		"schemaVersion":"evaluation/v3",
		"canJoin":{"schemaVersion":"expression-scalar/v3","resultType":"bool","expr":{"op":"bool_literal","value":true}},
		"canComplete":{"schemaVersion":"expression-scalar/v3","resultType":"bool","expr":{"op":"bool_literal","value":false}}
	}`
	for _, test := range []struct {
		name, evaluation string
		want             []TicketID
		complete         bool
	}{
		{name: "failed attempts count across rounds", evaluation: failedEvaluation, want: []TicketID{2, 2, 1, 2, 2}},
		{name: "committed seeds leave both indexes", evaluation: integrationCompleteEvaluationJSON, want: []TicketID{2, 1}, complete: true},
	} {
		t.Run(test.name, func(t *testing.T) {
			key := identity.LogicalNodeKey{Rule: identity.RuleKey{RuleID: 123}, PlacementID: 456}
			node := newAlgorithmIntegrationNode(t, key, integrationEmptyContractJSON,
				integrationNonePrefilterJSON, test.evaluation, `{"type":"constant","params":{"value":0}}`,
				selection, logicalNodeConfig{MaxPlayers: 1, SeedScheduler: seedSchedulerConfig{
					AttemptLimitPerProduceMatch: 1, AttemptLimitPerMatchRound: 1,
				}}, nil)
			addIntegrationTickets(t, node, &Ticket{TicketID: 1, CreatedAt: 1}, &Ticket{TicketID: 2, CreatedAt: 2})
			policy := node.seedOrderRuntime.(*latestOldestWeightedSeedOrderPolicy)
			for round, expected := range test.want {
				if err := node.BeginMatchRound(int64(round)); err != nil {
					t.Fatal(err)
				}
				match, err := node.ProduceMatch(context.Background())
				if err != nil {
					t.Fatal(err)
				}
				if test.complete {
					if match == nil || len(match.Tickets) != 1 || match.Tickets[0].TicketID != expected {
						t.Fatalf("round %d: got match %#v, want %d", round, match, expected)
					}
				} else if match != nil || len(policy.oldest.held) != 1 || policy.oldest.held[0].ticketID != expected {
					t.Fatalf("round %d: match=%#v held=%v, want failed seed %d", round, match, policy.oldest.held, expected)
				}
			}
			if test.complete {
				node.seedOrderRuntime.BeginRound(1)
				if node.Len() != 0 || policy.HasNext() || policy.arrival.entries.Len() != 0 || len(policy.oldest.active) != 0 {
					t.Fatalf("commit left indexes populated: node=%d arrival=%d oldest=%d", node.Len(), policy.arrival.entries.Len(), len(policy.oldest.active))
				}
			}
		})
	}
}

func TestWeightedSeedOrderRemovesCommittedCandidates(t *testing.T) {
	key := identity.LogicalNodeKey{Rule: identity.RuleKey{RuleID: 124}, PlacementID: 456}
	node := newAlgorithmIntegrationNode(t, key, integrationPartitionContractJSON,
		integrationBluePrefilterJSON, integrationMatchCountEvaluationJSON,
		`{"type":"created_at","params":{"direction":"ascending"}}`,
		`{"type":"latest_oldest_weighted","params":{"latestWeight":1,"oldestWeight":1}}`,
		logicalNodeConfig{MaxPlayers: 2, SeedScheduler: seedSchedulerConfig{
			AttemptLimitPerProduceMatch: 1, AttemptLimitPerMatchRound: 4,
		}}, integrationMatchFactProvider{})
	for id := TicketID(1); id <= 4; id++ {
		addIntegrationTickets(t, node, &Ticket{TicketID: id, CreatedAt: int64(id), StringLists: map[string][]string{"partition": {"blue"}}})
	}
	if err := node.BeginMatchRound(1); err != nil {
		t.Fatal(err)
	}
	for index, expected := range [][]TicketID{{4, 1}, {2, 3}} {
		match, err := node.ProduceMatch(context.Background())
		if err != nil || match == nil || len(match.Tickets) != 2 ||
			match.Tickets[0].TicketID != expected[0] || match.Tickets[1].TicketID != expected[1] {
			t.Fatalf("match %d: got %#v err=%v, want %v", index, match, err, expected)
		}
	}
	if node.Len() != 0 || node.seedOrderRuntime.HasNext() {
		t.Fatalf("committed tickets remain: node=%d hasNext=%v", node.Len(), node.seedOrderRuntime.HasNext())
	}
}
