package walk

import (
	"context"
	"errors"
	"fmt"
	"math"
	"testing"
	"time"

	"github.com/kmesiab/weird-earth/internal/apimock"
	"github.com/kmesiab/weird-earth/internal/geo"
	"github.com/kmesiab/weird-earth/internal/streetview"
)

const (
	originLat = 47.3
	originLng = -122.9
)

// visited is the explorer's own visit log (memory, not an external service).
type visited map[string]bool

func (v visited) RecordedPano(id string) bool { return v[id] }

// world is a mocked Google endpoint plus the visit log. The walker under test uses the
// production streetview client over HTTP for both its Graph and Locator.
type world struct {
	g    *apimock.Google
	seen visited
}

func newWorld(t *testing.T) *world {
	return &world{g: apimock.NewGoogle(t), seen: visited{}}
}

func (w *world) road(prefix string, heading float64, gaps ...float64) {
	w.g.Road(prefix, originLat, originLng, heading, gaps...)
}

func (w *world) walker(cfg Config) *Walker {
	sv := w.g.StreetView()
	return New(sv, sv, w.seen, cfg)
}

func even(n int, gap float64) []float64 { return apimock.Even(n, gap) }

func TestWalker_Walk(t *testing.T) {
	const east = 90.0
	tests := []struct {
		name      string
		build     func(w *world)
		req       Request
		cfg       func(c *Config)
		wantStop  Reason
		wantHops  int
		wantLast  string
		wantCover float64 // metres, checked to 0.5 m
		wantMode  Mode
	}{
		{
			name:  "exact distance reaches the target without a look-ahead call",
			build: func(w *world) { w.road("p", east, even(10, 10)...) },
			req:   Request{DistanceM: 50, Heading: east}, wantStop: Target, wantHops: 5, wantLast: "p5", wantCover: 50, wantMode: ModeLinks,
		},
		{
			name:  "overshoot stops at the last pano before the target",
			build: func(w *world) { w.road("p", east, even(10, 12)...) },
			req:   Request{DistanceM: 50, Heading: east}, wantStop: Target, wantHops: 4, wantLast: "p4", wantCover: 48, wantMode: ModeLinks,
		},
		{
			name:  "slack lets a hop overshoot by two metres",
			build: func(w *world) { w.road("p", east, even(10, 10.3)...) },
			req:   Request{DistanceM: 50, Heading: east}, wantStop: Target, wantHops: 5, wantLast: "p5", wantCover: 51.5, wantMode: ModeLinks,
		},
		{
			name:  "first hop is always taken even when it overshoots",
			build: func(w *world) { w.road("p", east, even(5, 30)...) },
			req:   Request{DistanceM: 10, Heading: east}, wantStop: Target, wantHops: 1, wantLast: "p1", wantCover: 30, wantMode: ModeLinks,
		},
		{
			name:  "omitted distance is a single step",
			build: func(w *world) { w.road("p", east, even(5, 30)...) },
			req:   Request{DistanceM: 0, Heading: east}, wantStop: SingleStep, wantHops: 1, wantLast: "p1", wantCover: 30, wantMode: ModeLinks,
		},
		{
			name: "stops on the intersection pano",
			build: func(w *world) {
				w.road("p", east, even(10, 10)...)
				w.g.AddPano("side1", w.g.Pano("p3").Lat+0.0002, w.g.Pano("p3").Lon) // a street leaving p3 due north
				w.g.Link("p3", "side1")
			},
			req: Request{DistanceM: 100, Heading: east, StopAtIntersection: true}, wantStop: Intersection, wantHops: 3, wantLast: "p3", wantCover: 30, wantMode: ModeLinks,
		},
		{
			name: "drives through an intersection when asked",
			build: func(w *world) {
				w.road("p", east, even(10, 10)...)
				w.g.AddPano("side1", w.g.Pano("p3").Lat+0.0002, w.g.Pano("p3").Lon)
				w.g.Link("p3", "side1")
			},
			req: Request{DistanceM: 100, Heading: east, StopAtIntersection: false}, wantStop: Target, wantHops: 10, wantLast: "p10", wantCover: 100, wantMode: ModeLinks,
		},
		{
			name: "T-junction with two sideways branches is an intersection",
			build: func(w *world) {
				w.road("p", east, even(3, 10)...)
				w.g.AddPano("n", w.g.Pano("p3").Lat+0.0002, w.g.Pano("p3").Lon)
				w.g.AddPano("s", w.g.Pano("p3").Lat-0.0002, w.g.Pano("p3").Lon)
				w.g.Link("p3", "n")
				w.g.Link("p3", "s")
			},
			req: Request{DistanceM: 100, Heading: east, StopAtIntersection: true}, wantStop: Intersection, wantHops: 3, wantLast: "p3", wantCover: 30, wantMode: ModeLinks,
		},
		{
			name:  "dead end",
			build: func(w *world) { w.road("p", east, even(3, 10)...) },
			req:   Request{DistanceM: 100, Heading: east, StopAtIntersection: true}, wantStop: DeadEnd, wantHops: 3, wantLast: "p3", wantCover: 30, wantMode: ModeLinks,
		},
		{
			name:  "nothing within the turn limit of the heading",
			build: func(w *world) { w.road("p", east, even(3, 10)...) },
			req:   Request{DistanceM: 100, Heading: 0}, wantStop: NoRoadAhead, wantHops: 0, wantLast: "p0", wantCover: 0,
		},
		{
			name: "follows a curve beyond the original heading",
			build: func(w *world) {
				lat, lng, h := originLat, originLng, east
				w.g.AddPano("p0", lat, lng)
				for i := 1; i <= 12; i++ { // 10 m hops turning 12° each: 144° of total turn
					h += 12
					lat, lng = geo.Project(lat, lng, h, 10)
					w.g.AddPano(fmt.Sprintf("p%d", i), lat, lng)
					w.g.Link(fmt.Sprintf("p%d", i-1), fmt.Sprintf("p%d", i))
				}
			},
			req: Request{DistanceM: 120, Heading: east + 12, StopAtIntersection: true}, wantStop: Target, wantHops: 12, wantLast: "p12", wantCover: 120, wantMode: ModeLinks,
		},
		{
			name: "right-angle corner stops the walk",
			build: func(w *world) {
				w.road("p", east, even(3, 10)...)
				lat, lng := w.g.Pano("p3").Lat, w.g.Pano("p3").Lon
				lat, lng = geo.Project(lat, lng, 180, 10)
				w.g.AddPano("q1", lat, lng)
				w.g.Link("p3", "q1")
			},
			req: Request{DistanceM: 100, Heading: east, StopAtIntersection: true}, wantStop: NoRoadAhead, wantHops: 3, wantLast: "p3", wantCover: 30, wantMode: ModeLinks,
		},
		{
			name: "ring road ends in a loop",
			build: func(w *world) {
				for i := 0; i < 12; i++ { // 12-gon, ~10 m sides, 30° turn per corner
					lat, lng := geo.Project(originLat, originLng, float64(i)*30, 20)
					w.g.AddPano(fmt.Sprintf("r%d", i), lat, lng)
				}
				for i := 0; i < 12; i++ {
					w.g.Link(fmt.Sprintf("r%d", i), fmt.Sprintf("r%d", (i+1)%12))
				}
			},
			req: Request{DistanceM: 500, Heading: 105, StopAtIntersection: true}, wantStop: Loop, wantHops: 11, wantLast: "r11", wantCover: -1, wantMode: ModeLinks,
		},
		{
			name:  "hop budget",
			build: func(w *world) { w.road("p", east, even(30, 10)...) },
			cfg:   func(c *Config) { c.MaxHops = 5 },
			req:   Request{DistanceM: 1000, Heading: east}, wantStop: MaxHops, wantHops: 5, wantLast: "p5", wantCover: 50, wantMode: ModeLinks,
		},
		{
			name: "entering visited ground after fresh ground is a revisit",
			build: func(w *world) {
				w.road("p", east, even(10, 10)...)
				w.seen["p4"], w.seen["p5"] = true, true
			},
			req: Request{DistanceM: 100, Heading: east}, wantStop: Revisit, wantHops: 3, wantLast: "p3", wantCover: 30, wantMode: ModeLinks,
		},
		{
			name: "walking an already-visited corridor on purpose is allowed",
			build: func(w *world) {
				w.road("p", east, even(10, 10)...)
				for i := 1; i <= 10; i++ {
					w.seen[fmt.Sprintf("p%d", i)] = true
				}
			},
			req: Request{DistanceM: 100, Heading: east}, wantStop: Target, wantHops: 10, wantLast: "p10", wantCover: 100, wantMode: ModeLinks,
		},
		{
			name:  "no tiles links: probes chain along the heading",
			build: func(w *world) { w.g.DisableTiles(); w.road("p", east, even(10, 10)...) },
			req:   Request{DistanceM: 40, Heading: east}, wantStop: Target, wantHops: 4, wantLast: "p4", wantCover: 40, wantMode: ModeProbe,
		},
		{
			name:  "no tiles links and no coverage ahead",
			build: func(w *world) { w.g.DisableTiles(); w.road("p", east, 10, 10, 200, 10) },
			req:   Request{DistanceM: 300, Heading: east}, wantStop: CoverageGap, wantHops: 2, wantLast: "p2", wantCover: 20, wantMode: ModeProbe,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			w := newWorld(t)
			tt.build(w)
			cfg := DefaultConfig()
			if tt.cfg != nil {
				tt.cfg(&cfg)
			}
			req := tt.req
			if req.From.ID == "" {
				req.From = w.g.Pano("p0")
				if r0 := w.g.Pano("r0"); r0.ID != "" {
					req.From = r0
				}
			}
			res, err := w.walker(cfg).Walk(context.Background(), req)
			if err != nil {
				t.Fatalf("Walk() error = %v", err)
			}
			if res.Stop != tt.wantStop || len(res.Hops) != tt.wantHops {
				t.Fatalf("Walk() stop=%s hops=%d (%s), want stop=%s hops=%d", res.Stop, len(res.Hops), res.Detail, tt.wantStop, tt.wantHops)
			}
			if tt.wantHops > 0 {
				last := res.Hops[len(res.Hops)-1]
				if last.Pano.ID != tt.wantLast || res.End.ID != tt.wantLast {
					t.Fatalf("ended at %s (End=%s), want %s", last.Pano.ID, res.End.ID, tt.wantLast)
				}
				if last.Mode != tt.wantMode {
					t.Fatalf("mode = %s, want %s", last.Mode, tt.wantMode)
				}
			}
			if tt.wantCover >= 0 && math.Abs(res.CoveredM-tt.wantCover) > 0.5 {
				t.Fatalf("covered %.2f m, want %.2f m", res.CoveredM, tt.wantCover)
			}
		})
	}
}

