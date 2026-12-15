// Package walk moves the explorer along the Street View road graph over a requested
// distance: it chains panorama-to-panorama hops, follows the road through curves,
// and stops at the last panorama at or before the target, or earlier at a decision point.
package walk

import (
	"context"
	"errors"
	"fmt"
	"math"
	"strings"

	"github.com/kmesiab/weird-earth/internal/geo"
	"github.com/kmesiab/weird-earth/internal/streetview"
)

// Graph is the road graph. Node returns a panorama with its links in one call;
// ok=false means link data is unavailable and the walker falls back to probing.
type Graph interface {
	Node(ctx context.Context, panoID string) (streetview.Node, bool)
}

// Locator snaps a point (or pano ID) to a panorama. It is the free Static metadata
// endpoint in production and is used for probe hops and for resolving a bare pano ID.
type Locator interface {
	Resolve(ctx context.Context, location, panoID string, radiusM int) (streetview.Pano, error)
}

// VisitLog says which panoramas the explorer has already stood on.
type VisitLog interface {
	RecordedPano(pano string) bool
}

// Reason is why a walk ended.
type Reason string

// Stop reasons. Arrival reasons (SingleStep, Target) mean the request was satisfied.
const (
	SingleStep   Reason = "single-step"   // no distance was given: one hop, as before
	Target       Reason = "target"        // at or within slack of the distance, or the next pano would overshoot it
	Intersection Reason = "intersection"  // the road branches here
	DeadEnd      Reason = "dead-end"      // the link graph has no way onward
	NoRoadAhead  Reason = "no-road-ahead" // links exist but none continues in the direction of travel
	CoverageGap  Reason = "coverage-gap"  // link data unavailable and no panorama found ahead by probing
	Loop         Reason = "loop"          // the next pano was already visited during this walk
	Revisit      Reason = "revisit"       // fresh ground ended; the next pano is one visited earlier
	MaxHops      Reason = "max-hops"      // hop budget exhausted
	Timeout      Reason = "timeout"       // context deadline reached after at least one hop
)

// Arrived reports whether the request was satisfied rather than cut short.
func (r Reason) Arrived() bool { return r == SingleStep || r == Target }

// Mode is how one hop was found.
type Mode string

// Hop modes.
const (
	ModeLinks Mode = "tiles-links"
	ModeProbe Mode = "static-metadata-probe"
)

// ErrNoStreetView is returned when the start panorama cannot be located at all.
var ErrNoStreetView = errors.New("start panorama unavailable")

// Config tunes the walk. DefaultConfig gives the production values.
type Config struct {
	MaxHops         int       // hard cap on hops per walk
	FirstTurnDeg    float64   // first hop: max angle between camera heading and the chosen link
	ContinueTurnDeg float64   // later hops: max angle between the travel bearing and the chosen link
	BranchMinDeg    float64   // links at least this far apart from the straight-on link make an intersection
	SlackM          float64   // a hop may overshoot the target by this much
	ProbeDistancesM []float64 // fallback: how far ahead to probe, nearest first
	ProbeRadiusM    int       // fallback: snap radius for each probe
	LinkRadiusM     int       // radius when resolving a bare pano ID
}

// DefaultConfig returns the production tuning.
func DefaultConfig() Config {
	return Config{MaxHops: 200, FirstTurnDeg: 67.5, ContinueTurnDeg: 45, BranchMinDeg: 30, SlackM: 2,
		ProbeDistancesM: []float64{12, 25, 45}, ProbeRadiusM: 15, LinkRadiusM: 50}
}

// Request is one walk.
type Request struct {
	From               streetview.Pano // current panorama
	Heading            float64         // camera heading, degrees; picks the first link
	DistanceM          float64         // 0 = a single hop
	StopAtIntersection bool            // stop on the intersection panorama instead of driving through
}

// Hop is one panorama reached during a walk.
type Hop struct {
	Pano  streetview.Pano
	StepM float64 // haversine distance from the previous panorama
	CumM  float64 // path length from the start
	Mode  Mode
	Seen  bool // the explorer had stood here before this walk
}

// Result is what a walk did. Hops may be empty; Stop then says why nothing moved.
type Result struct {
	Hops     []Hop
	AskedM   float64
	CoveredM float64
	Stop     Reason
	Detail   string // human-readable specifics for Stop (bearings, gap sizes)
	Bearing  float64
	Passed   int // intersections driven through (StopAtIntersection=false)
	// End is the last panorama with its links; LinksKnown is false when only a probe located it.
	End        streetview.Node
	LinksKnown bool
}

// Walker chains hops. Construct it with New; it holds no per-walk state.
type Walker struct {
	graph Graph
	loc   Locator
	log   VisitLog
	cfg   Config
}

