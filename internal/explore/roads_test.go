package explore

import "testing"

type counts map[string]int

func (c counts) VisitCount(pano string) int { return c[pano] }

func TestAnnotate_VisitCounts(t *testing.T) {
	got := Annotate([]Link{{PanoID: "a", Heading: 10, Bearing: "ahead"}, {PanoID: "b", Heading: 90, Bearing: "right"}}, counts{"a": 3})
	if got[0].State != Visited || got[0].Visits != 3 {
		t.Fatalf("visited = %+v", got[0])
	}
	if got[1].State != Unexplored || got[1].Visits != 0 {
		t.Fatalf("unexplored = %+v", got[1])
	}
}

func TestDescribe(t *testing.T) {
	links := []Link{{PanoID: "a", Heading: 10, Bearing: "ahead"}, {PanoID: "b", Heading: 90, Bearing: "right"}}
	tests := []struct {
		name      string
		links     []Link
		ok        bool
		wantText  string
		wantKnown bool
		wantLinks int
	}{
		{"unavailable", nil, false, "Roads: (link data unavailable; go_forward probes ahead).", false, 0},
		{"dead end", nil, true, "Roads: dead end.", true, 0},
		{"links", links, true, "Roads from here: 10° (ahead, visited, visits 3); 90° (right, unexplored, visits 0).", true, 2},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := Describe(tt.links, tt.ok, counts{"a": 3})
			if got.Text != tt.wantText || got.Known != tt.wantKnown || len(got.Links) != tt.wantLinks {
				t.Fatalf("got %+v", got)
			}
		})
	}
}
