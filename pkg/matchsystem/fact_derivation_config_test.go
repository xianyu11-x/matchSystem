package matchsystem

import (
	"encoding/json"
	"strings"
	"testing"
)

func ruleWithDerivation(t *testing.T, derivation string) []byte {
	t.Helper()
	var rule map[string]json.RawMessage
	if err := json.Unmarshal([]byte(validRuleJSON()), &rule); err != nil {
		t.Fatal(err)
	}
	var schema map[string]json.RawMessage
	if err := json.Unmarshal(rule["contract"], &schema); err != nil {
		t.Fatal(err)
	}
	schema["facts"] = json.RawMessage(`[{"name":"wait","type":"int64","scope":"object"},{"name":"anotherWait","type":"int64","scope":"object"},{"name":"count","type":"int64","scope":"match"}]`)
	var err error
	rule["contract"], err = json.Marshal(schema)
	if err != nil {
		t.Fatal(err)
	}
	if derivation != "" {
		rule["factDerivation"] = json.RawMessage(derivation)
	}
	out, err := json.Marshal(rule)
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func TestRuleFactDerivationExternalSpecsAndFingerprint(t *testing.T) {
	first := `{"schemaVersion":"fact-derivation/v1","object":[{"output":"wait","op":"elapsed_since_created_at","params":{}}],"match":[{"output":"count","op":"count_tickets","params":{}}]}`
	reordered := `{"match":[{"params":{},"op":"count_tickets","output":"count"}],"object":[{"params":{},"op":"elapsed_since_created_at","output":"wait"}],"schemaVersion":"fact-derivation/v1"}`
	compiled, err := CompileRuleJSON(ruleWithDerivation(t, first))
	if err != nil {
		t.Fatal(err)
	}
	external := compiled.ExternalFactSpecs()
	if len(external) != 1 || external[0].Name != "anotherWait" {
		t.Fatalf("外部事实列表错误: %+v", external)
	}
	external[0].Name = "mutated"
	if compiled.ExternalFactSpecs()[0].Name != "anotherWait" {
		t.Fatal("外部事实列表泄漏内部内容")
	}
	ordered, err := CompileRuleJSON(ruleWithDerivation(t, reordered))
	if err != nil || ordered.Fingerprint() != compiled.Fingerprint() {
		t.Fatalf("字段顺序改变了指纹: %v", err)
	}
	without, err := CompileRuleJSON(ruleWithDerivation(t, ""))
	if err != nil || len(without.ExternalFactSpecs()) != 3 || without.Fingerprint() == compiled.Fingerprint() {
		t.Fatalf("缺省派生或指纹错误: %v", err)
	}
	changed := strings.Replace(first, `"output":"wait"`, `"output":"anotherWait"`, 1)
	changedConfig, err := CompileRuleJSON(ruleWithDerivation(t, changed))
	if err != nil || changedConfig.Fingerprint() == compiled.Fingerprint() {
		t.Fatalf("派生变更未反映到指纹: %v", err)
	}
}

func TestRuleFactDerivationErrorPath(t *testing.T) {
	input := `{"schemaVersion":"fact-derivation/v1","match":[{"output":"count","op":"int64_add","params":{"input":{"source":"ticket_attribute","name":"missing"}}}]}`
	_, err := CompileRuleJSON(ruleWithDerivation(t, input))
	expectRuleConfigError(t, err, "$.factDerivation.match[0].params.input.name", "UNKNOWN_INPUT")
}
