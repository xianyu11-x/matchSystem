package matchsystem

import (
	"fmt"
	"math"
	"strings"
	"testing"

	"github.com/xianyu11-x/matchSystem/pkg/matchsystem/contract"
	"github.com/xianyu11-x/matchSystem/pkg/matchsystem/fact"
)

func TestNewCandidateScorerConstant(t *testing.T) {
	scorer, err := NewCandidateScorer(CandidateScorerConfig{
		Type:   CandidateScorerConstant,
		Params: []byte(`{"value":2.5}`),
	}, contract.Contract{})
	if err != nil {
		t.Fatalf("create constant scorer: %v", err)
	}
	score, err := scorer(CandidateScoreContext{})
	if err != nil {
		t.Fatalf("score constant candidate: %v", err)
	}
	if score != 2.5 {
		t.Fatalf("constant score: got %v, want 2.5", score)
	}
}

func TestNewCandidateScorerInt64Distance(t *testing.T) {
	schema := contract.Contract{Attributes: []contract.AttributeSpec{
		{Name: "rating", Type: fact.TypeInt64},
		{Name: "level", Type: fact.TypeInt64},
	}}
	scorer, err := NewCandidateScorer(CandidateScorerConfig{
		Type:   CandidateScorerInt64Distance,
		Params: []byte(`{"fields":[{"field":"rating","weight":1},{"field":"level","weight":0.2}]}`),
	}, schema)
	if err != nil {
		t.Fatalf("create distance scorer: %v", err)
	}
	makeTicket := func(rating, level int64) *Ticket {
		return &Ticket{Int64Values: map[string]int64{"rating": rating, "level": level}}
	}
	for _, test := range []struct {
		name      string
		seed      *Ticket
		candidate *Ticket
		want      float64
	}{
		{name: "weighted distance", seed: makeTicket(100, 10), candidate: makeTicket(104, 20), want: -6},
		{name: "same values", seed: makeTicket(7, -1), candidate: makeTicket(7, -1), want: 0},
		{name: "adjacent max values", seed: makeTicket(math.MaxInt64, 0), candidate: makeTicket(math.MaxInt64-1, 0), want: -1},
		{name: "adjacent min values", seed: makeTicket(math.MinInt64, 0), candidate: makeTicket(math.MinInt64+1, 0), want: -1},
		{name: "full range", seed: makeTicket(math.MinInt64, 0), candidate: makeTicket(math.MaxInt64, 0), want: -float64(^uint64(0))},
		{name: "full range reversed", seed: makeTicket(math.MaxInt64, 0), candidate: makeTicket(math.MinInt64, 0), want: -float64(^uint64(0))},
		{name: "seed missing", seed: &Ticket{Int64Values: map[string]int64{"rating": 100}}, candidate: makeTicket(100, 10), want: -math.MaxFloat64},
		{name: "candidate missing", seed: makeTicket(100, 10), candidate: &Ticket{Int64Values: map[string]int64{"rating": 100}}, want: -math.MaxFloat64},
	} {
		t.Run(test.name, func(t *testing.T) {
			got, err := scorer(CandidateScoreContext{Seed: test.seed, Candidate: test.candidate})
			if err != nil || got != test.want {
				t.Fatalf("distance score: got %v, err %v; want %v", got, err, test.want)
			}
		})
	}
	for _, test := range []struct {
		name string
		ctx  CandidateScoreContext
	}{
		{name: "nil seed", ctx: CandidateScoreContext{Candidate: makeTicket(0, 0)}},
		{name: "nil candidate", ctx: CandidateScoreContext{Seed: makeTicket(0, 0)}},
	} {
		t.Run(test.name, func(t *testing.T) {
			if _, err := scorer(test.ctx); err == nil || !strings.Contains(err.Error(), test.name) {
				t.Fatalf("expected %s error, got %v", test.name, err)
			}
		})
	}
}