func TestWalker_Walk_CallBudget(t *testing.T) {
	w := newWorld(t)
	w.road("p", 90, even(10, 10)...)
	if _, err := w.walker(DefaultConfig()).Walk(context.Background(), Request{From: w.g.Pano("p0"), Heading: 90, DistanceM: 50}); err != nil {
		t.Fatal(err)
	}
	// start + one per hop; reaching the target must not cost a look-ahead call.
	if n := w.g.Calls(apimock.TilesMetadata); n != 6 {
		t.Fatalf("Tiles metadata calls = %d, want 6", n)
	}
	if n := w.g.Calls(apimock.TilesSession); n != 1 {
		t.Fatalf("createSession calls = %d, want 1 (the session is reused)", n)
	}
}

func TestWalker_Walk_OvershootCostsOneLookAhead(t *testing.T) {
	w := newWorld(t)
	w.road("p", 90, even(10, 12)...)
	if _, err := w.walker(DefaultConfig()).Walk(context.Background(), Request{From: w.g.Pano("p0"), Heading: 90, DistanceM: 50}); err != nil {
		t.Fatal(err)
	}
	if n := w.g.Calls(apimock.TilesMetadata); n != 1+4+1 {
		t.Fatalf("Tiles metadata calls = %d, want 6 (start, 4 hops, 1 rejected look-ahead)", n)
	}
}

