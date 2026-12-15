package loop

import (
	"testing"

	"github.com/kmesiab/weird-earth/internal/policy"
)

func TestRoadsForAppliesPolicyEngine(t *testing.T) {
	h, _ := newHarness(t)
	if _, ok := h.Policies.(*policy.Engine); !ok {
		t.Fatalf("Init should install *policy.Engine, got %T", h.Policies)
	}
	mock := &policy.MockPolicy{PolicyName: "mock", Window: 2, Fires: true, Advice: policy.Advice{Text: "MOCK."}}
	h.Policies = policy.NewEngine(mock)
	got := h.RoadsFor(nil, false, 0)
	if want := "Roads: (link data unavailable; go_forward probes ahead). MOCK."; got != want {
		t.Fatalf("got %q, want %q", got, want)
	}
	if len(mock.Calls) != 1 || mock.Calls[0].RoadsKnown {
		t.Fatalf("policy saw %+v", mock.Calls)
	}
}
