package policy

// MockPolicy is a Policy whose result is fixed, for engine and harness tests.
type MockPolicy struct {
	PolicyName string
	Window     int
	Advice     Advice
	Fires      bool
	Calls      []State // every state Evaluate received
}

func (m *MockPolicy) Name() string  { return m.PolicyName }
func (m *MockPolicy) Lookback() int { return m.Window }
func (m *MockPolicy) Evaluate(s State) (Advice, bool) {
	m.Calls = append(m.Calls, s)
	return m.Advice, m.Fires
}
