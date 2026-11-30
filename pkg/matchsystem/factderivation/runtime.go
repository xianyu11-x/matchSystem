package factderivation

import (
	"fmt"
	"math"

	"github.com/xianyu11-x/matchSystem/pkg/common"
	"github.com/xianyu11-x/matchSystem/pkg/matchsystem/fact"
)

// Tick 返回当前计划生成的 Tick Fact 快照。
func (p *Plan) Tick() fact.Values {
	if p == nil || len(p.tick) == 0 {
		return fact.Values{}
	}
	values := fact.Values{Int64Values: make(map[string]int64, len(p.tick))}
	for _, op := range p.tick {
		values.Int64Values[op.output.Name] = op.constant
	}
	return values
}

// Object 计算当前 Ticket 的派生 Object Fact，并通过 Writer 发布。
func (p *Plan) Object(ticket *common.Ticket, now int64, tick fact.Values, out *fact.Writer) error {
	if p == nil || len(p.object) == 0 {
		return nil
	}
	if ticket == nil {
		return fmt.Errorf("fact derivation object: ticket is nil")
	}
	if out == nil {
		return fmt.Errorf("fact derivation object: writer is nil")
	}
	for _, op := range p.object {
		switch op.kind {
		case opElapsed:
			if err := out.SetInt64(op.output.Name, elapsed(now, ticket.CreatedAt)); err != nil {
				return fmt.Errorf("%s: %w", op.path, err)
			}
		case opExpire:
			input, err := readUint64s(op.input, ticket, fact.Values{})
			if err != nil {
				return fmt.Errorf("%s.params.input: %w", op.path, err)
			}
			threshold, ok := tick.Int64Values[op.after.name]
			if !ok {
				return fmt.Errorf("%s.params.after: tick Fact %q is missing", op.path, op.after.name)
			}
			if threshold < 0 {
				return fmt.Errorf("%s.params.after: expiry threshold must be nonnegative", op.path)
			}
			if elapsed(now, ticket.CreatedAt) > threshold {
				input = nil
			}
			if err := out.SetUint64s(op.output.Name, input); err != nil {
				return fmt.Errorf("%s: %w", op.path, err)
			}
		}
	}
	return nil
}

// Initialize 以种子输入创建派生 Match Fact 快照。
func (p *Plan) Initialize(in fact.InitializeInput) (fact.Values, error) {
	if p == nil || len(p.match) == 0 {
		return fact.Values{}, nil
	}
	if in.SeedAttributes == nil {
		return fact.Values{}, fmt.Errorf("fact derivation initialize: seed ticket is nil")
	}
	values := matchValues(len(p.match))
	for _, op := range p.match {
		switch op.kind {
		case opCount:
			values.Int64Values[op.output.Name] = 1
		case opMax, opAdd:
			value, err := readInt64(op.input, in.SeedAttributes, in.SeedFacts)
			if err != nil {
				return fact.Values{}, fmt.Errorf("%s.params.input: %w", op.path, err)
			}
			values.Int64Values[op.output.Name] = value
		case opUnion:
			input, err := readUint64s(op.input, in.SeedAttributes, in.SeedFacts)
			if err != nil {
				return fact.Values{}, fmt.Errorf("%s.params.input: %w", op.path, err)
			}
			union, err := distinctUnion(nil, input, op.output.MaxValues)
			if err != nil {
				return fact.Values{}, fmt.Errorf("%s: %w", op.path, err)
			}
			values.Uint64Lists[op.output.Name] = union
		}
	}
	return values, nil
}

