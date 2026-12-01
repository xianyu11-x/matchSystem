package simulator

import (
	"context"
	"encoding/json"
	"math"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/xianyu11-x/matchSystem/pkg/common"
	"github.com/xianyu11-x/matchSystem/pkg/matchsystem"
)

func scheduledPairFixture(t *testing.T, modifyTarget func(map[string]any)) (*Simulator, replayTimeline) {
	t.Helper()
	scenario, target := replayPairScenario(t)
	if modifyTarget != nil {
		var rule map[string]any
		if err := json.Unmarshal(target, &rule); err != nil {
			t.Fatal(err)
		}
		modifyTarget(rule)
		var err error
		target, err = json.Marshal(rule)
		if err != nil {
			t.Fatal(err)
		}
	}
	sim, err := NewSimulator(scenario)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = sim.Close() })
	installReplayTarget(t, sim, target)
	extracted := extractedReplay(t, sim)
	var timeline replayTimeline
	if err := json.Unmarshal([]byte(extracted.TimelineJSON), &timeline); err != nil {
		t.Fatal(err)
	}
	timeline.Events[0].BaseTime = time.UnixMilli(1700000000000).UTC()
	return sim, timeline
}

func scheduledEvent(timeline *replayTimeline, event matchsystem.TimelineEvent) uint64 {
	first := timeline.Events[0]
	event.Version = first.Version
	event.PhysicalNodeID = first.PhysicalNodeID
	event.LogicalNode = first.LogicalNode
	event.InstanceID = first.InstanceID
	event.BaseTime = first.BaseTime
	event.Sequence = uint64(len(timeline.Events) + 1)
	timeline.Events = append(timeline.Events, event)
	return event.Sequence
}

func scheduledTicket(id uint64, rating int64) *common.Ticket {
	return &common.Ticket{TicketID: id, CreatedAt: 1700000000000,
		StringLists: map[string][]string{"pool": {"all"}}, Uint64Lists: map[string][]uint64{},
		Int64Values: map[string]int64{"rating": rating}}
}

func runScheduledFixture(t *testing.T, sim *Simulator, timeline replayTimeline, schedule ReplaySchedule) ReplayResult {
	t.Helper()
	data, err := json.Marshal(timeline)
	if err != nil {
		t.Fatal(err)
	}
	result, err := sim.ReplayTimeline(context.Background(), ReplayRequest{TimelineJSON: string(data), TargetRuleID: "2", Schedule: &schedule})
	if err != nil {
		t.Fatal(err)
	}
	if result.Status != "completed" {
		t.Fatalf("调度回放中断: %+v", result)
	}
	return result
}

func TestScheduledReplayIgnoresSourceMatchAndAppliesCoincidentInputs(t *testing.T) {
	sim, timeline := scheduledPairFixture(t, nil)
	scheduledEvent(&timeline, matchsystem.TimelineEvent{Type: matchsystem.TimelineTicketAdd, Ticket: scheduledTicket(1, 1)})
	scheduledEvent(&timeline, matchsystem.TimelineEvent{Type: matchsystem.TimelineTicketAdd, Ticket: scheduledTicket(2, 1)})
	scheduledEvent(&timeline, matchsystem.TimelineEvent{Type: matchsystem.TimelineRoundBegin, Round: 1, Now: 99})
	scheduledEvent(&timeline, matchsystem.TimelineEvent{Type: matchsystem.TimelineProduceMatch, Round: 1, Now: 99, Result: matchsystem.TimelineResultMatch, MatchTicketIDs: []uint64{1, 2}})
	scheduledEvent(&timeline, matchsystem.TimelineEvent{Type: matchsystem.TimelineStreamEnd, OffsetNS: 200 * int64(time.Millisecond)})
	result := runScheduledFixture(t, sim, timeline, ReplaySchedule{IntervalMS: 200, MaxCallsPerRound: 10})
	if result.Rounds != 1 || result.Calls != 1 || result.Matches != 1 || len(result.Events) != 5 {
		t.Fatalf("同刻输入、源成局或空池提前停止错误: %+v", result)
	}
	match := result.Events[3]
	if match.Sequence != "4" || match.SourceSequence != "" || match.CallInRound != 1 || match.OffsetNS != "0" || match.Now != "1700000000000" || !reflect.DeepEqual(match.TicketIDs, []string{"1", "2"}) {
		t.Fatalf("候选成局错误: %+v", match)
	}
	if result.Events[1].SourceSequence != "2" || result.Events[4].SourceSequence != "6" || result.Schedule == nil {
		t.Fatalf("源序号或调度回显错误: %+v", result)
	}
}

