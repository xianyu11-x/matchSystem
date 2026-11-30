// Package factderivation 将规则中的内置 Fact 算子编译为可执行计划。
package factderivation

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"sort"

	"github.com/xianyu11-x/matchSystem/pkg/matchsystem/contract"
	"github.com/xianyu11-x/matchSystem/pkg/matchsystem/fact"
	"github.com/xianyu11-x/matchSystem/pkg/matchsystem/jsonstrict"
)

// SchemaVersion 是事实派生配置的版本。
const SchemaVersion = "fact-derivation/v1"

// Error 包含编译错误的阶段、配置路径和错误码。
type Error struct {
	Phase, Path, Code string
	Err               error
}

func (e *Error) Error() string {
	if e == nil {
		return "<nil>"
	}
	return fmt.Sprintf("fact derivation %s at %s [%s]: %v", e.Phase, e.Path, e.Code, e.Err)
}

func (e *Error) Unwrap() error { return e.Err }

func configError(phase, path, code, format string, args ...any) error {
	return &Error{Phase: phase, Path: path, Code: code, Err: fmt.Errorf(format, args...)}
}

type opKind uint8

const (
	opConstant opKind = iota + 1
	opElapsed
	opExpire
	opCount
	opMax
	opAdd
	opUnion
)

type valueRef struct {
	source    string
	name      string
	maxValues int
}

type operation struct {
	kind     opKind
	output   fact.Spec
	input    valueRef
	after    valueRef
	constant int64
	path     string
}

// Plan 是编译完成后可重复使用的只读 Fact 派生计划。
type Plan struct {
	specs  []fact.Spec
	tick   []operation
	object []operation
	match  []operation
}

// FactSpecs 返回本计划实际生成的 Fact 声明副本。
func (p *Plan) FactSpecs() []fact.Spec {
	if p == nil {
		return nil
	}
	return append([]fact.Spec(nil), p.specs...)
}

// CompileJSON 校验算子配置及其 Contract 依赖，生成可执行计划。
func CompileJSON(raw []byte, c contract.Contract, maxPlayers int) (*Plan, error) {
	if err := jsonstrict.ValidateWithOptions(raw, jsonstrict.Options{
		MaxBytes: 4 << 20, MaxDepth: 96, MaxObjectFields: 256,
		MaxArrayItems: 10000, MaxValues: 50000, MaxStringBytes: 1024,
	}); err != nil {
		var structural *jsonstrict.Error
		if errors.As(err, &structural) {
			return nil, &Error{Phase: "json", Path: structural.Path, Code: structural.Code, Err: structural.Err}
		}
		return nil, configError("json", "$", "INVALID_JSON", "%v", err)
	}
	if err := c.Validate(); err != nil {
		return nil, configError("compile", "$", "INVALID_CONTRACT", "%v", err)
	}
	if maxPlayers <= 0 {
		return nil, configError("compile", "$", "INVALID_MAX_PLAYERS", "maxPlayers must be positive")
	}
	root, err := object(raw, "$")
	if err != nil {
		return nil, err
	}
	if err := fields(root, "$", "schemaVersion", "tick", "object", "match"); err != nil {
		return nil, err
	}
	version, err := stringField(root, "schemaVersion", "$.schemaVersion")
	if err != nil {
		return nil, err
	}
	if version != SchemaVersion {
		return nil, configError("json", "$.schemaVersion", "UNKNOWN_SCHEMA_VERSION", "unsupported schemaVersion %q", version)
	}

	p := &Plan{}
	seen := make(map[string]struct{})
	sections := []struct {
		name   string
		scope  fact.Scope
		target *[]operation
	}{
		{"tick", fact.ScopeTick, &p.tick},
		{"object", fact.ScopeObject, &p.object},
		{"match", fact.ScopeMatch, &p.match},
	}
	sectionCount := 0
	for _, section := range sections {
		sectionRaw, exists := root[section.name]
		if !exists {
			continue
		}
		sectionCount++
		path := "$." + section.name
		var entries []json.RawMessage
		if len(bytes.TrimSpace(sectionRaw)) == 0 || bytes.TrimSpace(sectionRaw)[0] != '[' || json.Unmarshal(sectionRaw, &entries) != nil {
			return nil, configError("json", path, "TYPE_MISMATCH", "non-empty array is required")
		}
		if len(entries) == 0 {
			return nil, configError("json", path, "INVALID_VALUE", "array must not be empty")
		}
		for i, entry := range entries {
			itemPath := fmt.Sprintf("%s[%d]", path, i)
			op, err := compileOperation(entry, itemPath, section.scope, c, maxPlayers)
			if err != nil {
				return nil, err
			}
			if _, exists := seen[op.output.Name]; exists {
				return nil, configError("compile", itemPath+".output", "DUPLICATE_OUTPUT", "output %q is duplicated", op.output.Name)
			}
			seen[op.output.Name] = struct{}{}
			*section.target = append(*section.target, op)
			p.specs = append(p.specs, op.output)
		}
	}
	if sectionCount == 0 {
		return nil, configError("json", "$", "MISSING_SECTION", "at least one fact scope is required")
	}
	constants := make(map[string]int64, len(p.tick))
	for _, op := range p.tick {
		constants[op.output.Name] = op.constant
	}
	for _, op := range p.object {
		if op.kind == opExpire {
			if value, found := constants[op.after.name]; found && value < 0 {
				return nil, configError("compile", op.path+".params.after", "INVALID_THRESHOLD", "expiry threshold must be nonnegative")
			}
		}
	}
	return p, nil
}