type graphFunc func(context.Context, string) (streetview.Node, bool)

func (f graphFunc) Node(ctx context.Context, id string) (streetview.Node, bool) {
	return f(ctx, id)
}

func TestWalker_Walk_CancelledLookupDoesNotCommitCandidate(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	start := streetview.Pano{ID: "start", Lat: originLat, Lon: originLng}
	graph := graphFunc(func(_ context.Context, id string) (streetview.Node, bool) {
		if id == start.ID {
			return streetview.Node{Pano: start, Links: []streetview.Link{{PanoID: "next", Heading: 90}}}, true
		}
		lat, lon := geo.Project(start.Lat, start.Lon, 90, 10)
		cancel()
		return streetview.Node{Pano: streetview.Pano{ID: id, Lat: lat, Lon: lon}}, true
	})
	res, err := New(graph, nil, nil, DefaultConfig()).Walk(ctx, Request{From: start, Heading: 90})
	if !errors.Is(err, context.Canceled) || len(res.Hops) != 0 || res.End.ID != start.ID {
		t.Fatalf("Walk = %+v, %v; want cancellation at the start", res, err)
	}
}

func TestWalker_Walk_CancelledMidWalkKeepsHops(t *testing.T) {
	w := newWorld(t)
	w.road("p", 90, even(20, 10)...)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	w.g.OnTilesMetadata(func(n int) {
		if n == 4 {
			cancel()
		}
	})
	res, err := w.walker(DefaultConfig()).Walk(ctx, Request{From: w.g.Pano("p0"), Heading: 90, DistanceM: 200})
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("error = %v, want context.Canceled (stop=%s %s hops=%d)", err, res.Stop, res.Detail, len(res.Hops))
	}
	// The 4th Tiles call (fetching p3) is cut off in flight, so the two completed hops are kept.
	if len(res.Hops) != 2 || res.Hops[1].Pano.ID != "p2" {
		t.Fatalf("hops kept = %d, want 2 ending at p2", len(res.Hops))
	}
}