func TestScheduledReplayOrdersNanosecondsAndRetainsAllCalls(t *testing.T) {
	sim, timeline := scheduledPairFixture(t, nil)
	scheduledEvent(&timeline, matchsystem.TimelineEvent{Type: matchsystem.TimelineTicketAdd, Ticket: scheduledTicket(1, 1)})
	scheduledEvent(&timeline, matchsystem.TimelineEvent{Type: matchsystem.TimelineTicketAdd, OffsetNS: 999999, Ticket: scheduledTicket(2, 1)})
	scheduledEvent(&timeline, matchsystem.TimelineEvent{Type: matchsystem.TimelineStreamEnd, OffsetNS: 200 * int64(time.Millisecond)})
	result := runScheduledFixture(t, sim, timeline, ReplaySchedule{IntervalMS: 200, MaxCallsPerRound: 2})
	if result.Rounds != 2 || result.Calls != 3 || result.Matches != 1 {
		t.Fatalf("未按纳秒排序或未完整调用: %+v", result)
	}
	match := result.Events[len(result.Events)-2]
	if match.Type != string(matchsystem.TimelineProduceMatch) || match.OffsetNS != "200000000" || match.Now != "1700000000200" {
		t.Fatalf("后入池票据错误参与先前轮次: %+v", match)
	}
}

func TestScheduledReplayContinuesAfterNoMatchWithinRound(t *testing.T) {
	sim, timeline := scheduledPairFixture(t, func(rule map[string]any) {
		evaluation := rule["evaluation"].(map[string]any)
		evaluation["canJoin"] = map[string]any{"schemaVersion": "expression-scalar/v3", "resultType": "bool", "expr": map[string]any{
			"op": "int64_gte", "left": map[string]any{"op": "int64_ref", "source": "seed_attributes", "name": "rating"},
			"right": map[string]any{"op": "int64_literal", "value": 1},
		}}
	})
	for id, rating := range []int64{0, 1, 1} {
		scheduledEvent(&timeline, matchsystem.TimelineEvent{Type: matchsystem.TimelineTicketAdd, Ticket: scheduledTicket(uint64(id+1), rating)})
	}
	scheduledEvent(&timeline, matchsystem.TimelineEvent{Type: matchsystem.TimelineStreamEnd})
	result := runScheduledFixture(t, sim, timeline, ReplaySchedule{IntervalMS: 200, MaxCallsPerRound: 2})
	if result.Rounds != 1 || result.Calls != 2 || result.Matches != 1 {
		t.Fatalf("首个 no_match 后未继续调用: %+v", result)
	}
	match := result.Events[len(result.Events)-2]
	if match.CallInRound != 2 || !reflect.DeepEqual(match.TicketIDs, []string{"2", "1"}) {
		t.Fatalf("第二次调用的成局或位置错误: %+v", match)
	}
}

func TestScheduledReplayStopsAfterZeroSeedAttempt(t *testing.T) {
	sim, timeline := scheduledPairFixture(t, nil)
	scheduledEvent(&timeline, matchsystem.TimelineEvent{Type: matchsystem.TimelineTicketAdd, Ticket: scheduledTicket(1, 1)})
	scheduledEvent(&timeline, matchsystem.TimelineEvent{Type: matchsystem.TimelineStreamEnd})
	result := runScheduledFixture(t, sim, timeline, ReplaySchedule{IntervalMS: 200, MaxCallsPerRound: 10})
	if result.Rounds != 1 || result.Calls != 2 || result.SeedAttempts != 1 || result.Matches != 0 {
		t.Fatalf("种子耗尽后未提前结束或调用数不是实际值: %+v", result)
	}
}

