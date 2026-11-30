package factderivation

import (
	"errors"
	"math"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/xianyu11-x/matchSystem/pkg/common"
	"github.com/xianyu11-x/matchSystem/pkg/matchsystem/contract"
	"github.com/xianyu11-x/matchSystem/pkg/matchsystem/fact"
)

func testContract() contract.Contract {
	return contract.Contract{
		Attributes: []contract.AttributeSpec{
			{Name: "ids", Type: fact.TypeUint64s, MaxValues: 2},
			{Name: "amount", Type: fact.TypeInt64},
		},
		Facts: []fact.Spec{
			{Name: "threshold", Scope: fact.ScopeTick, Type: fact.TypeInt64},
			{Name: "externalThreshold", Scope: fact.ScopeTick, Type: fact.TypeInt64},
			{Name: "wait", Scope: fact.ScopeObject, Type: fact.TypeInt64},
			{Name: "active", Scope: fact.ScopeObject, Type: fact.TypeUint64s, MaxValues: 2},
			{Name: "objectAmount", Scope: fact.ScopeObject, Type: fact.TypeInt64},
			{Name: "count", Scope: fact.ScopeMatch, Type: fact.TypeInt64},
			{Name: "max", Scope: fact.ScopeMatch, Type: fact.TypeInt64},
			{Name: "sum", Scope: fact.ScopeMatch, Type: fact.TypeInt64},
			{Name: "union", Scope: fact.ScopeMatch, Type: fact.TypeUint64s, MaxValues: 6},
		},
	}
}

const planJSON = `{
 "schemaVersion":"fact-derivation/v1",
 "tick":[{"output":"threshold","op":"int64_constant","params":{"value":10}}],
 "object":[
  {"output":"wait","op":"elapsed_since_created_at","params":{}},
  {"output":"active","op":"uint64s_expire_after_wait","params":{"input":{"source":"ticket_attribute","name":"ids"},"after":{"source":"tick_fact","name":"threshold"}}}
 ],
 "match":[
  {"output":"count","op":"count_tickets","params":{}},
  {"output":"max","op":"int64_max","params":{"input":{"source":"object_fact","name":"objectAmount"}}},
  {"output":"sum","op":"int64_add","params":{"input":{"source":"ticket_attribute","name":"amount"}}},
  {"output":"union","op":"uint64s_union","params":{"input":{"source":"object_fact","name":"active"}}}
 ]
}`

func mustPlan(t *testing.T) *Plan {
	t.Helper()
	p, err := CompileJSON([]byte(planJSON), testContract(), 3)
	if err != nil {
		t.Fatalf("编译计划失败: %v", err)
	}
	return p
}

