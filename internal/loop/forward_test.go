package loop

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/kmesiab/weird-earth/internal/apimock"
	"github.com/kmesiab/weird-earth/internal/events"
	"github.com/kmesiab/weird-earth/internal/geo"
)

// go_forward runs end to end: the real harness, tool, walker and streetview client, with
// only the Google Static/Tiles endpoints mocked. Each case lays out its own road.

const east = 90.0

// sideStreet adds a panorama 20 m due north of at and links it, making at an intersection.
func sideStreet(g *apimock.Google, at, id string) {
	p := g.Pano(at)
	lat, lng := geo.Project(p.Lat, p.Lon, 0, 20)
	g.AddPano(id, lat, lng)
	g.Link(at, id)
}

// placeAt stands the camera on pano id facing heading, as search_address would.
func placeAt(h *Harness, a *apis, id string, heading float64) {
	p := a.google.Pano(id)
	h.Cam = Camera{Pano: p.ID, Lat: p.Lat, Lng: p.Lon, Heading: heading, FOV: 90, Copyright: p.Copyright}
}

func TestGoForward_Execute(t *testing.T) {
	tests := []struct {
		name         string
		build        func(g *apimock.Google)
		heading      float64
		args         map[string]string
		before       []string // panoramas already in memory before the walk
		wantContains []string
		wantErr      string
		wantVisits   []string
		wantPano     string
		wantNoWalk   bool // the request must be rejected before any Tiles call
	}{
		{
			name:    "single step keeps the old observation shape",
			build:   func(g *apimock.Google) { g.Road("p", seedLat, seedLng, east, apimock.Even(5, 10)...) },
			heading: east, wantContains: []string{"Walked 10 m via tiles-links.", "pano p1", "Roads from here: 270° (behind", "90° (ahead"},
			wantVisits: []string{"p1"}, wantPano: "p1",
		},
		{
			name: "distance with unit, early stop at an intersection",
			build: func(g *apimock.Google) {
				g.Road("p", seedLat, seedLng, east, apimock.Even(10, 10)...)
				sideStreet(g, "p3", "side")
			},
			heading: east, args: map[string]string{"distance": "0.5", "unit": "miles"},
			wantContains: []string{"Walked 30 m of 805 m asked in 3 step(s) via tiles-links", "Stopped: intersection:"},
			wantVisits:   []string{"p1", "p2", "p3"}, wantPano: "p3",
		},
		{
			name: "overshoot wording and stop_at_intersection=false",
			build: func(g *apimock.Google) {
				g.Road("p", seedLat, seedLng, east, 10, 10, 10, 15, 10)
				sideStreet(g, "p1", "side")
			},
			heading: east, args: map[string]string{"distance": "50", "stop_at_intersection": "false"},
			wantContains: []string{"Walked 45 m of 50 m asked in 4 step(s)", "arrived at the last panorama before the target", "Drove through 1 intersection(s)."},
			wantVisits:   []string{"p1", "p2", "p3", "p4"}, wantPano: "p4",
		},
		{
			name:    "first hop is taken even when it is longer than the request",
			build:   func(g *apimock.Google) { g.Road("p", seedLat, seedLng, east, 30) },
			heading: east, args: map[string]string{"distance": "10"},
			wantContains: []string{"Walked 30 m of 10 m asked in 1 step(s)"},
			wantVisits:   []string{"p1"}, wantPano: "p1",
		},
		{
			name:    "unit conversion: 700 feet is 213 m",
			build:   func(g *apimock.Google) { g.Road("p", seedLat, seedLng, east, apimock.Even(30, 10)...) },
			heading: east, args: map[string]string{"distance": "700", "unit": "feet", "stop_at_intersection": "false"},
			wantContains: []string{"Walked 210 m of 213 m asked in 21 step(s)"}, wantPano: "p21",
		},
		{
			name:    "request over a mile is clamped and says so",
			build:   func(g *apimock.Google) { g.Road("p", seedLat, seedLng, east, apimock.Even(3, 10)...) },
			heading: east, args: map[string]string{"distance": "10", "unit": "miles"},
			wantContains: []string{"clamped to the 1609 m maximum", "dead end"}, wantVisits: []string{"p1", "p2", "p3"}, wantPano: "p3",
		},
		{
			name:    "revisits are counted",
			build:   func(g *apimock.Google) { g.Road("p", seedLat, seedLng, east, apimock.Even(5, 10)...) },
			heading: east, args: map[string]string{"distance": "30"}, before: []string{"p1", "p2"},
			wantContains: []string{"2 of 3 panoramas on this walk were already visited"}, wantVisits: []string{"p1", "p2", "p3"}, wantPano: "p3",
		},
		{
			name:    "no road ahead becomes a tool error that carries the road hint",
			build:   func(g *apimock.Google) { g.Road("p", seedLat, seedLng, east, apimock.Even(3, 10)...) },
			heading: 180, args: map[string]string{"distance": "30"},
			wantErr: "no road within", wantContains: []string{"Roads from here: 90° (90° left"}, wantPano: "p0",
		},
		{
			name:    "unparseable distance never reaches the walker",
			build:   func(g *apimock.Google) { g.Road("p", seedLat, seedLng, east, apimock.Even(3, 10)...) },
			heading: east, args: map[string]string{"distance": "far"},
			wantErr: "invalid distance", wantPano: "p0", wantNoWalk: true,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			h, a := newBareHarness(t)
			tt.build(a.google)
			placeAt(h, a, "p0", tt.heading)
			for _, id := range tt.before {
				p := a.google.Pano(id)
				h.Mem.RecordVisit(0, id, p.Lat, p.Lon, tt.heading)
			}
			_, sub, cancel := h.Bus.Subscribe()
			defer cancel()

			o := h.Step(context.Background(), GoForward, tt.args)

			if tt.wantErr != "" {
				if !strings.HasPrefix(o.Text, "ERROR:") || !strings.Contains(o.Text, tt.wantErr) {
					t.Fatalf("observation = %q, want error containing %q", o.Text, tt.wantErr)
				}
			} else if strings.HasPrefix(o.Text, "ERROR:") {
				t.Fatalf("unexpected error: %q", o.Text)
			}
			if h.Cam.Pano != tt.wantPano || h.Cam.Heading != tt.heading {
				t.Fatalf("camera = %s; want pano %s heading %.0f (observation %q)", h.Cam, tt.wantPano, tt.heading, o.Text)
			}
			for _, s := range tt.wantContains {
				if !strings.Contains(o.Text, s) {
					t.Errorf("observation %q missing %q", o.Text, s)
				}
			}
			if tt.wantNoWalk && a.google.Calls(apimock.TilesMetadata) != 0 {
				t.Fatalf("rejected request still made %d Tiles calls", a.google.Calls(apimock.TilesMetadata))
			}
			if o.Image != nil || a.google.Calls(apimock.StaticImage) != 0 {
				t.Fatal("a move must not fetch or return an image")
			}
			if tt.wantVisits == nil {
				return
			}
			var published []string
		drain:
			for {
				select {
				case e := <-sub:
					if e.Kind == events.KindVisit {
						published = append(published, e.Data.(map[string]any)["pano"].(string))
					}
				default:
					break drain
				}
			}
			if strings.Join(published, ",") != strings.Join(tt.wantVisits, ",") {
				t.Fatalf("published visits %v, want one per hop %v", published, tt.wantVisits)
			}
			for _, id := range tt.wantVisits {
				want := 1
				for _, b := range tt.before {
					if b == id {
						want = 2
					}
				}
				if got := h.Mem.VisitCount(id); got != want {
					t.Fatalf("visit count for %s = %d, want %d", id, got, want)
				}
			}
		})
	}
}

