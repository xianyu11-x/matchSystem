package matchsystem

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/xianyu11-x/matchSystem/pkg/identity"
)

func TestCompileRuleJSON(t *testing.T) {
	compiled, err := CompileRuleJSON([]byte(validRuleJSON()))
	if err != nil {
		t.Fatalf("compile complete rule: %v", err)
	}
	if got, want := compiled.RuleKey(), (identity.RuleKey{Namespace: "3069011196268734596", RuleID: 1001}); got != want {
		t.Fatalf("RuleKey: got %#v, want %#v", got, want)
	}
	if compiled.plan == nil || compiled.scorer == nil || compiled.seedPolicy == nil {
		t.Fatalf("compiled rule did not retain all runtime products: %#v", compiled)
	}
	if got, want := compiled.config.CandidateLimitPerSeed, 128; got != want {
		t.Fatalf("candidate limit: got %d, want %d", got, want)
	}
	if got, want := compiled.config.CandidateScoringLimitPerSeed, defaultCandidateScoringLimitPerSeed; got != want {
		t.Fatalf("candidate scoring limit: got %d, want %d", got, want)
	}
	if got, want := compiled.config.SeedScheduler.AttemptLimitPerProduceMatch, 10; got != want {
		t.Fatalf("produce attempt limit: got %d, want %d", got, want)
	}
	if got, want := compiled.config.SeedScheduler.AttemptLimitPerMatchRound, 20; got != want {
		t.Fatalf("round attempt limit: got %d, want %d", got, want)
	}
	if len(compiled.Fingerprint()) != 64 {
		t.Fatalf("fingerprint should be a SHA-256 hex digest: %q", compiled.Fingerprint())
	}

	owned := compiled.Contract()
	owned.Attributes[0].Name = "changed"
	if got := compiled.Contract().Attributes[0].Name; got != "priority" {
		t.Fatalf("Contract returned a mutable internal value: %q", got)
	}
}

func TestCompileRuleJSONFingerprintCanonicalizesObjectOrder(t *testing.T) {
	first, err := CompileRuleJSON([]byte(validRuleJSON()))
	if err != nil {
		t.Fatalf("compile first rule: %v", err)
	}
	reordered := reorderRuleJSON(t, validRuleJSON())
	second, err := CompileRuleJSON([]byte(reordered))
	if err != nil {
		t.Fatalf("compile reordered rule: %v\njson=%s", err, reordered)
	}
	if first.Fingerprint() != second.Fingerprint() {
		t.Fatalf("equivalent JSON has different fingerprints: %q != %q", first.Fingerprint(), second.Fingerprint())
	}
}

func TestRuleKeyFingerprintAcceptsEquivalentEncodings(t *testing.T) {
	baseline, err := CompileRuleJSON([]byte(validRuleJSON()))
	if err != nil {
		t.Fatal(err)
	}
	for _, test := range []struct{ key, alias string }{
		{`{"ruleId":1001}`, ""},
		{`{"namespace":"","ruleId":"1001"}`, ""},
		{`{"namespace":"demo","ruleId":1001}`, "demo"},
		{`{"namespace":"01","ruleId":"1001"}`, "01"},
		{`{"namespace":"展示别名","ruleId":1001}`, "展示别名"},
	} {
		input := strings.Replace(validRuleJSON(), `{"namespace":"3069011196268734596","ruleId":1001}`, test.key, 1)
		compiled, err := CompileRuleJSON([]byte(input))
		if err != nil || compiled.RuleKey().RuleID != baseline.RuleKey().RuleID || compiled.RuleKey().Namespace != test.alias || compiled.Fingerprint() != baseline.Fingerprint() {
			t.Fatalf("别名应保留且不影响指纹: key=%s, compiled=%+v, err=%v", test.key, compiled, err)
		}
	}
	otherID := strings.Replace(validRuleJSON(), `"ruleId":1001`, `"ruleId":1002`, 1)
	changedID, err := CompileRuleJSON([]byte(otherID))
	if err != nil || changedID.Fingerprint() == baseline.Fingerprint() {
		t.Fatalf("不同 RuleID 应有不同指纹: %v", err)
	}
	otherLeaf := strings.Replace(validRuleJSON(), `"params":{"value":1}`, `"params":{"value":1.0}`, 1)
	changed, err := CompileRuleJSON([]byte(otherLeaf))
	if err != nil || changed.Fingerprint() == baseline.Fingerprint() {
		t.Fatalf("其他字段应保留原有指纹语义: %v", err)
	}
}