func TestScheduledReplayWindowWarmsUpAndIncludesEndTick(t *testing.T) {
	sim, timeline := scheduledPairFixture(t, nil)
	for _, item := range []struct {
		id     uint64
		offset int64
	}{{1, 0}, {2, 0}, {3, 100000000}, {4, 200000000}} {
		scheduledEvent(&timeline, matchsystem.TimelineEvent{Type: matchsystem.TimelineTicketAdd, OffsetNS: item.offset, Ticket: scheduledTicket(item.id, 1)})
	}
	scheduledEvent(&timeline, matchsystem.TimelineEvent{Type: matchsystem.TimelineStreamEnd, OffsetNS: 400000000})
	start, end := int64(200), int64(200)
	result := runScheduledFixture(t, sim, timeline, ReplaySchedule{IntervalMS: 200, MaxCallsPerRound: 2, StartOffsetMS: &start, EndOffsetMS: &end})
	if result.Rounds != 1 || result.Calls != 1 || result.Matches != 1 || len(result.Events) != 2 {
		t.Fatalf("预热或闭区间统计错误: %+v", result)
	}
	if result.Events[0].SourceSequence != "5" || result.Events[1].OffsetNS != "200000000" || !reflect.DeepEqual(result.Events[1].TicketIDs, []string{"3", "4"}) {
		t.Fatalf("预热队列或终点时刻不正确: %+v", result.Events)
	}
}

func TestScheduledReplayRejectsInvalidSettingsAndRanges(t *testing.T) {
	sim, timeline := scheduledPairFixture(t, nil)
	scheduledEvent(&timeline, matchsystem.TimelineEvent{Type: matchsystem.TimelineStreamEnd, OffsetNS: 500000000})
	data, err := json.Marshal(timeline)
	if err != nil {
		t.Fatal(err)
	}
	negative, tooLate, later, before, huge := int64(-1), int64(501), int64(201), int64(200), int64(math.MaxInt64)
	for _, schedule := range []ReplaySchedule{
		{IntervalMS: 0, MaxCallsPerRound: 1}, {IntervalMS: 86400001, MaxCallsPerRound: 1},
		{IntervalMS: 1, MaxCallsPerRound: 0}, {IntervalMS: 1, MaxCallsPerRound: 101},
		{IntervalMS: 1, MaxCallsPerRound: 1, StartOffsetMS: &negative},
		{IntervalMS: 1, MaxCallsPerRound: 1, EndOffsetMS: &tooLate},
		{IntervalMS: 1, MaxCallsPerRound: 1, StartOffsetMS: &later, EndOffsetMS: &before},
		{IntervalMS: 1, MaxCallsPerRound: 1, StartOffsetMS: &huge},
	} {
		if _, err := sim.ReplayTimeline(context.Background(), ReplayRequest{TimelineJSON: string(data), TargetRuleID: "2", Schedule: &schedule}); err == nil || !strings.Contains(err.Error(), "schedule") {
			t.Fatalf("无效调度未拒绝: %+v, %v", schedule, err)
		}
	}
}

func TestScheduledReplayAppliesAnchoredFactsAtExactTime(t *testing.T) {
	for _, test := range []struct {
		name, expectedOffset string
		factOffset           int64
	}{
		{"同刻事实先于轮次", "0", 0},
		{"稍后事实不得提前", "200000000", 1},
	} {
		t.Run(test.name, func(t *testing.T) {
			scenario, target := replayPairScenario(t)
			addObjectFact := func(raw []byte, targetRule bool) []byte {
				var rule map[string]any
				if err := json.Unmarshal(raw, &rule); err != nil {
					t.Fatal(err)
				}
				contract := rule["contract"].(map[string]any)
				contract["facts"] = append(contract["facts"].([]any), map[string]any{
					"name": "preferredRoles", "type": "strings", "scope": "object", "maxValues": 3,
				})
				if targetRule {
					rule["evaluation"].(map[string]any)["canJoin"] = map[string]any{
						"schemaVersion": "expression-scalar/v3", "resultType": "bool", "expr": map[string]any{
							"op": "strings_contains", "needle": "ready",
							"values": map[string]any{"op": "strings_ref", "source": "candidate_facts", "name": "preferredRoles"},
						},
					}
				}
				encoded, err := json.Marshal(rule)
				if err != nil {
					t.Fatal(err)
				}
				return encoded
			}
			scenario.Rules[0].RuleJSON = addObjectFact(scenario.Rules[0].RuleJSON, false)
			target = addObjectFact(target, true)
			sim, err := NewSimulator(scenario)
			if err != nil {
				t.Fatal(err)
			}
			defer sim.Close()
			installReplayTarget(t, sim, target)
			extracted := extractedReplay(t, sim)
			var timeline replayTimeline
			if err := json.Unmarshal([]byte(extracted.TimelineJSON), &timeline); err != nil {
				t.Fatal(err)
			}
			add1 := scheduledEvent(&timeline, matchsystem.TimelineEvent{Type: matchsystem.TimelineTicketAdd, Ticket: scheduledTicket(1, 1)})
			add2 := scheduledEvent(&timeline, matchsystem.TimelineEvent{Type: matchsystem.TimelineTicketAdd, Ticket: scheduledTicket(2, 1)})
			anchor := scheduledEvent(&timeline, matchsystem.TimelineEvent{Type: matchsystem.TimelineRoundBegin, Round: 1, Now: 10, OffsetNS: test.factOffset})
			scheduledEvent(&timeline, matchsystem.TimelineEvent{Type: matchsystem.TimelineStreamEnd, OffsetNS: 200000000})
			factValues := func(value string) FactSnapshot {
				return FactSnapshot{StringLists: map[string][]string{"preferredRoles": {value}}}
			}
			timeline.Facts = []replayFactsRecord{
				{InstanceID: timeline.InstanceID, AfterSequence: add1, Order: 1, TicketID: 1, AddSequence: add1, Facts: factValues("initial")},
				{InstanceID: timeline.InstanceID, AfterSequence: add2, Order: 2, TicketID: 2, AddSequence: add2, Facts: factValues("initial")},
				{InstanceID: timeline.InstanceID, AfterSequence: anchor, Order: 3, TicketID: 2, AddSequence: add2, Facts: factValues("ready")},
			}
			result := runScheduledFixture(t, sim, timeline, ReplaySchedule{IntervalMS: 200, MaxCallsPerRound: 2})
			if result.Matches != 1 || result.Events[len(result.Events)-2].OffsetNS != test.expectedOffset {
				t.Fatalf("事实应用时刻错误: %+v", result)
			}
		})
	}
}