func TestCompileStrictAndTypeChecks(t *testing.T) {
	tests := []struct {
		name, json, path, code string
		maxPlayers             int
	}{
		{"empty sections", `{"schemaVersion":"fact-derivation/v1"}`, "$", "MISSING_SECTION", 3},
		{"empty array", `{"schemaVersion":"fact-derivation/v1","tick":[]}`, "$.tick", "INVALID_VALUE", 3},
		{"wrong array type", `{"schemaVersion":"fact-derivation/v1","tick":{}}`, "$.tick", "TYPE_MISMATCH", 3},
		{"null", `{"schemaVersion":"fact-derivation/v1","tick":null}`, "$.tick", "NULL_NOT_ALLOWED", 3},
		{"version", `{"schemaVersion":"old","tick":[]}`, "$.schemaVersion", "UNKNOWN_SCHEMA_VERSION", 3},
		{"duplicate key", `{"schemaVersion":"fact-derivation/v1","tick":[],"tick":[]}`, "$.tick", "DUPLICATE_KEY", 3},
		{"unknown root", `{"schemaVersion":"fact-derivation/v1","other":1}`, "$.other", "UNKNOWN_FIELD", 3},
		{"missing params", `{"schemaVersion":"fact-derivation/v1","tick":[{"output":"threshold","op":"int64_constant"}]}`, "$.tick[0].params", "MISSING_FIELD", 3},
		{"params type", `{"schemaVersion":"fact-derivation/v1","tick":[{"output":"threshold","op":"int64_constant","params":[]}]}`, "$.tick[0].params", "TYPE_MISMATCH", 3},
		{"extra param", `{"schemaVersion":"fact-derivation/v1","match":[{"output":"count","op":"count_tickets","params":{"extra":1}}]}`, "$.match[0].params.extra", "UNKNOWN_FIELD", 3},
		{"fraction", `{"schemaVersion":"fact-derivation/v1","tick":[{"output":"threshold","op":"int64_constant","params":{"value":1.0}}]}`, "$.tick[0].params.value", "TYPE_MISMATCH", 3},
		{"int64 overflow", `{"schemaVersion":"fact-derivation/v1","tick":[{"output":"threshold","op":"int64_constant","params":{"value":9223372036854775808}}]}`, "$.tick[0].params.value", "TYPE_MISMATCH", 3},
		{"unknown output", `{"schemaVersion":"fact-derivation/v1","tick":[{"output":"unknown","op":"int64_constant","params":{"value":1}}]}`, "$.tick[0].output", "UNKNOWN_OUTPUT", 3},
		{"output scope", `{"schemaVersion":"fact-derivation/v1","tick":[{"output":"count","op":"int64_constant","params":{"value":1}}]}`, "$.tick[0].output", "OUTPUT_SCOPE_MISMATCH", 3},
		{"output type", `{"schemaVersion":"fact-derivation/v1","object":[{"output":"active","op":"elapsed_since_created_at","params":{}}]}`, "$.object[0].output", "OUTPUT_TYPE_MISMATCH", 3},
		{"operator scope", `{"schemaVersion":"fact-derivation/v1","match":[{"output":"count","op":"elapsed_since_created_at","params":{}}]}`, "$.match[0].op", "UNKNOWN_OPERATOR", 3},
		{"duplicate output", `{"schemaVersion":"fact-derivation/v1","match":[{"output":"count","op":"count_tickets","params":{}},{"output":"count","op":"count_tickets","params":{}}]}`, "$.match[1].output", "DUPLICATE_OUTPUT", 3},
		{"wrong input type", `{"schemaVersion":"fact-derivation/v1","match":[{"output":"sum","op":"int64_add","params":{"input":{"source":"ticket_attribute","name":"ids"}}}]}`, "$.match[0].params.input.name", "INPUT_TYPE_MISMATCH", 3},
		{"wrong input source", `{"schemaVersion":"fact-derivation/v1","match":[{"output":"sum","op":"int64_add","params":{"input":{"source":"tick_fact","name":"threshold"}}}]}`, "$.match[0].params.input.source", "INVALID_SOURCE", 3},
		{"wrong input scope", `{"schemaVersion":"fact-derivation/v1","match":[{"output":"sum","op":"int64_add","params":{"input":{"source":"object_fact","name":"threshold"}}}]}`, "$.match[0].params.input.name", "INPUT_SCOPE_MISMATCH", 3},
		{"unknown input", `{"schemaVersion":"fact-derivation/v1","match":[{"output":"sum","op":"int64_add","params":{"input":{"source":"ticket_attribute","name":"missing"}}}]}`, "$.match[0].params.input.name", "UNKNOWN_INPUT", 3},
		{"unknown input field", `{"schemaVersion":"fact-derivation/v1","match":[{"output":"sum","op":"int64_add","params":{"input":{"source":"ticket_attribute","name":"amount","extra":1}}}]}`, "$.match[0].params.input.extra", "UNKNOWN_FIELD", 3},
		{"union capacity", `{"schemaVersion":"fact-derivation/v1","match":[{"output":"union","op":"uint64s_union","params":{"input":{"source":"ticket_attribute","name":"ids"}}}]}`, "$.match[0].params.input", "OUTPUT_CAPACITY", math.MaxInt},
		{"negative threshold", strings.Replace(planJSON, `"value":10`, `"value":-1`, 1), "$.object[1].params.after", "INVALID_THRESHOLD", 3},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			_, err := CompileJSON([]byte(tc.json), testContract(), tc.maxPlayers)
			var compileErr *Error
			if !errors.As(err, &compileErr) || compileErr.Path != tc.path || compileErr.Code != tc.code {
				t.Fatalf("错误不符: got %v, want %s [%s]", err, tc.path, tc.code)
			}
		})
	}
	partial, err := CompileJSON([]byte(`{"schemaVersion":"fact-derivation/v1","tick":[{"output":"threshold","op":"int64_constant","params":{"value":0}}]}`), testContract(), 3)
	if err != nil || len(partial.FactSpecs()) != 1 {
		t.Fatalf("必须允许同一作用域部分派生: %v", err)
	}
	specs := partial.FactSpecs()
	specs[0].Name = "changed"
	if partial.FactSpecs()[0].Name != "threshold" {
		t.Fatal("FactSpecs 泄漏内部数组")
	}
}

func runObject(p *Plan, ticket *common.Ticket, now int64, tick fact.Values) (fact.Values, error) {
	layout, err := fact.NewObjectLayout(p.FactSpecs())
	if err != nil {
		return fact.Values{}, err
	}
	var slot fact.ObjectSlot
	slot.Init(layout)
	frame := fact.NewFrame(tick, 1, false)
	values, _, err := frame.Object(&slot, ticket, now, func(ticket *common.Ticket, now int64, tick fact.Values, out fact.Writer) error {
		return p.Object(ticket, now, tick, &out)
	})
	return values, err
}