func TestCompileRuleJSONUint64RuleKeyBounds(t *testing.T) {
	maxKey := `{"namespace":"18446744073709551615","ruleId":"18446744073709551615"}`
	raw := strings.Replace(validRuleJSON(), `{"namespace":"3069011196268734596","ruleId":1001}`, maxKey, 1)
	compiled, err := CompileRuleJSON([]byte(raw))
	if err != nil || compiled.RuleKey() != (identity.RuleKey{Namespace: "18446744073709551615", RuleID: ^uint64(0)}) {
		t.Fatalf("最大 uint64 RuleKey 未正确编译: %+v, %v", compiled, err)
	}
	for _, test := range []struct {
		key, path, code string
	}{
		{`{"ruleId":-1}`, "$.ruleKey.ruleId", "INVALID_RULE_ID"},
		{`{"ruleId":0}`, "$.ruleKey.ruleId", "INVALID_RULE_ID"},
		{`{"ruleId":18446744073709551616}`, "$.ruleKey.ruleId", "TYPE_MISMATCH"},
		{`{"ruleId":"18446744073709551616"}`, "$.ruleKey.ruleId", "TYPE_MISMATCH"},
		{`{"namespace":1,"ruleId":1}`, "$.ruleKey.namespace", "TYPE_MISMATCH"},
		{`{"namespace":true,"ruleId":1}`, "$.ruleKey.namespace", "TYPE_MISMATCH"},
		{`{"namespace":null,"ruleId":1}`, "$.ruleKey.namespace", "NULL_NOT_ALLOWED"},
		{`{"namespace":1.0,"ruleId":1}`, "$.ruleKey.namespace", "TYPE_MISMATCH"},
		{`{"ruleId":"name"}`, "$.ruleKey.ruleId", "TYPE_MISMATCH"},
		{`{"ruleId":"01"}`, "$.ruleKey.ruleId", "TYPE_MISMATCH"},
		{`{"ruleId":""}`, "$.ruleKey.ruleId", "TYPE_MISMATCH"},
		{`{"ruleId":null}`, "$.ruleKey.ruleId", "NULL_NOT_ALLOWED"},
		{`{"ruleId":1e0}`, "$.ruleKey.ruleId", "TYPE_MISMATCH"},
	} {
		raw := strings.Replace(validRuleJSON(), `{"namespace":"3069011196268734596","ruleId":1001}`, test.key, 1)
		_, err := CompileRuleJSON([]byte(raw))
		expectRuleConfigError(t, err, test.path, test.code)
	}
}

func TestCanonicalRuleJSONPreservesTypedJSONSemantics(t *testing.T) {
	tests := []struct {
		name string
		data string
		want string
	}{
		{
			name: "objects arrays strings and numbers",
			data: `{"z":[1,1e+02,123456789012345678901234567890],"a":{"\u0061":"\u0061","html":"<&>"}}`,
			want: `{"a":{"a":"a","html":"\u003c\u0026\u003e"},"z":[1,1e+02,123456789012345678901234567890]}`,
		},
		{name: "null", data: `null`, want: `null`},
		{name: "empty object", data: `{}`, want: `{}`},
		{name: "empty array", data: `[]`, want: `[]`},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			got, err := canonicalRuleJSON([]byte(test.data))
			if err != nil {
				t.Fatalf("canonicalize JSON: %v", err)
			}
			if string(got) != test.want {
				t.Fatalf("canonical JSON: got %q, want %q", got, test.want)
			}
		})
	}
}

