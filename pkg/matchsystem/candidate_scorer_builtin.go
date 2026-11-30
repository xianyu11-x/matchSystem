package matchsystem

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"math"

	"github.com/xianyu11-x/matchSystem/pkg/matchsystem/contract"
	"github.com/xianyu11-x/matchSystem/pkg/matchsystem/jsonstrict"
)

// CandidateScorerType identifies a built-in candidate scoring function.
//
// The values are part of the rule configuration format. They are deliberately
// kept separate from CandidateScorer, which is the runtime callback used by
// the matching pipeline.
type CandidateScorerType string

const (
	CandidateScorerConstant      CandidateScorerType = "constant"
	CandidateScorerCreatedAt     CandidateScorerType = "created_at"
	CandidateScorerInt64Field    CandidateScorerType = "int64_field"
	CandidateScorerInt64Distance CandidateScorerType = "int64_distance"
)

// CandidateScorerConfig is the JSON-facing description of one built-in
// scorer. Params must contain one JSON object whose shape is determined by
// Type.
type CandidateScorerConfig struct {
	Type   CandidateScorerType `json:"type"`
	Params json.RawMessage     `json:"params"`
}

type candidateScorerConstantParams struct {
	Value *float64 `json:"value"`
}

type candidateScorerCreatedAtParams struct {
	Direction string   `json:"direction"`
	Weight    *float64 `json:"weight"`
}

type candidateScorerInt64FieldParams struct {
	Field        string   `json:"field"`
	Direction    string   `json:"direction"`
	Weight       *float64 `json:"weight"`
	MissingScore *float64 `json:"missingScore"`
}

type candidateScorerDistanceParams struct {
	Fields []json.RawMessage `json:"fields"`
}

type candidateScorerDistanceField struct {
	Field  string  `json:"field"`
	Weight float64 `json:"weight"`
}

const (
	candidateScorerDirectionAscending  = "ascending"
	candidateScorerDirectionDescending = "descending"
	candidateScorerMaxWeight           = math.MaxFloat64 / float64(9223372036854775807)
)