func TestObjectTimeAndExpiry(t *testing.T) {
	p := mustPlan(t)
	ticket := &common.Ticket{CreatedAt: 100, Uint64Lists: map[string][]uint64{"ids": {4, 5}}}
	for _, tc := range []struct {
		now, wait int64
		ids       []uint64
	}{
		{90, 0, []uint64{4, 5}}, {110, 10, []uint64{4, 5}}, {111, 11, []uint64{}},
	} {
		got, err := runObject(p, ticket, tc.now, p.Tick())
		actual, present := got.Uint64Lists["active"]
		if err != nil || got.Int64Values["wait"] != tc.wait || !present || !slices.Equal(actual, tc.ids) {
			t.Fatalf("now=%d: values=%+v err=%v", tc.now, got, err)
		}
	}
	got, err := runObject(p, &common.Ticket{CreatedAt: math.MinInt64, Uint64Lists: map[string][]uint64{"ids": {}}}, math.MaxInt64, p.Tick())
	if err != nil || got.Int64Values["wait"] != math.MaxInt64 {
		t.Fatalf("等待时间饱和失败: %+v, %v", got, err)
	}
	if _, err := runObject(p, ticket, 100, fact.Values{}); err == nil {
		t.Fatal("缺失阈值应报错")
	}
	if _, err := runObject(p, ticket, 100, fact.Values{Int64Values: map[string]int64{"threshold": -1}}); err == nil {
		t.Fatal("负阈值应报错")
	}
	if _, err := runObject(p, &common.Ticket{Uint64Lists: map[string][]uint64{"ids": {1, 2, 3}}}, 1, p.Tick()); err == nil {
		t.Fatal("输入超过声明容量应报错")
	}
	if _, err := runObject(p, &common.Ticket{}, 1, p.Tick()); err == nil {
		t.Fatal("缺少属性应报错")
	}
}

func TestReducersAndSnapshotOwnership(t *testing.T) {
	p := mustPlan(t)
	seed := &common.Ticket{Int64Values: map[string]int64{"amount": -7}}
	initial, err := p.Initialize(fact.InitializeInput{SeedAttributes: seed, SeedFacts: fact.Values{Int64Values: map[string]int64{"objectAmount": -5}, Uint64Lists: map[string][]uint64{"active": {3, 2, 3}}}})
	if err == nil {
		t.Fatal("超出输入容量应报错")
	}
	initial, err = p.Initialize(fact.InitializeInput{SeedAttributes: seed, SeedFacts: fact.Values{Int64Values: map[string]int64{"objectAmount": -5}, Uint64Lists: map[string][]uint64{"active": {3, 3}}}})
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(initial.Int64Values, map[string]int64{"count": 1, "max": -5, "sum": -7}) || !reflect.DeepEqual(initial.Uint64Lists["union"], []uint64{3}) {
		t.Fatalf("种子结果: %+v", initial)
	}
	candidate := &common.Ticket{Int64Values: map[string]int64{"amount": 4}}
	joined, err := p.OnJoin(fact.JoinInput{Candidate: candidate, CandidateFacts: fact.Values{Int64Values: map[string]int64{"objectAmount": -8}, Uint64Lists: map[string][]uint64{"active": {3, 2}}}, MatchFactsBefore: initial})
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(joined.Int64Values, map[string]int64{"count": 2, "max": -5, "sum": -3}) || !reflect.DeepEqual(joined.Uint64Lists["union"], []uint64{3, 2}) {
		t.Fatalf("加入结果: %+v", joined)
	}
	joined.Uint64Lists["union"][0] = 999
	if initial.Uint64Lists["union"][0] != 3 {
		t.Fatal("新快照修改了旧快照")
	}
	if _, err := p.OnJoin(fact.JoinInput{Candidate: candidate, MatchFactsBefore: initial}); err == nil {
		t.Fatal("缺失对象 Fact 应报错")
	}
}

func TestReducerIntegerOverflowAndCapacity(t *testing.T) {
	p := mustPlan(t)
	for _, tc := range []struct {
		field            string
		previous, amount int64
	}{
		{"count", math.MaxInt64, 1}, {"sum", math.MaxInt64, 1}, {"sum", math.MinInt64, -1},
	} {
		before := fact.Values{Int64Values: map[string]int64{"count": 1, "max": 0, "sum": 0}, Uint64Lists: map[string][]uint64{"union": {}}}
		before.Int64Values[tc.field] = tc.previous
		_, err := p.OnJoin(fact.JoinInput{Candidate: &common.Ticket{Int64Values: map[string]int64{"amount": tc.amount}}, CandidateFacts: fact.Values{Int64Values: map[string]int64{"objectAmount": 0}, Uint64Lists: map[string][]uint64{"active": {}}}, MatchFactsBefore: before})
		if err == nil || !strings.Contains(err.Error(), "overflow") {
			t.Fatalf("%s 溢出未报错: %v", tc.field, err)
		}
	}
	before := fact.Values{Int64Values: map[string]int64{"count": 3, "max": 0, "sum": 0}, Uint64Lists: map[string][]uint64{"union": {1, 2, 3, 4, 5, 6}}}
	_, err := p.OnJoin(fact.JoinInput{Candidate: &common.Ticket{Int64Values: map[string]int64{"amount": 0}}, CandidateFacts: fact.Values{Int64Values: map[string]int64{"objectAmount": 0}, Uint64Lists: map[string][]uint64{"active": {7}}}, MatchFactsBefore: before})
	if err == nil || !strings.Contains(err.Error(), "capacity") {
		t.Fatalf("并集越界未报错: %v", err)
	}
}