func TestCompileRuleJSONStrictAggregateBoundary(t *testing.T) {
	tests := []struct {
		name string
		data string
		path string
		code string
	}{
		{
			name: "unknown top-level field",
			data: strings.TrimSuffix(validRuleJSON(), "}") + `,"unexpected":true}`,
			path: "$.unexpected",
			code: "UNKNOWN_FIELD",
		},
		{
			name: "missing schema version",
			data: strings.Replace(validRuleJSON(), `"schemaVersion":"match-rule/v1",`, "", 1),
			path: "$.schemaVersion",
			code: "UNKNOWN_SCHEMA_VERSION",
		},
		{
			name: "duplicate top-level field",
			data: strings.Replace(validRuleJSON(), `"schemaVersion":"match-rule/v1",`, `"schemaVersion":"match-rule/v1","schemaVersion":"match-rule/v1",`, 1),
			path: "$.schemaVersion",
			code: "DUPLICATE_KEY",
		},
		{
			name: "trailing JSON",
			data: validRuleJSON() + ` {}`,
			path: "$",
			code: "TRAILING_JSON",
		},
		{
			name: "null nested value",
			data: strings.Replace(validRuleJSON(), `"scoring":{"type":"constant","params":{"value":1}}`, `"scoring":null`, 1),
			path: "$.scoring",
			code: "NULL_NOT_ALLOWED",
		},
		{
			name: "missing top-level field",
			data: strings.Replace(validRuleJSON(), `,"runtime":{"candidateLimitPerSeed":128,"maxPlayers":8,"attemptLimitPerProduceMatch":10,"attemptLimitPerMatchRound":20}`, "", 1),
			path: "$.runtime",
			code: "MISSING_FIELD",
		},
		{
			name: "params must be object",
			data: strings.Replace(validRuleJSON(), `"params":{"value":1}`, `"params":[]`, 1),
			path: "$.scoring.params",
			code: "TYPE_MISMATCH",
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			_, err := CompileRuleJSON([]byte(test.data))
			expectRuleConfigError(t, err, test.path, test.code)
		})
	}
}

func TestCompileRuleJSONSeedSelectionValidation(t *testing.T) {
	priority := strings.Replace(validRuleJSON(), `"seedSelection":{"type":"arrival","params":{}}`, `"seedSelection":{"type":"int64_priority","params":{"field":"priority","direction":"descending"}}`, 1)
	if _, err := CompileRuleJSON([]byte(priority)); err != nil {
		t.Fatalf("int64 priority seed selection should compile: %v", err)
	}

	missingAttribute := strings.Replace(priority, `"field":"priority"`, `"field":"missing"`, 1)
	_, err := CompileRuleJSON([]byte(missingAttribute))
	expectRuleConfigError(t, err, "$.seedSelection.params.field", "ATTRIBUTE_NOT_FOUND")

	wrongType := strings.Replace(validRuleJSON(), `"seedSelection":{"type":"arrival","params":{}}`, `"seedSelection":{"type":"int64_priority","params":{"field":"tags","direction":"descending"}}`, 1)
	wrongType = strings.Replace(wrongType, `{"name":"priority","type":"int64"}`, `{"name":"tags","type":"strings","maxValues":1}`, 1)
	_, err = CompileRuleJSON([]byte(wrongType))
	expectRuleConfigError(t, err, "$.seedSelection.params.field", "ATTRIBUTE_TYPE_MISMATCH")

	unknownParam := strings.Replace(validRuleJSON(), `"seedSelection":{"type":"arrival","params":{}}`, `"seedSelection":{"type":"arrival","params":{"extra":true}}`, 1)
	_, err = CompileRuleJSON([]byte(unknownParam))
	expectRuleConfigError(t, err, "$.seedSelection.params.extra", "UNKNOWN_FIELD")

	unknownType := strings.Replace(validRuleJSON(), `"seedSelection":{"type":"arrival","params":{}}`, `"seedSelection":{"type":"future","params":{}}`, 1)
	_, err = CompileRuleJSON([]byte(unknownType))
	expectRuleConfigError(t, err, "$.seedSelection.type", "UNKNOWN_SEED_SELECTION_TYPE")
}