func TestGoForward_CancelledWalkKeepsHops(t *testing.T) {
	h, a := newBareHarness(t)
	a.google.Road("p", seedLat, seedLng, east, apimock.Even(20, 10)...)
	placeAt(h, a, "p0", east)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	a.google.OnTilesMetadata(func(n int) {
		if n == 4 {
			cancel()
		}
	})
	o := h.Step(ctx, GoForward, map[string]string{"distance": "200"})
	if strings.HasPrefix(o.Text, "ERROR:") || h.Cam.Pano != "p2" {
		t.Fatalf("camera %s, observation = %q", h.Cam, o.Text)
	}
	for _, s := range []string{"Walked 20 m of 200 m asked in 2 step(s)", "the walk was cancelled after the steps already taken"} {
		if !strings.Contains(o.Text, s) {
			t.Errorf("observation %q missing %q", o.Text, s)
		}
	}
	if h.Mem.VisitCount("p1") != 1 || h.Mem.VisitCount("p2") != 1 {
		t.Fatalf("visits p1=%d p2=%d", h.Mem.VisitCount("p1"), h.Mem.VisitCount("p2"))
	}
}

func TestGoForward_Schema(t *testing.T) {
	h, _ := newBareHarness(t)
	var tool Tool
	for _, x := range h.Tools() {
		if x.Name() == GoForward {
			tool = x
		}
	}
	if tool == nil {
		t.Fatal("go_forward tool not registered")
	}
	b, err := json.Marshal(tool.Schema())
	if err != nil {
		t.Fatal(err)
	}
	var s struct {
		Type       string `json:"type"`
		Required   []string
		Properties map[string]struct {
			Type string
			Enum []string
		}
	}
	if err := json.Unmarshal(b, &s); err != nil {
		t.Fatal(err)
	}
	if s.Type != "object" || len(s.Required) != 0 {
		t.Fatalf("schema = %s; every argument must be optional", b)
	}
	if s.Properties["distance"].Type != "number" || s.Properties["stop_at_intersection"].Type != "boolean" || len(s.Properties["unit"].Enum) != 4 {
		t.Fatalf("schema properties = %s", b)
	}
}

