package matchsystem

import (
	"context"
	"encoding/base64"
	"fmt"

	"github.com/xianyu11-x/matchSystem/pkg/common"
	"github.com/xianyu11-x/matchSystem/pkg/matchsystem/fact"
	"github.com/xianyu11-x/matchSystem/pkg/matchsystem/factderivation"
)

// rejectDerivedDescriptorClaims 不允许外部能力声明占用原生计划的输出名称。
// 额外声明仍可用于其他规则，但不能与当前计划的输出重名。
func rejectDerivedDescriptorClaims(provider string, scope fact.Scope, derived []fact.Spec, descriptor *ProviderDescriptor) error {
	if descriptor == nil || len(derived) == 0 {
		return nil
	}
	byName := make(map[string]fact.Spec, len(derived))
	for _, spec := range derived {
		byName[spec.Name] = spec
	}
	for _, actual := range descriptor.Facts {
		if expected, exists := byName[actual.Name]; exists {
			return newProviderHandshakeError(provider, scope, ProviderHandshakeDuplicateFact, actual.Name, descriptor,
				factSpecPointer(expected), factSpecPointer(actual), "Fact %q is already owned by fact derivation", actual.Name)
		}
	}
	return nil
}

// derivationDescriptor 标识实际参与运行的实现；规则参数只存在于规则指纹中。
func derivationDescriptor(scope fact.Scope, derived, external []fact.Spec, descriptor *ProviderDescriptor) *ProviderDescriptor {
	result := &ProviderDescriptor{
		ID:      "matchsystem.fact-derivation." + string(scope),
		Version: "v1",
	}
	if len(external) != 0 {
		result.ID += ".mixed." + base64.RawURLEncoding.EncodeToString([]byte(descriptor.ID))
		result.Version += "+" + base64.RawURLEncoding.EncodeToString([]byte(descriptor.Version))
		result.Facts = append(result.Facts, descriptor.Facts...)
	}
	result.Facts = append(result.Facts, derived...)
	return result
}

func composeTickFactProvider(plan *factderivation.Plan, externalSpecs []fact.Spec, external FactProvider) (FactProvider, error) {
	if len(externalSpecs) == 0 {
		return func(context.Context, TickFactInput) (Facts, error) { return plan.Tick(), nil }, nil
	}
	validator, err := fact.NewValidator(externalSpecs)
	if err != nil {
		return nil, err
	}
	return func(ctx context.Context, input TickFactInput) (Facts, error) {
		values, err := external(ctx, input)
		if err != nil {
			return Facts{}, err
		}
		if err := ctx.Err(); err != nil {
			return Facts{}, err
		}
		if _, err := validator.ValidateLayer("facts.tick", values, fact.ScopeTick); err != nil {
			return Facts{}, err
		}
		return mergeFactValues("facts.tick", values, plan.Tick())
	}, nil
}

func composeObjectFactProvider(plan *factderivation.Plan, derived, externalSpecs []fact.Spec, external ObjectFactProvider) (ObjectFactProvider, error) {
	if len(externalSpecs) == 0 {
		return func(object *common.Ticket, now int64, tick Facts, out ObjectFactWriter) error {
			return plan.Object(object, now, tick, &out)
		}, nil
	}
	validator, err := fact.NewValidator(externalSpecs)
	if err != nil {
		return nil, err
	}
	denied := make(map[string]struct{}, len(derived))
	for _, spec := range derived {
		denied[spec.Name] = struct{}{}
	}
	return func(object *common.Ticket, now int64, tick Facts, out ObjectFactWriter) error {
		externalWriter := out.DenyWritesTo(denied)
		if err := external(object, now, tick, externalWriter); err != nil {
			return err
		}
		// 检查借用的 Values，避免直接修改 Map 绕过写入器的名称限制。
		if _, err := validator.ValidateLayer("facts.object", out.Values(), fact.ScopeObject); err != nil {
			return err
		}
		return plan.Object(object, now, tick, &out)
	}, nil
}

type composedMatchFactProvider struct {
	plan      *factderivation.Plan
	external  MatchFactProvider
	validator *fact.Validator
}

func composeMatchFactProvider(plan *factderivation.Plan, externalSpecs []fact.Spec, external MatchFactProvider) (MatchFactProvider, error) {
	composed := &composedMatchFactProvider{plan: plan}
	if len(externalSpecs) != 0 {
		validator, err := fact.NewValidator(externalSpecs)
		if err != nil {
			return nil, err
		}
		composed.external = external
		composed.validator = validator
	}
	return composed, nil
}

func (p *composedMatchFactProvider) Initialize(ctx context.Context, input InitializeInput) (Facts, error) {
	derived, err := p.plan.Initialize(input)
	if err != nil || p.external == nil {
		return derived, err
	}
	// 原生计算已完成；入口提供的快照由当前调用独占。
	external, err := p.external.Initialize(ctx, input)
	if err != nil {
		return Facts{}, err
	}
	if err := ctx.Err(); err != nil {
		return Facts{}, err
	}
	if err := p.validator.ValidateCompleteMatch("facts.match", external); err != nil {
		return Facts{}, err
	}
	return mergeFactValues("facts.match", external, derived)
}

func (p *composedMatchFactProvider) OnJoin(ctx context.Context, input JoinInput) (Facts, error) {
	derived, err := p.plan.OnJoin(input)
	if err != nil || p.external == nil {
		return derived, err
	}
	external, err := p.external.OnJoin(ctx, input)
	if err != nil {
		return Facts{}, err
	}
	if err := ctx.Err(); err != nil {
		return Facts{}, err
	}
	if err := p.validator.ValidateCompleteMatch("facts.match", external); err != nil {
		return Facts{}, err
	}
	return mergeFactValues("facts.match", external, derived)
}

// mergeFactValues 复用本次原生计算拥有的 Map，按名称合并外部输出。
// 集合暂时借用外部输出；调用者在发布结果前会完成深拷贝。
func mergeFactValues(path string, external, derived fact.Values) (fact.Values, error) {
	result := derived
	contains := func(name string) bool {
		_, strings := result.StringLists[name]
		_, uint64s := result.Uint64Lists[name]
		_, int64s := result.Int64Values[name]
		return strings || uint64s || int64s
	}
	duplicate := func(name string) error {
		return &fact.Error{Path: path + "." + name, Code: "DUPLICATE_FACT_WRITE", Err: fmt.Errorf("Fact %q was written more than once", name)}
	}
	for name, values := range external.StringLists {
		if contains(name) {
			return fact.Values{}, duplicate(name)
		}
		if result.StringLists == nil {
			result.StringLists = make(map[string][]string, len(external.StringLists))
		}
		result.StringLists[name] = values
	}
	for name, values := range external.Uint64Lists {
		if contains(name) {
			return fact.Values{}, duplicate(name)
		}
		if result.Uint64Lists == nil {
			result.Uint64Lists = make(map[string][]uint64, len(external.Uint64Lists))
		}
		result.Uint64Lists[name] = values
	}
	for name, value := range external.Int64Values {
		if contains(name) {
			return fact.Values{}, duplicate(name)
		}
		if result.Int64Values == nil {
			result.Int64Values = make(map[string]int64, len(external.Int64Values))
		}
		result.Int64Values[name] = value
	}
	return result, nil
}