func TestCompileRuleJSONScoringFieldValidation(t *testing.T) {
	fieldScoring := strings.Replace(validRuleJSON(), `"scoring":{"type":"constant","params":{"value":1}}`, `"scoring":{"type":"int64_field","params":{"field":"priority","direction":"descending"}}`, 1)
	if _, err := CompileRuleJSON([]byte(fieldScoring)); err != nil {
		t.Fatalf("int64_field scoring should compile: %v", err)
	}

	missing := strings.Replace(fieldScoring, `"field":"priority"`, `"field":"missing"`, 1)
	_, err := CompileRuleJSON([]byte(missing))
	expectRuleConfigError(t, err, "$.scoring.params.field", "ATTRIBUTE_NOT_FOUND")

	wrongType := strings.Replace(fieldScoring, `{"name":"priority","type":"int64"}`, `{"name":"priority","type":"strings","maxValues":1}`, 1)
	_, err = CompileRuleJSON([]byte(wrongType))
	expectRuleConfigError(t, err, "$.scoring.params.field", "ATTRIBUTE_TYPE_MISMATCH")

	empty := strings.Replace(fieldScoring, `"field":"priority"`, `"field":""`, 1)
	_, err = CompileRuleJSON([]byte(empty))
	expectRuleConfigError(t, err, "$.scoring.params.field", "INVALID_VALUE")
}