func TestGoForward_FallsBackToProbesWithoutTiles(t *testing.T) {
	h, a := newBareHarness(t)
	a.google.DisableTiles() // createSession returns 403, as when the Map Tiles API is not enabled for the key
	a.google.Road("p", seedLat, seedLng, east, apimock.Even(10, 10)...)
	placeAt(h, a, "p0", east)
	o := h.Step(context.Background(), GoForward, map[string]string{"distance": "40"})
	if h.Cam.Pano != "p4" || !strings.Contains(o.Text, "Walked 40 m of 40 m asked in 4 step(s) via static-metadata-probe") {
		t.Fatalf("camera %s, observation = %q", h.Cam, o.Text)
	}
	if a.google.Calls(apimock.TilesMetadata) != 0 || a.google.Calls(apimock.StaticMetadata) == 0 {
		t.Fatalf("expected Static metadata probes only: tiles=%d static=%d", a.google.Calls(apimock.TilesMetadata), a.google.Calls(apimock.StaticMetadata))
	}
}

func TestGoForward_CoverageGapWithoutTilesIsAnError(t *testing.T) {
	h, a := newBareHarness(t)
	a.google.DisableTiles()
	a.google.Road("p", seedLat, seedLng, east, 200) // far beyond the 12/25/45 m probes
	placeAt(h, a, "p0", east)
	o := h.Step(context.Background(), GoForward, map[string]string{"distance": "100"})
	if !strings.HasPrefix(o.Text, "ERROR:") || !strings.Contains(o.Text, "no panorama found ahead by probing") || !strings.Contains(o.Text, "link data unavailable") {
		t.Fatalf("observation = %q", o.Text)
	}
	if errors.Is(h.fatalErr, errUnableToSee) {
		t.Fatal("a failed move must not be fatal")
	}
}

func TestGoForward_SearchThenWalk(t *testing.T) {
	h, a := newHarness(t)
	ctx := context.Background()
	if o := h.Step(ctx, SearchAddress, map[string]string{"query": "Shibuya"}); h.Cam.Pano != "s0" {
		t.Fatalf("search_address: %q", o.Text)
	}
	o := h.Step(ctx, GoForward, map[string]string{"distance": "1", "unit": "km"})
	if h.Cam.Pano != "s6" || !strings.Contains(o.Text, "in 6 step(s)") || !strings.Contains(o.Text, "dead end") {
		t.Fatalf("camera %s, observation = %q", h.Cam, o.Text)
	}
	if a.google.Calls(apimock.Geocode) != 1 {
		t.Fatalf("geocode calls = %d, want 1", a.google.Calls(apimock.Geocode))
	}
}
