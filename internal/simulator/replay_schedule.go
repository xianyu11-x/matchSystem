package simulator

import (
	"context"
	"fmt"
	"math"
	"strconv"
	"time"

	"github.com/xianyu11-x/matchSystem/pkg/common"
	"github.com/xianyu11-x/matchSystem/pkg/identity"
	"github.com/xianyu11-x/matchSystem/pkg/matchsystem"
)

const (
	maxReplayScheduleIntervalMS = int64(86400000)
	maxReplayScheduleCalls      = 100
	// 预算包含预热，足以覆盖三天、200 毫秒间隔和每轮十次调用。
	maxScheduledReplayRounds = 2000000
	maxScheduledReplayCalls  = 200000000
	maxReplayOffsetMS        = int64(math.MaxInt64 / int64(time.Millisecond))
)

type replayScheduleRange struct {
	startNS int64
	endNS   int64
}

func validateReplaySchedule(schedule ReplaySchedule, timeline replayTimeline) (replayScheduleRange, error) {
	if schedule.IntervalMS < 1 || schedule.IntervalMS > maxReplayScheduleIntervalMS {
		return replayScheduleRange{}, replayInvalid("$.schedule.intervalMs", "INVALID_SCHEDULE", "匹配间隔必须为 1..86400000 毫秒")
	}
	if schedule.MaxCallsPerRound < 1 || schedule.MaxCallsPerRound > maxReplayScheduleCalls {
		return replayScheduleRange{}, replayInvalid("$.schedule.maxCallsPerRound", "INVALID_SCHEDULE", "每轮调用上限必须为 1..100")
	}
	endOfData := timeline.Events[len(timeline.Events)-1].OffsetNS
	result := replayScheduleRange{endNS: endOfData}
	if schedule.StartOffsetMS != nil {
		if *schedule.StartOffsetMS < 0 || *schedule.StartOffsetMS > maxReplayOffsetMS {
			return replayScheduleRange{}, replayInvalid("$.schedule.startOffsetMs", "INVALID_SCHEDULE_RANGE", "回放起点必须在时间线范围内")
		}
		result.startNS = *schedule.StartOffsetMS * int64(time.Millisecond)
	}
	if schedule.EndOffsetMS != nil {
		if *schedule.EndOffsetMS < 0 || *schedule.EndOffsetMS > maxReplayOffsetMS {
			return replayScheduleRange{}, replayInvalid("$.schedule.endOffsetMs", "INVALID_SCHEDULE_RANGE", "回放终点必须在时间线范围内")
		}
		result.endNS = *schedule.EndOffsetMS * int64(time.Millisecond)
	}
	if result.startNS > endOfData {
		return replayScheduleRange{}, replayInvalid("$.schedule.startOffsetMs", "INVALID_SCHEDULE_RANGE", "回放起点必须在时间线范围内")
	}
	if result.endNS > endOfData {
		return replayScheduleRange{}, replayInvalid("$.schedule.endOffsetMs", "INVALID_SCHEDULE_RANGE", "回放终点必须在时间线范围内")
	}
	if result.startNS > result.endNS {
		return replayScheduleRange{}, replayInvalid("$.schedule", "INVALID_SCHEDULE_RANGE", "回放起点不能晚于终点")
	}
	return result, nil
}

