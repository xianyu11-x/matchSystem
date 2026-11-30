package matchsystem

import "container/list"

const maxSeedOrderWeight int64 = 1<<31 - 1

// latestOldestWeightedSeedOrderPolicy 复用到达链表和最老时间堆；
// 两种选择共用堆的 held 集合，确保同一轮不会重复返回种子。
type latestOldestWeightedSeedOrderPolicy struct {
	arrival arrivalSeedOrderPolicy
	oldest  oldestSeedOrderPolicy

	latestWeight  int64
	oldestWeight  int64
	latestCurrent int64
	oldestCurrent int64

	latestCursor *list.Element
	roundLimit   int
	roundYielded int
	roundActive  bool
}

func (p *latestOldestWeightedSeedOrderPolicy) Add(ticket *Ticket) {
	if p == nil || ticket == nil {
		return
	}
	if element := p.arrival.active[ticket.TicketID]; element != nil && p.latestCursor == element {
		p.latestCursor = element.Prev()
	}
	p.arrival.Add(ticket)
	p.oldest.Add(ticket)
}

func (p *latestOldestWeightedSeedOrderPolicy) Remove(ticketID TicketID) {
	if p == nil {
		return
	}
	if element := p.arrival.active[ticketID]; element != nil && p.latestCursor == element {
		p.latestCursor = element.Prev()
	}
	p.arrival.Remove(ticketID)
	p.oldest.Remove(ticketID)
}

func (p *latestOldestWeightedSeedOrderPolicy) BeginRound(limit int) {
	if p == nil {
		return
	}
	if limit < 0 {
		limit = 0
	}
	// 只恢复上一轮取出的活跃条目，不重建整个索引或重置权重状态。
	p.oldest.BeginRound(limit)
	p.latestCursor = p.arrival.entries.Back()
	p.roundLimit = limit
	p.roundYielded = 0
	p.roundActive = true
}

func (p *latestOldestWeightedSeedOrderPolicy) HasNext() bool {
	return p != nil && p.roundActive && p.roundYielded < p.roundLimit && p.oldest.entries.Len() > 0
}

func (p *latestOldestWeightedSeedOrderPolicy) Next() (TicketID, bool) {
	if !p.HasNext() {
		return 0, false
	}

	// 平滑加权轮询：分值相同时固定选择 latest，只在成功取出后提交分值。
	latest := p.latestCurrent + p.latestWeight
	oldest := p.oldestCurrent + p.oldestWeight
	var ticketID TicketID
	var ok bool
	if latest >= oldest {
		ticketID, ok = p.nextLatest()
		latest -= p.latestWeight + p.oldestWeight
	} else {
		ticketID, ok = p.oldest.Next()
		oldest -= p.latestWeight + p.oldestWeight
	}
	if !ok {
		return 0, false
	}
	p.latestCurrent, p.oldestCurrent = latest, oldest
	p.roundYielded++
	return ticketID, true
}

func (p *latestOldestWeightedSeedOrderPolicy) nextLatest() (TicketID, bool) {
	for p.latestCursor != nil {
		element := p.latestCursor
		p.latestCursor = element.Prev()
		arrival := element.Value.(arrivalSeedEntry)
		entry := p.oldest.active[arrival.ticketID]
		// 已被 oldest 分支取出的条目留在链表中；每个游标每轮至多跳过一次。
		if entry == nil || !entry.active || entry.heapIndex < 0 {
			continue
		}
		p.oldest.entries.remove(entry.heapIndex)
		entry.heldIndex = len(p.oldest.held)
		p.oldest.held = append(p.oldest.held, entry)
		return entry.ticketID, true
	}
	return 0, false
}