// NewCandidateScorer 根据配置编译内置计分器；返回的回调仅捕获自身持有的不可变配置，
// 供一个 LogicalNode 独占使用。
func NewCandidateScorer(config CandidateScorerConfig, schema contract.Contract) (CandidateScorer, error) {
	switch config.Type {
	case CandidateScorerConstant:
		params, err := decodeCandidateScorerParams[candidateScorerConstantParams](config.Params)
		if err != nil {
			return nil, fmt.Errorf("decode %q scorer params: %w", config.Type, err)
		}
		value := params.Value
		if value == nil {
			return nil, fmt.Errorf("%q scorer params.value is required", config.Type)
		}
		if !finiteCandidateScore(*value) {
			return nil, fmt.Errorf("%q scorer params.value must be finite", config.Type)
		}
		return func(CandidateScoreContext) (float64, error) {
			return *value, nil
		}, nil

	case CandidateScorerCreatedAt:
		params, err := decodeCandidateScorerParams[candidateScorerCreatedAtParams](config.Params)
		if err != nil {
			return nil, fmt.Errorf("decode %q scorer params: %w", config.Type, err)
		}
		value := params
		if err := validateCandidateScorerDirection(config.Type, value.Direction); err != nil {
			return nil, err
		}
		weight, err := candidateScorerWeight(config.Type, value.Weight)
		if err != nil {
			return nil, err
		}
		factor := candidateScorerDirectionFactor(value.Direction)
		return func(ctx CandidateScoreContext) (float64, error) {
			if ctx.Candidate == nil {
				return 0, fmt.Errorf("%q scorer received a nil candidate", config.Type)
			}
			return float64(ctx.Candidate.CreatedAt) * factor * weight, nil
		}, nil

	case CandidateScorerInt64Field:
		params, err := decodeCandidateScorerParams[candidateScorerInt64FieldParams](config.Params)
		if err != nil {
			return nil, fmt.Errorf("decode %q scorer params: %w", config.Type, err)
		}
		value := params
		if value.Field == "" {
			return nil, fmt.Errorf("%q scorer params.field is required", config.Type)
		}
		if err := validateCandidateScorerDirection(config.Type, value.Direction); err != nil {
			return nil, err
		}
		weight, err := candidateScorerWeight(config.Type, value.Weight)
		if err != nil {
			return nil, err
		}
		missingScore := -math.MaxFloat64
		if value.MissingScore != nil {
			if !finiteCandidateScore(*value.MissingScore) {
				return nil, fmt.Errorf("%q scorer params.missingScore must be finite", config.Type)
			}
			missingScore = *value.MissingScore
		}
		attribute, found := candidateScorerAttribute(schema, value.Field)
		if !found {
			return nil, fmt.Errorf("%q scorer field %q is not a declared attribute", config.Type, value.Field)
		}
		if attribute.Type != contract.FactTypeInt64 {
			return nil, fmt.Errorf("%q scorer field %q must be an int64 attribute", config.Type, value.Field)
		}
		factor := candidateScorerDirectionFactor(value.Direction)
		return func(ctx CandidateScoreContext) (float64, error) {
			if ctx.Candidate == nil {
				return 0, fmt.Errorf("%q scorer received a nil candidate", config.Type)
			}
			raw, found := ctx.Candidate.Int64Attribute(value.Field)
			if !found {
				// missingScore is already in final score space. Keeping it out of
				// the direction/weight transform guarantees that the default
				// value is always worse than a present field.
				return missingScore, nil
			}
			return float64(raw) * factor * weight, nil
		}, nil

	case CandidateScorerInt64Distance:
		fields, err := decodeCandidateDistanceFields(config.Params)
		if err != nil {
			return nil, err
		}
		for i, field := range fields {
			path := fmt.Sprintf("$.params.fields[%d].field", i)
			if err := requireInt64RuleAttribute(schema, field.Field, path, "scoring"); err != nil {
				return nil, err
			}
		}
		return func(ctx CandidateScoreContext) (float64, error) {
			if ctx.Seed == nil {
				return 0, fmt.Errorf("%q scorer received a nil seed", config.Type)
			}
			if ctx.Candidate == nil {
				return 0, fmt.Errorf("%q scorer received a nil candidate", config.Type)
			}
			distance := 0.0
			for _, field := range fields {
				seed, seedFound := ctx.Seed.Int64Attribute(field.Field)
				candidate, candidateFound := ctx.Candidate.Int64Attribute(field.Field)
				if !seedFound || !candidateFound {
					return -math.MaxFloat64, nil
				}
				// 先按无符号整数求精确差值，避免有符号溢出及过早转换造成精度丢失。
				var difference uint64
				if seed >= candidate {
					difference = uint64(seed) - uint64(candidate)
				} else {
					difference = uint64(candidate) - uint64(seed)
				}
				// 显式舍入乘积，使运行时计算与配置校验的上界一致。
				weighted := float64(float64(difference) * field.Weight)
				distance += weighted
			}
			return -distance, nil
		}, nil

	default:
		return nil, fmt.Errorf("unsupported candidate scorer type %q", config.Type)
	}
}

func decodeCandidateDistanceFields(raw json.RawMessage) ([]candidateScorerDistanceField, error) {
	const paramsPath = "$.params"
	const path = paramsPath + ".fields"
	value, decodeErr := decodeCandidateScorerParams[candidateScorerDistanceParams](raw)
	if decodeErr != nil {
		// 通用解码器先检查根类型，再运行结构校验；这里保留原有结构错误优先级。
		if err := jsonstrict.ValidateWithOptions(raw, jsonstrict.Options{}); err != nil {
			return nil, fmt.Errorf("decode %q scorer params: %w", CandidateScorerInt64Distance, err)
		}
	}
	params, err := decodeRuleJSONObject(raw, paramsPath)
	if err != nil {
		return nil, err
	}
	if err := checkRuleJSONFields(params, paramsPath, "fields"); err != nil {
		return nil, err
	}
	if _, err := requiredRuleField(params, "fields", path); err != nil {
		return nil, err
	}
	if decodeErr != nil {
		return nil, ruleJSONError(path, "TYPE_MISMATCH", "array is required")
	}
	if len(value.Fields) == 0 {
		return nil, ruleJSONError(path, "INVALID_VALUE", "at least one field is required")
	}
	fields := make([]candidateScorerDistanceField, 0, len(value.Fields))
	seen := make(map[string]struct{}, len(value.Fields))
	worstDistance := 0.0
	for i, rawField := range value.Fields {
		itemPath := fmt.Sprintf("%s[%d]", path, i)
		item, err := decodeRuleJSONObject(rawField, itemPath)
		if err != nil {
			return nil, err
		}
		if err := checkRuleJSONFields(item, itemPath, "field", "weight"); err != nil {
			return nil, err
		}
		if _, err := requiredRuleField(item, "field", itemPath+".field"); err != nil {
			return nil, err
		}
		field, err := decodeCandidateScorerParams[candidateScorerDistanceField](rawField)
		if err != nil {
			return nil, candidateDistanceFieldDecodeError(item, itemPath, seen, err)
		}
		if err := validateCandidateDistanceFieldName(field.Field, itemPath, seen); err != nil {
			return nil, err
		}
		if _, err := requiredRuleField(item, "weight", itemPath+".weight"); err != nil {
			return nil, err
		}
		if !finiteCandidateScore(field.Weight) || field.Weight <= 0 {
			return nil, ruleJSONError(itemPath+".weight", "INVALID_VALUE", "weight must be finite and greater than zero")
		}
		// float64 转换将最大 uint64 差值向上取整，提供保守且与运行时一致的上界。
		weighted := float64(float64(^uint64(0)) * field.Weight)
		worstDistance += weighted
		if !finiteCandidateScore(worstDistance) || worstDistance >= math.MaxFloat64 {
			return nil, ruleJSONError(itemPath+".weight", "INVALID_VALUE", "weighted worst-case distance must be less than the maximum finite score")
		}
		fields = append(fields, *field)
	}
	return fields, nil
}