func compileOperation(raw []byte, path string, scope fact.Scope, c contract.Contract, maxPlayers int) (operation, error) {
	item, err := object(raw, path)
	if err != nil {
		return operation{}, err
	}
	if err := fields(item, path, "output", "op", "params"); err != nil {
		return operation{}, err
	}
	name, err := stringField(item, "output", path+".output")
	if err != nil {
		return operation{}, err
	}
	if name == "" {
		return operation{}, configError("json", path+".output", "INVALID_VALUE", "output must not be empty")
	}
	opName, err := stringField(item, "op", path+".op")
	if err != nil {
		return operation{}, err
	}
	paramsRaw, err := required(item, "params", path+".params")
	if err != nil {
		return operation{}, err
	}
	params, err := object(paramsRaw, path+".params")
	if err != nil {
		return operation{}, err
	}
	var output fact.Spec
	found := false
	for _, spec := range c.Facts {
		if spec.Name == name {
			output, found = spec, true
			break
		}
	}
	if !found {
		return operation{}, configError("compile", path+".output", "UNKNOWN_OUTPUT", "output %q is not a declared Fact", name)
	}
	if output.Scope != scope {
		return operation{}, configError("compile", path+".output", "OUTPUT_SCOPE_MISMATCH", "output %q belongs to %s scope", name, output.Scope)
	}
	op := operation{output: output, path: path}
	var outputType fact.Type
	switch {
	case scope == fact.ScopeTick && opName == "int64_constant":
		op.kind, outputType = opConstant, fact.TypeInt64
		if err := fields(params, path+".params", "value"); err != nil {
			return operation{}, err
		}
		value, err := required(params, "value", path+".params.value")
		if err != nil {
			return operation{}, err
		}
		if err := json.Unmarshal(value, &op.constant); err != nil {
			return operation{}, configError("json", path+".params.value", "TYPE_MISMATCH", "value must be an int64 integer")
		}
	case scope == fact.ScopeObject && opName == "elapsed_since_created_at":
		op.kind, outputType = opElapsed, fact.TypeInt64
		if err := fields(params, path+".params"); err != nil {
			return operation{}, err
		}
	case scope == fact.ScopeObject && opName == "uint64s_expire_after_wait":
		op.kind, outputType = opExpire, fact.TypeUint64s
		if err := fields(params, path+".params", "input", "after"); err != nil {
			return operation{}, err
		}
		op.input, err = compileRef(params, "input", path+".params.input", c, fact.TypeUint64s, "ticket_attribute")
		if err != nil {
			return operation{}, err
		}
		op.after, err = compileRef(params, "after", path+".params.after", c, fact.TypeInt64, "tick_fact")
		if err != nil {
			return operation{}, err
		}
		if output.MaxValues < op.input.maxValues {
			return operation{}, configError("compile", path+".params.input", "OUTPUT_CAPACITY", "output capacity %d is less than input capacity %d", output.MaxValues, op.input.maxValues)
		}
	case scope == fact.ScopeMatch && opName == "count_tickets":
		op.kind, outputType = opCount, fact.TypeInt64
		if err := fields(params, path+".params"); err != nil {
			return operation{}, err
		}
	case scope == fact.ScopeMatch && (opName == "int64_max" || opName == "int64_add" || opName == "uint64s_union"):
		outputType = fact.TypeInt64
		switch opName {
		case "int64_max":
			op.kind = opMax
		case "int64_add":
			op.kind = opAdd
		case "uint64s_union":
			op.kind, outputType = opUnion, fact.TypeUint64s
		}
		if err := fields(params, path+".params", "input"); err != nil {
			return operation{}, err
		}
		op.input, err = compileRef(params, "input", path+".params.input", c, outputType, "ticket_attribute", "object_fact")
		if err != nil {
			return operation{}, err
		}
		if op.kind == opUnion && op.input.maxValues > output.MaxValues/maxPlayers {
			return operation{}, configError("compile", path+".params.input", "OUTPUT_CAPACITY", "output capacity %d is smaller than maxPlayers %d times input capacity %d", output.MaxValues, maxPlayers, op.input.maxValues)
		}
	default:
		return operation{}, configError("compile", path+".op", "UNKNOWN_OPERATOR", "operator %q is not supported in %s scope", opName, scope)
	}
	if output.Type != outputType {
		return operation{}, configError("compile", path+".output", "OUTPUT_TYPE_MISMATCH", "output %q has incompatible type", name)
	}
	return op, nil
}