func TestNewCandidateScorerInt64DistanceWorstCaseBound(t *testing.T) {
	schema := contract.Contract{Attributes: []contract.AttributeSpec{
		{Name: "rating", Type: fact.TypeInt64},
		{Name: "level", Type: fact.TypeInt64},
	}}
	boundary := math.MaxFloat64 / float64(^uint64(0))
	belowBoundary := math.Nextafter(boundary, 0)
	for _, test := range []struct {
		name   string
		params string
		valid  bool
	}{
		{name: "below sentinel", params: fmt.Sprintf(`{"fields":[{"field":"rating","weight":%.17g}]}`, belowBoundary), valid: true},
		{name: "sentinel", params: fmt.Sprintf(`{"fields":[{"field":"rating","weight":%.17g}]}`, boundary)},
		{name: "individual overflow", params: `{"fields":[{"field":"rating","weight":1e300}]}`},
		{name: "sum overflow", params: fmt.Sprintf(`{"fields":[{"field":"rating","weight":%.17g},{"field":"level","weight":%.17g}]}`, boundary*0.6, boundary*0.6)},
	} {
		t.Run(test.name, func(t *testing.T) {
			scorer, err := NewCandidateScorer(CandidateScorerConfig{Type: CandidateScorerInt64Distance, Params: []byte(test.params)}, schema)
			if !test.valid {
				if err == nil {
					t.Fatal("invalid worst-case bound was accepted")
				}
				return
			}
			if err != nil {
				t.Fatalf("valid bound rejected: %v", err)
			}
			got, err := scorer(CandidateScoreContext{
				Seed:      &Ticket{Int64Values: map[string]int64{"rating": math.MinInt64}},
				Candidate: &Ticket{Int64Values: map[string]int64{"rating": math.MaxInt64}},
			})
			if err != nil || !finiteCandidateScore(got) || got <= -math.MaxFloat64 {
				t.Fatalf("valid distance collided with missing sentinel: score=%v, err=%v", got, err)
			}
		})
	}
}

func TestNewCandidateScorerCreatedAtDirectionAndWeight(t *testing.T) {
	tests := []struct {
		name   string
		params string
		want   float64
	}{
		{name: "descending", params: `{"direction":"descending"}`, want: 10},
		{name: "ascending", params: `{"direction":"ascending"}`, want: -10},
		{name: "weighted", params: `{"direction":"descending","weight":2.5}`, want: 25},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			scorer, err := NewCandidateScorer(CandidateScorerConfig{
				Type:   CandidateScorerCreatedAt,
				Params: []byte(test.params),
			}, contract.Contract{})
			if err != nil {
				t.Fatalf("create created_at scorer: %v", err)
			}
			score, err := scorer(CandidateScoreContext{Candidate: &Ticket{CreatedAt: 10}})
			if err != nil {
				t.Fatalf("score created_at candidate: %v", err)
			}
			if score != test.want {
				t.Fatalf("created_at score: got %v, want %v", score, test.want)
			}
		})
	}
}

func TestNewCandidateScorerInt64Field(t *testing.T) {
	schema := contract.Contract{Attributes: []contract.AttributeSpec{
		{Name: "rating", Type: fact.TypeInt64},
	}}
	const descending = `{"field":"rating","direction":"descending","weight":2}`
	scorer, err := NewCandidateScorer(CandidateScorerConfig{
		Type:   CandidateScorerInt64Field,
		Params: []byte(descending),
	}, schema)
	if err != nil {
		t.Fatalf("create int64_field scorer: %v", err)
	}
	for _, test := range []struct {
		name   string
		ticket *Ticket
		want   float64
	}{
		{name: "present", ticket: &Ticket{Int64Values: map[string]int64{"rating": 7}}, want: 14},
		{name: "missing", ticket: &Ticket{Int64Values: map[string]int64{}}, want: -math.MaxFloat64},
	} {
		t.Run(test.name, func(t *testing.T) {
			score, err := scorer(CandidateScoreContext{Candidate: test.ticket})
			if err != nil {
				t.Fatalf("score int64_field candidate: %v", err)
			}
			if score != test.want {
				t.Fatalf("int64_field score: got %v, want %v", score, test.want)
			}
		})
	}

	ascending, err := NewCandidateScorer(CandidateScorerConfig{
		Type:   CandidateScorerInt64Field,
		Params: []byte(`{"field":"rating","direction":"ascending"}`),
	}, schema)
	if err != nil {
		t.Fatalf("create ascending int64_field scorer: %v", err)
	}
	score, err := ascending(CandidateScoreContext{Candidate: &Ticket{Int64Values: map[string]int64{"rating": 7}}})
	if err != nil || score != -7 {
		t.Fatalf("ascending int64_field score: got %v, err %v; want -7, nil", score, err)
	}
}

