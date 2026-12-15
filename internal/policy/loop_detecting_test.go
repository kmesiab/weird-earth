package policy

import (
	"testing"

	"github.com/kmesiab/weird-earth/internal/explore"
)

func visits(panos ...string) []Visit {
	out := make([]Visit, len(panos))
	for i, p := range panos {
		out[i] = Visit{Turn: i + 1, PanoID: p}
	}
	return out
}

func TestNewLoopDetectingPolicy_Defaults(t *testing.T) {
	tests := []struct {
		name string
		in   LoopDetectingPolicyConfig
		want LoopDetectingPolicyConfig
	}{
		{"zero", LoopDetectingPolicyConfig{}, LoopDetectingPolicyConfig{WindowStops: 6, MaxPanos: 3}},
		{"window only", LoopDetectingPolicyConfig{WindowStops: 4}, LoopDetectingPolicyConfig{WindowStops: 4, MaxPanos: 3}},
		{"explicit", LoopDetectingPolicyConfig{WindowStops: 8, MaxPanos: 2}, LoopDetectingPolicyConfig{WindowStops: 8, MaxPanos: 2}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			p := NewLoopDetectingPolicy(tt.in)
			if p.Config() != tt.want || p.Lookback() != tt.want.WindowStops || p.Name() != LoopDetecting {
				t.Fatalf("config = %+v", p.Config())
			}
		})
	}
}

func TestLoopDetectingPolicy_Stuck(t *testing.T) {
	cfg := LoopDetectingPolicyConfig{WindowStops: 4, MaxPanos: 2}
	tests := []struct {
		name   string
		recent []Visit
		want   bool
	}{
		{"window not full", visits("a", "b", "a"), false},
		{"two panos", visits("a", "b", "a", "b"), true},
		{"one pano", visits("a", "a", "a", "a"), true},
		{"four distinct", visits("a", "b", "c", "d"), false},
		{"only newest window counts", visits("x", "y", "z", "a", "b", "a", "b"), true},
		{"escaped loop", visits("a", "b", "a", "b", "c", "d"), false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := NewLoopDetectingPolicy(cfg).Stuck(tt.recent); got != tt.want {
				t.Fatalf("Stuck = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestLoopDetectingPolicy_Evaluate(t *testing.T) {
	stuck := visits("a", "b", "a", "b", "a", "b")
	unexplored := explore.AnnotatedLink{Link: explore.Link{PanoID: "c", Heading: 40, Bearing: "left"}, State: explore.Unexplored}
	visited := explore.AnnotatedLink{Link: explore.Link{PanoID: "a", Heading: 200, Bearing: "behind"}, Visits: 3, State: explore.Visited}
	tests := []struct {
		name     string
		state    State
		wantFire bool
		wantText string
	}{
		{"not stuck", State{Recent: visits("a", "b", "c", "d", "e", "f"), Roads: []explore.AnnotatedLink{unexplored}, RoadsKnown: true}, false, ""},
		{"links unavailable", State{Recent: stuck}, true,
			"LOOP: the last stops repeat a small set of panoramas. Consider recall or search_address; the choice is yours."},
		{"dead end", State{Recent: stuck, RoadsKnown: true}, true,
			"LOOP: dead end inside a repeated set. Consider search_address."},
		{"unexplored link", State{Recent: stuck, Roads: []explore.AnnotatedLink{visited, unexplored}, RoadsKnown: true}, true,
			"LOOP: the same small set of panoramas has been revisited in the recent turns. An unexplored link is 40° (left). You can take it, recall, or search_address."},
		{"all visited", State{Recent: stuck, Roads: []explore.AnnotatedLink{visited}, RoadsKnown: true}, true,
			"LOOP: the same small set of panoramas has been revisited in the recent turns. No unexplored link from here. You can recall or search_address."},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			a, fired := NewLoopDetectingPolicy(DefaultLoopDetectingPolicyConfig()).Evaluate(tt.state)
			if fired != tt.wantFire || a.Text != tt.wantText {
				t.Fatalf("fired=%v text=%q", fired, a.Text)
			}
			if fired && a.Policy != LoopDetecting {
				t.Fatalf("policy = %q", a.Policy)
			}
		})
	}
}

type counts map[string]int

func (c counts) VisitCount(pano string) int { return c[pano] }

// TestObservationText pins the composed road line plus LOOP hint to the exact
// text the pre-engine explore.Policy.Describe produced.
func TestObservationText(t *testing.T) {
	stuck := visits("a", "b", "a", "b", "a", "b")
	links := []explore.Link{{PanoID: "a", Heading: 10, Bearing: "ahead"}, {PanoID: "c", Heading: 40, Bearing: "left"}}
	tests := []struct {
		name   string
		links  []explore.Link
		ok     bool
		recent []Visit
		want   string
	}{
		{"unavailable loop", nil, false, stuck, "Roads: (link data unavailable; go_forward probes ahead). LOOP: the last stops repeat a small set of panoramas. Consider recall or search_address; the choice is yours."},
		{"dead end loop", nil, true, stuck, "Roads: dead end. LOOP: dead end inside a repeated set. Consider search_address."},
		{"links loop", links, true, stuck, "Roads from here: 10° (ahead, visited, visits 3); 40° (left, unexplored, visits 0). LOOP: the same small set of panoramas has been revisited in the recent turns. An unexplored link is 40° (left). You can take it, recall, or search_address."},
		{"links no loop", links, true, visits("a", "b"), "Roads from here: 10° (ahead, visited, visits 3); 40° (left, unexplored, visits 0)."},
	}
	engine := NewEngine(NewLoopDetectingPolicy(DefaultLoopDetectingPolicyConfig()))
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			roads := explore.Describe(tt.links, tt.ok, counts{"a": 3})
			got := Apply(roads.Text, engine.Evaluate(State{Recent: tt.recent, Roads: roads.Links, RoadsKnown: roads.Known}))
			if got != tt.want {
				t.Fatalf("got  %q\nwant %q", got, tt.want)
			}
		})
	}
}