func TestCompileRuleJSONDistanceScoringValidation(t *testing.T) {
	const original = `"scoring":{"type":"constant","params":{"value":1}}`
	for _, test := range []struct {
		name, params, path, code string
	}{
		{name: "missing fields", params: `{}`, path: "$.scoring.params.fields", code: "MISSING_FIELD"},
		{name: "empty fields", params: `{"fields":[]}`, path: "$.scoring.params.fields", code: "INVALID_VALUE"},
		{name: "fields is object", params: `{"fields":{}}`, path: "$.scoring.params.fields", code: "TYPE_MISMATCH"},
		{name: "uppercase fields", params: `{"Fields":[{"field":"priority","weight":1}]}`, path: "$.scoring.params.Fields", code: "UNKNOWN_FIELD"},
		{name: "mixed fields casing", params: `{"fields":[{"field":"priority","weight":1}],"Fields":[]}`, path: "$.scoring.params.Fields", code: "UNKNOWN_FIELD"},
		{name: "item is number", params: `{"fields":[1]}`, path: "$.scoring.params.fields[0]", code: "TYPE_MISMATCH"},
		{name: "uppercase item field", params: `{"fields":[{"Field":"priority","weight":1}]}`, path: "$.scoring.params.fields[0].Field", code: "UNKNOWN_FIELD"},
		{name: "mixed item field casing", params: `{"fields":[{"field":"priority","Field":"priority","weight":1}]}`, path: "$.scoring.params.fields[0].Field", code: "UNKNOWN_FIELD"},
		{name: "uppercase item weight", params: `{"fields":[{"field":"priority","Weight":1}]}`, path: "$.scoring.params.fields[0].Weight", code: "UNKNOWN_FIELD"},
		{name: "mixed item weight casing", params: `{"fields":[{"field":"priority","weight":1,"Weight":2}]}`, path: "$.scoring.params.fields[0].Weight", code: "UNKNOWN_FIELD"},
		{name: "missing field", params: `{"fields":[{"weight":1}]}`, path: "$.scoring.params.fields[0].field", code: "MISSING_FIELD"},
		{name: "empty field", params: `{"fields":[{"field":"","weight":1}]}`, path: "$.scoring.params.fields[0].field", code: "INVALID_VALUE"},
		{name: "field is number", params: `{"fields":[{"field":1,"weight":1}]}`, path: "$.scoring.params.fields[0].field", code: "TYPE_MISMATCH"},
		{name: "missing weight", params: `{"fields":[{"field":"priority"}]}`, path: "$.scoring.params.fields[0].weight", code: "MISSING_FIELD"},
		{name: "weight is string", params: `{"fields":[{"field":"priority","weight":"1"}]}`, path: "$.scoring.params.fields[0].weight", code: "TYPE_MISMATCH"},
		{name: "zero weight", params: `{"fields":[{"field":"priority","weight":0}]}`, path: "$.scoring.params.fields[0].weight", code: "INVALID_VALUE"},
		{name: "negative weight", params: `{"fields":[{"field":"priority","weight":-1}]}`, path: "$.scoring.params.fields[0].weight", code: "INVALID_VALUE"},
		{name: "excessive weight", params: `{"fields":[{"field":"priority","weight":1e300}]}`, path: "$.scoring.params.fields[0].weight", code: "INVALID_VALUE"},
		{name: "unknown item field", params: `{"fields":[{"field":"priority","weight":1,"extra":true}]}`, path: "$.scoring.params.fields[0].extra", code: "UNKNOWN_FIELD"},
		{name: "duplicate field", params: `{"fields":[{"field":"priority","weight":1},{"field":"priority","weight":1}]}`, path: "$.scoring.params.fields[1].field", code: "INVALID_VALUE"},
		{name: "unknown attribute", params: `{"fields":[{"field":"missing","weight":1}]}`, path: "$.scoring.params.fields[0].field", code: "ATTRIBUTE_NOT_FOUND"},
		{name: "custom missing score", params: `{"fields":[{"field":"priority","weight":1}],"missingScore":1}`, path: "$.scoring.params.missingScore", code: "UNKNOWN_FIELD"},
		{name: "null weight", params: `{"fields":[{"field":"priority","weight":null}]}`, path: "$.scoring.params.fields[0].weight", code: "NULL_NOT_ALLOWED"},
		{name: "duplicate JSON key", params: `{"fields":[{"field":"priority","weight":1,"weight":2}]}`, path: "$.scoring.params.fields[0].weight", code: "DUPLICATE_KEY"},
		{name: "second item is number", params: `{"fields":[{"field":"priority","weight":1},2]}`, path: "$.scoring.params.fields[1]", code: "TYPE_MISMATCH"},
		{name: "second item field is number", params: `{"fields":[{"field":"priority","weight":1},{"field":1,"weight":1}]}`, path: "$.scoring.params.fields[1].field", code: "TYPE_MISMATCH"},
		{name: "second item weight is string", params: `{"fields":[{"field":"priority","weight":1},{"field":"createTime","weight":"1"}]}`, path: "$.scoring.params.fields[1].weight", code: "TYPE_MISMATCH"},
		{name: "second item mixed casing", params: `{"fields":[{"field":"priority","weight":1},{"field":"createTime","Field":"priority","weight":1}]}`, path: "$.scoring.params.fields[1].Field", code: "UNKNOWN_FIELD"},
		{name: "empty field before invalid weight", params: `{"fields":[{"field":"","weight":"1"}]}`, path: "$.scoring.params.fields[0].field", code: "INVALID_VALUE"},
		{name: "duplicate field before invalid weight", params: `{"fields":[{"field":"priority","weight":1},{"field":"priority","weight":"1"}]}`, path: "$.scoring.params.fields[1].field", code: "INVALID_VALUE"},
	} {
		t.Run(test.name, func(t *testing.T) {
			replacement := `"scoring":{"type":"int64_distance","params":` + test.params + `}`
			_, err := CompileRuleJSON([]byte(strings.Replace(validRuleJSON(), original, replacement, 1)))
			expectRuleConfigError(t, err, test.path, test.code)
		})
	}
	valid := `"scoring":{"type":"int64_distance","params":{"fields":[{"field":"priority","weight":1},{"field":"createTime","weight":0.2}]}}`
	if _, err := CompileRuleJSON([]byte(strings.Replace(validRuleJSON(), original, valid, 1))); err != nil {
		t.Fatalf("distance scorer with a builtin attribute should compile: %v", err)
	}
	wrongType := strings.Replace(validRuleJSON(), `{"name":"priority","type":"int64"}`, `{"name":"priority","type":"strings","maxValues":1}`, 1)
	_, err := CompileRuleJSON([]byte(strings.Replace(wrongType, original, valid, 1)))
	expectRuleConfigError(t, err, "$.scoring.params.fields[0].field", "ATTRIBUTE_TYPE_MISMATCH")
}