func TestScheduledReplayWarmupFailureIsReported(t *testing.T) {
	sim, timeline := scheduledPairFixture(t, nil)
	scheduledEvent(&timeline, matchsystem.TimelineEvent{Type: matchsystem.TimelineTicketAdd, Ticket: scheduledTicket(1, 1)})
	scheduledEvent(&timeline, matchsystem.TimelineEvent{Type: matchsystem.TimelineRoundBegin, Round: 1, Now: 10})
	scheduledEvent(&timeline, matchsystem.TimelineEvent{Type: matchsystem.TimelineProduceMatch, Round: 1, Now: 10, Result: matchsystem.TimelineResultMatch, MatchTicketIDs: []uint64{1}})
	scheduledEvent(&timeline, matchsystem.TimelineEvent{Type: matchsystem.TimelineTicketAdd, OffsetNS: 100000000, Ticket: scheduledTicket(1, 1)})
	scheduledEvent(&timeline, matchsystem.TimelineEvent{Type: matchsystem.TimelineStreamEnd, OffsetNS: 200000000})
	data, err := json.Marshal(timeline)
	if err != nil {
		t.Fatal(err)
	}
	start := int64(200)
	result, err := sim.ReplayTimeline(context.Background(), ReplayRequest{TimelineJSON: string(data), TargetRuleID: "2", Schedule: &ReplaySchedule{IntervalMS: 200, MaxCallsPerRound: 1, StartOffsetMS: &start}})
	if err != nil || result.Status != "interrupted" || result.InterruptedAt != "1" || result.Rounds != 0 || result.Calls != 0 || len(result.Events) != 1 || result.Events[0].SourceSequence != "5" || !strings.Contains(result.Error, "相同 TicketID") {
		t.Fatalf("预热失败未正确报告: %+v, %v", result, err)
	}
}

func TestScheduledReplaySkipsEmptyLongGapWithoutOffsetOverflow(t *testing.T) {
	sim, timeline := scheduledPairFixture(t, nil)
	add := scheduledEvent(&timeline, matchsystem.TimelineEvent{Type: matchsystem.TimelineTicketAdd, OffsetNS: 200000000, Ticket: scheduledTicket(1, 1)})
	scheduledEvent(&timeline, matchsystem.TimelineEvent{Type: matchsystem.TimelineTicketWithdraw, OffsetNS: 200000000, TicketID: 1, AddSequence: add})
	scheduledEvent(&timeline, matchsystem.TimelineEvent{Type: matchsystem.TimelineStreamEnd, OffsetNS: math.MaxInt64 - 1})
	result := runScheduledFixture(t, sim, timeline, ReplaySchedule{IntervalMS: 1, MaxCallsPerRound: 10})
	if result.Rounds != 0 || result.Calls != 0 || result.Matches != 0 || len(result.Events) != 4 {
		t.Fatalf("空池长区间没有正确跳过: %+v", result)
	}
}