func compileRef(params map[string]json.RawMessage, key, path string, c contract.Contract, expected fact.Type, allowed ...string) (valueRef, error) {
	raw, err := required(params, key, path)
	if err != nil {
		return valueRef{}, err
	}
	obj, err := object(raw, path)
	if err != nil {
		return valueRef{}, err
	}
	if err := fields(obj, path, "source", "name"); err != nil {
		return valueRef{}, err
	}
	source, err := stringField(obj, "source", path+".source")
	if err != nil {
		return valueRef{}, err
	}
	name, err := stringField(obj, "name", path+".name")
	if err != nil {
		return valueRef{}, err
	}
	if name == "" {
		return valueRef{}, configError("json", path+".name", "INVALID_VALUE", "name must not be empty")
	}
	validSource := false
	for _, candidate := range allowed {
		if source == candidate {
			validSource = true
			break
		}
	}
	if !validSource {
		return valueRef{}, configError("compile", path+".source", "INVALID_SOURCE", "source %q is not allowed here", source)
	}
	ref := valueRef{source: source, name: name}
	if source == "ticket_attribute" {
		for _, spec := range c.EffectiveAttributeSpecs() {
			if spec.Name == name {
				if spec.Type != expected {
					return valueRef{}, configError("compile", path+".name", "INPUT_TYPE_MISMATCH", "attribute %q has incompatible type", name)
				}
				ref.maxValues = spec.MaxValues
				return ref, nil
			}
		}
	} else {
		wantedScope := fact.ScopeObject
		if source == "tick_fact" {
			wantedScope = fact.ScopeTick
		}
		for _, spec := range c.Facts {
			if spec.Name == name {
				if spec.Scope != wantedScope {
					return valueRef{}, configError("compile", path+".name", "INPUT_SCOPE_MISMATCH", "Fact %q has incompatible scope", name)
				}
				if spec.Type != expected {
					return valueRef{}, configError("compile", path+".name", "INPUT_TYPE_MISMATCH", "Fact %q has incompatible type", name)
				}
				ref.maxValues = spec.MaxValues
				return ref, nil
			}
		}
	}
	return valueRef{}, configError("compile", path+".name", "UNKNOWN_INPUT", "input %q is not declared", name)
}

func object(raw []byte, path string) (map[string]json.RawMessage, error) {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || trimmed[0] != '{' {
		return nil, configError("json", path, "TYPE_MISMATCH", "object is required")
	}
	var result map[string]json.RawMessage
	if err := json.Unmarshal(trimmed, &result); err != nil || result == nil {
		return nil, configError("json", path, "TYPE_MISMATCH", "object is required")
	}
	return result, nil
}

func fields(obj map[string]json.RawMessage, path string, allowed ...string) error {
	valid := make(map[string]bool, len(allowed))
	for _, name := range allowed {
		valid[name] = true
	}
	var unknown []string
	for name := range obj {
		if !valid[name] {
			unknown = append(unknown, name)
		}
	}
	if len(unknown) > 0 {
		sort.Strings(unknown)
		return configError("json", path+"."+unknown[0], "UNKNOWN_FIELD", "unknown field %q", unknown[0])
	}
	return nil
}

func required(obj map[string]json.RawMessage, key, path string) (json.RawMessage, error) {
	raw, ok := obj[key]
	if !ok {
		return nil, configError("json", path, "MISSING_FIELD", "%s is required", key)
	}
	return raw, nil
}

func stringField(obj map[string]json.RawMessage, key, path string) (string, error) {
	raw, err := required(obj, key, path)
	if err != nil {
		return "", err
	}
	var value string
	if err := json.Unmarshal(raw, &value); err != nil {
		return "", configError("json", path, "TYPE_MISMATCH", "string is required")
	}
	return value, nil
}
