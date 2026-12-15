package policy

import (
	"slices"
	"strings"
)

// Engine evaluates registered policies in registration order.
type Engine struct {
	policies []Policy
}

// NewEngine returns an engine over policies. Order is preserved and is the
// order advice appears in the observation.
func NewEngine(policies ...Policy) *Engine {
	return &Engine{policies: slices.Clone(policies)}
}

// Policies returns the registered policies in evaluation order.
func (e *Engine) Policies() []Policy { return slices.Clone(e.policies) }

// Lookback is the largest stop history any registered policy needs.
func (e *Engine) Lookback() int {
	n := 0
	for _, p := range e.policies {
		n = max(n, p.Lookback())
	}
	return n
}

// Evaluate returns the advice of every policy that fired, in registration order.
func (e *Engine) Evaluate(s State) []Advice {
	var out []Advice
	for _, p := range e.policies {
		if a, ok := p.Evaluate(s); ok {
			if a.Policy == "" {
				a.Policy = p.Name()
			}
			out = append(out, a)
		}
	}
	return out
}

// Apply appends each piece of advice to text, separated by single spaces.
func Apply(text string, advice []Advice) string {
	if len(advice) == 0 {
		return text
	}
	var b strings.Builder
	b.WriteString(text)
	for _, a := range advice {
		b.WriteString(" ")
		b.WriteString(a.Text)
	}
	return b.String()
}
