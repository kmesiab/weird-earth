package policy

import (
	"reflect"
	"testing"
)

func TestEngine_Evaluate(t *testing.T) {
	tests := []struct {
		name     string
		policies []*MockPolicy
		want     []Advice
	}{
		{"no policies", nil, nil},
		{"none fire", []*MockPolicy{{PolicyName: "a"}, {PolicyName: "b"}}, nil},
		{"registration order", []*MockPolicy{
			{PolicyName: "a", Fires: true, Advice: Advice{Text: "first"}},
			{PolicyName: "b"},
			{PolicyName: "c", Fires: true, Advice: Advice{Policy: "custom", Text: "third"}},
		}, []Advice{{Policy: "a", Text: "first"}, {Policy: "custom", Text: "third"}}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ps := make([]Policy, len(tt.policies))
			for i, p := range tt.policies {
				ps[i] = p
			}
			state := State{Recent: visits("a"), RoadsKnown: true}
			got := NewEngine(ps...).Evaluate(state)
			if !reflect.DeepEqual(got, tt.want) {
				t.Fatalf("advice = %+v, want %+v", got, tt.want)
			}
			for _, p := range tt.policies {
				if len(p.Calls) != 1 || !reflect.DeepEqual(p.Calls[0], state) {
					t.Fatalf("%s saw %+v", p.PolicyName, p.Calls)
				}
			}
		})
	}
}

func TestEngine_Lookback(t *testing.T) {
	tests := []struct {
		name    string
		windows []int
		want    int
	}{
		{"empty", nil, 0},
		{"max wins", []int{3, 9, 6}, 9},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var ps []Policy
			for _, w := range tt.windows {
				ps = append(ps, &MockPolicy{Window: w})
			}
			if got := NewEngine(ps...).Lookback(); got != tt.want {
				t.Fatalf("Lookback = %d, want %d", got, tt.want)
			}
		})
	}
}

func TestApply(t *testing.T) {
	tests := []struct {
		name   string
		advice []Advice
		want   string
	}{
		{"none", nil, "Roads: dead end."},
		{"two", []Advice{{Text: "A."}, {Text: "B."}}, "Roads: dead end. A. B."},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := Apply("Roads: dead end.", tt.advice); got != tt.want {
				t.Fatalf("got %q", got)
			}
		})
	}
}