func TestWalker_Walk_DeadlineMidRequestIsTimeoutNotCoverageGap(t *testing.T) {
	w := newWorld(t)
	w.road("p", 90, even(20, 10)...)
	ctx, cancel := context.WithTimeout(context.Background(), 500*time.Millisecond)
	defer cancel()
	deadline, _ := ctx.Deadline()
	w.g.OnTilesMetadata(func(n int) {
		if n == 4 { // hold the p3 lookup until the walk's time budget has run out
			time.Sleep(time.Until(deadline) + 50*time.Millisecond)
		}
	})
	res, err := w.walker(DefaultConfig()).Walk(ctx, Request{From: w.g.Pano("p0"), Heading: 90, DistanceM: 200})
	if err != nil {
		t.Fatalf("error = %v, want a Timeout result", err)
	}
	if res.Stop != Timeout || len(res.Hops) != 2 {
		t.Fatalf("stop=%s (%s) hops=%d, want timeout after 2 hops", res.Stop, res.Detail, len(res.Hops))
	}
}

func TestWalker_Walk_ResolvesLinkTargetWhenNodeFails(t *testing.T) {
	w := newWorld(t)
	w.road("p", 90, even(3, 10)...)
	w.g.FailTilesMetadata("p2") // HTTP 500 from Tiles for one pano, as a transient error would
	res, err := w.walker(DefaultConfig()).Walk(context.Background(), Request{From: w.g.Pano("p0"), Heading: 90, DistanceM: 30})
	if err != nil {
		t.Fatal(err)
	}
	if res.Stop != Target || len(res.Hops) != 3 || res.End.ID != "p3" {
		t.Fatalf("walk did not recover and reach the target: stop=%s end=%s hops=%+v", res.Stop, res.End.ID, res.Hops)
	}
	if hop := res.Hops[1]; hop.Pano.ID != "p2" || hop.Mode != ModeLinks {
		t.Errorf("second hop = %+v, want the linked pano resolved by ID", hop)
	}
	// p2's links were unknown, so p3 was reached by probing; Tiles then answered for p3, so its links are known.
	if hop := res.Hops[2]; hop.Pano.ID != "p3" || hop.Mode != ModeProbe || !res.LinksKnown {
		t.Errorf("third hop = %+v, links known = %v; want a probe hop whose links were recovered from Tiles", hop, res.LinksKnown)
	}
	if n := w.g.Calls(apimock.StaticMetadata); n < 2 {
		t.Errorf("Static metadata calls = %d, want at least one lookup and one probe", n)
	}
}