// New returns a Walker. log may be nil, which disables revisit detection. Zero Config
// fields take their DefaultConfig values.
func New(g Graph, l Locator, log VisitLog, cfg Config) *Walker {
	def := DefaultConfig()
	if cfg.MaxHops <= 0 {
		cfg.MaxHops = def.MaxHops
	}
	if cfg.FirstTurnDeg <= 0 {
		cfg.FirstTurnDeg = def.FirstTurnDeg
	}
	if cfg.ContinueTurnDeg <= 0 {
		cfg.ContinueTurnDeg = def.ContinueTurnDeg
	}
	if cfg.BranchMinDeg <= 0 {
		cfg.BranchMinDeg = def.BranchMinDeg
	}
	if cfg.SlackM <= 0 {
		cfg.SlackM = def.SlackM
	}
	if len(cfg.ProbeDistancesM) == 0 {
		cfg.ProbeDistancesM = def.ProbeDistancesM
	}
	if cfg.ProbeRadiusM <= 0 {
		cfg.ProbeRadiusM = def.ProbeRadiusM
	}
	if cfg.LinkRadiusM <= 0 {
		cfg.LinkRadiusM = def.LinkRadiusM
	}
	return &Walker{graph: g, loc: l, log: log, cfg: cfg}
}

// contextDone reports whether ctx has ended. After at least one hop a deadline becomes a
// Timeout result; otherwise the context error is returned with the hops taken so far.
func (w *Walker) contextDone(ctx context.Context, hop int, res *Result) (bool, error) {
	err := ctx.Err()
	if err == nil {
		return false, nil
	}
	if hop > 0 && errors.Is(err, context.DeadlineExceeded) {
		res.Stop, res.Detail = Timeout, "time budget for this walk ran out"
		return true, nil
	}
	return true, err
}

type cursor struct {
	node  streetview.Node
	known bool // node.Links is authoritative
	prev  string
	isNew bool // this pano was first reached in an earlier hop of this walk and unseen before
}

// Walk runs one request. Only an unlocatable start or a cancelled context is an error;
// every other outcome, including "could not move", is a Result with Stop set.
func (w *Walker) Walk(ctx context.Context, req Request) (Result, error) {
	res := Result{AskedM: req.DistanceM, Bearing: geo.Norm(req.Heading)}
	start, known := w.graph.Node(ctx, req.From.ID)
	if !known {
		start = streetview.Node{Pano: req.From}
	}
	if start.ID == "" {
		return res, ErrNoStreetView
	}
	cur := cursor{node: start, known: known}
	res.End, res.LinksKnown = cur.node, cur.known
	visited := map[string]bool{start.ID: true}
	travel := geo.Norm(req.Heading)
	maxHops := w.cfg.MaxHops
	if req.DistanceM <= 0 {
		maxHops = 1
	}

	for hop := 0; ; hop++ {
		if hop >= maxHops {
			if req.DistanceM <= 0 {
				res.Stop = SingleStep
			} else {
				res.Stop, res.Detail = MaxHops, fmt.Sprintf("hop limit of %d reached", maxHops)
			}
			return res, nil
		}
		if done, err := w.contextDone(ctx, hop, &res); done {
			return res, err
		}

		limit := w.cfg.ContinueTurnDeg
		if hop == 0 {
			limit = w.cfg.FirstTurnDeg
		}
		next, mode, stop, detail := w.choose(ctx, cur, travel, limit)
		if stop == "" && !next.known {
			// Probe and fallback hops carry no links. Ask Tiles again for this
			// panorama so road following and intersection stops resume once Tiles recovers.
			if n, ok := w.graph.Node(ctx, next.ID); ok && (n.Lat != 0 || n.Lon != 0) {
				next.Node, next.known = n, true
			}
		}
		if done, err := w.contextDone(ctx, hop, &res); done {
			return res, err
		}
		if stop != "" {
			res.Stop, res.Detail = stop, detail
			return res, nil
		}
		if visited[next.ID] {
			res.Stop, res.Detail = Loop, "the road leads back to a panorama already passed on this walk"
			return res, nil
		}
		seen := w.log != nil && w.log.RecordedPano(next.ID)
		if seen && hop > 0 && cur.isNew {
			res.Stop, res.Detail = Revisit, "the next panorama is ground you have already visited"
			return res, nil
		}
		step := geo.HaversineM(cur.node.Lat, cur.node.Lon, next.Lat, next.Lon)
		if hop > 0 && req.DistanceM > 0 && res.CoveredM+step > req.DistanceM+w.cfg.SlackM {
			res.Stop = Target
			res.Detail = fmt.Sprintf("the next panorama is %.0f m ahead and would overshoot by %.0f m", step, res.CoveredM+step-req.DistanceM)
			return res, nil
		}

		// Commit the hop.
		bearing := geo.Bearing(cur.node.Lat, cur.node.Lon, next.Lat, next.Lon)
		res.CoveredM += step
		res.Hops = append(res.Hops, Hop{Pano: next.Pano, StepM: step, CumM: res.CoveredM, Mode: mode, Seen: seen})
		visited[next.ID] = true
		if mode == ModeLinks {
			travel = bearing // follow the road, not the original heading
		}
		res.Bearing = geo.Norm(travel)
		cur = cursor{node: next.Node, known: next.known, prev: cur.node.ID, isNew: !seen}
		res.End, res.LinksKnown = cur.node, cur.known

		if req.DistanceM <= 0 {
			res.Stop = SingleStep
			return res, nil
		}
		if branches := w.branches(cur, travel); len(branches) > 0 {
			if req.StopAtIntersection {
				res.Stop, res.Detail = Intersection, "road also leads "+strings.Join(branches, ", ")
				return res, nil
			}
			res.Passed++
		}
		if res.CoveredM >= req.DistanceM-w.cfg.SlackM {
			res.Stop = Target
			return res, nil
		}
	}
}