func TestNewCandidateScorerStrictParams(t *testing.T) {
	schema := contract.Contract{Attributes: []contract.AttributeSpec{{Name: "rating", Type: fact.TypeInt64}}}
	tests := []struct {
		name   string
		typeID CandidateScorerType
		params string
	}{
		{name: "missing params", typeID: CandidateScorerConstant, params: ""},
		{name: "array params", typeID: CandidateScorerConstant, params: `[]`},
		{name: "null params", typeID: CandidateScorerConstant, params: `null`},
		{name: "trailing value", typeID: CandidateScorerConstant, params: `{"value":1} {}`},
		{name: "unknown constant field", typeID: CandidateScorerConstant, params: `{"value":1,"extra":true}`},
		{name: "invalid constant value", typeID: CandidateScorerConstant, params: `{"value":1e999}`},
		{name: "missing created_at direction", typeID: CandidateScorerCreatedAt, params: `{}`},
		{name: "invalid created_at direction", typeID: CandidateScorerCreatedAt, params: `{"direction":"sideways"}`},
		{name: "zero weight", typeID: CandidateScorerCreatedAt, params: `{"direction":"descending","weight":0}`},
		{name: "negative weight", typeID: CandidateScorerCreatedAt, params: `{"direction":"descending","weight":-1}`},
		{name: "overflowing weight", typeID: CandidateScorerCreatedAt, params: `{"direction":"descending","weight":1e300}`},
		{name: "unknown int64 field param", typeID: CandidateScorerInt64Field, params: `{"field":"rating","direction":"descending","extra":1}`},
		{name: "missing int64 direction", typeID: CandidateScorerInt64Field, params: `{"field":"rating"}`},
		{name: "missing int64 field", typeID: CandidateScorerInt64Field, params: `{"direction":"descending"}`},
		{name: "missingScore nonfinite", typeID: CandidateScorerInt64Field, params: `{"field":"rating","direction":"descending","missingScore":1e999}`},
		{name: "distance missing fields", typeID: CandidateScorerInt64Distance, params: `{}`},
		{name: "distance empty fields", typeID: CandidateScorerInt64Distance, params: `{"fields":[]}`},
		{name: "distance unknown field", typeID: CandidateScorerInt64Distance, params: `{"fields":[{"field":"rating","weight":1,"extra":true}]}`},
		{name: "distance uppercase fields", typeID: CandidateScorerInt64Distance, params: `{"Fields":[{"field":"rating","weight":1}]}`},
		{name: "distance mixed fields casing", typeID: CandidateScorerInt64Distance, params: `{"fields":[{"field":"rating","weight":1}],"Fields":[]}`},
		{name: "distance uppercase item field", typeID: CandidateScorerInt64Distance, params: `{"fields":[{"Field":"rating","weight":1}]}`},
		{name: "distance mixed item field casing", typeID: CandidateScorerInt64Distance, params: `{"fields":[{"field":"rating","Field":"rating","weight":1}]}`},
		{name: "distance uppercase item weight", typeID: CandidateScorerInt64Distance, params: `{"fields":[{"field":"rating","Weight":1}]}`},
		{name: "distance mixed item weight casing", typeID: CandidateScorerInt64Distance, params: `{"fields":[{"field":"rating","weight":1,"Weight":2}]}`},
		{name: "distance missing weight", typeID: CandidateScorerInt64Distance, params: `{"fields":[{"field":"rating"}]}`},
		{name: "distance missing field", typeID: CandidateScorerInt64Distance, params: `{"fields":[{"weight":1}]}`},
		{name: "distance field type", typeID: CandidateScorerInt64Distance, params: `{"fields":[{"field":1,"weight":1}]}`},
		{name: "distance weight type", typeID: CandidateScorerInt64Distance, params: `{"fields":[{"field":"rating","weight":"1"}]}`},
		{name: "distance second item type", typeID: CandidateScorerInt64Distance, params: `{"fields":[{"field":"rating","weight":1},2]}`},
		{name: "distance duplicate field", typeID: CandidateScorerInt64Distance, params: `{"fields":[{"field":"rating","weight":1},{"field":"rating","weight":2}]}`},
		{name: "distance duplicate JSON key", typeID: CandidateScorerInt64Distance, params: `{"fields":[{"field":"rating","weight":1,"weight":2}]}`},
		{name: "distance null weight", typeID: CandidateScorerInt64Distance, params: `{"fields":[{"field":"rating","weight":null}]}`},
		{name: "distance missingScore not allowed", typeID: CandidateScorerInt64Distance, params: `{"fields":[{"field":"rating","weight":1}],"missingScore":0}`},
		{name: "distance undeclared attribute", typeID: CandidateScorerInt64Distance, params: `{"fields":[{"field":"missing","weight":1}]}`},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			if _, err := NewCandidateScorer(CandidateScorerConfig{Type: test.typeID, Params: []byte(test.params)}, schema); err == nil {
				t.Fatal("invalid scorer configuration was accepted")
			}
		})
	}
}

