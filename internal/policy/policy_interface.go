package policy

// Policy is one behavior rule evaluated against the agent's travel state.
// Implementations advise; they never pick or block a tool call. The model
// still chooses the next action.
type Policy interface {
	// Name identifies the policy in Advice and logs.
	Name() string
	// Lookback is how many recent stops State.Recent must carry for this
	// policy to evaluate. Zero means it reads no stop history.
	Lookback() int
	// Evaluate returns advice and true when the policy fires on s.
	Evaluate(s State) (Advice, bool)
}