type candidate struct {
	streetview.Node
	known bool
}

// choose picks the next panorama from cur, or returns the reason there is none.
func (w *Walker) choose(ctx context.Context, cur cursor, travel, limit float64) (candidate, Mode, Reason, string) {
	if !cur.known {
		return w.probe(ctx, cur, travel, limit)
	}
	if len(cur.node.Links) == 0 {
		return candidate{}, "", DeadEnd, "the link graph has no panorama beyond this one"
	}
	best, bestDiff := "", 361.0
	for _, l := range cur.node.Links {
		if l.PanoID == cur.prev {
			continue
		}
		if d := geo.AngleDiff(l.Heading, travel); d < bestDiff {
			best, bestDiff = l.PanoID, d
		}
	}
	switch {
	case best == "" && cur.prev != "":
		return candidate{}, "", DeadEnd, "the only link leads back the way you came"
	case best == "" || bestDiff > limit:
		return candidate{}, "", NoRoadAhead, fmt.Sprintf("no road within %.0f° of heading %.0f°", limit, travel)
	}
	n, known := w.graph.Node(ctx, best)
	if !known || (n.Lat == 0 && n.Lon == 0) { // transient Tiles failure or missing coordinates: locate by pano ID
		p, err := w.loc.Resolve(ctx, "", best, w.cfg.LinkRadiusM)
		if err != nil {
			return candidate{}, "", CoverageGap, fmt.Sprintf("linked panorama could not be resolved: %v", err)
		}
		return candidate{Node: streetview.Node{Pano: p}}, ModeLinks, "", ""
	}
	return candidate{Node: n, known: true}, ModeLinks, "", ""
}

// probe is the no-links fallback: look for a panorama straight ahead at growing offsets.
// limit is the same turn limit the link path uses for this hop.
func (w *Walker) probe(ctx context.Context, cur cursor, travel, limit float64) (candidate, Mode, Reason, string) {
	for _, d := range w.cfg.ProbeDistancesM {
		lat, lng := geo.Project(cur.node.Lat, cur.node.Lon, travel, d)
		p, err := w.loc.Resolve(ctx, fmt.Sprintf("%.7f,%.7f", lat, lng), "", w.cfg.ProbeRadiusM)
		if err != nil || p.ID == cur.node.ID || p.ID == cur.prev {
			continue
		}
		if geo.AngleDiff(geo.Bearing(cur.node.Lat, cur.node.Lon, p.Lat, p.Lon), travel) <= limit {
			return candidate{Node: streetview.Node{Pano: p}}, ModeProbe, "", ""
		}
	}
	return candidate{}, "", CoverageGap, "link data unavailable and no panorama found ahead by probing"
}

// branches lists the links at cur that leave the road at least BranchMinDeg away from
// the straight-on link, excluding the way back. Empty when the road does not fork.
func (w *Walker) branches(cur cursor, travel float64) []string {
	if !cur.known {
		return nil
	}
	var fwd []streetview.Link
	for _, l := range cur.node.Links {
		if l.PanoID != cur.prev {
			fwd = append(fwd, l)
		}
	}
	if len(fwd) < 2 {
		return nil
	}
	straight := fwd[0]
	for _, l := range fwd[1:] {
		if geo.AngleDiff(l.Heading, travel) < geo.AngleDiff(straight.Heading, travel) {
			straight = l
		}
	}
	var out []string
	for _, l := range fwd {
		if l.PanoID != straight.PanoID && geo.AngleDiff(l.Heading, straight.Heading) >= w.cfg.BranchMinDeg {
			out = append(out, relative(travel, l.Heading))
		}
	}
	return out
}

// relative renders a link heading relative to the travel bearing: "90° right".
func relative(travel, heading float64) string {
	d := geo.Norm(heading - travel)
	switch {
	case d < 22.5 || d > 337.5:
		return "ahead"
	case d <= 180:
		return fmt.Sprintf("%.0f° right", math.Round(d))
	default:
		return fmt.Sprintf("%.0f° left", math.Round(360-d))
	}
}
