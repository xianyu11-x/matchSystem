package fact

import "testing"

func TestSameSpecs(t *testing.T) {
	rank := Spec{Name: "rank", Type: TypeInt64, Scope: ScopeObject, Description: "rank"}
	tags := Spec{Name: "tags", Type: TypeStrings, MaxValues: 3, Scope: ScopeTick, Description: "tags"}
	other := Spec{Name: "other", Type: TypeUint64s, MaxValues: 2, Scope: ScopeMatch}

	changedType := rank
	changedType.Type = TypeStrings
	changedMaxValues := rank
	changedMaxValues.MaxValues = 1
	changedScope := rank
	changedScope.Scope = ScopeMatch
	changedDescription := rank
	changedDescription.Description = "changed"

	tests := []struct {
		name        string
		left, right []Spec
		want        bool
	}{
		{name: "both nil", want: true},
		{name: "nil and empty", left: nil, right: []Spec{}, want: true},
		{name: "one empty", left: []Spec{rank}, want: false},
		{name: "same order", left: []Spec{rank, tags}, right: []Spec{rank, tags}, want: true},
		{name: "different order", left: []Spec{rank, tags}, right: []Spec{tags, rank}, want: true},
		{name: "missing name", left: []Spec{rank, tags}, right: []Spec{rank, other}, want: false},
		{name: "different type", left: []Spec{rank}, right: []Spec{changedType}, want: false},
		{name: "different max values", left: []Spec{rank}, right: []Spec{changedMaxValues}, want: false},
		{name: "different scope", left: []Spec{rank}, right: []Spec{changedScope}, want: false},
		{name: "different description", left: []Spec{rank}, right: []Spec{changedDescription}, want: false},
		{name: "left duplicate", left: []Spec{rank, rank}, right: []Spec{rank, tags}, want: false},
		{name: "right duplicate", left: []Spec{rank, tags}, right: []Spec{rank, rank}, want: false},
		{name: "both duplicate", left: []Spec{rank, rank}, right: []Spec{rank, rank}, want: false},
		{name: "duplicates with different values", left: []Spec{rank, changedDescription}, right: []Spec{changedDescription, changedDescription}, want: false},
		{name: "unique invalid declarations", left: []Spec{{}, {Name: "invalid"}}, right: []Spec{{Name: "invalid"}, {}}, want: true},
		{name: "duplicate empty name", left: []Spec{{}, {}}, right: []Spec{{}, {}}, want: false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := SameSpecs(tt.left, tt.right); got != tt.want {
				t.Errorf("SameSpecs(left, right) = %t, want %t", got, tt.want)
			}
			if got := SameSpecs(tt.right, tt.left); got != tt.want {
				t.Errorf("SameSpecs(right, left) = %t, want %t", got, tt.want)
			}
		})
	}
}