// replayScheduled 按源票据事件和 Fact 更新重放，匹配时点由候选配置独立决定。
// 起点前的预热会修改候选队列和消耗预算，但不会产生展示事件或统计。
func replayScheduled(ctx context.Context, node *matchsystem.LogicalNode, registry *ObservationRegistry, owner identity.OwnerRef, timeline replayTimeline, request ReplayRequest, bounds replayScheduleRange, provider string) ReplayResult {
	result := ReplayResult{
		InstanceID: timeline.InstanceID, TargetRuleID: request.TargetRuleID, Status: "completed",
		Provider: provider, Schedule: request.Schedule, Events: make([]ReplayEventResult, 0),
	}
	base := timeline.Events[0].BaseTime
	active := make(map[uint64]uint64)
	var allRounds, allCalls int
	factIndex := 0
	appendEntry := func(entry ReplayEventResult) {
		entry.Sequence = strconv.Itoa(len(result.Events) + 1)
		result.Events = append(result.Events, entry)
	}
	interrupt := func(entry ReplayEventResult, message string) {
		entry.Status, entry.Error = "error", message
		appendEntry(entry)
		result.Status, result.InterruptedAt, result.Error = "interrupted", entrySequence(result.Events), message
	}
	newSourceEntry := func(event matchsystem.TimelineEvent) ReplayEventResult {
		entry := ReplayEventResult{
			SourceSequence: strconv.FormatUint(event.Sequence, 10), Type: string(event.Type),
			OffsetNS: strconv.FormatInt(event.OffsetNS, 10), Round: strconv.Itoa(allRounds),
			Now: strconv.FormatInt(base.Add(time.Duration(event.OffsetNS)).UnixMilli(), 10), Status: "applied",
		}
		if event.Ticket != nil {
			entry.TicketID = strconv.FormatUint(event.Ticket.TicketID, 10)
		} else if event.TicketID != 0 {
			entry.TicketID = strconv.FormatUint(event.TicketID, 10)
		}
		return entry
	}
	newGridEntry := func(offsetNS int64, typ string) ReplayEventResult {
		return ReplayEventResult{
			Type: typ, OffsetNS: strconv.FormatInt(offsetNS, 10),
			Round:  strconv.Itoa(allRounds),
			Now:    strconv.FormatInt(base.Add(time.Duration(offsetNS)).UnixMilli(), 10),
			Status: "applied",
		}
	}
	// 每轮最多产生指定次数的调用；未成局本身不代表种子流已耗尽。
	runRound := func(offsetNS int64) bool {
		entry := newGridEntry(offsetNS, string(matchsystem.TimelineRoundBegin))
		if err := ctx.Err(); err != nil {
			interrupt(entry, err.Error())
			return false
		}
		if allRounds >= maxScheduledReplayRounds {
			interrupt(entry, fmt.Sprintf("调度回放超过 %d 轮执行上限（包含预热）", maxScheduledReplayRounds))
			return false
		}
		if err := node.BeginMatchRound(base.Add(time.Duration(offsetNS)).UnixMilli()); err != nil {
			interrupt(entry, err.Error())
			return false
		}
		allRounds++
		visible := offsetNS >= bounds.startNS
		if visible {
			result.Rounds++
		}
		for call := 1; call <= request.Schedule.MaxCallsPerRound && len(active) > 0; call++ {
			entry = newGridEntry(offsetNS, string(matchsystem.TimelineProduceMatch))
			entry.CallInRound = call
			if err := ctx.Err(); err != nil {
				interrupt(entry, err.Error())
				return false
			}
			if allCalls >= maxScheduledReplayCalls {
				interrupt(entry, fmt.Sprintf("调度回放超过 %d 次调用上限（包含预热）", maxScheduledReplayCalls))
				return false
			}
			allCalls++
			if visible {
				result.Calls++
			}
			match, metrics, err := node.ProduceMatchWithMetrics(ctx)
			entry.SeedAttempts = metrics.SeedAttempts
			if visible {
				result.SeedAttempts += metrics.SeedAttempts
			}
			if err != nil {
				interrupt(entry, err.Error())
				return false
			}
			if match == nil {
				// 零次种子尝试表明当前轮次的种子流或预算已耗尽；本轮没有输入变化。
				if metrics.SeedAttempts == 0 {
					break
				}
				continue
			}
			entry.Status = "matched"
			if visible {
				result.Matches++
			}
			for _, ticket := range match.Tickets {
				if ticket == nil {
					continue
				}
				entry.TicketIDs = append(entry.TicketIDs, strconv.FormatUint(ticket.TicketID, 10))
				delete(active, ticket.TicketID)
				registry.RemoveTicket(owner, ticket.TicketID)
			}
			if visible {
				appendEntry(entry)
			}
		}
		return true
	}

	interval := request.Schedule.IntervalMS * int64(time.Millisecond)
	nextGrid := int64(0)
	gridAvailable := true
	advanceGrid := func() {
		if nextGrid > math.MaxInt64-interval {
			gridAvailable = false
		} else {
			nextGrid += interval
		}
	}
	for index := 0; index < len(timeline.Events); {
		eventNS := timeline.Events[index].OffsetNS
		// 空队列没有可执行轮次，直接跳到下一事件所在的网格。
		for gridAvailable && nextGrid < eventNS && nextGrid <= bounds.endNS {
			if len(active) == 0 {
				steps := eventNS / interval
				if eventNS%interval != 0 {
					steps++
				}
				if steps > math.MaxInt64/interval {
					gridAvailable = false
				} else {
					nextGrid = steps * interval
				}
				break
			}
			if !runRound(nextGrid) {
				return result
			}
			advanceGrid()
		}
		if eventNS > bounds.endNS {
			break
		}
		// 相同纳秒时点严格按源序应用全部输入和 Fact 更新，再执行该时点的轮次。
		var endEntry *ReplayEventResult
		for index < len(timeline.Events) && timeline.Events[index].OffsetNS == eventNS {
			event := timeline.Events[index]
			entry := newSourceEntry(event)
			visible := eventNS >= bounds.startNS
			include := false
			if err := ctx.Err(); err != nil {
				interrupt(entry, err.Error())
				return result
			}
			switch event.Type {
			case matchsystem.TimelineStreamStart, matchsystem.TimelineStreamEnd:
				include = true
			case matchsystem.TimelineTicketAdd:
				include = true
				if active[event.Ticket.TicketID] != 0 {
					entry.Error = fmt.Sprintf("目标队列仍有相同 TicketID %d，无法再次入池", event.Ticket.TicketID)
				} else if err := node.Add(event.Ticket); err != nil {
					entry.Error = err.Error()
				} else {
					active[event.Ticket.TicketID] = event.Sequence
					if _, err := registry.RecordTicket(owner, common.RouteDecision{Owner: owner}, event.Ticket, FactSnapshot{}); err != nil {
						entry.Error = err.Error()
					}
				}
			case matchsystem.TimelineTicketWithdraw, matchsystem.TimelineTicketRemove:
				include = true
				if active[event.TicketID] != event.AddSequence {
					entry.Status = "already_left"
				} else {
					node.Remove(event.TicketID)
					registry.RemoveTicket(owner, event.TicketID)
					delete(active, event.TicketID)
				}
			}
			for factIndex < len(timeline.Facts) && timeline.Facts[factIndex].AfterSequence == event.Sequence {
				values := timeline.Facts[factIndex]
				if active[values.TicketID] == values.AddSequence {
					if err := registry.SetObjectFacts(owner, values.TicketID, values.Facts); err != nil && entry.Error == "" {
						entry.Error = err.Error()
					}
				}
				factIndex++
			}
			if entry.Error != "" {
				interrupt(entry, entry.Error)
				return result
			}
			if visible && include {
				if event.Type == matchsystem.TimelineStreamEnd {
					endEntry = &entry
				} else {
					appendEntry(entry)
				}
			}
			index++
		}
		if gridAvailable && nextGrid == eventNS {
			if len(active) > 0 && !runRound(nextGrid) {
				return result
			}
			advanceGrid()
		}
		if endEntry != nil {
			endEntry.Round = strconv.Itoa(allRounds)
			appendEntry(*endEntry)
		}
	}
	return result
}

func entrySequence(events []ReplayEventResult) string {
	return events[len(events)-1].Sequence
}
