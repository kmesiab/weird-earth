package loop

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/kmesiab/weird-earth/internal/llm"
	"github.com/kmesiab/weird-earth/internal/streetview"
	"github.com/kmesiab/weird-earth/internal/walk"
)

// ForwardConfig bounds go_forward.
type ForwardConfig struct {
	MaxDistanceM float64       // requests above this are clamped
	Timeout      time.Duration // wall-clock budget for one walk; 0 = none
}

// DefaultForwardConfig returns one mile and a 45 s budget.
func DefaultForwardConfig() ForwardConfig {
	return ForwardConfig{MaxDistanceM: walk.MaxDistanceM, Timeout: 45 * time.Second}
}

// goForward walks along the road, one step by default or up to a requested distance.
type goForward struct{ env ForwardEnv }

// NewGoForward builds the walk tool from its dependencies.
func NewGoForward(env ForwardEnv) Tool { return goForward{env} }

func (goForward) Name() string { return GoForward }

func (goForward) Description() string {
	return "Walk forward along the road in the direction you are facing. With no distance you take one step to the next panorama (about 10 m). " +
		"With a distance (e.g. 150 meters, 0.5 miles) the walk chains steps until it has covered that far, stopping at the last panorama at or before the target. " +
		"Your heading stays the same and you see nothing on the way: take_picture when you arrive. " +
		"The walk stops early at an intersection (unless stop_at_intersection is false), a dead end, a corner where the road turns away, a gap in coverage, " +
		"or when it would loop back onto ground you already visited. The result states how far you got and why you stopped. Maximum one mile per call."
}

func (goForward) Schema() llm.Schema {
	exclusiveMin, maximum := 0.0, 100000.0
	return llm.ObjectSchema(map[string]llm.Property{
		"distance": {
			Type: "number", ExclusiveMinimum: &exclusiveMin, Maximum: &maximum,
			Description: "How far to walk along the road, in the given unit. Omit to take a single step (about 10 m). Anything over one mile is clamped to one mile.",
		},
		"unit": {
			Type: "string", Enum: []string{"meters", "feet", "kilometers", "miles"}, Default: "meters",
			Description: "Unit for distance. Defaults to meters.",
		},
		"stop_at_intersection": {
			Type: "boolean", Default: true,
			Description: "Stop on the first panorama where the road branches, so you can look and choose (default true). Set false to drive straight through junctions.",
		},
	})
}

// Execute walks, records every hop as a visit (no pictures are taken), updates the camera
// to the last panorama, and reports asked-versus-covered distance and why the walk ended.
func (t goForward) Execute(ctx context.Context, cam *Camera, args map[string]string) (Observation, error) {
	env := t.env
	cfg := env.ForwardConfig()
	d, err := walk.ParseDistance(args["distance"], args["unit"], cfg.MaxDistanceM)
	if err != nil {
		return Observation{}, fmt.Errorf("go_forward: %w", err)
	}
	if cfg.Timeout > 0 && d.Meters > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, cfg.Timeout)
		defer cancel()
	}
	res, err := env.Walk(ctx, walk.Request{
		From:               streetview.Pano{ID: cam.Pano, Lat: cam.Lat, Lon: cam.Lng, Copyright: cam.Copyright},
		Heading:            cam.Heading,
		DistanceM:          d.Meters,
		StopAtIntersection: args["stop_at_intersection"] != "false",
	})
	if err != nil && len(res.Hops) == 0 {
		return Observation{}, fmt.Errorf("go_forward: %w", err)
	}
	if len(res.Hops) == 0 {
		return Observation{}, errors.New(res.Detail + ". " + env.RoadsFor(res.End.Links, res.LinksKnown, cam.Heading))
	}

	revisited := 0
	for _, hop := range res.Hops {
		before := env.RecordVisit(env.CurrentTurn(), hop.Pano.ID, hop.Pano.Lat, hop.Pano.Lon, cam.Heading)
		if before > 0 {
			revisited++
		}
		env.PublishVisit(hop.Pano.ID, hop.Pano.Lat, hop.Pano.Lon, false)
	}
	last := res.Hops[len(res.Hops)-1]
	cam.Pano, cam.Lat, cam.Lng, cam.Copyright = last.Pano.ID, last.Pano.Lat, last.Pano.Lon, last.Pano.Copyright

	var b strings.Builder
	if res.Stop == walk.SingleStep {
		fmt.Fprintf(&b, "Walked %.0f m via %s. %s.", res.CoveredM, last.Mode, cam)
	} else {
		stop := stopText(res)
		if err != nil {
			stop = "the walk was cancelled after the steps already taken"
		}
		fmt.Fprintf(&b, "Walked %.0f m of %.0f m asked in %d step(s) via %s. %s. Stopped: %s.", res.CoveredM, d.Meters, len(res.Hops), modes(res.Hops), cam, stop)
		if d.Clamped {
			fmt.Fprintf(&b, " (Request of %.0f m clamped to the %.0f m maximum.)", d.Requested, d.Meters)
		}
		if res.Bearing != cam.Heading && walk.ModeLinks == last.Mode {
			fmt.Fprintf(&b, " The road now runs toward %.0f°; your camera still faces %.0f°.", res.Bearing, cam.Heading)
		}
		if res.Passed > 0 {
			fmt.Fprintf(&b, " Drove through %d intersection(s).", res.Passed)
		}
	}
	if revisited > 0 {
		if len(res.Hops) == 1 {
			fmt.Fprintf(&b, " MEMORY: you have stood here before.")
		} else {
			fmt.Fprintf(&b, " MEMORY: %d of %d panoramas on this walk were already visited.", revisited, len(res.Hops))
		}
	}
	return Observation{Text: b.String() + " " + env.RoadsFor(res.End.Links, res.LinksKnown, cam.Heading)}, nil
}

func modes(hops []walk.Hop) string {
	seen := map[walk.Mode]bool{}
	var out []string
	for _, h := range hops {
		if !seen[h.Mode] {
			seen[h.Mode] = true
			out = append(out, string(h.Mode))
		}
	}
	return strings.Join(out, "+")
}

func stopText(r walk.Result) string {
	switch r.Stop {
	case walk.Target:
		if r.Detail != "" {
			return "arrived at the last panorama before the target (" + r.Detail + ")"
		}
		return "arrived at the target distance"
	case walk.Intersection:
		return "intersection: " + r.Detail
	case walk.DeadEnd:
		return "dead end: " + r.Detail
	case walk.NoRoadAhead:
		return "the road turns away: " + r.Detail
	case walk.CoverageGap:
		return "coverage gap: " + r.Detail
	case walk.Loop:
		return "loop: " + r.Detail
	case walk.Revisit:
		return "revisit: " + r.Detail
	case walk.MaxHops:
		return "hop limit: " + r.Detail
	case walk.Timeout:
		return "timeout: " + r.Detail
	}
	return string(r.Stop)
}