func TestWalker_New_DefaultsSlackM(t *testing.T) {
	w := newWorld(t)
	w.road("p", 90, even(8, 10.3)...)
	res, err := w.walker(Config{}).Walk(context.Background(), Request{From: w.g.Pano("p0"), Heading: 90, DistanceM: 50})
	if err != nil {
		t.Fatal(err)
	}
	// With the default 2 m slack the fifth hop at 51.5 m is accepted; zero slack stops at 41.2 m.
	if len(res.Hops) != 5 || math.Abs(res.CoveredM-51.5) > 0.5 || res.Stop != Target {
		t.Fatalf("hops=%d covered=%.1f stop=%s, want 5 hops, 51.5 m, target", len(res.Hops), res.CoveredM, res.Stop)
	}
}

func TestWalker_Walk_RecoversLinksAfterProbe(t *testing.T) {
	w := newWorld(t)
	w.road("p", 90, even(5, 10)...)
	// Side road off p3: p3 is an intersection.
	p3 := w.g.Pano("p3")
	lat, lng := geo.Project(p3.Lat, p3.Lon, 0, 10)
	w.g.AddPano("side", lat, lng)
	w.g.Link("p3", "side")

	// Tiles answers for the start, then fails for p1, so p1 is located by ID
	// without links and the next hop is found by probing.
	w.g.FailTilesMetadata("p1")
	res, err := w.walker(DefaultConfig()).Walk(context.Background(), Request{From: w.g.Pano("p0"), Heading: 90, DistanceM: 200, StopAtIntersection: true})
	if err != nil {
		t.Fatal(err)
	}
	if res.Stop != Intersection || res.End.ID != "p3" {
		t.Fatalf("stop=%s (%s) end=%s hops=%+v; want intersection stop at p3", res.Stop, res.Detail, res.End.ID, res.Hops)
	}
}

// The start's Tiles request is the client's first. A transient HTTP 500 there
// must not switch Tiles off for the rest of the walk: the probe hop to p1 asks
// Tiles again, sees the side road, and stops at the intersection.
func TestWalker_Walk_FirstTilesFailureStillStopsAtIntersection(t *testing.T) {
	w := newWorld(t)
	w.road("p", 90, even(4, 12)...)
	p1 := w.g.Pano("p1")
	lat, lng := geo.Project(p1.Lat, p1.Lon, 0, 12)
	w.g.AddPano("side", lat, lng)
	w.g.Link("p1", "side")

	w.g.FailTilesMetadata("p0")
	res, err := w.walker(DefaultConfig()).Walk(context.Background(), Request{From: w.g.Pano("p0"), Heading: 90, DistanceM: 200, StopAtIntersection: true})
	if err != nil {
		t.Fatal(err)
	}
	if res.Stop != Intersection || res.End.ID != "p1" || math.Abs(res.CoveredM-12) > 0.5 {
		t.Fatalf("stop=%s (%s) end=%s covered=%.1f hops=%+v; want intersection stop at p1 after 12 m", res.Stop, res.Detail, res.End.ID, res.CoveredM, res.Hops)
	}
}

// With Tiles unavailable every hop is a probe. After the first hop the probe
// must honour ContinueTurnDeg (45°): a panorama 60° off the travel bearing is
// not the road ahead, so the walk ends at p1 instead of turning onto it.
func TestWalker_Walk_ProbeHonoursContinueTurnLimit(t *testing.T) {
	w := newWorld(t)
	w.g.DisableTiles()
	w.road("p", 90, 10)
	p1 := w.g.Pano("p1")
	lat, lng := geo.Project(p1.Lat, p1.Lon, 30, 10)
	w.g.AddPano("off", lat, lng)

	res, err := w.walker(DefaultConfig()).Walk(context.Background(), Request{From: w.g.Pano("p0"), Heading: 90, DistanceM: 200, StopAtIntersection: true})
	if err != nil {
		t.Fatal(err)
	}
	if res.Stop != CoverageGap || res.End.ID != "p1" || len(res.Hops) != 1 {
		t.Fatalf("stop=%s (%s) end=%s hops=%+v; want coverage-gap at p1 after one hop", res.Stop, res.Detail, res.End.ID, res.Hops)
	}
}