func TestCompileRuleJSONRuntimeValidation(t *testing.T) {
	zero := strings.Replace(validRuleJSON(), `"candidateLimitPerSeed":128`, `"candidateLimitPerSeed":0`, 1)
	_, err := CompileRuleJSON([]byte(zero))
	expectRuleConfigError(t, err, "$.runtime.candidateLimitPerSeed", "INVALID_VALUE")

	badOrder := strings.Replace(validRuleJSON(), `"attemptLimitPerProduceMatch":10,"attemptLimitPerMatchRound":20`, `"attemptLimitPerProduceMatch":21,"attemptLimitPerMatchRound":20`, 1)
	_, err = CompileRuleJSON([]byte(badOrder))
	expectRuleConfigError(t, err, "$.runtime.attemptLimitPerProduceMatch", "INVALID_VALUE")

	zeroScoring := strings.Replace(validRuleJSON(), `"candidateLimitPerSeed":128`, `"candidateScoringLimitPerSeed":0,"candidateLimitPerSeed":128`, 1)
	_, err = CompileRuleJSON([]byte(zeroScoring))
	expectRuleConfigError(t, err, "$.runtime.candidateScoringLimitPerSeed", "INVALID_VALUE")

	withoutCandidateLimits := strings.Replace(validRuleJSON(), `"candidateLimitPerSeed":128,`, "", 1)
	compiled, err := CompileRuleJSON([]byte(withoutCandidateLimits))
	if err != nil {
		t.Fatalf("omitted candidate limits should use defaults: %v", err)
	}
	if got, want := compiled.config.CandidateLimitPerSeed, defaultCandidateLimitPerSeed; got != want {
		t.Fatalf("default candidate limit: got %d, want %d", got, want)
	}
	if got, want := compiled.config.CandidateScoringLimitPerSeed, defaultCandidateScoringLimitPerSeed; got != want {
		t.Fatalf("default candidate scoring limit: got %d, want %d", got, want)
	}
}

func expectRuleConfigError(t *testing.T, err error, path, code string) {
	t.Helper()
	if err == nil {
		t.Fatalf("expected %s at %s, got nil", code, path)
	}
	var configErr *RuleConfigError
	if !errors.As(err, &configErr) {
		t.Fatalf("error is not RuleConfigError: %T %v", err, err)
	}
	if configErr.Path != path || configErr.Code != code {
		t.Fatalf("RuleConfigError: got path=%q code=%q, want path=%q code=%q (%v)", configErr.Path, configErr.Code, path, code, err)
	}
}

func validRuleJSON() string {
	return `{"schemaVersion":"match-rule/v1","ruleKey":{"namespace":"3069011196268734596","ruleId":1001},"contract":{"schemaVersion":"logical-node-contract/v3","attributes":[{"name":"priority","type":"int64"}],"facts":[],"indexes":[]},"prefilter":{"schemaVersion":"prefilter/v3","bitmap":{"resultType":"bitmap","expr":{"op":"none"}}},"evaluation":{"schemaVersion":"evaluation/v3","canJoin":{"schemaVersion":"expression-scalar/v3","resultType":"bool","expr":{"op":"bool_literal","value":true}},"canComplete":{"schemaVersion":"expression-scalar/v3","resultType":"bool","expr":{"op":"bool_literal","value":true}}},"scoring":{"type":"constant","params":{"value":1}},"seedSelection":{"type":"arrival","params":{}},"runtime":{"candidateLimitPerSeed":128,"maxPlayers":8,"attemptLimitPerProduceMatch":10,"attemptLimitPerMatchRound":20}}`
}

func reorderRuleJSON(t *testing.T, data string) string {
	t.Helper()
	var fields map[string]json.RawMessage
	if err := json.Unmarshal([]byte(data), &fields); err != nil {
		t.Fatalf("decode rule fixture: %v", err)
	}
	order := []string{"runtime", "seedSelection", "scoring", "evaluation", "prefilter", "contract", "ruleKey", "schemaVersion"}
	var builder strings.Builder
	builder.WriteByte('{')
	for index, name := range order {
		if index != 0 {
			builder.WriteByte(',')
		}
		builder.WriteString(strconvQuote(name))
		builder.WriteByte(':')
		builder.Write(fields[name])
	}
	builder.WriteByte('}')
	return builder.String()
}

func strconvQuote(value string) string {
	encoded, _ := json.Marshal(value)
	return string(encoded)
}