// OnJoin 以加入前快照与当前候选生成新的派生 Match Fact 快照。
func (p *Plan) OnJoin(in fact.JoinInput) (fact.Values, error) {
	if p == nil || len(p.match) == 0 {
		return fact.Values{}, nil
	}
	if in.Candidate == nil {
		return fact.Values{}, fmt.Errorf("fact derivation join: candidate ticket is nil")
	}
	values := matchValues(len(p.match))
	for _, op := range p.match {
		switch op.kind {
		case opCount, opMax, opAdd:
			before, ok := in.MatchFactsBefore.Int64Values[op.output.Name]
			if !ok {
				return fact.Values{}, fmt.Errorf("%s: previous match Fact %q is missing", op.path, op.output.Name)
			}
			value := int64(1)
			if op.kind != opCount {
				var err error
				value, err = readInt64(op.input, in.Candidate, in.CandidateFacts)
				if err != nil {
					return fact.Values{}, fmt.Errorf("%s.params.input: %w", op.path, err)
				}
			}
			if op.kind == opMax {
				if before > value {
					value = before
				}
			} else {
				if (value > 0 && before > math.MaxInt64-value) || (value < 0 && before < math.MinInt64-value) {
					return fact.Values{}, fmt.Errorf("%s: integer overflow for match Fact %q", op.path, op.output.Name)
				}
				value += before
			}
			values.Int64Values[op.output.Name] = value
		case opUnion:
			before, ok := in.MatchFactsBefore.Uint64Lists[op.output.Name]
			if !ok {
				return fact.Values{}, fmt.Errorf("%s: previous match Fact %q is missing", op.path, op.output.Name)
			}
			if len(before) > op.output.MaxValues {
				return fact.Values{}, fmt.Errorf("%s: previous match Fact %q exceeds capacity", op.path, op.output.Name)
			}
			input, err := readUint64s(op.input, in.Candidate, in.CandidateFacts)
			if err != nil {
				return fact.Values{}, fmt.Errorf("%s.params.input: %w", op.path, err)
			}
			union, err := distinctUnion(before, input, op.output.MaxValues)
			if err != nil {
				return fact.Values{}, fmt.Errorf("%s: %w", op.path, err)
			}
			values.Uint64Lists[op.output.Name] = union
		}
	}
	return values, nil
}

func elapsed(now, created int64) int64 {
	if now <= created {
		return 0
	}
	if created < 0 && now > math.MaxInt64+created {
		return math.MaxInt64
	}
	return now - created
}

func matchValues(size int) fact.Values {
	return fact.Values{Int64Values: make(map[string]int64, size), Uint64Lists: make(map[string][]uint64, size)}
}

func readInt64(ref valueRef, ticket *common.Ticket, object fact.Values) (int64, error) {
	if ref.source == "ticket_attribute" {
		value, ok := ticket.Int64Attribute(ref.name)
		if !ok {
			return 0, fmt.Errorf("ticket attribute %q is missing", ref.name)
		}
		return value, nil
	}
	value, ok := object.Int64Values[ref.name]
	if !ok {
		return 0, fmt.Errorf("object Fact %q is missing", ref.name)
	}
	return value, nil
}

func readUint64s(ref valueRef, ticket *common.Ticket, object fact.Values) ([]uint64, error) {
	var values []uint64
	var ok bool
	if ref.source == "ticket_attribute" {
		if ticket != nil {
			values, ok = ticket.Uint64Lists[ref.name]
		}
	} else {
		values, ok = object.Uint64Lists[ref.name]
	}
	if !ok {
		return nil, fmt.Errorf("%s %q is missing", ref.source, ref.name)
	}
	if len(values) > ref.maxValues {
		return nil, fmt.Errorf("%s %q contains %d values; maximum is %d", ref.source, ref.name, len(values), ref.maxValues)
	}
	return values, nil
}

func distinctUnion(first, second []uint64, limit int) ([]uint64, error) {
	seen := make(map[uint64]struct{}, len(first)+len(second))
	result := make([]uint64, 0, len(first)+len(second))
	for _, group := range [][]uint64{first, second} {
		for _, value := range group {
			if _, exists := seen[value]; exists {
				continue
			}
			if len(result) >= limit {
				return nil, fmt.Errorf("union exceeds output capacity %d", limit)
			}
			seen[value] = struct{}{}
			result = append(result, value)
		}
	}
	return result, nil
}