func TestNewCandidateScorerInt64FieldRequiresContractInt64Attribute(t *testing.T) {
	for _, schema := range []contract.Contract{
		{},
		{Attributes: []contract.AttributeSpec{{Name: "rating", Type: fact.TypeStrings, MaxValues: 1}}},
	} {
		_, err := NewCandidateScorer(CandidateScorerConfig{
			Type:   CandidateScorerInt64Field,
			Params: []byte(`{"field":"rating","direction":"descending"}`),
		}, schema)
		if err == nil {
			t.Fatal("int64_field scorer accepted a non-int64 or undeclared attribute")
		}
	}
}

func TestNewCandidateScorerInt64DistanceRequiresInt64Attribute(t *testing.T) {
	for _, schema := range []contract.Contract{
		{},
		{Attributes: []contract.AttributeSpec{{Name: "rating", Type: fact.TypeStrings, MaxValues: 1}}},
	} {
		_, err := NewCandidateScorer(CandidateScorerConfig{
			Type:   CandidateScorerInt64Distance,
			Params: []byte(`{"fields":[{"field":"rating","weight":1}]}`),
		}, schema)
		if err == nil {
			t.Fatal("int64_distance scorer accepted a non-int64 or undeclared attribute")
		}
	}
}

func TestNewCandidateScorerRejectsUnknownTypeAndNilCandidate(t *testing.T) {
	if _, err := NewCandidateScorer(CandidateScorerConfig{Type: "future", Params: []byte(`{}`)}, contract.Contract{}); err == nil {
		t.Fatal("unknown scorer type was accepted")
	}
	scorer, err := NewCandidateScorer(CandidateScorerConfig{
		Type:   CandidateScorerCreatedAt,
		Params: []byte(`{"direction":"descending"}`),
	}, contract.Contract{})
	if err != nil {
		t.Fatalf("create scorer: %v", err)
	}
	if _, err := scorer(CandidateScoreContext{}); err == nil || !strings.Contains(err.Error(), "nil candidate") {
		t.Fatalf("nil candidate error: %v", err)
	}
}