func validateCandidateDistanceFieldName(name, itemPath string, seen map[string]struct{}) error {
	if name == "" {
		return ruleJSONError(itemPath+".field", "INVALID_VALUE", "field must not be empty")
	}
	if _, duplicate := seen[name]; duplicate {
		return ruleJSONError(itemPath+".field", "INVALID_VALUE", "field must be unique")
	}
	seen[name] = struct{}{}
	return nil
}

// 仅在通用解码失败时定位类型错误，避免成功路径重复解码每个标量。
func candidateDistanceFieldDecodeError(item map[string]json.RawMessage, itemPath string, seen map[string]struct{}, decodeErr error) error {
	name, err := requiredRuleString(item, "field", itemPath+".field")
	if err != nil {
		return err
	}
	if err := validateCandidateDistanceFieldName(name, itemPath, seen); err != nil {
		return err
	}
	rawWeight, err := requiredRuleField(item, "weight", itemPath+".weight")
	if err != nil {
		return err
	}
	if _, err := decodeRuleFloat(rawWeight, itemPath+".weight"); err != nil {
		return err
	}
	return fmt.Errorf("decode %q scorer field: %w", CandidateScorerInt64Distance, decodeErr)
}

func decodeCandidateScorerParams[T any](raw json.RawMessage) (*T, error) {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 {
		return nil, fmt.Errorf("params is required")
	}
	if trimmed[0] != '{' {
		return nil, fmt.Errorf("params must be one JSON object")
	}
	// Keep the scorer parameter boundary consistent with the other JSON
	// compilers: reject duplicate keys, null values, malformed input, and
	// trailing JSON before decoding the type-specific object.
	if err := jsonstrict.ValidateWithOptions(trimmed, jsonstrict.Options{}); err != nil {
		return nil, err
	}
	var target T
	decoder := json.NewDecoder(bytes.NewReader(trimmed))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&target); err != nil {
		return nil, err
	}
	var trailing json.RawMessage
	if err := decoder.Decode(&trailing); err != io.EOF {
		if err == nil {
			return nil, fmt.Errorf("params must contain one JSON object")
		}
		return nil, err
	}
	return &target, nil
}

func validateCandidateScorerDirection(kind CandidateScorerType, direction string) error {
	if direction != candidateScorerDirectionAscending && direction != candidateScorerDirectionDescending {
		return fmt.Errorf("%q scorer params.direction must be %q or %q", kind, candidateScorerDirectionAscending, candidateScorerDirectionDescending)
	}
	return nil
}

func candidateScorerDirectionFactor(direction string) float64 {
	if direction == candidateScorerDirectionAscending {
		return -1
	}
	return 1
}

func candidateScorerWeight(kind CandidateScorerType, value *float64) (float64, error) {
	weight := 1.0
	if value != nil {
		weight = *value
	}
	if !finiteCandidateScore(weight) || weight <= 0 || weight > candidateScorerMaxWeight {
		return 0, fmt.Errorf("%q scorer params.weight must be finite, greater than zero, and at most %g", kind, candidateScorerMaxWeight)
	}
	return weight, nil
}

func finiteCandidateScore(value float64) bool {
	return !math.IsNaN(value) && !math.IsInf(value, 0)
}

func candidateScorerAttribute(schema contract.Contract, name string) (contract.AttributeSpec, bool) {
	for _, attribute := range schema.EffectiveAttributeSpecs() {
		if attribute.Name == name {
			return attribute, true
		}
	}
	return contract.AttributeSpec{}, false
}
